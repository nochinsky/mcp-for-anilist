package anilist

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"math"
	"regexp"
	"slices"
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
	entryFields = `id userId mediaId status score progress progressVolumes repeat priority private notes ` +
		`hiddenFromStatusLists customLists(asArray: true) advancedScores ` +
		`startedAt { year month day } completedAt { year month day }`
	listState   = `mediaListEntry { status score progress progressVolumes }`
	personName  = `id name { userPreferred }`
	listOptions = `customLists advancedScoring advancedScoringEnabled sectionOrder splitCompletedSectionByFormat`
	userFields  = `id name siteUrl mediaListOptions { scoreFormat animeList { ` + listOptions + ` } ` +
		`mangaList { ` + listOptions + ` } }`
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

// birthday is a date that may have no year: "1990-04-02" or "04-02".
func birthday(d Date) string {
	if d.Year == 0 && d.Month != 0 && d.Day != 0 {
		return fmt.Sprintf("%02d-%02d", d.Month, d.Day)
	}
	return d.String()
}

// Entry is one anime or manga on a user's list.
type Entry struct {
	ID, UserID, MediaID       int
	Status                    string
	Score                     float64 // in the user's score format; 0 is no score
	Progress, ProgressVolumes int
	Repeat, Priority          int
	Private                   bool
	HiddenFromStatusLists     bool
	Notes                     string
	CustomLists               Lists
	AdvancedScores            Scores
	StartedAt, CompletedAt    Date
	Media                     *Media
}

// Lists are the custom lists an entry is in. AniList sends [{"name", "enabled"}] (asArray) or
// {"name": enabled}, and null when the user has none.
type Lists []string

func (l *Lists) UnmarshalJSON(b []byte) error {
	*l = nil
	var array []struct {
		Name    string
		Enabled bool
	}
	if json.Unmarshal(b, &array) == nil {
		for _, x := range array {
			if x.Enabled {
				*l = append(*l, x.Name)
			}
		}
		return nil
	}
	var object map[string]bool
	if err := json.Unmarshal(b, &object); err != nil {
		return err
	}
	for name, in := range object {
		if in {
			*l = append(*l, name)
		}
	}
	slices.Sort(*l)
	return nil
}

// Scores are an entry's advanced scores by category: an object, or [] when there are none.
type Scores map[string]float64

func (s *Scores) UnmarshalJSON(b []byte) error {
	*s = nil
	var object map[string]float64
	if json.Unmarshal(b, &object) == nil {
		*s = object
	}
	return nil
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
	IsFavourite, IsAdult                  bool
	SiteURL, Description                  string
	Tags                                  []struct {
		Name                             string
		Rank                             int
		IsMediaSpoiler, IsGeneralSpoiler bool
	}
	Studios           struct{ Nodes []Person }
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
			UserRating          string
			MediaRecommendation *Media
		}
	}
	Characters struct {
		Edges []struct {
			Role        string
			Node        Person
			VoiceActors []Person
		}
	}
	Staff struct {
		Edges []struct {
			Role string
			Node Person
		}
	}
	Reviews        struct{ Nodes []Review }
	MediaListEntry *Entry
}

// Person is a character, a staff member or a studio, by ID and name.
type Person struct {
	ID          int
	Name        Name
	IsFavourite bool
}

func (p Person) String() string { return fmt.Sprintf("%d %s", p.ID, p.Name) }

// Name is a person's or a studio's name: AniList sends {"userPreferred": ...} for characters and
// staff, and a string for studios.
type Name string

func (n *Name) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*n = Name(s)
		return nil
	}
	var o struct{ UserPreferred, Full string }
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	*n = Name(cmp.Or(o.UserPreferred, o.Full))
	return nil
}

// User is an AniList user: the signed-in one, or another whose profile or list is read.
type User struct {
	ID               int
	Name, SiteURL    string
	MediaListOptions struct {
		ScoreFormat          string
		AnimeList, MangaList ListOptions
	}
	Statistics struct{ Anime, Manga Stats }
	Favourites struct {
		Anime, Manga               connection[Media]
		Characters, Staff, Studios connection[Person]
	}
}

type connection[T any] struct {
	PageInfo struct {
		Total       int
		HasNextPage bool
	}
	Nodes []T
}

// ListOptions are how a user set up their anime or their manga list.
type ListOptions struct {
	CustomLists, AdvancedScoring, SectionOrder            []string
	AdvancedScoringEnabled, SplitCompletedSectionByFormat bool
}

