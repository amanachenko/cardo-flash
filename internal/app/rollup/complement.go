package rollup

import "sort"

// Group is one row a page may show beside a total: a team or an area, the area a team sits in
// (empty for an area, or for a team with none), and its active people. The group named "" holds
// the people with no team (or no area): it is never shown, but it is part of the total.
type Group struct {
	Name, Parent string
	People       int
}

// Shown applies the floor to one level of groups under a total and returns the names a page may
// show. A group below the floor is hidden. The total minus the groups shown is a figure too, so
// while it covers between 1 and floor-1 people the smallest shown group is hidden as well
// (complementary suppression). Example, floor 5: a fleet of 13 in teams of 6, 5 and 2. Hiding
// the 2 alone would leave fleet spend minus the two shown teams equal to those two people's
// spend, so the team of 5 is hidden too, and what is left covers 7.
func Shown(groups []Group, total, floor int) map[string]bool {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	shown := map[string]bool{}
	rest := total
	for _, g := range groups {
		if g.Name != "" && g.People >= floor && !shown[g.Name] {
			shown[g.Name] = true
			rest -= g.People
		}
	}
	// Smallest first; between two of a size the later name goes, so the same week always hides
	// the same groups.
	order := append([]Group(nil), groups...)
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].People != order[j].People {
			return order[i].People < order[j].People
		}
		return order[i].Name > order[j].Name
	})
	for _, g := range order {
		if rest <= 0 || rest >= floor {
			break
		}
		if shown[g.Name] {
			delete(shown, g.Name)
			rest += g.People
		}
	}
	return shown
}

// ShownNested is Shown for a page that shows areas and, under them, teams. Areas are decided
// against the total. Each shown area's teams are decided against that area, since the area
// minus its shown teams is a figure too. The teams outside every shown area are decided against
// what the shown areas leave of the total.
func ShownNested(areas, teams []Group, total, floor int) (areaShown, teamShown map[string]bool) {
	areaShown = Shown(areas, total, floor)
	teamShown = map[string]bool{}
	rest := total
	for _, a := range areas {
		if areaShown[a.Name] {
			rest -= a.People
		}
	}
	inside := map[string][]Group{}
	var outside []Group
	for _, t := range teams {
		if t.Parent != "" && areaShown[t.Parent] {
			inside[t.Parent] = append(inside[t.Parent], t)
		} else {
			outside = append(outside, t)
		}
	}
	for _, a := range areas {
		if !areaShown[a.Name] {
			continue
		}
		for n := range Shown(inside[a.Name], a.People, floor) {
			teamShown[n] = true
		}
	}
	for n := range Shown(outside, rest, floor) {
		teamShown[n] = true
	}
	return areaShown, teamShown
}
