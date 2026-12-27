package anilist

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Changes are the fields anilist_save sets; nil ones stay as they are.
type Changes struct {
	Status             *string
	Progress, Volumes  *int
	Score              *float64
	Repeat, Priority   *int
	Notes              *string
	Private, Hidden    *bool
	Started, Completed *Date
	CustomLists        *[]string          // the whole set; a name not yet a custom list becomes one
	Advanced           map[string]float64 // by category; the categories not given stay
}

func (c Changes) empty() bool {
	return c.Status == nil && c.Progress == nil && c.Volumes == nil && c.Score == nil && c.Repeat == nil &&
		c.Priority == nil && c.Notes == nil && c.Private == nil && c.Hidden == nil && c.Started == nil &&
		c.Completed == nil && c.CustomLists == nil && c.Advanced == nil
}

const (
	// MaxMany is how many titles one call saves.
	MaxMany = 50
	// MaxRemove is how many titles one call removes. AniList has no bulk delete and counts every
	// deletion against its rate limit, several in one request included, so this many must fit in
	// a minute's 30 with room for the calls around them.
	MaxRemove = 20
)

// lookup is the signed-in user and the titles with the user's entries for them, by media ID,
// checked to be theirs. It reads the user afresh, for their current list options.
func (a *AniList) lookup(ctx context.Context, ids []int) (User, map[int]*Media, error) {
	var data struct {
		Viewer User
		Page   struct{ Media []Media }
	}
	err := a.client.Do(ctx, `query Entries($ids: [Int]) { Viewer { `+userFields+` } Page(perPage: 50) { `+
		`media(id_in: $ids) { `+mediaFields+` mediaListEntry { `+entryFields+` } } } }`, map[string]any{"ids": ids}, &data)
	if err != nil {
		return User{}, nil, err
	}
	v := data.Viewer
	a.remember(v)
	found := map[int]*Media{}
	for i := range data.Page.Media {
		m := &data.Page.Media[i]
		found[m.ID] = m
	}
	for _, id := range ids {
		m := found[id]
		if m == nil {
			return v, nil, fmt.Errorf("no anime or manga has media ID %d: find it with anilist_search", id)
		}
		if e := m.MediaListEntry; e != nil && e.UserID != v.ID {
			return v, nil, fmt.Errorf("the list entry for %d belongs to another account", id)
		}
	}
	return v, found, nil
}

// Save adds a title to the list, or changes its entry, setting only the given fields.
func (a *AniList) Save(ctx context.Context, id int, c Changes) (string, error) {
	v, found, err := a.lookup(ctx, []int{id})
	if err != nil {
		return "", err
	}
	m := found[id]
	before := m.MediaListEntry
	format := v.format()
	if err := check(c, m, before, format); err != nil {
		return "", err
	}
	options := v.Lists(m.Type)
	advanced, err := advancedScores(c.Advanced, options, before, format)
	if err != nil {
		return "", err
	}
	var created []string
	if c.CustomLists != nil {
		var lists []string
		lists, created = customLists(*c.CustomLists, options.CustomLists)
		c.CustomLists = &lists
	}
	if len(created) > 0 {
		if err := a.createLists(ctx, m.Type, options, created); err != nil {
			return "", err
		}
	}
	var mu mutation
	mu.add("id", "Int", before != nil, entryID(before))
	mu.add("mediaId", "Int", before == nil, id)
	fields(&mu, c)
	mu.add("customLists", "[String]", c.CustomLists != nil, deref(c.CustomLists))
	mu.add("advancedScores", "[Float]", advanced != nil, advanced)
	var data struct{ SaveMediaListEntry Entry }
	if err := a.client.Do(ctx, mu.query("Save", "SaveMediaListEntry", entryFields), mu.vars, &data); err != nil {
		return "", err
	}
	after := &data.SaveMediaListEntry
	name := fmt.Sprintf("%s (%d)", title(m), m.ID)
	// AniList ignores a custom list it doesn't have, and its list settings can be read out of
	// date for a while after a change, so the result is checked rather than assumed.
	var missing []string
	if c.CustomLists != nil {
		for _, list := range *c.CustomLists {
			if find(after.CustomLists, list) == "" {
				missing = append(missing, list)
			}
		}
	}
	// Hidden from the status lists and in no custom list, the entry would show nowhere on
	// AniList: whatever led there, show it again.
	nowhere := after.HiddenFromStatusLists && len(after.CustomLists) == 0
	if nowhere {
		var shown struct{ SaveMediaListEntry Entry }
		if err := a.client.Do(ctx, `mutation Unhide($id: Int) { SaveMediaListEntry(id: $id, hiddenFromStatusLists: false) { `+
			entryFields+` } }`, map[string]any{"id": after.ID}, &shown); err != nil {
			return "", fmt.Errorf("AniList saved %s as %s, but it is hidden from the status lists and in no custom list, "+
				"so it shows nowhere, and showing it again failed: %w", name, entryState(after, m, format, false), err)
		}
		after = &shown.SaveMediaListEntry
	}
	switch {
	case len(missing) > 0:
		return "", fmt.Errorf("AniList saved %s as %s, but not in the custom list %s: AniList's list settings can lag "+
			"a minute behind a change, so try again shortly", name, entryState(after, m, format, false), strings.Join(quoted(missing), ", "))
	case nowhere:
		return "", fmt.Errorf("AniList saved %s as %s: it is in no custom list, so it was not hidden from the status lists, "+
			"where it would show nowhere", name, entryState(after, m, format, false))
	}
	var out string
	if len(created) > 0 {
		out = fmt.Sprintf("Created the custom %s list %s.\n", strings.ToLower(m.Type), strings.Join(quoted(created), ", "))
	}
	if before == nil {
		return out + fmt.Sprintf("Added %s to the user's %s list: %s", name, strings.ToLower(m.Type),
			entryState(after, m, format, c.Advanced != nil)), nil
	}
	full := c.Advanced != nil
	out += fmt.Sprintf("Saved %s.\nbefore: %s\nafter:  %s", name, entryState(before, m, format, full), entryState(after, m, format, full))
	if c.Notes != nil && before.Notes != "" && before.Notes != after.Notes {
		out += "\nprevious notes: " + strconv.Quote(before.Notes)
	}
	return out, nil
}

