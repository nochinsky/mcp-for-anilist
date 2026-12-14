package anilist

import (
	"context"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// GraphQL selections. JSON field names match the Go fields below without tags (encoding/json
// matches names case-insensitively).
const (
	mediaFields = `id type format status title { userPreferred } season seasonYear startDate { year } ` +
		`episodes chapters volumes`
	entryFields = `id userId mediaId status score progress progressVolumes repeat private notes ` +
		`startedAt { year month day } completedAt { year month day }`
	listState = `mediaListEntry { status score progress progressVolumes }`
)

// Date is AniList's fuzzy date: the year, month or day may be unknown (0).
type Date struct{ Year, Month, Day int }

func (d Date) String() string {
	switch {
	case d.Year == 0:
		return ""
	case d.Month == 0:
		return strconv.Itoa(d.Year)
	case d.Day == 0:
		return fmt.Sprintf("%d-%02d", d.Year, d.Month)
	}
	return fmt.Sprintf("%d-%02d-%02d", d.Year, d.Month, d.Day)
}

// Entry is one anime or manga on the user's list.
type Entry struct {
	ID, UserID, MediaID       int
	Status                    string
	Score                     float64 // in the user's score format; 0 is no score
	Progress, ProgressVolumes int
	Repeat                    int
	Private                   bool
	Notes                     string
	StartedAt, CompletedAt    Date
	Media                     *Media
}

// Media is an anime or a manga.
type Media struct {
	ID                                    int
	Type, Format, Status, Season, Source  string
	Title                                 struct{ Romaji, English, Native, UserPreferred string }
	SeasonYear                            int
	StartDate                             Date
	Episodes, Duration, Chapters, Volumes int
	Genres                                []string
	WeightedScore, MeanScore, Popularity  int
	SiteURL, Description                  string
	Tags                                  []struct {
		Name                             string
		Rank                             int
		IsMediaSpoiler, IsGeneralSpoiler bool
	}
	Studios           struct{ Nodes []struct{ Name string } }
	NextAiringEpisode *struct{ Episode, AiringAt int64 }
	Relations         struct {
		Edges []struct {
			RelationType string
			Node         Media
		}
	}
	Recommendations struct {
		Nodes []struct {
			Rating              int
			MediaRecommendation *Media
		}
	}
	MediaListEntry *Entry
}

// Viewer is the user the token belongs to.
type Viewer struct {
	ID               int
	Name, SiteURL    string
	MediaListOptions struct{ ScoreFormat string }
	Statistics       struct{ Anime, Manga Stats }
}

// Stats are a user's statistics for anime or manga.
type Stats struct {
	Count                                                      int
	MeanScore                                                  float64
	MinutesWatched, EpisodesWatched, ChaptersRead, VolumesRead int
	Statuses                                                   []struct {
		Status string
		Count  int
	}
	Genres []struct {
		Genre     string
		Count     int
		MeanScore float64
	}
	Tags []struct {
		Tag       struct{ Name string }
		Count     int
		MeanScore float64
	}
}

// AniList answers the tools' questions, as text for a model.
type AniList struct {
	client *Client

	mu     sync.Mutex
	viewer *Viewer // remembered: id, name and score format; anilist_profile refreshes it
}

// New makes the AniList tools' backend.
func New(c *Client) *AniList { return &AniList{client: c} }

// Viewer is the token's user, remembered after the first time.
func (a *AniList) Viewer(ctx context.Context) (Viewer, error) {
	a.mu.Lock()
	v := a.viewer
	a.mu.Unlock()
	if v != nil {
		return *v, nil
	}
	var data struct{ Viewer Viewer }
	if err := a.client.Do(ctx, `query Viewer { Viewer { id name siteUrl mediaListOptions { scoreFormat } } }`, nil, &data); err != nil {
		return Viewer{}, err
	}
	a.remember(data.Viewer)
	return data.Viewer, nil
}

func (a *AniList) remember(v Viewer) {
	a.mu.Lock()
	a.viewer = &v
	a.mu.Unlock()
}

// Profile is the user, their score format and their statistics.
func (a *AniList) Profile(ctx context.Context) (string, error) {
	stats := `count meanScore statuses(sort: COUNT_DESC) { status count } ` +
		`genres(limit: 10, sort: COUNT_DESC) { genre count meanScore } ` +
		`tags(limit: 10, sort: COUNT_DESC) { tag { name } count meanScore }`
	var data struct{ Viewer Viewer }
	err := a.client.Do(ctx, `query Profile { Viewer { id name siteUrl mediaListOptions { scoreFormat } statistics { `+
		`anime { `+stats+` minutesWatched episodesWatched } manga { `+stats+` chaptersRead volumesRead } } } }`, nil, &data)
	if err != nil {
		return "", err
	}
	v := data.Viewer
	a.remember(v)
	var b strings.Builder
	format := v.MediaListOptions.ScoreFormat
	fmt.Fprintf(&b, "%s · %s\nScores: %s (%s; 0 is no score)\n", v.Name, v.SiteURL, format, scoreRule(format))
	an, ma := v.Statistics.Anime, v.Statistics.Manga
	fmt.Fprintf(&b, "Anime: %d titles · mean score %.1f · %d episodes · %.1f days\n", an.Count, an.MeanScore,
		an.EpisodesWatched, float64(an.MinutesWatched)/1440)
	writeStats(&b, an)
	fmt.Fprintf(&b, "Manga: %d titles · mean score %.1f · %d chapters · %d volumes\n", ma.Count, ma.MeanScore,
		ma.ChaptersRead, ma.VolumesRead)
	writeStats(&b, ma)
	return strings.TrimSpace(b.String()), nil
}

func writeStats(b *strings.Builder, s Stats) {
	if s.Count == 0 {
		return
	}
	var parts []string
	for _, x := range s.Statuses {
		parts = append(parts, fmt.Sprintf("%s %d", x.Status, x.Count))
	}
	fmt.Fprintf(b, "  by status: %s\n", strings.Join(parts, ", "))
	parts = parts[:0]
	for _, x := range s.Genres {
		parts = append(parts, fmt.Sprintf("%s %d (%.1f)", x.Genre, x.Count, x.MeanScore))
	}
	fmt.Fprintf(b, "  top genres (titles, mean score): %s\n", strings.Join(parts, ", "))
	parts = parts[:0]
	for _, x := range s.Tags {
		parts = append(parts, fmt.Sprintf("%s %d (%.1f)", x.Tag.Name, x.Count, x.MeanScore))
	}
	fmt.Fprintf(b, "  top tags: %s\n", strings.Join(parts, ", "))
}

// LibraryPage is how many entries one page of the list has.
const LibraryPage = 100

// Library is one page of the user's anime or manga list, grouped by status.
func (a *AniList) Library(ctx context.Context, kind, status, sort string, page int) (string, error) {
	v, err := a.Viewer(ctx)
	if err != nil {
		return "", err
	}
	vars := map[string]any{"userId": v.ID, "type": kind, "sort": []string{sort}, "chunk": page, "perChunk": LibraryPage}
	if status != "" {
		vars["status"] = status
	}
	var data struct {
		MediaListCollection struct {
			HasNextChunk bool
			Lists        []struct{ Entries []Entry }
		}
	}
	err = a.client.Do(ctx, `query Library($userId: Int, $type: MediaType, $status: MediaListStatus, $sort: [MediaListSort], `+
		`$chunk: Int, $perChunk: Int) { MediaListCollection(userId: $userId, type: $type, status: $status, sort: $sort, `+
		`chunk: $chunk, perChunk: $perChunk, forceSingleCompletedList: true) { hasNextChunk `+
		`lists { entries { `+entryFields+` media { `+mediaFields+` } } } } }`, vars, &data)
	if err != nil {
		return "", err
	}
	// Entries hidden from the status lists appear only in custom lists, so read every list and
	// group the entries by their own status, each once.
	groups := map[string][]Entry{}
	seen := map[int]bool{}
	for _, list := range data.MediaListCollection.Lists {
		for _, e := range list.Entries {
			if e.Media != nil && !seen[e.ID] {
				seen[e.ID] = true
				groups[e.Status] = append(groups[e.Status], e)
			}
		}
	}
	var b strings.Builder
	n := 0
	for _, s := range statuses {
		if len(groups[s]) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s:\n", s)
		for _, e := range groups[s] {
			fmt.Fprintf(&b, "%s · %s\n", mediaLine(e.Media), entryState(&e, e.Media, v.MediaListOptions.ScoreFormat, false))
			n++
		}
	}
	what := strings.ToLower(kind) + " list"
	if status != "" {
		what = fmt.Sprintf("%s list, %s", strings.ToLower(kind), status)
	}
	head := fmt.Sprintf("%s's %s, page %d: %d entries (media ID · title · format year · status details).", v.Name, what, page, n)
	if n == 0 {
		return head, nil
	}
	if data.MediaListCollection.HasNextChunk {
		return fmt.Sprintf("%s\n%s\nMore on page %d.", head, strings.TrimRight(b.String(), "\n"), page+1), nil
	}
	return fmt.Sprintf("%s\n%s\nThat is the whole list.", head, strings.TrimRight(b.String(), "\n")), nil
}

// Query is what anilist_search looks for.
type Query struct {
	Type, Search, Genre, Format, Sort string
	Year, Page                        int
	NotOnList                         bool
}

// Search finds anime or manga, 10 a page.
func (a *AniList) Search(ctx context.Context, q Query) (string, error) {
	vars := map[string]any{"type": q.Type, "page": q.Page, "sort": []string{q.Sort}}
	for key, value := range map[string]string{"search": q.Search, "genre": q.Genre, "format": q.Format} {
		if value != "" {
			vars[key] = value
		}
	}
	if q.Year != 0 {
		vars["year"] = fmt.Sprintf("%d%%", q.Year)
	}
	if q.NotOnList {
		vars["onList"] = false
	}
	var data struct {
		Page struct {
			PageInfo struct{ HasNextPage bool }
			Media    []Media
		}
	}
	err := a.client.Do(ctx, `query Search($type: MediaType, $page: Int, $search: String, $genre: String, $format: MediaFormat, `+
		`$year: String, $onList: Boolean, $sort: [MediaSort]) { Page(page: $page, perPage: 10) { pageInfo { hasNextPage } `+
		`media(type: $type, search: $search, genre: $genre, format: $format, startDate_like: $year, onList: $onList, sort: $sort) `+
		`{ `+mediaFields+` genres weightedScore `+listState+` } } }`, vars, &data)
	if err != nil {
		return "", err
	}
	if len(data.Page.Media) == 0 {
		return "Nothing found.", nil
	}
	format := ""
	if v, err := a.Viewer(ctx); err == nil {
		format = v.MediaListOptions.ScoreFormat
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Page %d (media ID · title · format year · genres · AniList score · the user's entry):\n", q.Page)
	for _, m := range data.Page.Media {
		b.WriteString(mediaLine(&m))
		if len(m.Genres) > 0 {
			b.WriteString(" · " + strings.Join(m.Genres[:min(3, len(m.Genres))], ", "))
		}
		if m.WeightedScore > 0 {
			fmt.Fprintf(&b, " · %d%%", m.WeightedScore)
		}
		b.WriteString(onList(&m, format) + "\n")
	}
	if data.Page.PageInfo.HasNextPage {
		fmt.Fprintf(&b, "More on page %d.", q.Page+1)
	}
	return strings.TrimSpace(b.String()), nil
}

// Details is everything worth knowing about one anime or manga.
func (a *AniList) Details(ctx context.Context, id int) (string, error) {
	var data struct{ Media Media }
	err := a.client.Do(ctx, `query Details($id: Int) { Media(id: $id) { `+mediaFields+` `+
		`title { romaji english native userPreferred } duration source genres weightedScore meanScore popularity siteUrl `+
		`description(asHtml: false) tags { name rank isMediaSpoiler isGeneralSpoiler } studios(isMain: true) { nodes { name } } `+
		`nextAiringEpisode { episode airingAt } mediaListEntry { `+entryFields+` } `+
		`relations { edges { relationType(version: 2) node { `+mediaFields+` `+listState+` } } } `+
		`recommendations(sort: RATING_DESC, perPage: 6) { nodes { rating mediaRecommendation { `+mediaFields+` `+listState+` } } } } }`,
		map[string]any{"id": id}, &data)
	if NotFound(err) {
		return "", fmt.Errorf("no anime or manga has media ID %d", id)
	}
	if err != nil {
		return "", err
	}
	m := &data.Media
	format := ""
	if v, err := a.Viewer(ctx); err == nil {
		format = v.MediaListOptions.ScoreFormat
	}
	var b strings.Builder
	b.WriteString(title(m))
	if others := otherTitles(m); others != "" {
		b.WriteString(" (" + others + ")")
	}
	fmt.Fprintf(&b, "\nmedia ID %d · %s · %s · %s", m.ID, strings.ToLower(m.Type), m.Format, m.Status)
	if m.Season != "" && m.SeasonYear != 0 {
		fmt.Fprintf(&b, " · %s %d", m.Season, m.SeasonYear)
	} else if y := year(m); y != 0 {
		fmt.Fprintf(&b, " · %d", y)
	}
	if m.Type == "ANIME" {
		if m.Episodes > 0 {
			fmt.Fprintf(&b, " · %d episodes", m.Episodes)
		}
		if m.Duration > 0 {
			fmt.Fprintf(&b, " × %d min", m.Duration)
		}
	} else {
		if m.Chapters > 0 {
			fmt.Fprintf(&b, " · %d chapters", m.Chapters)
		}
		if m.Volumes > 0 {
			fmt.Fprintf(&b, " · %d volumes", m.Volumes)
		}
	}
	b.WriteString("\n")
	var facts []string
	if len(m.Studios.Nodes) > 0 {
		var names []string
		for _, s := range m.Studios.Nodes {
			names = append(names, s.Name)
		}
		facts = append(facts, "studio "+strings.Join(names, ", "))
	}
	if m.Source != "" {
		facts = append(facts, "source "+m.Source)
	}
	if m.WeightedScore > 0 {
		facts = append(facts, fmt.Sprintf("AniList score %d%%", m.WeightedScore))
	}
	if m.Popularity > 0 {
		facts = append(facts, fmt.Sprintf("on %d lists", m.Popularity))
	}
	if len(facts) > 0 {
		b.WriteString(strings.Join(facts, " · ") + "\n")
	}
	if len(m.Genres) > 0 {
		b.WriteString("Genres: " + strings.Join(m.Genres, ", ") + "\n")
	}
	var tags []string
	for _, t := range m.Tags {
		if !t.IsMediaSpoiler && !t.IsGeneralSpoiler && t.Rank >= 60 && len(tags) < 10 {
			tags = append(tags, fmt.Sprintf("%s %d%%", t.Name, t.Rank))
		}
	}
	if len(tags) > 0 {
		b.WriteString("Tags: " + strings.Join(tags, ", ") + "\n")
	}
	if next := m.NextAiringEpisode; next != nil {
		fmt.Fprintf(&b, "Next: episode %d on %s\n", next.Episode, time.Unix(next.AiringAt, 0).UTC().Format("2006-01-02 15:04 UTC"))
	}
	if m.MediaListEntry != nil {
		b.WriteString("On the user's list: " + entryState(m.MediaListEntry, m, format, true) + "\n")
	} else {
		b.WriteString("Not on the user's list.\n")
	}
	b.WriteString(m.SiteURL + "\n")
	if text := plain(m.Description); text != "" {
		b.WriteString("\n" + cut(text, 1500) + "\n")
	}
	if edges := m.Relations.Edges; len(edges) > 0 {
		b.WriteString("\nRelated:\n")
		for i, e := range edges {
			if i == 12 {
				fmt.Fprintf(&b, "(%d more)\n", len(edges)-i)
				break
			}
			fmt.Fprintf(&b, "%s %s%s\n", e.RelationType, mediaLine(&e.Node), onList(&e.Node, format))
		}
	}
	var recs []string
	for _, r := range m.Recommendations.Nodes {
		if r.MediaRecommendation != nil {
			recs = append(recs, fmt.Sprintf("%s · +%d%s", mediaLine(r.MediaRecommendation), r.Rating, onList(r.MediaRecommendation, format)))
		}
	}
	if len(recs) > 0 {
		b.WriteString("\nRecommended by AniList users (+votes):\n" + strings.Join(recs, "\n") + "\n")
	}
	return strings.TrimSpace(b.String()), nil
}

// Changes are the fields anilist_save sets; nil ones stay as they are.
type Changes struct {
	Status             *string
	Progress, Volumes  *int
	Score              *float64
	Repeat             *int
	Notes              *string
	Private            *bool
	Started, Completed *Date
}

// Save adds a title to the list, or changes its entry, setting only the given fields.
func (a *AniList) Save(ctx context.Context, id int, c Changes) (string, error) {
	v, m, err := a.lookup(ctx, id)
	if err != nil {
		return "", err
	}
	before := m.MediaListEntry
	format := v.MediaListOptions.ScoreFormat
	if err := check(c, m, before, format); err != nil {
		return "", err
	}
	entryID := 0
	if before != nil {
		entryID = before.ID
	}
	query, vars := saveMutation(entryID, id, c)
	var data struct{ SaveMediaListEntry Entry }
	if err := a.client.Do(ctx, query, vars, &data); err != nil {
		return "", err
	}
	after := &data.SaveMediaListEntry
	name := fmt.Sprintf("%s (%d)", title(m), m.ID)
	if before == nil {
		return fmt.Sprintf("Added %s to the user's %s list: %s", name, strings.ToLower(m.Type), entryState(after, m, format, false)), nil
	}
	out := fmt.Sprintf("Saved %s.\nbefore: %s\nafter:  %s", name, entryState(before, m, format, false), entryState(after, m, format, false))
	if c.Notes != nil && before.Notes != "" && before.Notes != after.Notes {
		out += "\nprevious notes: " + strconv.Quote(before.Notes)
	}
	return out, nil
}

// saveMutation sets the given fields of a title's entry, and only those: a field left out of
// the mutation stays as it is, where a null would clear it. AniList updates the entry with the
// given id, or adds the media to the list when there is none (entryID 0).
func saveMutation(entryID, mediaID int, c Changes) (string, map[string]any) {
	var params, args []string
	vars := map[string]any{}
	add := func(name, kind string, given bool, value any) {
		if given {
			params = append(params, fmt.Sprintf("$%s: %s", name, kind))
			args = append(args, fmt.Sprintf("%s: $%s", name, name))
			vars[name] = value
		}
	}
	add("id", "Int", entryID != 0, entryID)
	add("mediaId", "Int", entryID == 0, mediaID)
	add("status", "MediaListStatus", c.Status != nil, deref(c.Status))
	add("progress", "Int", c.Progress != nil, deref(c.Progress))
	add("progressVolumes", "Int", c.Volumes != nil, deref(c.Volumes))
	add("score", "Float", c.Score != nil, deref(c.Score))
	add("repeat", "Int", c.Repeat != nil, deref(c.Repeat))
	add("notes", "String", c.Notes != nil, deref(c.Notes))
	add("private", "Boolean", c.Private != nil, deref(c.Private))
	add("startedAt", "FuzzyDateInput", c.Started != nil, fuzzy(c.Started))
	add("completedAt", "FuzzyDateInput", c.Completed != nil, fuzzy(c.Completed))
	return fmt.Sprintf("mutation Save(%s) { SaveMediaListEntry(%s) { %s } }",
		strings.Join(params, ", "), strings.Join(args, ", "), entryFields), vars
}

// Remove deletes a title's entry from the list.
func (a *AniList) Remove(ctx context.Context, id int) (string, error) {
	_, m, err := a.lookup(ctx, id)
	if err != nil {
		return "", err
	}
	e := m.MediaListEntry
	if e == nil {
		return "", fmt.Errorf("%s (%d) is not on the user's list", title(m), id)
	}
	var data struct{ DeleteMediaListEntry struct{ Deleted bool } }
	if err := a.client.Do(ctx, `mutation Remove($id: Int) { DeleteMediaListEntry(id: $id) { deleted } }`,
		map[string]any{"id": e.ID}, &data); err != nil {
		return "", err
	}
	if !data.DeleteMediaListEntry.Deleted {
		return "", fmt.Errorf("AniList did not confirm removing %s (%d): read the entry to see whether it is gone", title(m), id)
	}
	v, _ := a.Viewer(ctx)
	return fmt.Sprintf("Removed %s (%d) from the user's list. It was: %s", title(m), id,
		entryState(e, m, v.MediaListOptions.ScoreFormat, true)), nil
}

// lookup is the user and a title with the user's entry for it, checked to be theirs.
func (a *AniList) lookup(ctx context.Context, id int) (Viewer, *Media, error) {
	v, err := a.Viewer(ctx)
	if err != nil {
		return v, nil, err
	}
	var data struct{ Media Media }
	err = a.client.Do(ctx, `query Entry($id: Int) { Media(id: $id) { `+mediaFields+` mediaListEntry { `+entryFields+` } } }`,
		map[string]any{"id": id}, &data)
	if NotFound(err) {
		return v, nil, fmt.Errorf("no anime or manga has media ID %d: find it with anilist_search", id)
	}
	if err != nil {
		return v, nil, err
	}
	if e := data.Media.MediaListEntry; e != nil && e.UserID != v.ID {
		return v, nil, fmt.Errorf("the list entry for %d belongs to another account", id)
	}
	return v, &data.Media, nil
}

// check refuses changes AniList would accept but that can't be what the user meant.
func check(c Changes, m *Media, e *Entry, format string) error {
	if c == (Changes{}) {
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
	for name, n := range map[string]*int{"progress": c.Progress, "volumes": c.Volumes, "repeat": c.Repeat} {
		if n != nil && *n < 0 {
			return fmt.Errorf("%s can't be negative", name)
		}
	}
	return nil
}

var scoreMax = map[string]float64{"POINT_100": 100, "POINT_10_DECIMAL": 10, "POINT_10": 10, "POINT_5": 5, "POINT_3": 3}

func checkScore(s float64, format string) error {
	top, ok := scoreMax[format]
	if !ok {
		return fmt.Errorf("unknown score format %q", format)
	}
	step := 1.0
	if format == "POINT_10_DECIMAL" {
		step = 0.1
	}
	if s < 0 || s > top || !whole(s/step) {
		return fmt.Errorf("score %g doesn't fit the user's score format %s (%s; 0 is no score): "+
			"never convert a score between formats without asking", s, format, scoreRule(format))
	}
	return nil
}

func whole(x float64) bool { return math.Abs(x-math.Round(x)) < 1e-9 }

func scoreRule(format string) string {
	switch format {
	case "POINT_100":
		return "whole numbers 1-100"
	case "POINT_10_DECIMAL":
		return "1-10 with one decimal"
	case "POINT_10":
		return "whole numbers 1-10"
	case "POINT_5":
		return "1-5 stars"
	case "POINT_3":
		return "1-3: 1 is a frown, 3 a smile"
	}
	return "unknown"
}

func scoreText(s float64, format string) string {
	if s == 0 {
		return ""
	}
	if top, ok := scoreMax[format]; ok {
		return fmt.Sprintf("%s/%g", strconv.FormatFloat(s, 'f', -1, 64), top)
	}
	return "score " + strconv.FormatFloat(s, 'f', -1, 64)
}

// title is the title in the user's chosen title language.
func title(m *Media) string {
	for _, t := range []string{m.Title.UserPreferred, m.Title.Romaji, m.Title.English, m.Title.Native} {
		if t != "" {
			return t
		}
	}
	return fmt.Sprintf("media %d", m.ID)
}

func otherTitles(m *Media) string {
	seen := map[string]bool{title(m): true}
	var out []string
	for _, t := range []string{m.Title.Romaji, m.Title.English, m.Title.Native} {
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return strings.Join(out, "; ")
}

func year(m *Media) int {
	if m.SeasonYear != 0 {
		return m.SeasonYear
	}
	return m.StartDate.Year
}

// mediaLine is "154587 Sousou no Frieren · TV 2023".
func mediaLine(m *Media) string {
	s := fmt.Sprintf("%d %s", m.ID, title(m))
	var what []string
	if m.Format != "" {
		what = append(what, m.Format)
	}
	if y := year(m); y != 0 {
		what = append(what, strconv.Itoa(y))
	}
	if len(what) > 0 {
		s += " · " + strings.Join(what, " ")
	}
	return s
}

// entryState is "CURRENT · ep 12/28 · 9/10 · ...": where the user is with a title.
func entryState(e *Entry, m *Media, format string, fullNotes bool) string {
	parts := []string{e.Status}
	if p := progress(e, m); p != "" {
		parts = append(parts, p)
	}
	if s := scoreText(e.Score, format); s != "" {
		parts = append(parts, s)
	}
	if e.Repeat > 0 {
		parts = append(parts, fmt.Sprintf("repeated %d×", e.Repeat))
	}
	if e.Private {
		parts = append(parts, "private")
	}
	if d := e.StartedAt.String(); d != "" {
		parts = append(parts, "started "+d)
	}
	if d := e.CompletedAt.String(); d != "" {
		parts = append(parts, "finished "+d)
	}
	if e.Notes != "" {
		notes := e.Notes
		if !fullNotes {
			notes = cut(strings.Join(strings.Fields(notes), " "), 80)
		}
		parts = append(parts, "notes: "+strconv.Quote(notes))
	}
	return strings.Join(parts, " · ")
}

func progress(e *Entry, m *Media) string {
	if e.Progress == 0 && e.ProgressVolumes == 0 && e.Status == "PLANNING" {
		return ""
	}
	of := func(n, total int) string {
		if total > 0 {
			return fmt.Sprintf("%d/%d", n, total)
		}
		return fmt.Sprintf("%d/?", n)
	}
	if m.Type == "MANGA" {
		s := "ch " + of(e.Progress, m.Chapters)
		if e.ProgressVolumes > 0 || m.Volumes > 0 {
			s += ", vol " + of(e.ProgressVolumes, m.Volumes)
		}
		return s
	}
	return "ep " + of(e.Progress, m.Episodes)
}

// onList is " · yours: CURRENT ep 3/12", or "" for a title not on the user's list.
func onList(m *Media, format string) string {
	if m.MediaListEntry == nil {
		return ""
	}
	return " · yours: " + entryState(m.MediaListEntry, m, format, false)
}

var tag = regexp.MustCompile(`<[^>]*>`)

// plain is a description without its HTML.
func plain(s string) string {
	s = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n").Replace(s)
	s = html.UnescapeString(tag.ReplaceAllString(s, ""))
	lines := strings.Split(s, "\n")
	var out []string
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// cut shortens s to n characters, marking the cut.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

func fuzzy(d *Date) any {
	if d == nil {
		return nil
	}
	out := map[string]any{"year": nil, "month": nil, "day": nil}
	for key, n := range map[string]int{"year": d.Year, "month": d.Month, "day": d.Day} {
		if n != 0 {
			out[key] = n
		}
	}
	return out
}
