package anilist

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func tool(a *AniList, name string) func(string) (string, error) {
	for _, t := range a.Tools() {
		if t.Name == name {
			return func(args string) (string, error) { return t.Run(context.Background(), json.RawMessage(args)) }
		}
	}
	panic(name)
}

// refuses checks that each of these arguments is refused, before anything is sent.
func refuses(t *testing.T, f *fakeAniList, run func(string) (string, error), cases map[string]string) {
	t.Helper()
	for args, problem := range cases {
		before := len(f.ops())
		if _, err := run(args); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("%s: %v, want %q", args, err, problem)
		}
		if ops := f.ops(); len(ops) != before {
			t.Errorf("%s sent %v", args, ops[before:])
		}
	}
}

func TestToolArguments(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entries": entries(`{` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT"}}`),
		"Save":    `{"SaveMediaListEntry": {"id": 99, "userId": 7, "status": "PAUSED"}}`,
	})
	save := tool(a, "anilist_save")
	refuses(t, f, save, map[string]string{
		`{"media_id": 1, "progres": 3}`:                  `unknown field "progres"`,
		`{"status": "PAUSED"}`:                           "media_id is required",
		`{"media_id": 1, "media_ids": [2]}`:              "give media_id or media_ids, not both",
		`{"media_ids": [2, 2], "status": "PAUSED"}`:      "each given once",
		`{"media_ids": [], "status": "PAUSED"}`:          "media_ids takes 1 to 50 IDs",
		`{"media_id": 1, "status": "WATCHING"}`:          "status must be one of CURRENT, REPEATING",
		`{"media_id": 1, "started": "yesterday"}`:        "started must be YYYY-MM-DD",
		`{"media_id": 1, "progress": "3"}`:               "invalid arguments",
		`{"media_id": 1, "completed": "2024-13"}`:        "completed must be",
		`{"media_id": 1, "custom_lists": "Comfy"}`:       "invalid arguments",
		`{"media_id": 1, "advanced_scores": {"a": "b"}}`: "invalid arguments",
	})
	_, err := save(`{"media_id": 154587, "status": "paused", "started": "2024-03", "completed": ""}`)
	if err != nil {
		t.Fatal(err)
	}
	wantVars(t, f.last(), map[string]any{"completedAt": map[string]any{"day": nil, "month": nil, "year": nil}, "id": 99,
		"startedAt": map[string]any{"day": nil, "month": 3, "year": 2024}, "status": "PAUSED"})

	refuses(t, f, tool(a, "anilist_details"), map[string]string{
		`{}`:                             "give one of character_id, media_id, review_id, staff_id, studio_id",
		`{"media_id": 1, "staff_id": 2}`: "give only one of character_id, media_id, review_id, staff_id, studio_id, not media_id and staff_id",
	})
	refuses(t, f, tool(a, "anilist_remove"), map[string]string{
		`{}`:                                     "give one of custom_list, media_id, media_ids, review_id",
		`{"media_id": 1, "review_id": 2}`:        "give only one of",
		`{"custom_list": "Comfy"}`:               "custom_list needs type",
		`{"review_id": 2, "type": "ANIME"}`:      "type goes with custom_list",
		`{"custom_list": "Comfy", "type": "TV"}`: "type must be one of ANIME, MANGA",

		`{"media_ids": [1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21]}`: "media_ids takes 1 to 20 IDs",
	})
	refuses(t, f, tool(a, "anilist_favourite"), map[string]string{
		`{"id": 5, "favourite": true}`:                                    "type is required",
		`{"type": "CHARACTER", "id": 5}`:                                  "give id and favourite",
		`{"type": "CHARACTER", "id": 5, "favourite": true, "order": [5]}`: "give either id and favourite, or order",
		`{"type": "USER", "id": 5, "favourite": true}`:                    "type must be one of ANIME, MANGA, CHARACTER, STAFF, STUDIO",
	})
	refuses(t, f, tool(a, "anilist_vote"), map[string]string{
		`{"vote": "yes", "review_id": 1}`: "vote must be one of up, down, none",
		`{"vote": "up"}`:                  "give either review_id, or media_id and recommended_id",
		`{"vote": "up", "media_id": 1}`:   "give either review_id",
		`{"vote": "up", "review_id": 1, "media_id": 2, "recommended_id": 3}`: "give either review_id",
	})
	refuses(t, f, tool(a, "anilist_review"), map[string]string{
		`{"summary": "x"}`:              "media_id is required",
		`{"media_id": 1}`:               "nothing to change",
		`{"media_id": 1, "score": 101}`: "a review's score is 0-100",
	})
	refuses(t, f, tool(a, "anilist_schedule"), map[string]string{`{"days": 8}`: "days is 1-7"})
	refuses(t, f, tool(a, "anilist_library"), map[string]string{`{}`: "type is required"})
}

func TestSearchArguments(t *testing.T) {
	a, f := backend(t, map[string]string{"Search": `{"Page": {"pageInfo": {"hasNextPage": false}, "media": []}}`})
	search := tool(a, "anilist_search")
	refuses(t, f, search, map[string]string{
		`{"type": "anime", "sort": "match"}`:            "needs a query",
		`{"type": "staff", "query": "x", "year": 2020}`: "genre, year, season, format, not_on_list and sort are for anime and manga, not STAFF",
		`{"query": "x"}`:                                      "type is required",
		`{"type": "anime", "season": "winter"}`:               "season needs year too",
		`{"type": "manga", "season": "FALL", "year": 2025}`:   "season is for anime",
		`{"type": "anime", "season": "AUTUMN", "year": 2025}`: "season",
	})
	out, err := search(`{"type": "anime", "genre": "Drama", "year": 2023, "not_on_list": true}`)
	want(t, out, err, "Nothing found.")
	wantVars(t, f.last(), map[string]any{"genre": "Drama", "onList": false, "page": 1, "sort": []string{"POPULARITY_DESC"},
		"type": "ANIME", "year": "2023%"})
	if _, err := search(`{"type": "anime", "season": "winter", "year": 2027}`); err != nil {
		t.Fatal(err)
	}
	wantVars(t, f.last(), map[string]any{"page": 1, "sort": []string{"POPULARITY_DESC"}, "type": "ANIME",
		"season": "WINTER", "seasonYear": 2027})
	if _, err := search(`{"type": "anime", "query": "frieren"}`); err != nil {
		t.Fatal(err)
	}
	if got := f.last().Vars["sort"]; len(got.([]any)) != 1 || got.([]any)[0] != "SEARCH_MATCH" {
		t.Errorf("a query sorts by match: %v", got)
	}
}

func TestAnnotations(t *testing.T) {
	readOnly := map[string]bool{"anilist_profile": true, "anilist_library": true, "anilist_search": true,
		"anilist_details": true, "anilist_schedule": true}
	tools := New(nil).Tools()
	if len(tools) != 10 {
		t.Errorf("%d tools", len(tools))
	}
	for _, tool := range tools {
		a := tool.Annotations
		if a.ReadOnly != readOnly[tool.Name] || a.Destructive == a.ReadOnly || !a.OpenWorld {
			t.Errorf("%s: %+v", tool.Name, a)
		}
		var schema struct {
			Type                 string
			Properties           map[string]any
			AdditionalProperties *bool
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil || schema.Type != "object" ||
			schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Errorf("%s: schema %s %v", tool.Name, tool.InputSchema, err)
		}
	}
}
