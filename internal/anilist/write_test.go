package anilist

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSaveSendsOnlyTheGivenFields(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT", "progress": 11, "score": 9, "notes": "old notes"}}`),
		"Save":    `{"SaveMediaListEntry": {"id": 99, "userId": 7, "status": "COMPLETED", "progress": 28, "score": 9.5, "notes": "new"}}`,
	})
	status, progress, score, notes := "COMPLETED", 28, 9.5, "new"
	out, err := a.Save(context.Background(), 154587, Changes{Status: &status, Progress: &progress, Score: &score, Notes: &notes,
		Completed: &Date{2026, 12, 14}})
	want(t, out, err, "Saved Sousou no Frieren (154587).\n"+
		"before: CURRENT · ep 11/28 · 9/10 · notes: \"old notes\"\n"+
		"after:  COMPLETED · ep 28/28 · 9.5/10 · notes: \"new\"\n"+
		"previous notes: \"old notes\"")
	save := f.last()
	wantVars(t, save, map[string]any{"completedAt": map[string]any{"day": 14, "month": 12, "year": 2026}, "id": 99,
		"notes": "new", "progress": 28, "score": 9.5, "status": "COMPLETED"})
	params := strings.SplitN(save.Query, "{", 2)[0]
	for _, absent := range []string{"repeat", "private", "startedAt", "progressVolumes", "priority", "hidden", "customLists", "advancedScores"} {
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
		"Entries": entries(`{` + frieren + `, "mediaListEntry": null}`),
		"Save":    `{"SaveMediaListEntry": {"id": 5, "userId": 7, "status": "PLANNING"}}`,
	})
	_, err := a.Save(context.Background(), 154587, Changes{Repeat: new(int)})
	wantError(t, err, "give a status to add it")
	status := "PLANNING"
	out, err := a.Save(context.Background(), 154587, Changes{Status: &status})
	want(t, out, err, "Added Sousou no Frieren (154587) to the user's anime list: PLANNING")
	wantVars(t, f.last(), map[string]any{"mediaId": 154587, "status": "PLANNING"})
	if ops := f.ops(); !reflect.DeepEqual(ops, []string{"Entries", "Entries", "Save"}) {
		t.Errorf("requests %v (the user is read with the entry)", ops)
	}
}

func TestSaveRefusesWhatCantBeMeant(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT", "progress": 3}}`),
	})
	n := func(v int) *int { return &v }
	s := func(v float64) *float64 { return &v }
	yes := true
	for _, c := range []struct {
		changes Changes
		problem string
	}{
		{Changes{}, "nothing to change"},
		{Changes{Progress: n(29)}, "more than the 28 episodes"},
		{Changes{Progress: n(-1)}, "can't be negative"},
		{Changes{Priority: n(-1)}, "priority can't be negative"},
		{Changes{Volumes: n(2)}, "volumes are for manga"},
		{Changes{Score: s(8.55)}, "doesn't fit the user's score format POINT_10_DECIMAL"},
		{Changes{Score: s(11)}, "doesn't fit"},
		{Changes{Hidden: &yes}, "is in no custom list"},
		{Changes{CustomLists: &[]string{" "}}, "can't be empty"},
		{Changes{Advanced: map[string]float64{"Plot": 8}}, `no advanced scoring category "Plot": the user's are Story, Characters, Visuals`},
		{Changes{Advanced: map[string]float64{"story": 8.55}}, "Story: score 8.55 doesn't fit"},
	} {
		_, err := a.Save(context.Background(), 154587, c.changes)
		wantError(t, err, c.problem)
	}
	for _, op := range f.ops() {
		if op != "Entries" {
			t.Fatalf("a refused change sent %s", op)
		}
	}
}