// SaveMany makes the same change to several titles already on the list.
func (a *AniList) SaveMany(ctx context.Context, ids []int, c Changes) (string, error) {
	if c.Progress != nil || c.Volumes != nil || c.Notes != nil || c.CustomLists != nil || c.Advanced != nil {
		return "", fmt.Errorf("with media_ids, only status, score, repeat, priority, private, hidden, started and " +
			"completed can be changed: save the others one title at a time")
	}
	v, found, err := a.lookup(ctx, ids)
	if err != nil {
		return "", err
	}
	format := v.format()
	var entries []int
	var missing []string
	for _, id := range ids {
		m := found[id]
		if m.MediaListEntry == nil {
			missing = append(missing, fmt.Sprintf("%s (%d)", title(m), id))
			continue
		}
		if err := check(c, m, m.MediaListEntry, format); err != nil {
			return "", err
		}
		entries = append(entries, m.MediaListEntry.ID)
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("not on the user's list, so nothing was changed: %s (add them one at a time with media_id)",
			strings.Join(missing, ", "))
	}
	var mu mutation
	mu.add("ids", "[Int]", true, entries)
	fields(&mu, c)
	var data struct{ UpdateMediaListEntries []Entry }
	if err := a.client.Do(ctx, mu.query("SaveMany", "UpdateMediaListEntries", entryFields), mu.vars, &data); err != nil {
		return "", err
	}
	after := map[int]*Entry{}
	for i := range data.UpdateMediaListEntries {
		e := &data.UpdateMediaListEntries[i]
		after[e.MediaID] = e
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Saved %d entries.", len(ids))
	for _, id := range ids {
		m := found[id]
		fmt.Fprintf(&b, "\n%s\n  before: %s", mediaLine(m), entryState(m.MediaListEntry, m, format, false))
		if e := after[id]; e != nil {
			fmt.Fprintf(&b, "\n  after:  %s", entryState(e, m, format, false))
		} else {
			b.WriteString("\n  after:  (AniList didn't return it: read the entry to check)")
		}
	}
	return b.String(), nil
}

func entryID(e *Entry) int {
	if e == nil {
		return 0
	}
	return e.ID
}

// fields adds the changes both one-title and many-title saves can make.
func fields(mu *mutation, c Changes) {
	mu.add("status", "MediaListStatus", c.Status != nil, deref(c.Status))
	mu.add("progress", "Int", c.Progress != nil, deref(c.Progress))
	mu.add("progressVolumes", "Int", c.Volumes != nil, deref(c.Volumes))
	mu.add("score", "Float", c.Score != nil, deref(c.Score))
	mu.add("repeat", "Int", c.Repeat != nil, deref(c.Repeat))
	mu.add("priority", "Int", c.Priority != nil, deref(c.Priority))
	mu.add("notes", "String", c.Notes != nil, deref(c.Notes))
	mu.add("private", "Boolean", c.Private != nil, deref(c.Private))
	mu.add("hiddenFromStatusLists", "Boolean", c.Hidden != nil, deref(c.Hidden))
	mu.add("startedAt", "FuzzyDateInput", c.Started != nil, fuzzy(c.Started))
	mu.add("completedAt", "FuzzyDateInput", c.Completed != nil, fuzzy(c.Completed))
}

// check refuses changes AniList would accept but that can't be what the user meant.
func check(c Changes, m *Media, e *Entry, format string) error {
	if c.empty() {
		return fmt.Errorf("nothing to change: give at least one field")
	}
	if e == nil && c.Status == nil {
		return fmt.Errorf("%s (%d) is not on the user's list yet: give a status to add it", title(m), m.ID)
	}
	if c.Score != nil {
		if err := checkScore(*c.Score, format); err != nil {
			return err
		}
	}
	unit, total := "episodes", m.Episodes
	if m.Type == "MANGA" {
		unit, total = "chapters", m.Chapters
	}
	if c.Progress != nil && total > 0 && *c.Progress > total {
		return fmt.Errorf("progress %d is more than the %d %s %s has", *c.Progress, total, unit, title(m))
	}
	if c.Volumes != nil && m.Type != "MANGA" {
		return fmt.Errorf("volumes are for manga; %s is an anime", title(m))
	}
	if c.Volumes != nil && m.Volumes > 0 && *c.Volumes > m.Volumes {
		return fmt.Errorf("volumes %d is more than the %d %s has", *c.Volumes, m.Volumes, title(m))
	}
	for name, n := range map[string]*int{"progress": c.Progress, "volumes": c.Volumes, "repeat": c.Repeat, "priority": c.Priority} {
		if n != nil && *n < 0 {
			return fmt.Errorf("%s can't be negative", name)
		}
	}
	var lists []string
	if e != nil {
		lists = e.CustomLists
	}
	if c.CustomLists != nil {
		lists = *c.CustomLists
		for _, name := range lists {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("a custom list name can't be empty")
			}
		}
	}
	if c.Hidden != nil && *c.Hidden && len(lists) == 0 {
		return fmt.Errorf("%s (%d) is in no custom list: hidden from the status lists, it would show in none", title(m), m.ID)
	}
	return nil
}

