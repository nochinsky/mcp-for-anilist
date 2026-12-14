package anilist

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAniList answers GraphQL requests by operation name ("Viewer", "Save", ...): from queue
// first, one answer a request, then from answers.
type fakeAniList struct {
	t       *testing.T
	answers map[string]string // operation → JSON data
	mu      sync.Mutex
	queue   map[string][]string
	calls   []request
}

type request struct {
	Op, Query string
	Vars      map[string]any
	Header    http.Header
}

var operation = regexp.MustCompile(`^\s*(?:query|mutation) (\w+)`)

func (f *fakeAniList) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query     string
		Variables map[string]any
	}
	json.NewDecoder(r.Body).Decode(&body)
	op := operation.FindStringSubmatch(body.Query)[1]
	f.mu.Lock()
	f.calls = append(f.calls, request{op, body.Query, body.Variables, r.Header})
	data, ok := f.answers[op]
	if q := f.queue[op]; len(q) > 0 {
		data, ok = q[0], true
		f.queue[op] = q[1:]
	}
	f.mu.Unlock()
	if !ok {
		f.t.Errorf("unexpected %s", op)
		data = `null`
	}
	if strings.HasPrefix(data, `{"errors"`) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(data))
		return
	}
	w.Write([]byte(`{"data": ` + data + `}`))
}

func (f *fakeAniList) ops() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, c.Op)
	}
	return out
}

func (f *fakeAniList) last() request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

// call is the last request of an operation.
func (f *fakeAniList) call(op string) request {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].Op == op {
			return f.calls[i]
		}
	}
	f.t.Fatalf("no %s request", op)
	return request{}
}

// kim scores out of 10 with a decimal, has two custom anime lists and three advanced scoring
// categories for anime.
const kimLists = `{"scoreFormat": "POINT_10_DECIMAL",
	"animeList": {"customLists": ["Comfy", "Rewatch"], "advancedScoring": ["Story", "Characters", "Visuals"],
		"advancedScoringEnabled": true, "sectionOrder": ["Watching", "Comfy", "Rewatch"], "splitCompletedSectionByFormat": false},
	"mangaList": {"customLists": [], "advancedScoring": [], "advancedScoringEnabled": false}}`

const kim = `{"id": 7, "name": "kim", "siteUrl": "https://anilist.co/user/kim", "mediaListOptions": ` + kimLists + `}`

const viewer = `{"Viewer": ` + kim + `}`

const frieren = `"id": 154587, "type": "ANIME", "format": "TV", "title": {"userPreferred": "Sousou no Frieren"}, "seasonYear": 2023, "episodes": 28`

const bebop = `"id": 1, "type": "ANIME", "format": "TV", "title": {"userPreferred": "Cowboy Bebop"}, "seasonYear": 1998, "episodes": 26`

// entries answers the Entries lookup: kim, and these media with their entries.
func entries(media ...string) string {
	return `{"Viewer": ` + kim + `, "Page": {"media": [` + strings.Join(media, ", ") + `]}}`
}

func backend(t *testing.T, answers map[string]string) (*AniList, *fakeAniList) {
	f := &fakeAniList{t: t, answers: map[string]string{"Viewer": viewer}, queue: map[string][]string{}}
	for k, v := range answers {
		f.answers[k] = v
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := NewClient(func() (string, error) { return "secret-token", nil }, "test-agent")
	c.URL = srv.URL
	return New(c), f
}

func want(t *testing.T, got string, err error, want string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func wantError(t *testing.T, err error, problem string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), problem) {
		t.Errorf("error %v, want %q", err, problem)
	}
}

func wantVars(t *testing.T, r request, vars map[string]any) {
	t.Helper()
	got, _ := json.Marshal(r.Vars)
	wanted, _ := json.Marshal(vars)
	if string(got) != string(wanted) {
		t.Errorf("%s vars\n%s\nwant\n%s", r.Op, got, wanted)
	}
}