func TestAdvancedScoresNeedTheirFormat(t *testing.T) {
	on := ListOptions{AdvancedScoring: []string{"Story"}, AdvancedScoringEnabled: true}
	_, err := advancedScores(map[string]float64{"Story": 4}, on, nil, "POINT_5")
	wantError(t, err, "work only with the 100 point and 10 point decimal score formats, and the user's is POINT_5")
	_, err = advancedScores(map[string]float64{"Story": 80}, ListOptions{AdvancedScoring: []string{"Story"}}, nil, "POINT_100")
	wantError(t, err, "advanced scoring is off")
	scores, err := advancedScores(map[string]float64{"story": 80}, on, nil, "POINT_100")
	if err != nil || !reflect.DeepEqual(scores, []float64{80}) {
		t.Errorf("got %v, %v", scores, err)
	}
}

func TestSaveChecksTheOwner(t *testing.T) {
	a, _ := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": {"id": 99, "userId": 8, "status": "CURRENT"}}`),
	})
	status := "DROPPED"
	_, err := a.Save(context.Background(), 154587, Changes{Status: &status})
	wantError(t, err, "another account")
	_, err = a.Save(context.Background(), 5, Changes{Status: &status})
	wantError(t, err, "no anime or manga has media ID 5")
}

func TestSaveListsAndAdvancedScores(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT",
			"customLists": [{"name": "Comfy", "enabled": true}, {"name": "Rewatch", "enabled": false}],
			"advancedScores": {"Story": 7, "Characters": 9, "Visuals": 0}}}`),
		"Lists": `{"UpdateUser": {"mediaListOptions": {"animeList": {"customLists": ["Comfy", "Rewatch", "Favourites 2026"]}}}}`,
		"Save": `{"SaveMediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT", "hiddenFromStatusLists": true,
			"customLists": [{"name": "Comfy", "enabled": true}, {"name": "Favourites 2026", "enabled": true}],
			"advancedScores": {"Story": 8, "Characters": 9, "Visuals": 0}}}`,
	})
	yes := true
	out, err := a.Save(context.Background(), 154587, Changes{CustomLists: &[]string{"comfy", "Favourites 2026", "COMFY"},
		Advanced: map[string]float64{"story": 8}, Hidden: &yes})
	want(t, out, err, "Created the custom anime list \"Favourites 2026\".\n"+
		"Saved Sousou no Frieren (154587).\n"+
		"before: CURRENT · ep 0/28 · in Comfy · advanced: Characters 9, Story 7\n"+
		"after:  CURRENT · ep 0/28 · hidden from status lists · in Comfy, Favourites 2026 · advanced: Characters 9, Story 8")
	if ops := f.ops(); !reflect.DeepEqual(ops, []string{"Entries", "Lists", "Save"}) {
		t.Errorf("requests %v", ops)
	}
	// The list options are sent as they are, with the new list added, so that nothing else changes.
	lists := f.call("Lists")
	if !strings.Contains(lists.Query, "UpdateUser(animeListOptions: $options)") {
		t.Errorf("query %s", lists.Query)
	}
	wantVars(t, lists, map[string]any{"options": map[string]any{
		"advancedScoring": []string{"Story", "Characters", "Visuals"}, "advancedScoringEnabled": true,
		"customLists": []string{"Comfy", "Rewatch", "Favourites 2026"}, "splitCompletedSectionByFormat": false}})
	// Advanced scores go in the categories' order, the ones not given as they were.
	wantVars(t, f.call("Save"), map[string]any{"advancedScores": []float64{8, 9, 0}, "customLists": []string{"Comfy", "Favourites 2026"},
		"hiddenFromStatusLists": true, "id": 99})
}

func TestSaveMany(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{`+frieren+`, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT"}}`,
			`{`+bebop+`, "mediaListEntry": {"id": 98, "userId": 7, "status": "PLANNING"}}`),
		"SaveMany": `{"UpdateMediaListEntries": [{"id": 98, "userId": 7, "mediaId": 1, "status": "DROPPED"},
			{"id": 99, "userId": 7, "mediaId": 154587, "status": "DROPPED"}]}`,
	})
	ctx := context.Background()
	dropped := "DROPPED"
	out, err := a.SaveMany(ctx, []int{154587, 1}, Changes{Status: &dropped})
	want(t, out, err, "Saved 2 entries.\n"+
		"154587 Sousou no Frieren · TV 2023\n  before: CURRENT · ep 0/28\n  after:  DROPPED · ep 0/28\n"+
		"1 Cowboy Bebop · TV 1998\n  before: PLANNING\n  after:  DROPPED · ep 0/26")
	wantVars(t, f.last(), map[string]any{"ids": []int{99, 98}, "status": "DROPPED"})

	_, err = a.SaveMany(ctx, []int{154587, 1}, Changes{Progress: new(int)})
	wantError(t, err, "with media_ids, only status, score")

	f.answers["Entries"] = entries(`{`+frieren+`, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT"}}`,
		`{`+bebop+`, "mediaListEntry": null}`)
	_, err = a.SaveMany(ctx, []int{154587, 1}, Changes{Status: &dropped})
	wantError(t, err, "not on the user's list, so nothing was changed: Cowboy Bebop (1)")
	if f.last().Op != "Entries" {
		t.Error("a refused change was sent")
	}
}

