package anilist

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Profile is a user, their list setup, favourites and statistics; the signed-in user's when
// name is "".
func (a *AniList) Profile(ctx context.Context, name string) (string, error) {
	stats := `count meanScore statuses(sort: COUNT_DESC) { status count } ` +
		`genres(limit: 10, sort: COUNT_DESC) { genre count meanScore } ` +
		`tags(limit: 10, sort: COUNT_DESC) { tag { name } count meanScore }`
	favourites := `favourites { anime(perPage: 10) { pageInfo { total } nodes { ` + mediaFields + ` } } ` +
		`manga(perPage: 10) { pageInfo { total } nodes { ` + mediaFields + ` } } ` +
		`characters(perPage: 10) { pageInfo { total } nodes { ` + personName + ` } } ` +
		`staff(perPage: 10) { pageInfo { total } nodes { ` + personName + ` } } ` +
		`studios(perPage: 10) { pageInfo { total } nodes { id name } } }`
	fields := userFields + ` statistics { anime { ` + stats + ` minutesWatched episodesWatched } ` +
		`manga { ` + stats + ` chaptersRead volumesRead } } ` + favourites
	var data struct{ Viewer, User *User }
	var err error
	if name == "" {
		err = a.client.Do(ctx, `query Profile { Viewer { `+fields+` } }`, nil, &data)
	} else {
		err = a.client.Do(ctx, `query Profile($name: String) { User(name: $name) { `+fields+` } }`,
			map[string]any{"name": name}, &data)
	}
	if NotFound(err) && name != "" {
		return "", fmt.Errorf("no AniList user is named %q", name)
	}
	if err != nil {
		return "", err
	}
	u := data.Viewer
	if u == nil {
		u = data.User
	}
	if u == nil {
		return "", fmt.Errorf("no AniList user is named %q", name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s", u.Name, u.SiteURL)
	if name == "" {
		a.remember(*u)
		b.WriteString(" (the signed-in user)")
	}
	format := u.format()
	fmt.Fprintf(&b, "\nScores: %s (%s; 0 is no score)\n", format, scoreRule(format))
	for _, kind := range types {
		o := u.Lists(kind)
		var parts []string
		if len(o.CustomLists) > 0 {
			parts = append(parts, "custom lists "+strings.Join(o.CustomLists, ", "))
		}
		if len(o.AdvancedScoring) > 0 {
			on := "off"
			if o.AdvancedScoringEnabled {
				on = "on"
			}
			parts = append(parts, fmt.Sprintf("advanced scoring (%s) %s", on, strings.Join(o.AdvancedScoring, ", ")))
		}
		if len(parts) > 0 {
			fmt.Fprintf(&b, "%s%s list: %s\n", kind[:1], strings.ToLower(kind[1:]), strings.Join(parts, " · "))
		}
	}
	an, ma := u.Statistics.Anime, u.Statistics.Manga
	fmt.Fprintf(&b, "Anime: %d titles · mean score %.1f/100 · %d episodes · %.1f days\n", an.Count, an.MeanScore,
		an.EpisodesWatched, float64(an.MinutesWatched)/1440)
	writeStats(&b, an)
	fmt.Fprintf(&b, "Manga: %d titles · mean score %.1f/100 · %d chapters · %d volumes\n", ma.Count, ma.MeanScore,
		ma.ChaptersRead, ma.VolumesRead)
	writeStats(&b, ma)
	f := u.Favourites
	writeFavourites(&b, "anime", f.Anime.PageInfo.Total, f.Anime.Nodes, func(m Media) string { return mediaLine(&m) })
	writeFavourites(&b, "manga", f.Manga.PageInfo.Total, f.Manga.Nodes, func(m Media) string { return mediaLine(&m) })
	writeFavourites(&b, "characters", f.Characters.PageInfo.Total, f.Characters.Nodes, Person.String)
	writeFavourites(&b, "staff", f.Staff.PageInfo.Total, f.Staff.Nodes, Person.String)
	writeFavourites(&b, "studios", f.Studios.PageInfo.Total, f.Studios.Nodes, Person.String)
	return strings.TrimSpace(b.String()), nil
}

func writeStats(b *strings.Builder, s Stats) {
	line := func(label string, parts []string) {
		if len(parts) > 0 {
			fmt.Fprintf(b, "  %s: %s\n", label, strings.Join(parts, ", "))
		}
	}
	var statuses, genres, tags []string
	for _, x := range s.Statuses {
		statuses = append(statuses, fmt.Sprintf("%s %d", x.Status, x.Count))
	}
	for _, x := range s.Genres {
		genres = append(genres, fmt.Sprintf("%s %d (%.1f)", x.Genre, x.Count, x.MeanScore))
	}
	for _, x := range s.Tags {
		tags = append(tags, fmt.Sprintf("%s %d (%.1f)", x.Tag.Name, x.Count, x.MeanScore))
	}
	line("by status", statuses)
	line("top genres (titles, mean score out of 100)", genres)
	line("top tags", tags)
}

func writeFavourites[T any](b *strings.Builder, what string, total int, nodes []T, line func(T) string) {
	total = max(total, len(nodes))
	if total == 0 {
		return
	}
	items := make([]string, len(nodes))
	for i, n := range nodes {
		items[i] = line(n)
	}
	fmt.Fprintf(b, "Favourite %s (%d): %s", what, total, strings.Join(items, "; "))
	if total > len(nodes) {
		fmt.Fprintf(b, "; and %d more", total-len(nodes))
	}
	b.WriteString("\n")
}

// LibraryPage is how many entries one page of the list has.
const LibraryPage = 100

// ListQuery is what anilist_library reads.
type ListQuery struct {
	Type, Status, Sort string
	User               string // "" is the signed-in user
	CustomList         string // only this custom list
	Page               int
}

// Library is one page of a user's anime or manga list, grouped by status.
func (a *AniList) Library(ctx context.Context, q ListQuery) (string, error) {
	vars := map[string]any{"type": q.Type, "sort": []string{q.Sort}, "chunk": q.Page, "perChunk": LibraryPage}
	if q.User != "" {
		vars["userName"] = q.User
	} else {
		v, err := a.Viewer(ctx)
		if err != nil {
			return "", err
		}
		vars["userId"] = v.ID
	}
	if q.Status != "" {
		vars["status"] = q.Status
	}
	var data struct {
		MediaListCollection struct {
			HasNextChunk bool
			User         User
			Lists        []struct {
				Name         string
				IsCustomList bool
				Entries      []Entry
			}
		}
	}
	err := a.client.Do(ctx, `query Library($userId: Int, $userName: String, $type: MediaType, $status: MediaListStatus, `+
		`$sort: [MediaListSort], $chunk: Int, $perChunk: Int) { MediaListCollection(userId: $userId, userName: $userName, `+
		`type: $type, status: $status, sort: $sort, chunk: $chunk, perChunk: $perChunk, forceSingleCompletedList: true) { `+
		`hasNextChunk user { name mediaListOptions { scoreFormat animeList { customLists } mangaList { customLists } } } `+
		`lists { name isCustomList entries { `+entryFields+` media { `+mediaFields+` } } } } }`, vars, &data)
	if NotFound(err) && q.User != "" {
		return "", fmt.Errorf("no AniList user is named %q", q.User)
	}
	if err != nil {
		return "", err
	}
	c := data.MediaListCollection
	u := c.User
	custom := ""
	if q.CustomList != "" {
		lists := u.Lists(q.Type).CustomLists
		if custom = find(lists, q.CustomList); custom == "" {
			return "", fmt.Errorf("%s has no custom %s list named %q (they have: %s)", u.Name, strings.ToLower(q.Type),
				q.CustomList, orNone(lists))
		}
	}
	// Entries hidden from the status lists appear only in custom lists, so read every list and
	// group the entries by their own status, each once.
	groups := map[string][]Entry{}
	seen := map[int]bool{}
	for _, list := range c.Lists {
		if custom != "" && !(list.IsCustomList && strings.EqualFold(list.Name, custom)) {
			continue
		}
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
			fmt.Fprintf(&b, "%s · %s\n", mediaLine(e.Media), entryState(&e, e.Media, u.format(), false))
			n++
		}
	}
	what := []string{strings.ToLower(q.Type) + " list"}
	if q.Status != "" {
		what = append(what, q.Status)
	}
	if custom != "" {
		what = append(what, "custom list "+custom)
	}
	head := fmt.Sprintf("%s's %s, page %d: %d entries (media ID · title · format year · status details).",
		u.Name, strings.Join(what, ", "), q.Page, n)
	body := strings.TrimRight(b.String(), "\n")
	switch {
	case c.HasNextChunk:
		return fmt.Sprintf("%s\n%s\nMore on page %d.", head, body, q.Page+1), nil
	case n == 0:
		return head, nil
	}
	return fmt.Sprintf("%s\n%s\nThat is the whole list.", head, body), nil
}

// find is the name in names that matches name, ignoring case, or "".
func find(names []string, name string) string {
	for _, n := range names {
		if strings.EqualFold(strings.TrimSpace(name), n) {
			return n
		}
	}
	return ""
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// Query is what anilist_search looks for among anime and manga.
type Query struct {
	Type, Search, Genre, Format, Sort string
	Season                            string // with Year, the season's year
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
	switch {
	case q.Season != "": // AniList's season year: WINTER 2027 includes December 2026
		vars["season"], vars["seasonYear"] = q.Season, q.Year
	case q.Year != 0:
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
		`$year: String, $season: MediaSeason, $seasonYear: Int, $onList: Boolean, $sort: [MediaSort]) { `+
		`Page(page: $page, perPage: 10) { pageInfo { hasNextPage } media(type: $type, search: $search, genre: $genre, `+
		`format: $format, startDate_like: $year, season: $season, seasonYear: $seasonYear, onList: $onList, sort: $sort) `+
		`{ `+mediaFields+` genres weightedScore `+listState+` } } }`, vars, &data)
	if err != nil {
		return "", err
	}
	if len(data.Page.Media) == 0 {
		return "Nothing found.", nil
	}
	format := a.format(ctx)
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
	v, err := a.Viewer(ctx)
	if err != nil {
		return "", err
	}
	var data struct {
		Media Media
		Own   struct{ Reviews []Review }
	}
	err = a.client.Do(ctx, `query Details($id: Int, $user: Int) { Media(id: $id) { `+mediaFields+` `+
		`title { romaji english native userPreferred } duration source genres weightedScore meanScore popularity siteUrl `+
		`isFavourite description(asHtml: false) tags { name rank isMediaSpoiler isGeneralSpoiler } `+
		`studios(isMain: true) { nodes { id name } } nextAiringEpisode { episode airingAt } mediaListEntry { `+entryFields+` } `+
		`characters(sort: [ROLE, RELEVANCE], perPage: 8) { edges { role node { `+personName+` } `+
		`voiceActors(language: JAPANESE) { `+personName+` } } } `+
		`staff(sort: [RELEVANCE], perPage: 6) { edges { role node { `+personName+` } } } `+
		`relations { edges { relationType(version: 2) node { `+mediaFields+` `+listState+` } } } `+
		`recommendations(sort: RATING_DESC, perPage: 6) { nodes { rating userRating mediaRecommendation { `+mediaFields+` `+listState+` } } } `+
		`reviews(sort: [RATING_DESC], perPage: 3) { nodes { `+reviewFields+` } } } `+
		`own: Page(perPage: 1) { reviews(mediaId: $id, userId: $user) { `+reviewFields+` } } }`,
		map[string]any{"id": id, "user": v.ID}, &data)
	if NotFound(err) {
		return "", fmt.Errorf("no anime or manga has media ID %d", id)
	}
	if err != nil {
		return "", err
	}
	m := &data.Media
	format := v.format()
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
			names = append(names, s.String())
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
		fmt.Fprintf(&b, "Next: episode %d on %s\n", next.Episode, when(next.AiringAt))
	}
	if m.MediaListEntry != nil {
		b.WriteString("On the user's list: " + entryState(m.MediaListEntry, m, format, true) + "\n")
	} else {
		b.WriteString("Not on the user's list.\n")
	}
	if m.IsFavourite {
		b.WriteString("In the user's favourites.\n")
	}
	if len(data.Own.Reviews) > 0 {
		b.WriteString("The user's review: " + reviewLine(data.Own.Reviews[0], false) + "\n")
	}
	b.WriteString(m.SiteURL + "\n")
	if text := plain(m.Description); text != "" {
		b.WriteString("\n" + cut(text, 1500) + "\n")
	}
	if edges := m.Characters.Edges; len(edges) > 0 {
		b.WriteString("\nCharacters (role · ID name · Japanese voice):\n")
		for _, e := range edges {
			fmt.Fprintf(&b, "%s %s", e.Role, e.Node)
			if len(e.VoiceActors) > 0 {
				fmt.Fprintf(&b, " · voiced by %s", e.VoiceActors[0])
			}
			b.WriteString("\n")
		}
	}
	if edges := m.Staff.Edges; len(edges) > 0 {
		b.WriteString("\nStaff:\n")
		for _, e := range edges {
			fmt.Fprintf(&b, "%s: %s\n", e.Role, e.Node)
		}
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
			recs = append(recs, fmt.Sprintf("%s · +%d%s%s", mediaLine(r.MediaRecommendation), r.Rating,
				voted(r.UserRating), onList(r.MediaRecommendation, format)))
		}
	}
	if len(recs) > 0 {
		b.WriteString("\nRecommended by AniList users (+votes):\n" + strings.Join(recs, "\n") + "\n")
	}
	if reviews := m.Reviews.Nodes; len(reviews) > 0 {
		b.WriteString("\nTop reviews (review ID · score · helpful · author: summary):\n")
		for _, r := range reviews {
			b.WriteString(reviewLine(r, true) + "\n")
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// voted is the user's vote on a review or a recommendation.
func voted(rating string) string {
	switch rating {
	case "UP_VOTE", "RATE_UP":
		return " · the user voted up"
	case "DOWN_VOTE", "RATE_DOWN":
		return " · the user voted down"
	}
	return ""
}

// maxSchedulePages bounds anilist_schedule: a week is about 150 episodes, 3 pages.
const maxSchedulePages = 10

// Schedule is the anime episodes airing in the next days: titles on the user's list, or all.
func (a *AniList) Schedule(ctx context.Context, days int, all bool) (string, error) {
	format := a.format(ctx)
	from := a.now().Unix()
	vars := map[string]any{"from": from, "to": from + int64(days)*86400}
	var b strings.Builder
	day, n, more := "", 0, false
	for page := 1; ; page++ {
		vars["page"] = page
		var data struct {
			Page struct {
				PageInfo        struct{ HasNextPage bool }
				AiringSchedules []struct {
					Episode  int
					AiringAt int64
					Media    *Media
				}
			}
		}
		err := a.client.Do(ctx, `query Schedule($from: Int, $to: Int, $page: Int) { Page(page: $page, perPage: 50) { `+
			`pageInfo { hasNextPage } airingSchedules(airingAt_greater: $from, airingAt_lesser: $to, sort: TIME) { `+
			`episode airingAt media { `+mediaFields+` isAdult `+listState+` } } } }`, vars, &data)
		if err != nil {
			return "", err
		}
		for _, s := range data.Page.AiringSchedules {
			m := s.Media
			if m == nil || m.MediaListEntry == nil && (!all || m.IsAdult) {
				continue
			}
			t := time.Unix(s.AiringAt, 0).UTC()
			if d := t.Format("Mon 2006-01-02"); d != day {
				day = d
				fmt.Fprintf(&b, "\n%s:\n", d)
			}
			fmt.Fprintf(&b, "%s ep %d · %s%s\n", t.Format("15:04"), s.Episode, mediaLine(m), onList(m, format))
			n++
		}
		if !data.Page.PageInfo.HasNextPage {
			break
		}
		if page == maxSchedulePages {
			more = true
			break
		}
	}
	which := "on the user's list"
	if all {
		which = "of all anime"
	}
	if n == 0 {
		return fmt.Sprintf("No episodes %s air in the next %d days.", which, days), nil
	}
	out := fmt.Sprintf("Episodes %s airing in the next %d days (times in UTC; time · episode · media ID · title):%s",
		which, days, strings.TrimRight(b.String(), "\n"))
	if more {
		out += fmt.Sprintf("\nStopped after %d pages: ask for fewer days.", maxSchedulePages)
	}
	return out, nil
}