func TestLists(t *testing.T) {
	var e Entry
	if err := json.Unmarshal([]byte(`{"customLists": [{"name": "B", "enabled": true}, {"name": "A", "enabled": false}],
		"advancedScores": {"Story": 8}}`), &e); err != nil || !reflect.DeepEqual(e.CustomLists, Lists{"B"}) || e.AdvancedScores["Story"] != 8 {
		t.Errorf("array: %v %v %v", e.CustomLists, e.AdvancedScores, err)
	}
	e = Entry{}
	if err := json.Unmarshal([]byte(`{"customLists": {"Z": true, "A": true, "M": false}, "advancedScores": []}`), &e); err != nil ||
		!reflect.DeepEqual(e.CustomLists, Lists{"A", "Z"}) || e.AdvancedScores != nil {
		t.Errorf("object: %v %v %v", e.CustomLists, e.AdvancedScores, err)
	}
	e = Entry{}
	if err := json.Unmarshal([]byte(`{"customLists": null, "advancedScores": null}`), &e); err != nil || e.CustomLists != nil {
		t.Errorf("null: %v %v", e.CustomLists, err)
	}
}

func TestLibrary(t *testing.T) {
	a, f := backend(t, map[string]string{"Library": `{"MediaListCollection": {"hasNextChunk": true,
		"user": {"name": "kim", "mediaListOptions": {"scoreFormat": "POINT_10_DECIMAL", "animeList": {"customLists": ["Comfy"]}}},
		"lists": [
		{"name": "Watching", "isCustomList": false, "entries": [
			{"id": 1, "status": "CURRENT", "progress": 12, "score": 9, "media": {` + frieren + `}},
			{"id": 2, "status": "CURRENT", "progress": 30, "progressVolumes": 3, "media": {"id": 30002, "type": "MANGA", "format": "MANGA", "title": {"userPreferred": "Berserk"}, "startDate": {"year": 1989}, "volumes": 42}}]},
		{"name": "Comfy", "isCustomList": true, "entries": [
			{"id": 1, "status": "CURRENT", "progress": 12, "score": 9, "media": {` + frieren + `}},
			{"id": 4, "status": "PAUSED", "progress": 2, "media": {"id": 21, "title": {"userPreferred": "One Piece"}, "format": "TV", "seasonYear": 1999, "type": "ANIME"}}]},
		{"name": "Planning", "isCustomList": false, "entries": [{"id": 3, "status": "PLANNING", "media": {"id": 1, "title": {"romaji": "Cowboy Bebop"}, "format": "TV", "seasonYear": 1998, "type": "ANIME", "episodes": 26}}]}]}}`})
	ctx := context.Background()
	out, err := a.Library(ctx, ListQuery{Type: "ANIME", Sort: "UPDATED_TIME_DESC", Page: 1})
	// One Piece is only in a custom list (hidden from the status lists); Frieren is in both.
	want(t, out, err, "kim's anime list, page 1: 4 entries (media ID · title · format year · status details).\n\n"+
		"CURRENT:\n"+
		"154587 Sousou no Frieren · TV 2023 · CURRENT · ep 12/28 · 9/10\n"+
		"30002 Berserk · MANGA 1989 · CURRENT · ch 30/?, vol 3/42\n\n"+
		"PAUSED:\n"+
		"21 One Piece · TV 1999 · PAUSED · ep 2/?\n\n"+
		"PLANNING:\n"+
		"1 Cowboy Bebop · TV 1998 · PLANNING\n"+
		"More on page 2.")
	wantVars(t, f.last(), map[string]any{"chunk": 1, "perChunk": LibraryPage, "sort": []string{"UPDATED_TIME_DESC"},
		"type": "ANIME", "userId": 7})

	out, err = a.Library(ctx, ListQuery{Type: "ANIME", Sort: "UPDATED_TIME_DESC", Page: 1, CustomList: "comfy", User: "kim"})
	want(t, out, err, "kim's anime list, custom list Comfy, page 1: 2 entries (media ID · title · format year · status details).\n\n"+
		"CURRENT:\n"+
		"154587 Sousou no Frieren · TV 2023 · CURRENT · ep 12/28 · 9/10\n\n"+
		"PAUSED:\n"+
		"21 One Piece · TV 1999 · PAUSED · ep 2/?\n"+
		"More on page 2.")
	if v := f.last().Vars; v["userName"] != "kim" || v["userId"] != nil {
		t.Errorf("another user's list is read by name: %v", v)
	}
	_, err = a.Library(ctx, ListQuery{Type: "ANIME", Sort: "UPDATED_TIME_DESC", Page: 1, CustomList: "Nope"})
	wantError(t, err, `kim has no custom anime list named "Nope" (they have: Comfy)`)
}

