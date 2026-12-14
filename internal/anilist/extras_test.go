package anilist

import (
	"context"
	"strings"
	"testing"
)

// isFavourite is read out of date after a change, and ToggleFavourite flips whatever is there,
// so whether something is a favourite comes from the favourites, and the toggle's answer is
// checked.
func TestFavourite(t *testing.T) {
	none := `{"pageInfo": {"hasNextPage": false}, "nodes": []}`
	five := `{"pageInfo": {"hasNextPage": false}, "nodes": [{"id": 5}]}`
	a, f := backend(t, map[string]string{
		// isFavourite says yes, out of date: it is ignored.
		"Favourite":  `{"Character": {"id": 5, "name": {"userPreferred": "Frieren"}, "isFavourite": true}}`,
		"Favourites": `{"Viewer": {"favourites": {"characters": ` + none + `}}}`,
		"Toggle":     `{"ToggleFavourite": {"characters": ` + five + `}}`,
	})
	ctx := context.Background()
	out, err := a.Favourite(ctx, "CHARACTER", 5, false)
	want(t, out, err, "5 Frieren is not in the user's favourite characters.")
	if f.last().Op != "Favourites" {
		t.Error("toggled something already as wanted")
	}
	out, err = a.Favourite(ctx, "CHARACTER", 5, true)
	want(t, out, err, "Added 5 Frieren to the user's favourite characters.")
	if q := f.last().Query; !strings.Contains(q, "ToggleFavourite(characterId: $id) { characters(perPage: 50)") {
		t.Errorf("query %s", q)
	}

	f.answers["Toggle"] = `{"ToggleFavourite": {"characters": ` + none + `}}`
	_, err = a.Favourite(ctx, "CHARACTER", 5, true)
	wantError(t, err, "AniList's answer doesn't have 5 Frieren in the user's favourite characters after the change")

	f.answers["Favourite"] = `{"Media": {` + frieren + `, "isFavourite": false}}`
	f.answers["Favourites"] = `{"Viewer": {"favourites": {"anime": {"pageInfo": {"hasNextPage": false}, "nodes": [{"id": 154587}]}}}}`
	f.answers["Toggle"] = `{"ToggleFavourite": {"anime": ` + none + `}}`
	out, err = a.Favourite(ctx, "ANIME", 154587, false)
	want(t, out, err, "Took 154587 Sousou no Frieren · TV 2023 out of the user's favourite anime.")
	if q := f.last().Query; !strings.Contains(q, "ToggleFavourite(animeId: $id)") {
		t.Errorf("query %s", q)
	}
	_, err = a.Favourite(ctx, "MANGA", 154587, true)
	wantError(t, err, "154587 is anime, not manga: give type ANIME")
}

func TestFavouriteOrder(t *testing.T) {
	a, f := backend(t, map[string]string{"Order": `{"UpdateFavouriteOrder": {"anime": {"pageInfo": {"total": 3}}}}`})
	f.queue["Favourites"] = []string{
		`{"Viewer": {"favourites": {"anime": {"pageInfo": {"hasNextPage": true}, "nodes": [{` + bebop + `}, {` + frieren + `}]}}}}`,
		`{"Viewer": {"favourites": {"anime": {"pageInfo": {"hasNextPage": false}, "nodes": [{"id": 21, "title": {"userPreferred": "One Piece"}}]}}}}`,
	}
	out, err := a.FavouriteOrder(context.Background(), "ANIME", []int{21, 154587})
	want(t, out, err, "The user's favourite anime, in their new order:\n"+
		"1. 21 One Piece\n2. 154587 Sousou no Frieren · TV 2023\n3. 1 Cowboy Bebop · TV 1998")
	wantVars(t, f.last(), map[string]any{"ids": []int{21, 154587, 1}, "order": []int{1, 2, 3}})
	if q := f.last().Query; !strings.Contains(q, "UpdateFavouriteOrder(animeIds: $ids, animeOrder: $order)") {
		t.Errorf("query %s", q)
	}

	f.answers["Favourites"] = `{"Viewer": {"favourites": {"anime": {"pageInfo": {"hasNextPage": false}, "nodes": [{` + bebop + `}]}}}}`
	_, err = a.FavouriteOrder(context.Background(), "ANIME", []int{4})
	wantError(t, err, "4 is not one of the user's favourite anime")
}