// advancedScores are all of an entry's advanced scores in the order of the user's categories:
// the given ones, and the current ones for the rest. nil when none are given.
func advancedScores(given map[string]float64, o ListOptions, e *Entry, format string) ([]float64, error) {
	if given == nil {
		return nil, nil
	}
	// AniList keeps whatever numbers it's sent, but its site uses advanced scores only with these
	// two formats.
	if format != "POINT_100" && format != "POINT_10_DECIMAL" {
		return nil, fmt.Errorf("advanced scores work only with the 100 point and 10 point decimal score formats, "+
			"and the user's is %s", format)
	}
	if len(o.AdvancedScoring) == 0 || !o.AdvancedScoringEnabled {
		return nil, fmt.Errorf("advanced scoring is off for this list: the user turns it on in AniList's list settings")
	}
	scores := make([]float64, len(o.AdvancedScoring))
	for i, category := range o.AdvancedScoring {
		if e != nil {
			scores[i] = e.AdvancedScores[category]
		}
	}
	for name, score := range given {
		i := slices.IndexFunc(o.AdvancedScoring, func(c string) bool { return strings.EqualFold(c, strings.TrimSpace(name)) })
		if i < 0 {
			return nil, fmt.Errorf("no advanced scoring category %q: the user's are %s", name, strings.Join(o.AdvancedScoring, ", "))
		}
		if err := checkScore(score, format); err != nil {
			return nil, fmt.Errorf("%s: %w", o.AdvancedScoring[i], err)
		}
		scores[i] = score
	}
	return scores, nil
}

// customLists are the wanted list names spelt as the user's existing lists are, and the names
// that are new.
func customLists(wanted, existing []string) (lists, created []string) {
	for _, name := range wanted {
		name = strings.TrimSpace(name)
		if have := find(existing, name); have != "" {
			name = have
		} else if find(created, name) == "" {
			created = append(created, name)
		}
		if find(lists, name) == "" {
			lists = append(lists, name)
		}
	}
	return lists, created
}