func TestProfile(t *testing.T) {
	a, f := backend(t, map[string]string{"Profile": `{"Viewer": {"id": 7, "name": "kim", "siteUrl": "https://anilist.co/user/kim",
		"mediaListOptions": ` + kimLists + `, "statistics": {
		"anime": {"count": 2, "meanScore": 85, "minutesWatched": 2880, "episodesWatched": 40,
			"statuses": [{"status": "CURRENT", "count": 2}], "genres": [{"genre": "Drama", "count": 2, "meanScore": 85}], "tags": []},
		"manga": {"count": 0}},
		"favourites": {"anime": {"pageInfo": {"total": 2}, "nodes": [{` + frieren + `}]},
			"characters": {"pageInfo": {"total": 1}, "nodes": [{"id": 5, "name": {"userPreferred": "Frieren"}}]},
			"studios": {"pageInfo": {"total": 1}, "nodes": [{"id": 11, "name": "Madhouse"}]}}}}`})
	ctx := context.Background()
	out, err := a.Profile(ctx, "")
	want(t, out, err, "kim · https://anilist.co/user/kim (the signed-in user)\n"+
		"Scores: POINT_10_DECIMAL (1-10 with one decimal; 0 is no score)\n"+
		"Anime list: custom lists Comfy, Rewatch · advanced scoring (on) Story, Characters, Visuals\n"+
		"Anime: 2 titles · mean score 85.0/100 · 40 episodes · 2.0 days\n"+
		"  by status: CURRENT 2\n"+
		"  top genres (titles, mean score out of 100): Drama 2 (85.0)\n"+
		"Manga: 0 titles · mean score 0.0/100 · 0 chapters · 0 volumes\n"+
		"Favourite anime (2): 154587 Sousou no Frieren · TV 2023; and 1 more\n"+
		"Favourite characters (1): 5 Frieren\n"+
		"Favourite studios (1): 11 Madhouse")
	if _, err := a.Viewer(ctx); err != nil || len(f.ops()) != 1 {
		t.Errorf("the profile is remembered as the viewer: %v %v", f.ops(), err)
	}

	f.answers["Profile"] = `{"errors": [{"message": "Not Found.", "status": 404}], "data": {"User": null}}`
	_, err = a.Profile(ctx, "ghost")
	wantError(t, err, `no AniList user is named "ghost"`)
	if v := f.last().Vars; v["name"] != "ghost" || !strings.Contains(f.last().Query, "User(name: $name)") {
		t.Errorf("%v %s", v, f.last().Query)
	}
}

