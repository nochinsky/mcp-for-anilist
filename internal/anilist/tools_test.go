package anilist

import (
	"context"
	"encoding/json"
	"reflect"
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

func TestToolArguments(t *testing.T) {
	a, f := backend(t, map[string]string{
		"Entry": `{"Media": {` + frieren + `, "mediaListEntry": {"id": 99, "userId": 7, "status": "CURRENT"}}}`,
		"Save":  `{"SaveMediaListEntry": {"id": 99, "userId": 7, "status": "PAUSED"}}`,
	})
	save := tool(a, "anilist_save")
	for args, problem := range map[string]string{
		`{"media_id": 1, "progres": 3}`:           `unknown field "progres"`,
		`{"status": "PAUSED"}`:                    "media_id is required",
		`{"media_id": 1, "status": "WATCHING"}`:   "status must be one of CURRENT, PLANNING",
		`{"media_id": 1, "started": "yesterday"}`: "started must be YYYY-MM-DD",
		`{"media_id": 1, "progress": "3"}`:        "invalid arguments",
		`{"media_id": 1, "completed": "2024-13"}`: "completed must be",
	} {
		if _, err := save(args); err == nil || !strings.Contains(err.Error(), problem) {
			t.Errorf("%s: %v, want %q", args, err, problem)
		}
	}
	if _, err := save(`{"media_id": 154587, "status": "paused", "started": "2024-03", "completed": ""}`); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"mediaId": 154587.0, "status": "PAUSED",
		"startedAt":   map[string]any{"year": 2024.0, "month": 3.0, "day": nil},
		"completedAt": map[string]any{"year": nil, "month": nil, "day": nil}}
	if got := f.last().Vars; !reflect.DeepEqual(got, want) {
		t.Errorf("vars %v", got)
	}
}

func TestSearchArguments(t *testing.T) {
	a, f := backend(t, map[string]string{"Search": `{"Page": {"pageInfo": {"hasNextPage": false}, "media": []}}`})
	search := tool(a, "anilist_search")
	if _, err := search(`{"type": "anime", "sort": "match"}`); err == nil || !strings.Contains(err.Error(), "needs a query") {
		t.Errorf("match without a query: %v", err)
	}
	out, err := search(`{"type": "anime", "genre": "Drama", "year": 2023, "not_on_list": true}`)
	if err != nil || out != "Nothing found." {
		t.Fatalf("%q %v", out, err)
	}
	want := map[string]any{"type": "ANIME", "page": 1.0, "sort": []any{"POPULARITY_DESC"}, "genre": "Drama", "year": "2023%", "onList": false}
	if got := f.last().Vars; !reflect.DeepEqual(got, want) {
		t.Errorf("vars %v", got)
	}
	if _, err := search(`{"type": "anime", "query": "frieren"}`); err != nil {
		t.Fatal(err)
	}
	if got := f.last().Vars["sort"]; !reflect.DeepEqual(got, []any{"SEARCH_MATCH"}) {
		t.Errorf("a query sorts by match: %v", got)
	}
}

func TestAnnotations(t *testing.T) {
	for _, tool := range New(nil).Tools() {
		writes := tool.Name == "anilist_save" || tool.Name == "anilist_remove"
		if tool.Annotations.ReadOnly == writes || tool.Annotations.Destructive != (tool.Name == "anilist_remove") {
			t.Errorf("%s: %+v", tool.Name, tool.Annotations)
		}
		var schema map[string]any
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil || schema["type"] != "object" {
			t.Errorf("%s: schema %v", tool.Name, err)
		}
	}
}