// createLists adds custom lists to the user's anime or manga list options, and checks AniList's
// answer for them. The options are sent as they are, so that only the new lists change; the
// section order is left to AniList.
func (a *AniList) createLists(ctx context.Context, kind string, o ListOptions, names []string) error {
	options := map[string]any{
		"customLists":                   append(slices.Clone(o.CustomLists), names...),
		"advancedScoring":               o.AdvancedScoring,
		"advancedScoringEnabled":        o.AdvancedScoringEnabled,
		"splitCompletedSectionByFormat": o.SplitCompletedSectionByFormat,
	}
	arg := "animeListOptions"
	if kind == "MANGA" {
		arg = "mangaListOptions"
	}
	defer a.forget()
	var data struct{ UpdateUser User }
	if err := a.client.Do(ctx, fmt.Sprintf(`mutation Lists($options: MediaListOptionsInput) { UpdateUser(%s: $options) { `+
		`mediaListOptions { animeList { customLists } mangaList { customLists } } } }`, arg),
		map[string]any{"options": options}, &data); err != nil {
		return err
	}
	have := data.UpdateUser.Lists(kind).CustomLists
	for _, name := range names {
		if find(have, name) == "" {
			return fmt.Errorf("AniList did not create the custom list %q (it has: %s); nothing was saved", name, orNone(have))
		}
	}
	return nil
}

// Remove deletes titles' entries from the list, one at a time.
func (a *AniList) Remove(ctx context.Context, ids []int) (string, error) {
	v, found, err := a.lookup(ctx, ids)
	if err != nil {
		return "", err
	}
	var missing []string
	for _, id := range ids {
		if m := found[id]; m.MediaListEntry == nil {
			missing = append(missing, fmt.Sprintf("%s (%d)", title(m), id))
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("not on the user's list, so nothing was removed: %s", strings.Join(missing, ", "))
	}
	var removed []string
	for _, id := range ids {
		m := found[id]
		e := m.MediaListEntry
		var data struct{ DeleteMediaListEntry struct{ Deleted bool } }
		err := a.client.Do(ctx, `mutation Remove($id: Int) { DeleteMediaListEntry(id: $id) { deleted } }`,
			map[string]any{"id": e.ID}, &data)
		if err == nil && !data.DeleteMediaListEntry.Deleted {
			err = fmt.Errorf("AniList did not confirm removing %s (%d): read the entry to see whether it is gone", title(m), id)
		}
		if err != nil {
			if len(removed) == 0 {
				return "", err
			}
			return "", fmt.Errorf("%w\nRemoved before that:\n%s", err, strings.Join(removed, "\n"))
		}
		removed = append(removed, fmt.Sprintf("%s (%d), which was: %s", title(m), id, entryState(e, m, v.format(), true)))
	}
	if len(removed) == 1 {
		return "Removed from the user's list: " + removed[0], nil
	}
	return fmt.Sprintf("Removed %d titles from the user's list:\n%s", len(removed), strings.Join(removed, "\n")), nil
}

// RemoveList deletes one of the user's custom lists; its entries stay on the list.
func (a *AniList) RemoveList(ctx context.Context, kind, name string) (string, error) {
	a.forget() // read the lists as they are now
	v, err := a.Viewer(ctx)
	if err != nil {
		return "", err
	}
	lists := v.Lists(kind).CustomLists
	list := find(lists, name)
	if list == "" {
		return "", fmt.Errorf("the user has no custom %s list named %q (they have: %s)", strings.ToLower(kind), name, orNone(lists))
	}
	defer a.forget()
	var data struct{ DeleteCustomList struct{ Deleted bool } }
	if err := a.client.Do(ctx, `mutation RemoveList($list: String, $type: MediaType) { DeleteCustomList(customList: $list, type: $type) { deleted } }`,
		map[string]any{"list": list, "type": kind}, &data); err != nil {
		return "", err
	}
	if !data.DeleteCustomList.Deleted {
		return "", fmt.Errorf("AniList did not confirm deleting the custom list %q: read the profile to see whether it is gone", list)
	}
	return fmt.Sprintf("Deleted the custom %s list %q. The titles in it stay on the user's list.", strings.ToLower(kind), list), nil
}

func quoted(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strconv.Quote(n)
	}
	return out
}