func TestDetails(t *testing.T) {
	a, f := backend(t, map[string]string{"Details": `{"Media": {` + frieren + `, "status": "FINISHED", "isFavourite": true,
		"mediaListEntry": {"id": 99, "userId": 7, "status": "COMPLETED", "progress": 28, "score": 9.5, "notes": "a long note",
			"advancedScores": {"Story": 9, "Visuals": 0}, "customLists": [{"name": "Comfy", "enabled": true}]},
		"characters": {"edges": [{"role": "MAIN", "node": {"id": 5, "name": {"userPreferred": "Frieren"}},
			"voiceActors": [{"id": 9, "name": {"userPreferred": "Atsumi Tanezaki"}}]}]},
		"staff": {"edges": [{"role": "Director", "node": {"id": 8, "name": {"userPreferred": "Keiichirou Saitou"}}}]},
		"studios": {"nodes": [{"id": 11, "name": "Madhouse"}]},
		"recommendations": {"nodes": [{"rating": 40, "userRating": "RATE_UP", "mediaRecommendation": {` + bebop + `}}]},
		"reviews": {"nodes": [{"id": 4, "summary": "Quiet and great", "score": 95, "rating": 120, "ratingAmount": 130, "user": {"name": "sam"}}]}},
		"own": {"reviews": [{"id": 6, "summary": "Mine", "score": 90, "private": true}]}}`})
	out, err := a.Details(context.Background(), 154587)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"studio 11 Madhouse",
		"On the user's list: COMPLETED · ep 28/28 · 9.5/10 · in Comfy · advanced: Story 9 · notes: \"a long note\"",
		"In the user's favourites.",
		"The user's review: 6 · 90/100 · private: Mine",
		"MAIN 5 Frieren · voiced by 9 Atsumi Tanezaki",
		"Director: 8 Keiichirou Saitou",
		"1 Cowboy Bebop · TV 1998 · +40 · the user voted up",
		"4 · 95/100 · 120 of 130 found it helpful · by sam: Quiet and great",
	} {
		if !strings.Contains(out, line+"\n") && !strings.HasSuffix(out, line) {
			t.Errorf("no line %q in\n%s", line, out)
		}
	}
	wantVars(t, f.last(), map[string]any{"id": 154587, "user": 7})

	f.answers["Details"] = `{"errors": [{"message": "Not Found.", "status": 404}], "data": {"Media": null}}`
	if _, err := a.Details(context.Background(), 5); err == nil || err.Error() != "no anime or manga has media ID 5" {
		t.Errorf("got %v", err)
	}
}

func TestPeople(t *testing.T) {
	a, f := backend(t, map[string]string{
		"People": `{"Page": {"pageInfo": {"hasNextPage": false}, "characters": [{"id": 5, "name": {"userPreferred": "Frieren"},
			"favourites": 100, "isFavourite": true, "media": {"nodes": [{"id": 154587, "title": {"userPreferred": "Sousou no Frieren"}}]}}]}}`,
		"Character": `{"Character": {"id": 5, "name": {"full": "Frieren", "native": "フリーレン", "alternative": [""], "userPreferred": "Frieren"},
			"gender": "Female", "age": "1000+", "dateOfBirth": {"month": 4, "day": 2}, "favourites": 100,
			"siteUrl": "https://anilist.co/character/5", "description": "An elf. ~!She is <b>old</b>.!~",
			"media": {"edges": [{"characterRole": "MAIN", "voiceActors": [{"id": 9, "name": {"userPreferred": "Atsumi Tanezaki"}}],
				"node": {` + frieren + `, "mediaListEntry": {"status": "CURRENT", "progress": 3}}}]}}}`,
		"Staff": `{"errors": [{"message": "Not Found.", "status": 404}], "data": {"Staff": null}}`,
	})
	ctx := context.Background()
	out, err := a.SearchPeople(ctx, "CHARACTER", "frieren", 1)
	want(t, out, err, "Page 1 (character ID · name · known from · favourites):\n"+
		"5 Frieren · Sousou no Frieren · 100 favourites · in the user's favourites")
	wantVars(t, f.last(), map[string]any{"page": 1, "search": "frieren", "sort": []string{"SEARCH_MATCH"}})
	if q := f.last().Query; !strings.Contains(q, "$sort: [CharacterSort]") || !strings.Contains(q, "characters(search: $search") {
		t.Errorf("query %s", q)
	}
	out, err = a.Character(ctx, 5)
	want(t, out, err, "Frieren (フリーレン)\n"+
		"character ID 5 · Female · age 1000+ · born 04-02 · 100 favourites\n"+
		"https://anilist.co/character/5\n\n"+
		"An elf. [spoiler]\n\n"+
		"Appears in (role · media · Japanese voice):\n"+
		"MAIN 154587 Sousou no Frieren · TV 2023 · voiced by 9 Atsumi Tanezaki · yours: CURRENT · ep 3/28")
	_, err = a.Staff(ctx, 3)
	wantError(t, err, "no staff member has ID 3")
}

