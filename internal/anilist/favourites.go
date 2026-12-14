package anilist

import (
	"context"
	"fmt"
	"strings"
)

// What can be a favourite, and how AniList's API names it.
var favouriteKinds = map[string]struct {
	root, arg, field, plural, single string
}{
	"ANIME":     {"Media", "anime", "anime", "anime", "anime"},
	"MANGA":     {"Media", "manga", "manga", "manga", "manga"},
	"CHARACTER": {"Character", "character", "characters", "characters", "character"},
	"STAFF":     {"Staff", "staff", "staff", "staff", "staff member"},
	"STUDIO":    {"Studio", "studio", "studios", "studios", "studio"},
}

// favouriteFields select what a favourite is called.
func favouriteFields(kind string) string {
	switch kind {
	case "ANIME", "MANGA":
		return mediaFields
	case "STUDIO":
		return "id name"
	}
	return personName
}

// favouriteNode is a favourite: an anime or manga, or a person or studio. Media has the type
// and isFavourite fields for all of them.
type favouriteNode struct {
	Media
	Name Name
}

func (n *favouriteNode) String() string {
	if n.Name != "" {
		return fmt.Sprintf("%d %s", n.ID, n.Name)
	}
	return mediaLine(&n.Media)
}

// Favourite adds something to the user's favourites (on) or takes it out.
func (a *AniList) Favourite(ctx context.Context, kind string, id int, on bool) (string, error) {
	k := favouriteKinds[kind]
	var data map[string]*favouriteNode
	err := a.client.Do(ctx, fmt.Sprintf(`query Favourite($id: Int) { %s(id: $id) { %s } }`,
		k.root, favouriteFields(kind)), map[string]any{"id": id}, &data)
	if NotFound(err) {
		return "", fmt.Errorf("no %s has ID %d", k.single, id)
	}
	if err != nil {
		return "", err
	}
	x := data[k.root]
	if x == nil {
		return "", fmt.Errorf("no %s has ID %d", k.single, id)
	}
	if k.root == "Media" && x.Type != kind {
		return "", fmt.Errorf("%d is %s, not %s: give type %s", id, strings.ToLower(x.Type), k.single, x.Type)
	}
	name, list := x.String(), "the user's favourite "+k.plural
	// isFavourite is read out of date for a while after a change, and ToggleFavourite flips
	// whatever is there, so the state comes from the favourites themselves.
	current, err := a.favourites(ctx, kind)
	if err != nil {
		return "", err
	}
	if has(current, id) == on {
		if on {
			return fmt.Sprintf("%s is already in %s.", name, list), nil
		}
		return fmt.Sprintf("%s is not in %s.", name, list), nil
	}
	var toggled struct{ ToggleFavourite map[string]favouritePage }
	if err := a.client.Do(ctx, fmt.Sprintf(`mutation Toggle($id: Int) { ToggleFavourite(%sId: $id) { `+
		`%s(perPage: 50) { pageInfo { hasNextPage } nodes { id } } } }`, k.arg, k.field), map[string]any{"id": id}, &toggled); err != nil {
		return "", err
	}
	// The answer is the favourites after the change: check it. A new favourite comes last, so
	// past the first 50 it can't be seen there.
	after := toggled.ToggleFavourite[k.field]
	switch in := has(after.Nodes, id); {
	case on && !in && !after.PageInfo.HasNextPage:
		return "", fmt.Errorf("AniList's answer doesn't have %s in %s after the change: read the profile to check", name, list)
	case !on && in:
		return "", fmt.Errorf("AniList's answer still has %s in %s after the change: read the profile to check", name, list)
	}
	if on {
		return fmt.Sprintf("Added %s to %s.", name, list), nil
	}
	return fmt.Sprintf("Took %s out of %s.", name, list), nil
}

// maxFavouritePages bounds reading a kind of favourites, 25 a page.
const maxFavouritePages = 20

type favouritePage struct {
	PageInfo struct{ HasNextPage bool }
	Nodes    []favouriteNode
}

// favourites are the user's favourites of a kind, in their order.
func (a *AniList) favourites(ctx context.Context, kind string) ([]favouriteNode, error) {
	k := favouriteKinds[kind]
	var current []favouriteNode
	for page := 1; ; page++ {
		var data struct {
			Viewer struct{ Favourites map[string]favouritePage }
		}
		err := a.client.Do(ctx, fmt.Sprintf(`query Favourites($page: Int) { Viewer { favourites { `+
			`%s(page: $page, perPage: 25) { pageInfo { hasNextPage } nodes { %s } } } } }`, k.field, favouriteFields(kind)),
			map[string]any{"page": page}, &data)
		if err != nil {
			return nil, err
		}
		c := data.Viewer.Favourites[k.field]
		current = append(current, c.Nodes...)
		if !c.PageInfo.HasNextPage {
			return current, nil
		}
		if page == maxFavouritePages {
			return nil, fmt.Errorf("the user has more than %d favourite %s: too many to handle here", len(current), k.plural)
		}
	}
}

func has(nodes []favouriteNode, id int) bool {
	for _, n := range nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

// FavouriteOrder puts the user's favourites of a kind in a new order: ids first, as given, and
// the rest after them as they were.
func (a *AniList) FavouriteOrder(ctx context.Context, kind string, ids []int) (string, error) {
	k := favouriteKinds[kind]
	current, err := a.favourites(ctx, kind)
	if err != nil {
		return "", err
	}
	index := map[int]int{}
	for i, n := range current {
		index[n.ID] = i
	}
	var order []favouriteNode
	used := map[int]bool{}
	for _, id := range ids {
		i, ok := index[id]
		if !ok {
			return "", fmt.Errorf("%d is not one of the user's favourite %s", id, k.plural)
		}
		if used[id] {
			return "", fmt.Errorf("%d is in order twice", id)
		}
		used[id] = true
		order = append(order, current[i])
	}
	for _, n := range current {
		if !used[n.ID] {
			order = append(order, n)
		}
	}
	all := make([]int, len(order))
	positions := make([]int, len(order))
	for i, n := range order {
		all[i], positions[i] = n.ID, i+1
	}
	var saved any
	if err := a.client.Do(ctx, fmt.Sprintf(`mutation Order($ids: [Int], $order: [Int]) { `+
		`UpdateFavouriteOrder(%sIds: $ids, %sOrder: $order) { %s(perPage: 1) { pageInfo { total } } } }`, k.arg, k.arg, k.field),
		map[string]any{"ids": all, "order": positions}, &saved); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The user's favourite %s, in their new order:", k.plural)
	for i, n := range order {
		fmt.Fprintf(&b, "\n%d. %s", i+1, n.String())
	}
	return b.String(), nil
}