// Lists are the user's options for their anime (kind "ANIME") or manga list.
func (u User) Lists(kind string) ListOptions {
	if kind == "MANGA" {
		return u.MediaListOptions.MangaList
	}
	return u.MediaListOptions.AnimeList
}

func (u User) format() string { return u.MediaListOptions.ScoreFormat }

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
	now    func() time.Time

	mu     sync.Mutex
	viewer *User // remembered: id, name, score format and list options
}

// New makes the AniList tools' backend.
func New(c *Client) *AniList { return &AniList{client: c, now: time.Now} }

// Viewer is the token's user, remembered after the first time.
func (a *AniList) Viewer(ctx context.Context) (User, error) {
	a.mu.Lock()
	v := a.viewer
	a.mu.Unlock()
	if v != nil {
		return *v, nil
	}
	var data struct{ Viewer User }
	if err := a.client.Do(ctx, `query Viewer { Viewer { `+userFields+` } }`, nil, &data); err != nil {
		return User{}, err
	}
	a.remember(data.Viewer)
	return data.Viewer, nil
}

func (a *AniList) remember(v User) {
	a.mu.Lock()
	a.viewer = &v
	a.mu.Unlock()
}

// forget drops the remembered viewer, after a change to the user's list options.
func (a *AniList) forget() {
	a.mu.Lock()
	a.viewer = nil
	a.mu.Unlock()
}

// format is the signed-in user's score format, or "" when it can't be read.
func (a *AniList) format(ctx context.Context) string {
	v, err := a.Viewer(ctx)
	if err != nil {
		return ""
	}
	return v.format()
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
		return fmt.Sprintf("%s/%g", number(s), top)
	}
	return "score " + number(s)
}

func number(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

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

// entryState is "CURRENT · ep 12/28 · 9/10 · ...": where the user is with a title. full adds
// the advanced scores and the whole notes.
func entryState(e *Entry, m *Media, format string, full bool) string {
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
	if e.Priority > 0 {
		parts = append(parts, fmt.Sprintf("priority %d", e.Priority))
	}
	if e.Private {
		parts = append(parts, "private")
	}
	if e.HiddenFromStatusLists {
		parts = append(parts, "hidden from status lists")
	}
	if len(e.CustomLists) > 0 {
		parts = append(parts, "in "+strings.Join(e.CustomLists, ", "))
	}
	if d := e.StartedAt.String(); d != "" {
		parts = append(parts, "started "+d)
	}
	if d := e.CompletedAt.String(); d != "" {
		parts = append(parts, "finished "+d)
	}
	if full {
		var scores []string
		for _, name := range slices.Sorted(maps.Keys(e.AdvancedScores)) {
			if s := e.AdvancedScores[name]; s != 0 {
				scores = append(scores, name+" "+number(s))
			}
		}
		if len(scores) > 0 {
			parts = append(parts, "advanced: "+strings.Join(scores, ", "))
		}
	}
	if e.Notes != "" {
		notes := e.Notes
		if !full {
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

// favourite marks something in the user's favourites.
func favourite(is bool) string {
	if is {
		return " · in the user's favourites"
	}
	return ""
}

var (
	tag     = regexp.MustCompile(`<[^>]*>`)
	spoiler = regexp.MustCompile(`(?s)~!.*?!~`)
)

// plain is a description without its HTML and its spoilers.
func plain(s string) string {
	s = spoiler.ReplaceAllString(s, "[spoiler]")
	s = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n").Replace(s)
	s = html.UnescapeString(tag.ReplaceAllString(s, ""))
	var out []string
	for _, l := range strings.Split(s, "\n") {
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

// when is a Unix time as "Mon 2026-12-14 15:30 UTC".
func when(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("Mon 2006-01-02 15:04 UTC")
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

// mutation builds a mutation that sends only the given arguments: an argument left out stays
// as it is on AniList, where a null would clear it.
type mutation struct {
	params, args []string
	vars         map[string]any
}

func (m *mutation) add(name, kind string, given bool, value any) {
	if !given {
		return
	}
	if m.vars == nil {
		m.vars = map[string]any{}
	}
	m.params = append(m.params, fmt.Sprintf("$%s: %s", name, kind))
	m.args = append(m.args, fmt.Sprintf("%s: $%s", name, name))
	m.vars[name] = value
}

func (m *mutation) query(op, field, selection string) string {
	return fmt.Sprintf("mutation %s(%s) { %s(%s) { %s } }", op, strings.Join(m.params, ", "), field,
		strings.Join(m.args, ", "), selection)
}