func TestSchedule(t *testing.T) {
	a, f := backend(t, nil)
	a.now = func() time.Time { return time.Unix(1800000000, 0) } // Fri 2027-01-15 08:00 UTC
	pages := []string{
		`{"Page": {"pageInfo": {"hasNextPage": true}, "airingSchedules": [
			{"episode": 5, "airingAt": 1800003600, "media": {` + frieren + `, "mediaListEntry": {"status": "CURRENT", "progress": 3}}},
			{"episode": 1, "airingAt": 1800007200, "media": {` + bebop + `}}]}}`,
		`{"Page": {"pageInfo": {"hasNextPage": false}, "airingSchedules": [
			{"episode": 2, "airingAt": 1800090000, "media": {"id": 3, "title": {"userPreferred": "Adult"}, "isAdult": true}}]}}`,
	}
	ctx := context.Background()
	f.queue["Schedule"] = pages
	out, err := a.Schedule(ctx, 7, false)
	want(t, out, err, "Episodes on the user's list airing in the next 7 days (times in UTC; time · episode · media ID · title):\n"+
		"Fri 2027-01-15:\n"+
		"09:00 ep 5 · 154587 Sousou no Frieren · TV 2023 · yours: CURRENT · ep 3/28")
	wantVars(t, f.last(), map[string]any{"from": 1800000000, "page": 2, "to": 1800604800})

	f.queue["Schedule"] = pages
	out, err = a.Schedule(ctx, 7, true)
	want(t, out, err, "Episodes of all anime airing in the next 7 days (times in UTC; time · episode · media ID · title):\n"+
		"Fri 2027-01-15:\n"+
		"09:00 ep 5 · 154587 Sousou no Frieren · TV 2023 · yours: CURRENT · ep 3/28\n"+
		"10:00 ep 1 · 1 Cowboy Bebop · TV 1998")
}

func TestPlain(t *testing.T) {
	in := "Elf mage <i>Frieren</i> &amp; friends.<br><br>\n(Source: Crunchyroll)"
	if got := plain(in); got != "Elf mage Frieren & friends.\n(Source: Crunchyroll)" {
		t.Errorf("got %q", got)
	}
}

func TestScoreFormats(t *testing.T) {
	for _, c := range []struct {
		score  float64
		format string
		ok     bool
	}{
		{85, "POINT_100", true}, {85.5, "POINT_100", false}, {8.5, "POINT_10_DECIMAL", true}, {0.3, "POINT_10_DECIMAL", true},
		{8.5, "POINT_10", false}, {10, "POINT_10", true}, {5, "POINT_5", true}, {6, "POINT_5", false},
		{3, "POINT_3", true}, {0, "POINT_3", true}, {-1, "POINT_100", false},
	} {
		if err := checkScore(c.score, c.format); (err == nil) != c.ok {
			t.Errorf("%g in %s: %v", c.score, c.format, err)
		}
	}
}