func TestReviews(t *testing.T) {
	a, f := backend(t, map[string]string{
		"OwnReview":  `{"Media": {` + frieren + `}, "Page": {"reviews": []}}`,
		"SaveReview": `{"SaveReview": {"id": 4, "userId": 7, "summary": "Quiet and great", "score": 90, "siteUrl": "https://anilist.co/review/4"}}`,
	})
	ctx := context.Background()
	text := func(s string) *string { return &s }
	score := 90
	_, err := a.SaveReview(ctx, 154587, ReviewChanges{Summary: text("Quiet and great"), Score: &score})
	wantError(t, err, "a new one needs summary, body and score")
	out, err := a.SaveReview(ctx, 154587, ReviewChanges{Summary: text("Quiet and great"), Body: text("Long text."), Score: &score})
	want(t, out, err, "Posted the user's public review of 154587 Sousou no Frieren · TV 2023: 4 · 90/100: Quiet and great\n"+
		"https://anilist.co/review/4")
	wantVars(t, f.last(), map[string]any{"body": "Long text.", "mediaId": 154587, "score": 90, "summary": "Quiet and great"})

	f.answers["OwnReview"] = `{"Media": {` + frieren + `}, "Page": {"reviews": [{"id": 4, "userId": 7, "summary": "Quiet and great",
		"body": "Long text.", "score": 90}]}}`
	out, err = a.SaveReview(ctx, 154587, ReviewChanges{Body: text("New text.")})
	if err != nil || !strings.HasSuffix(out, "\n\nThe text it replaced:\nLong text.") {
		t.Errorf("%q %v", out, err)
	}
	// AniList wants every field on each save, so the ones not given are sent as they are.
	wantVars(t, f.last(), map[string]any{"body": "New text.", "id": 4, "mediaId": 154587, "private": false, "score": 90,
		"summary": "Quiet and great"})

	f.answers["Review"] = `{"Review": {"id": 4, "userId": 8, "user": {"name": "sam"}, "media": {` + frieren + `}}}`
	_, err = a.RemoveReview(ctx, 4)
	wantError(t, err, "review 4 is by sam, not the user")
	if f.last().Op != "Review" {
		t.Error("deleted someone else's review")
	}
	f.answers["Review"] = `{"Review": {"id": 4, "userId": 7, "summary": "Quiet and great", "score": 90, "body": "Long text.",
		"user": {"name": "kim"}, "media": {` + frieren + `}}}`
	f.answers["RemoveReview"] = `{"DeleteReview": {"deleted": true}}`
	out, err = a.RemoveReview(ctx, 4)
	want(t, out, err, "Deleted the user's review of 154587 Sousou no Frieren · TV 2023. It was: 4 · 90/100: Quiet and great\n\nLong text.")
}

func TestVotes(t *testing.T) {
	a, f := backend(t, map[string]string{
		"VoteReview":         `{"RateReview": {"id": 4, "rating": 121, "ratingAmount": 131, "media": {` + frieren + `}}}`,
		"VoteRecommendation": `{"SaveRecommendation": {"rating": 39, "media": {` + frieren + `}, "mediaRecommendation": {` + bebop + `}}}`,
	})
	ctx := context.Background()
	out, err := a.VoteReview(ctx, 4, "up")
	want(t, out, err, "Voted up on review 4 of 154587 Sousou no Frieren · TV 2023: now 121 of 131 found it helpful.")
	wantVars(t, f.last(), map[string]any{"id": 4, "rating": "UP_VOTE"})
	out, err = a.VoteRecommendation(ctx, 154587, 1, "none")
	want(t, out, err, "Took back the vote on recommending 1 Cowboy Bebop · TV 1998 to fans of 154587 Sousou no Frieren · TV 2023: now +39.")
	wantVars(t, f.last(), map[string]any{"media": 154587, "rating": "NO_RATING", "recommended": 1})
	_, err = a.VoteRecommendation(ctx, 1, 1, "up")
	wantError(t, err, "can't be recommended to fans of itself")
}
