package anilist

import (
	"cmp"
	"context"
	"fmt"
	"strings"
)

// Review is a review of an anime or manga.
type Review struct {
	ID, UserID, MediaID, Score, Rating, RatingAmount int
	Summary, Body, UserRating, SiteURL               string
	Private                                          bool
	User                                             struct{ Name string }
	Media                                            *Media
}

const reviewFields = `id userId summary score rating ratingAmount userRating private user { name }`

// reviewLine is "4321 · 90/100 · 120 of 130 found it helpful · by kim: summary".
func reviewLine(r Review, author bool) string {
	parts := []string{fmt.Sprintf("%d · %d/100", r.ID, r.Score)}
	if r.RatingAmount > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d found it helpful", r.Rating, r.RatingAmount))
	}
	if r.Private {
		parts = append(parts, "private")
	}
	s := strings.Join(parts, " · ") + voted(r.UserRating)
	if author {
		s += " · by " + r.User.Name
	}
	return s + ": " + r.Summary
}

// ReviewText is one review, whole.
func (a *AniList) ReviewText(ctx context.Context, id int) (string, error) {
	r, err := a.review(ctx, id)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Review %s\nof %s\n%s\n\n%s", reviewLine(r, true), mediaLine(r.Media), r.SiteURL, plain(r.Body))
	return b.String(), nil
}

func (a *AniList) review(ctx context.Context, id int) (Review, error) {
	var data struct{ Review Review }
	err := a.client.Do(ctx, `query Review($id: Int) { Review(id: $id) { `+reviewFields+` body(asHtml: false) siteUrl `+
		`media { `+mediaFields+` } } }`, map[string]any{"id": id}, &data)
	if NotFound(err) || err == nil && data.Review.Media == nil {
		return Review{}, fmt.Errorf("no review has ID %d", id)
	}
	return data.Review, err
}

// ReviewChanges are the fields anilist_review sets; nil ones stay as they are.
type ReviewChanges struct {
	Summary, Body *string
	Score         *int
	Private       *bool
}

// SaveReview writes the user's review of a title, or changes it.
func (a *AniList) SaveReview(ctx context.Context, mediaID int, c ReviewChanges) (string, error) {
	if c.Summary == nil && c.Body == nil && c.Score == nil && c.Private == nil {
		return "", fmt.Errorf("nothing to change: give at least one field")
	}
	if c.Score != nil && (*c.Score < 0 || *c.Score > 100) {
		return "", fmt.Errorf("a review's score is 0-100")
	}
	v, err := a.Viewer(ctx)
	if err != nil {
		return "", err
	}
	var data struct {
		Media *Media
		Page  struct{ Reviews []Review }
	}
	err = a.client.Do(ctx, `query OwnReview($media: Int, $user: Int) { Media(id: $media) { `+mediaFields+` } `+
		`Page(perPage: 1) { reviews(mediaId: $media, userId: $user) { `+reviewFields+` body(asHtml: false) } } }`,
		map[string]any{"media": mediaID, "user": v.ID}, &data)
	if NotFound(err) || err == nil && data.Media == nil {
		return "", fmt.Errorf("no anime or manga has media ID %d: find it with anilist_search", mediaID)
	}
	if err != nil {
		return "", err
	}
	m := data.Media
	var before *Review
	if len(data.Page.Reviews) > 0 {
		before = &data.Page.Reviews[0]
	}
	if before == nil && (c.Summary == nil || c.Body == nil || c.Score == nil) {
		return "", fmt.Errorf("the user has no review of %s (%d) yet: a new one needs summary, body and score", title(m), m.ID)
	}
	if before != nil { // AniList wants every field on each save: the ones not given stay as they are
		c.Summary = cmp.Or(c.Summary, &before.Summary)
		c.Body = cmp.Or(c.Body, &before.Body)
		c.Score = cmp.Or(c.Score, &before.Score)
		c.Private = cmp.Or(c.Private, &before.Private)
	}
	var mu mutation
	if before != nil {
		mu.add("id", "Int", true, before.ID)
	}
	mu.add("mediaId", "Int", true, mediaID)
	mu.add("summary", "String", c.Summary != nil, deref(c.Summary))
	mu.add("body", "String", c.Body != nil, deref(c.Body))
	mu.add("score", "Int", c.Score != nil, deref(c.Score))
	mu.add("private", "Boolean", c.Private != nil, deref(c.Private))
	var saved struct{ SaveReview Review }
	if err := a.client.Do(ctx, mu.query("SaveReview", "SaveReview", reviewFields+" siteUrl"), mu.vars, &saved); err != nil {
		return "", err
	}
	r := saved.SaveReview
	public := "public"
	if r.Private {
		public = "private"
	}
	if before == nil {
		return fmt.Sprintf("Posted the user's %s review of %s: %s\n%s", public, mediaLine(m), reviewLine(r, false), r.SiteURL), nil
	}
	out := fmt.Sprintf("Saved the user's %s review of %s.\nbefore: %s\nafter:  %s\n%s", public, mediaLine(m),
		reviewLine(*before, false), reviewLine(r, false), r.SiteURL)
	if *c.Body != before.Body {
		out += "\n\nThe text it replaced:\n" + before.Body
	}
	return out, nil
}