func TestClientRateLimit(t *testing.T) {
	var mu sync.Mutex
	replies := []func(w http.ResponseWriter){
		func(w http.ResponseWriter) { // the window is used up: the next request waits for the reset
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1000040")
			w.Write([]byte(`{"data": {"ok": 1}}`))
		},
		func(w http.ResponseWriter) { w.Header().Set("Retry-After", "30"); w.WriteHeader(429) },
		func(w http.ResponseWriter) { w.Write([]byte(`{"data": {"ok": 2}}`)) },
		func(w http.ResponseWriter) { w.Header().Set("Retry-After", "5"); w.WriteHeader(429) },
		func(w http.ResponseWriter) { w.Header().Set("Retry-After", "5"); w.WriteHeader(429) },
		func(w http.ResponseWriter) { w.Header().Set("Retry-After", "600"); w.WriteHeader(429) },
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reply := replies[0]
		replies = replies[1:]
		mu.Unlock()
		reply(w)
	}))
	defer srv.Close()
	c := NewClient(func() (string, error) { return "t", nil }, "ua")
	c.URL = srv.URL
	now := time.Unix(1000000, 0)
	var slept []time.Duration
	c.now = func() time.Time { return now }
	c.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); now = now.Add(d); return nil }
	var out struct{ OK int }
	ctx := context.Background()
	if err := c.Do(ctx, "query A { ok }", nil, &out); err != nil || out.OK != 1 {
		t.Fatalf("%v %v", out, err)
	}
	if err := c.Do(ctx, "mutation B { ok }", nil, &out); err != nil || out.OK != 2 {
		t.Fatalf("a 429 is tried again once, writes too: %v %v", out, err)
	}
	if want := []time.Duration{40 * time.Second, 30 * time.Second}; !reflect.DeepEqual(slept, want) {
		t.Errorf("slept %v, want %v", slept, want)
	}
	if err := c.Do(ctx, "query C { ok }", nil, &out); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("only once: %v", err)
	}
	slept = nil
	if err := c.Do(ctx, "query D { ok }", nil, &out); err == nil || !strings.Contains(err.Error(), "try again in 10m0s") {
		t.Errorf("a long wait is not waited for: %v", err)
	}
	if len(slept) != 1 || slept[0] != 5*time.Second {
		t.Errorf("slept %v: the last window was waited for, not the long one", slept)
	}
	// Nothing is sent while the window is used up, and a long wait for it is not waited.
	if err := c.Do(ctx, "query E { ok }", nil, &out); err == nil || !strings.Contains(err.Error(), "try again in 10m0s") {
		t.Errorf("sent or waited inside the window: %v", err)
	}
}

func TestClientErrors(t *testing.T) {
	var reply func(w http.ResponseWriter, r *http.Request)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reply(w, r) }))
	defer srv.Close()
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token followed a redirect")
		}
	}))
	defer elsewhere.Close()
	c := NewClient(func() (string, error) { return "t", nil }, "ua")
	c.URL = srv.URL
	var out any
	ctx := context.Background()
	for _, tc := range []struct {
		name, query string
		reply       func(w http.ResponseWriter, r *http.Request)
		want        string
	}{
		{"token", "query A { a }", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(400)
			w.Write([]byte(`{"errors": [{"message": "Invalid token", "status": 400}], "data": null}`))
		}, ErrToken.Error()},
		{"validation", "mutation A { a }", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(400)
			w.Write([]byte(`{"errors": [{"message": "validation", "status": 400, "validation": {"score": ["The score must be at most 10."]}}]}`))
		}, "AniList: validation (score: The score must be at most 10.)"},
		{"server", "mutation A { a }", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) },
			"may or may not have been made"},
		{"redirect", "query A { a }", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
		}, "AniList answered HTTP 307 without JSON"},
	} {
		reply = tc.reply
		if err := c.Do(ctx, tc.query, nil, &out); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}

	c.URL = "http://127.0.0.1:1" // nothing listens: the write's outcome is unknown
	if err := c.Do(ctx, "mutation A { a }", nil, &out); err == nil || !strings.Contains(err.Error(), "may or may not") {
		t.Errorf("lost write: %v", err)
	}
	c.Token = func() (string, error) { return "", errors.New("no AniList token") }
	if err := c.Do(ctx, "query A { a }", nil, &out); err == nil || err.Error() != "no AniList token" {
		t.Errorf("no token: %v", err)
	}
}
