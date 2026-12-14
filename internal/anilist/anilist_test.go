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

// fakeAniList answers GraphQL requests by operation name ("Viewer", "Save", ...).
type fakeAniList struct {
	t       *testing.T
	answers map[string]string // operation → JSON data
	mu      sync.Mutex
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
	f.mu.Unlock()
	data, ok := f.answers[op]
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

const viewer = `{"Viewer": {"id": 7, "name": "kim", "siteUrl": "https://anilist.co/user/kim", "mediaListOptions": {"scoreFormat": "POINT_10_DECIMAL"}}}`

const frieren = `"id": 154587, "type": "ANIME", "format": "TV", "title": {"userPreferred": "Sousou no Frieren"}, "seasonYear": 2023, "episodes": 28`

func backend(t *testing.T, answers map[string]string) (*AniList, *fakeAniList) {
	f := &fakeAniList{t: t, answers: map[string]string{"Viewer": viewer}}
	for k, v := range answers {
		f.answers[k] = v
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := NewClient(func() (string, error) { return "secret-token", nil }, "test-agent")
	c.URL = srv.URL
	return New(c), f
}

func TestSaveSendsOnlyTheGivenFields(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entry": `{"Media": {` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT", "progress": 11, "score": 9, "notes": "old notes"}}}`,
		"Save":  `{"SaveMediaListEntry": {"id": 99, "userId": 7, "status": "COMPLETED", "progress": 28, "score": 9.5, "notes": "new"}}`,
	})
	status, progress, score, notes := "COMPLETED", 28, 9.5, "new"
	out, err := a.Save(context.Background(), 154587, Changes{Status: &status, Progress: &progress, Score: &score, Notes: &notes,
		Completed: &Date{2026, 12, 14}})
	if err != nil {
		t.Fatal(err)
	}
	want := "Saved Sousou no Frieren (154587).\n" +
		"before: CURRENT · ep 11/28 · 9/10 · notes: \"old notes\"\n" +
		"after:  COMPLETED · ep 28/28 · 9.5/10 · notes: \"new\"\n" +
		"previous notes: \"old notes\""
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	save := f.last()
	wantVars := map[string]any{"id": 99.0, "status": "COMPLETED", "progress": 28.0, "score": 9.5, "notes": "new",
		"completedAt": map[string]any{"year": 2026.0, "month": 12.0, "day": 14.0}}
	if !reflect.DeepEqual(save.Vars, wantVars) {
		t.Errorf("vars %v", save.Vars)
	}
	params := strings.SplitN(save.Query, "{", 2)[0]
	for _, absent := range []string{"repeat", "private", "startedAt", "progressVolumes"} {
		if strings.Contains(params, absent) {
			t.Errorf("%s was not given but is in the mutation: %s", absent, params)
		}
	}
	if h := save.Header; h.Get("Authorization") != "Bearer secret-token" || h.Get("User-Agent") != "test-agent" {
		t.Errorf("headers %v", h)
	}
}

func TestSaveAddsWithAStatus(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entry": `{"Media": {` + frieren + `, "mediaListEntry": null}}`,
		"Save":  `{"SaveMediaListEntry": {"id": 5, "userId": 7, "status": "PLANNING"}}`,
	})
	if _, err := a.Save(context.Background(), 154587, Changes{Repeat: new(int)}); err == nil ||
		!strings.Contains(err.Error(), "give a status to add it") {
		t.Errorf("adding without a status: %v", err)
	}
	status := "PLANNING"
	out, err := a.Save(context.Background(), 154587, Changes{Status: &status})
	if err != nil || out != "Added Sousou no Frieren (154587) to the user's anime list: PLANNING" {
		t.Errorf("%q %v", out, err)
	}
	if v := f.last().Vars; v["mediaId"] != 154587.0 || v["id"] != nil {
		t.Errorf("a new entry is added by its media ID: %v", v)
	}
	if ops := f.ops(); !reflect.DeepEqual(ops, []string{"Viewer", "Entry", "Entry", "Save"}) {
		t.Errorf("requests %v (the viewer is remembered)", ops)
	}
}

func TestSaveRefusesWhatCantBeMeant(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entry": `{"Media": {` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT", "progress": 3}}}`,
	})
	n := func(v int) *int { return &v }
	s := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		changes Changes
		problem string
	}{
		{Changes{}, "nothing to change"},
		{Changes{Progress: n(29)}, "more than the 28 episodes"},
		{Changes{Progress: n(-1)}, "can't be negative"},
		{Changes{Volumes: n(2)}, "volumes are for manga"},
		{Changes{Score: s(8.55)}, "doesn't fit the user's score format POINT_10_DECIMAL"},
		{Changes{Score: s(11)}, "doesn't fit"},
	} {
		if _, err := a.Save(context.Background(), 154587, c.changes); err == nil || !strings.Contains(err.Error(), c.problem) {
			t.Errorf("%+v: %v, want %q", c.changes, err, c.problem)
		}
	}
	for _, op := range f.ops() {
		if op == "Save" {
			t.Fatal("a refused change was sent")
		}
	}
}