// RemoveReview deletes one of the user's reviews.
func (a *AniList) RemoveReview(ctx context.Context, id int) (string, error) {
	v, err := a.Viewer(ctx)
	if err != nil {
		return "", err
	}
	r, err := a.review(ctx, id)
	if err != nil {
		return "", err
	}
	if r.UserID != v.ID {
		return "", fmt.Errorf("review %d is by %s, not the user", id, r.User.Name)
	}
	var data struct{ DeleteReview struct{ Deleted bool } }
	if err := a.client.Do(ctx, `mutation RemoveReview($id: Int) { DeleteReview(id: $id) { deleted } }`,
		map[string]any{"id": id}, &data); err != nil {
		return "", err
	}
	if !data.DeleteReview.Deleted {
		return "", fmt.Errorf("AniList did not confirm deleting review %d: read it to see whether it is gone", id)
	}
	return fmt.Sprintf("Deleted the user's review of %s. It was: %s\n\n%s", mediaLine(r.Media), reviewLine(r, false), r.Body), nil
}

// Votes are anilist_vote's votes, as AniList names them for reviews and recommendations.
var votes = map[string]struct{ review, recommendation string }{
	"up": {"UP_VOTE", "RATE_UP"}, "down": {"DOWN_VOTE", "RATE_DOWN"}, "none": {"NO_VOTE", "NO_RATING"},
}

// VoteReview votes on whether a review is helpful.
func (a *AniList) VoteReview(ctx context.Context, id int, vote string) (string, error) {
	var data struct{ RateReview Review }
	err := a.client.Do(ctx, `mutation VoteReview($id: Int, $rating: ReviewRating) { RateReview(reviewId: $id, rating: $rating) { `+
		reviewFields+` media { `+mediaFields+` } } }`, map[string]any{"id": id, "rating": votes[vote].review}, &data)
	if NotFound(err) {
		return "", fmt.Errorf("no review has ID %d", id)
	}
	if err != nil {
		return "", err
	}
	r := data.RateReview
	of := ""
	if r.Media != nil {
		of = " of " + mediaLine(r.Media)
	}
	return fmt.Sprintf("%s on review %d%s: now %d of %d found it helpful.", votedOn(vote), r.ID, of, r.Rating, r.RatingAmount), nil
}

// VoteRecommendation votes on recommending one title to fans of another. Voting up a pair
// nobody has recommended yet recommends it.
func (a *AniList) VoteRecommendation(ctx context.Context, mediaID, recommendedID int, vote string) (string, error) {
	if mediaID == recommendedID {
		return "", fmt.Errorf("a title can't be recommended to fans of itself")
	}
	var data struct {
		SaveRecommendation struct {
			Rating                     int
			Media, MediaRecommendation *Media
		}
	}
	err := a.client.Do(ctx, `mutation VoteRecommendation($media: Int, $recommended: Int, $rating: RecommendationRating) { `+
		`SaveRecommendation(mediaId: $media, mediaRecommendationId: $recommended, rating: $rating) { rating `+
		`media { `+mediaFields+` } mediaRecommendation { `+mediaFields+` } } }`,
		map[string]any{"media": mediaID, "recommended": recommendedID, "rating": votes[vote].recommendation}, &data)
	if err != nil {
		return "", err
	}
	r := data.SaveRecommendation
	if r.Media == nil || r.MediaRecommendation == nil {
		return fmt.Sprintf("%s on recommending %d to fans of %d.", votedOn(vote), recommendedID, mediaID), nil
	}
	return fmt.Sprintf("%s on recommending %s to fans of %s: now +%d.", votedOn(vote), mediaLine(r.MediaRecommendation),
		mediaLine(r.Media), r.Rating), nil
}

func votedOn(vote string) string {
	if vote == "none" {
		return "Took back the vote"
	}
	return "Voted " + vote
}