func TestRemove(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "DROPPED", "progress": 4, "notes": "slow start"}}`),
		"Remove":  `{"DeleteMediaListEntry": {"deleted": true}}`,
	})
	ctx := context.Background()
	out, err := a.Remove(ctx, []int{154587})
	want(t, out, err, "Removed from the user's list: Sousou no Frieren (154587), which was: DROPPED · ep 4/28 · notes: \"slow start\"")
	wantVars(t, f.last(), map[string]any{"id": 99})

	f.answers["Entries"] = entries(`{`+frieren+`, "mediaListEntry": {"id": 99, "userId": 7, "status": "DROPPED"}}`,
		`{`+bebop+`, "mediaListEntry": {"id": 98, "userId": 7, "status": "PLANNING"}}`)
	f.queue["Remove"] = []string{`{"DeleteMediaListEntry": {"deleted": true}}`, `{"DeleteMediaListEntry": {"deleted": false}}`}
	_, err = a.Remove(ctx, []int{154587, 1})
	wantError(t, err, "did not confirm removing Cowboy Bebop (1): read the entry to see whether it is gone\n"+
		"Removed before that:\nSousou no Frieren (154587), which was: DROPPED · ep 0/28")

	f.answers["Entries"] = entries(`{` + frieren + `, "mediaListEntry": null}`)
	before := len(f.ops())
	_, err = a.Remove(ctx, []int{154587})
	wantError(t, err, "not on the user's list, so nothing was removed")
	if ops := f.ops(); len(ops) != before+1 {
		t.Errorf("deleted something that wasn't there: %v", ops[before:])
	}
}

// The most titles one call removes fit in AniList's limit of 30 requests a minute, where every
// deletion counts, so that the call finishes without waiting.
func TestRemoveFitsTheRateLimit(t *testing.T) {
	var ids []int
	var media []string
	for id := 1; id <= MaxRemove; id++ {
		ids = append(ids, id)
		media = append(media, fmt.Sprintf(`{"id": %d, "type": "ANIME", "title": {"userPreferred": "Title %[1]d"},
			"mediaListEntry": {"id": %d, "userId": 7, "status": "PLANNING"}}`, id, 100+id))
	}
	remaining := 30
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		data := `{"DeleteMediaListEntry": {"deleted": true}}`
		cost := 1
		if strings.Contains(string(body), "query Entries") {
			data, cost = entries(media...), 2 // the user and the titles
		}
		remaining -= cost
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
		w.Write([]byte(`{"data": ` + data + `}`))
	}))
	defer srv.Close()
	c := NewClient(func() (string, error) { return "t", nil }, "ua")
	c.URL = srv.URL
	c.sleep = func(context.Context, time.Duration) error { t.Error("waited for the rate limit"); return nil }
	out, err := New(c).Remove(context.Background(), ids)
	if err != nil || !strings.HasPrefix(out, fmt.Sprintf("Removed %d titles", MaxRemove)) {
		t.Errorf("got %q, %v", out, err)
	}
	if remaining < 5 {
		t.Errorf("only %d requests left for the calls around it", remaining)
	}
}

func TestRemoveList(t *testing.T) {
	a, f := backend(t, map[string]string{"RemoveList": `{"DeleteCustomList": {"deleted": true}}`})
	ctx := context.Background()
	out, err := a.RemoveList(ctx, "ANIME", "comfy")
	want(t, out, err, `Deleted the custom anime list "Comfy". The titles in it stay on the user's list.`)
	wantVars(t, f.last(), map[string]any{"list": "Comfy", "type": "ANIME"})
	_, err = a.RemoveList(ctx, "MANGA", "Comfy")
	wantError(t, err, `the user has no custom manga list named "Comfy" (they have: none)`)
	if ops := f.ops(); !reflect.DeepEqual(ops, []string{"Viewer", "RemoveList", "Viewer"}) {
		t.Errorf("requests %v: the lists are read afresh", ops)
	}
}