func TestSaveChecksTheOwner(t *testing.T) {
	a, _ := backend(t, map[string]string{
		"Entry": `{"Media": {` + frieren + `, "mediaListEntry": {"id": 99, "userId": 8, "status": "CURRENT"}}}`,
	})
	status := "DROPPED"
	if _, err := a.Save(context.Background(), 154587, Changes{Status: &status}); err == nil || !strings.Contains(err.Error(), "another account") {
		t.Errorf("got %v", err)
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

func TestRemove(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entry":  `{"Media": {` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "DROPPED", "progress": 4, "notes": "slow start"}}}`,
		"Remove": `{"DeleteMediaListEntry": {"deleted": true}}`,
	})
	out, err := a.Remove(context.Background(), 154587)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Removed Sousou no Frieren (154587) from the user's list. It was: DROPPED · ep 4/28 · notes: \"slow start\""; out != want {
		t.Errorf("got %q", out)
	}
	if id := f.last().Vars["id"]; id != 99.0 {
		t.Errorf("deleted entry %v, want the entry's id 99", id)
	}

	a, f = backend(t, map[string]string{"Entry": `{"Media": {` + frieren + `, "mediaListEntry": null}}`})
	if _, err := a.Remove(context.Background(), 154587); err == nil || !strings.Contains(err.Error(), "not on the user's list") {
		t.Errorf("not on the list: %v", err)
	}
	if f.last().Op == "Remove" {
		t.Error("deleted something that wasn't there")
	}
}

func TestLibrary(t *testing.T) {
	a, f := backend(t, map[string]string{"Library": `{"MediaListCollection": {"hasNextChunk": true, "lists": [
		{"entries": [
			{"id": 1, "status": "CURRENT", "progress": 12, "score": 9, "media": {` + frieren + `}},
			{"id": 2, "status": "CURRENT", "progress": 30, "progressVolumes": 3, "media": {"id": 30002, "type": "MANGA", "format": "MANGA", "title": {"userPreferred": "Berserk"}, "startDate": {"year": 1989}, "volumes": 42}}]},
		{"entries": [
			{"id": 1, "status": "CURRENT", "progress": 12, "score": 9, "media": {` + frieren + `}},
			{"id": 4, "status": "PAUSED", "progress": 2, "media": {"id": 21, "title": {"userPreferred": "One Piece"}, "format": "TV", "seasonYear": 1999, "type": "ANIME"}}]},
		{"entries": [{"id": 3, "status": "PLANNING", "media": {"id": 1, "title": {"romaji": "Cowboy Bebop"}, "format": "TV", "seasonYear": 1998, "type": "ANIME", "episodes": 26}}]}]}}`})
	out, err := a.Library(context.Background(), "ANIME", "", "UPDATED_TIME_DESC", 1)
	if err != nil {
		t.Fatal(err)
	}
	// One Piece is only in a custom list (hidden from the status lists); Frieren is in both.
	want := "kim's anime list, page 1: 4 entries (media ID · title · format year · status details).\n\n" +
		"CURRENT:\n" +
		"154587 Sousou no Frieren · TV 2023 · CURRENT · ep 12/28 · 9/10\n" +
		"30002 Berserk · MANGA 1989 · CURRENT · ch 30/?, vol 3/42\n\n" +
		"PAUSED:\n" +
		"21 One Piece · TV 1999 · PAUSED · ep 2/?\n\n" +
		"PLANNING:\n" +
		"1 Cowboy Bebop · TV 1998 · PLANNING\n" +
		"More on page 2."
	if out != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
	vars := f.last().Vars
	if vars["userId"] != 7.0 || vars["chunk"] != 1.0 || vars["perChunk"] != float64(LibraryPage) || vars["status"] != nil {
		t.Errorf("vars %v", vars)
	}
}

func TestDetailsOfAnUnknownID(t *testing.T) {
	a, _ := backend(t, map[string]string{"Details": `{"errors": [{"message": "Not Found.", "status": 404}], "data": {"Media": null}}`})
	if _, err := a.Details(context.Background(), 5); err == nil || err.Error() != "no anime or manga has media ID 5" {
		t.Errorf("got %v", err)
	}
}

func TestPlain(t *testing.T) {
	in := "Elf mage <i>Frieren</i> &amp; friends.<br><br>\n(Source: Crunchyroll)"
	if got := plain(in); got != "Elf mage Frieren & friends.\n(Source: Crunchyroll)" {
		t.Errorf("got %q", got)
	}
}

func TestClientRateLimit(t *testing.T) {
	var mu sync.Mutex
	replies := []func(w http.ResponseWriter){
		func(w http.ResponseWriter) { // the window is used up: the next request waits for the reset
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1000060")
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
	if want := []time.Duration{60 * time.Second, 30 * time.Second}; !reflect.DeepEqual(slept, want) {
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
