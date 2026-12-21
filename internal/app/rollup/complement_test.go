package rollup

import (
	"reflect"
	"sort"
	"testing"
)

func names(m map[string]bool) []string {
	out := []string{}
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// What a reader can work out by subtracting the shown groups from the total never covers one to
// four people.
func TestShownLeavesNoSmallRemainder(t *testing.T) {
	for name, c := range map[string]struct {
		groups []Group
		total  int
		want   []string
	}{
		"nothing hidden":             {[]Group{{Name: "a", People: 6}, {Name: "b", People: 5}}, 11, []string{"a", "b"}},
		"a small team takes another": {[]Group{{Name: "a", People: 6}, {Name: "b", People: 5}, {Name: "c", People: 2}}, 13, []string{"a"}},
		"hidden together reach five": {[]Group{{Name: "a", People: 6}, {Name: "b", People: 3}, {Name: "c", People: 2}}, 11, []string{"a"}},
		"people with no team count":  {[]Group{{Name: "a", People: 6}, {Name: "b", People: 7}, {Name: "", People: 1}}, 14, []string{"b"}},
		"no team people, five":       {[]Group{{Name: "a", People: 6}, {Name: "", People: 5}}, 11, []string{"a"}},
		"everything hidden":          {[]Group{{Name: "a", People: 6}, {Name: "", People: 2}}, 8, []string{}},
	} {
		got := names(Shown(c.groups, c.total, 5))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: shown = %v, want %v", name, got, c.want)
		}
		rest := c.total
		for _, g := range c.groups {
			if Shown(c.groups, c.total, 5)[g.Name] {
				rest -= g.People
			}
		}
		if rest > 0 && rest < 5 {
			t.Errorf("%s: the total minus the shown groups covers %d people", name, rest)
		}
	}
}

// An area minus its shown teams is a figure too, and so is the total minus the shown areas and
// the teams shown outside them.
func TestShownNestedChecksEveryArea(t *testing.T) {
	areas := []Group{{Name: "core", People: 13}, {Name: "edge", People: 7}}
	teams := []Group{
		{Name: "api", Parent: "core", People: 6}, {Name: "web", Parent: "core", People: 5}, {Name: "ops", Parent: "core", People: 2},
		{Name: "mobile", Parent: "edge", People: 7},
	}
	areaOn, teamOn := ShownNested(areas, teams, 20, 5)
	if got := names(areaOn); !reflect.DeepEqual(got, []string{"core", "edge"}) {
		t.Errorf("areas shown = %v", got)
	}
	// core minus api and web would be ops' two people, so web goes too; mobile is all of edge.
	if got := names(teamOn); !reflect.DeepEqual(got, []string{"api", "mobile"}) {
		t.Errorf("teams shown = %v", got)
	}
}

// An area hidden to protect a small one keeps its teams hidden too: showing its one team would
// give the hidden area's figure back, and the small area's with it.
func TestShownNestedKeepsAHiddenAreaHidden(t *testing.T) {
	areas := []Group{{Name: "a", People: 10}, {Name: "b", People: 6}, {Name: "c", People: 2}}
	teams := []Group{{Name: "a1", Parent: "a", People: 10}, {Name: "b1", Parent: "b", People: 6}, {Name: "c1", Parent: "c", People: 2}}
	areaOn, teamOn := ShownNested(areas, teams, 18, 5)
	if got := names(areaOn); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("areas shown = %v, want only a: b goes with c", got)
	}
	if got := names(teamOn); !reflect.DeepEqual(got, []string{"a1"}) {
		t.Errorf("teams shown = %v, want only a1", got)
	}
}