// AniList's list settings can be read out of date after a change, so creating a list and
// saving into it are checked in AniList's answers.
func TestSaveChecksTheLists(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": null}`),
		"Lists":   `{"UpdateUser": {"mediaListOptions": {"animeList": {"customLists": ["Comfy", "Rewatch"]}}}}`,
	})
	ctx := context.Background()
	planning, yes := "PLANNING", true
	_, err := a.Save(ctx, 154587, Changes{Status: &planning, CustomLists: &[]string{"New"}})
	wantError(t, err, `AniList did not create the custom list "New" (it has: Comfy, Rewatch); nothing was saved`)
	if f.last().Op != "Lists" {
		t.Errorf("saved after the list wasn't made: %v", f.ops())
	}

	// The lookup said Comfy exists, but AniList no longer has it: the entry came back hidden
	// in no list, so it is shown again.
	f.answers["Save"] = `{"SaveMediaListEntry": {"id": 5, "userId": 7, "status": "PLANNING", "hiddenFromStatusLists": true, "customLists": null}}`
	f.answers["Unhide"] = `{"SaveMediaListEntry": {"id": 5, "userId": 7, "status": "PLANNING", "hiddenFromStatusLists": false, "customLists": null}}`
	_, err = a.Save(ctx, 154587, Changes{Status: &planning, CustomLists: &[]string{"Comfy"}, Hidden: &yes})
	wantError(t, err, `AniList saved Sousou no Frieren (154587) as PLANNING, but not in the custom list "Comfy": `+
		"AniList's list settings can lag a minute behind a change, so try again shortly")
	wantVars(t, f.last(), map[string]any{"id": 5})
	if f.last().Op != "Unhide" {
		t.Errorf("requests %v", f.ops())
	}
}

// An entry the lookup thought was in a custom list, hidden on its own, comes back in none: it
// is shown again rather than left where AniList shows it nowhere.
func TestSaveNeverHidesInNoList(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": {"id": 5, "userId": 7, "status": "PLANNING",
			"customLists": [{"name": "Comfy", "enabled": true}]}}`),
		"Save":   `{"SaveMediaListEntry": {"id": 5, "userId": 7, "status": "PLANNING", "hiddenFromStatusLists": true}}`,
		"Unhide": `{"SaveMediaListEntry": {"id": 5, "userId": 7, "status": "PLANNING", "hiddenFromStatusLists": false}}`,
	})
	yes := true
	_, err := a.Save(context.Background(), 154587, Changes{Hidden: &yes})
	wantError(t, err, "AniList saved Sousou no Frieren (154587) as PLANNING: it is in no custom list, so it was not hidden")
	if ops := f.ops(); !reflect.DeepEqual(ops, []string{"Entries", "Save", "Unhide"}) {
		t.Errorf("requests %v", ops)
	}

	// Showing it again fails: the answer must not claim it was shown.
	f.answers["Unhide"] = `{"errors": [{"message": "Internal Server Error.", "status": 500}], "data": null}`
	_, err = a.Save(context.Background(), 154587, Changes{Hidden: &yes})
	if err == nil || !strings.Contains(err.Error(), "so it shows nowhere, and showing it again failed") ||
		strings.Contains(err.Error(), "was not hidden") {
		t.Errorf("error %v", err)
	}
}
