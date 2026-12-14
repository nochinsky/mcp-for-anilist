package anilist

import (
	"cmp"
	"context"
	"fmt"
	"strings"
)

// names are a character's or a staff member's names.
type names struct {
	Full, Native, UserPreferred string
	Alternative                 []string
}

// String is the name with its native and alternative forms: "Frieren (フリーレン; also ...)".
func (n names) String() string {
	s := cmp.Or(n.UserPreferred, n.Full)
	var more []string
	if n.Native != "" && n.Native != s {
		more = append(more, n.Native)
	}
	var also []string
	for _, a := range n.Alternative {
		if a != "" && a != s {
			also = append(also, a)
		}
	}
	if len(also) > 0 {
		more = append(more, "also "+strings.Join(also, ", "))
	}
	if len(more) > 0 {
		s += " (" + strings.Join(more, "; ") + ")"
	}
	return s
}

// SearchPeople finds characters, staff or studios (kind CHARACTER, STAFF or STUDIO) by name,
// 10 a page; the most favourited without a search.
func (a *AniList) SearchPeople(ctx context.Context, kind, search string, page int) (string, error) {
	sort := "FAVOURITES_DESC"
	vars := map[string]any{"page": page}
	if search != "" {
		sort = "SEARCH_MATCH"
		vars["search"] = search
	}
	vars["sort"] = []string{sort}
	var field, sortType, fields, legend string
	switch kind {
	case "CHARACTER":
		field, sortType, legend = "characters", "CharacterSort", "character ID · name · known from"
		fields = personName + ` media(sort: POPULARITY_DESC, perPage: 2) { nodes { id title { userPreferred } } }`
	case "STAFF":
		field, sortType, legend = "staff", "StaffSort", "staff ID · name · occupations"
		fields = personName + ` primaryOccupations`
	default:
		field, sortType, legend = "studios", "StudioSort", "studio ID · name"
		fields = `id name isAnimationStudio`
	}
	var data struct {
		Page struct {
			PageInfo                   struct{ HasNextPage bool }
			Characters, Staff, Studios []struct {
				Person
				Favourites         int
				PrimaryOccupations []string
				IsAnimationStudio  bool
				Media              struct{ Nodes []Media }
			}
		}
	}
	err := a.client.Do(ctx, fmt.Sprintf(`query People($page: Int, $search: String, $sort: [%s]) { `+
		`Page(page: $page, perPage: 10) { pageInfo { hasNextPage } %s(search: $search, sort: $sort) { `+
		`%s favourites isFavourite } } }`, sortType, field, fields), vars, &data)
	if err != nil {
		return "", err
	}
	found := append(append(data.Page.Characters, data.Page.Staff...), data.Page.Studios...)
	if len(found) == 0 {
		return "Nothing found.", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Page %d (%s · favourites):\n", page, legend)
	for _, p := range found {
		b.WriteString(p.Person.String())
		var from []string
		for _, m := range p.Media.Nodes {
			from = append(from, title(&m))
		}
		switch {
		case len(from) > 0:
			b.WriteString(" · " + strings.Join(from, ", "))
		case len(p.PrimaryOccupations) > 0:
			b.WriteString(" · " + strings.Join(p.PrimaryOccupations, ", "))
		case kind == "STUDIO" && p.IsAnimationStudio:
			b.WriteString(" · animation studio")
		}
		fmt.Fprintf(&b, " · %d favourites%s\n", p.Favourites, favourite(p.IsFavourite))
	}
	if data.Page.PageInfo.HasNextPage {
		fmt.Fprintf(&b, "More on page %d.", page+1)
	}
	return strings.TrimSpace(b.String()), nil
}

// Character is a character: names, description, appearances and voice actors.
func (a *AniList) Character(ctx context.Context, id int) (string, error) {
	var data struct {
		Character struct {
			ID                   int
			Name                 names
			Gender, Age, SiteURL string
			Description          string
			DateOfBirth          Date
			Favourites           int
			IsFavourite          bool
			Media                struct {
				Edges []struct {
					CharacterRole string
					VoiceActors   []Person
					Node          Media
				}
			}
		}
	}
	err := a.client.Do(ctx, `query Character($id: Int) { Character(id: $id) { id name { full native alternative userPreferred } `+
		`gender age dateOfBirth { year month day } favourites isFavourite siteUrl description(asHtml: false) `+
		`media(sort: POPULARITY_DESC, perPage: 12) { edges { characterRole voiceActors(language: JAPANESE) { `+personName+` } `+
		`node { `+mediaFields+` `+listState+` } } } } }`, map[string]any{"id": id}, &data)
	if NotFound(err) {
		return "", fmt.Errorf("no character has ID %d", id)
	}
	if err != nil {
		return "", err
	}
	c := data.Character
	format := a.format(ctx)
	var b strings.Builder
	b.WriteString(c.Name.String() + "\n")
	facts := []string{fmt.Sprintf("character ID %d", c.ID)}
	for _, f := range []string{c.Gender, prefixed("age ", c.Age), prefixed("born ", birthday(c.DateOfBirth))} {
		if f != "" {
			facts = append(facts, f)
		}
	}
	facts = append(facts, fmt.Sprintf("%d favourites", c.Favourites))
	b.WriteString(strings.Join(facts, " · ") + favourite(c.IsFavourite) + "\n" + c.SiteURL + "\n")
	if text := plain(c.Description); text != "" {
		b.WriteString("\n" + cut(text, 1500) + "\n")
	}
	if edges := c.Media.Edges; len(edges) > 0 {
		b.WriteString("\nAppears in (role · media · Japanese voice):\n")
		for _, e := range edges {
			fmt.Fprintf(&b, "%s %s", e.CharacterRole, mediaLine(&e.Node))
			if len(e.VoiceActors) > 0 {
				fmt.Fprintf(&b, " · voiced by %s", e.VoiceActors[0])
			}
			b.WriteString(onList(&e.Node, format) + "\n")
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// Staff is a voice actor, director, author or other creator: their roles and characters.
func (a *AniList) Staff(ctx context.Context, id int) (string, error) {
	var data struct {
		Staff struct {
			ID                       int
			Name                     names
			LanguageV2, Gender       string
			SiteURL, Description     string
			PrimaryOccupations       []string
			Age, Favourites          int
			DateOfBirth, DateOfDeath Date
			YearsActive              []int
			IsFavourite              bool
			CharacterMedia           struct {
				Edges []struct {
					CharacterRole string
					Characters    []Person
					Node          Media
				}
			}
			StaffMedia struct {
				Edges []struct {
					StaffRole string
					Node      Media
				}
			}
		}
	}
	err := a.client.Do(ctx, `query Staff($id: Int) { Staff(id: $id) { id name { full native alternative userPreferred } `+
		`languageV2 primaryOccupations gender age dateOfBirth { year month day } dateOfDeath { year month day } yearsActive `+
		`favourites isFavourite siteUrl description(asHtml: false) `+
		`characterMedia(sort: POPULARITY_DESC, perPage: 12) { edges { characterRole characters { `+personName+` } `+
		`node { `+mediaFields+` `+listState+` } } } `+
		`staffMedia(sort: POPULARITY_DESC, perPage: 12) { edges { staffRole node { `+mediaFields+` `+listState+` } } } } }`,
		map[string]any{"id": id}, &data)
	if NotFound(err) {
		return "", fmt.Errorf("no staff member has ID %d", id)
	}
	if err != nil {
		return "", err
	}
	s := data.Staff
	format := a.format(ctx)
	var b strings.Builder
	b.WriteString(s.Name.String() + "\n")
	facts := []string{fmt.Sprintf("staff ID %d", s.ID)}
	if len(s.PrimaryOccupations) > 0 {
		facts = append(facts, strings.Join(s.PrimaryOccupations, ", "))
	}
	for _, f := range []string{s.LanguageV2, s.Gender, prefixed("born ", birthday(s.DateOfBirth)),
		prefixed("died ", birthday(s.DateOfDeath))} {
		if f != "" {
			facts = append(facts, f)
		}
	}
	if s.Age > 0 {
		facts = append(facts, fmt.Sprintf("age %d", s.Age))
	}
	if len(s.YearsActive) > 0 {
		facts = append(facts, fmt.Sprintf("active since %d", s.YearsActive[0]))
	}
	facts = append(facts, fmt.Sprintf("%d favourites", s.Favourites))
	b.WriteString(strings.Join(facts, " · ") + favourite(s.IsFavourite) + "\n" + s.SiteURL + "\n")
	if text := plain(s.Description); text != "" {
		b.WriteString("\n" + cut(text, 1500) + "\n")
	}
	if edges := s.CharacterMedia.Edges; len(edges) > 0 {
		b.WriteString("\nVoiced (character · role · media):\n")
		for _, e := range edges {
			var chars []string
			for _, c := range e.Characters {
				chars = append(chars, c.String())
			}
			fmt.Fprintf(&b, "%s · %s in %s%s\n", strings.Join(chars, ", "), e.CharacterRole, mediaLine(&e.Node), onList(&e.Node, format))
		}
	}
	if edges := s.StaffMedia.Edges; len(edges) > 0 {
		b.WriteString("\nWorked on (role · media):\n")
		for _, e := range edges {
			fmt.Fprintf(&b, "%s: %s%s\n", e.StaffRole, mediaLine(&e.Node), onList(&e.Node, format))
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// Studio is a studio and its most popular productions.
func (a *AniList) Studio(ctx context.Context, id int) (string, error) {
	var data struct {
		Studio struct {
			ID, Favourites                 int
			Name, SiteURL                  string
			IsAnimationStudio, IsFavourite bool
			Media                          connection[Media]
		}
	}
	err := a.client.Do(ctx, `query Studio($id: Int) { Studio(id: $id) { id name isAnimationStudio favourites isFavourite siteUrl `+
		`media(isMain: true, sort: POPULARITY_DESC, perPage: 20) { pageInfo { total } nodes { `+mediaFields+` `+listState+` } } } }`,
		map[string]any{"id": id}, &data)
	if NotFound(err) {
		return "", fmt.Errorf("no studio has ID %d", id)
	}
	if err != nil {
		return "", err
	}
	s := data.Studio
	format := a.format(ctx)
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nstudio ID %d", s.Name, s.ID)
	if s.IsAnimationStudio {
		b.WriteString(" · animation studio")
	}
	fmt.Fprintf(&b, " · %d favourites%s\n%s\n", s.Favourites, favourite(s.IsFavourite), s.SiteURL)
	if nodes := s.Media.Nodes; len(nodes) > 0 {
		fmt.Fprintf(&b, "\nMain productions, most popular first (%d of %d):\n", len(nodes), max(s.Media.PageInfo.Total, len(nodes)))
		for _, m := range nodes {
			b.WriteString(mediaLine(&m) + onList(&m, format) + "\n")
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// prefixed is prefix+s, or "" for an empty s.
func prefixed(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}
