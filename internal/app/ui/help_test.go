package ui

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// The main measure follows the kind unless the rollout names a goal this comparison can show;
// it never follows which measure moved.
func TestMainMeasureFollowsKindThenGoal(t *testing.T) {
	for _, c := range []struct{ kind, mode, goal, want string }{
		{"command", "with", "", rollup.MeasureLoops},
		{"skill", "with", "", rollup.MeasureLoops},
		{"instructions", "before", "", rollup.MeasureLoops},
		{"mcp", "with", "", rollup.MeasureFailed},
		{"plugin", "with", "", rollup.MeasureFailed},
		{"plugin", "with", "cost", rollup.MeasureCost},
		{"command", "with", "start", rollup.MeasureLoops}, // starting context has no with/without
		{"instructions", "before", "start", rollup.MeasureStart},
		{"skill", "with", GoalUnseen, rollup.MeasureLoops},
	} {
		if got := mainMeasure(c.kind, c.mode, c.goal); got != c.want {
			t.Errorf("%s, %s, goal %q: main = %s, want %s", c.kind, c.mode, c.goal, got, c.want)
		}
	}
}

// The panel lists the main measure first and labels it; with an unseen goal no measure is main.
// Starting context appears only before and after.
func TestHelpOrdersMeasuresAndHonoursUnseen(t *testing.T) {
	people := func(n int) []float64 { return make([]float64, n) }
	comps := map[string]domain.Comparison{}
	for _, m := range rollup.MeasureOrder {
		comps[m] = domain.Comparison{Measure: m, People: 6, Left: people(6), Right: people(6), LeftValue: 4, RightValue: 2,
			LeftSums: domain.SideSums{CostUSD: 1}, RightSums: domain.SideSums{CostUSD: 1}}
	}
	h := assembleHelp(Help{Mode: "with"}, comps, 5, "plugin", "", "acme-docs", "W10 to W17")
	if len(h.Measures) != 4 || h.Measures[0].Key != rollup.MeasureFailed || !h.Measures[0].Main {
		t.Fatalf("with/without on a plugin: %+v, want four measures, failed calls first and main", h.Measures)
	}
	for _, m := range h.Measures[1:] {
		if m.Main || m.Key == rollup.MeasureStart {
			t.Errorf("other view %s: main %v; starting context must not appear with/without", m.Key, m.Main)
		}
	}
	if string(h.Headline) != string(h.Measures[0].Headline) {
		t.Error("the panel's headline is not the main measure's")
	}
	u := assembleHelp(Help{Mode: "before"}, comps, 5, "instructions", GoalUnseen, "acme-standards.md", "")
	if !u.Unseen || len(u.Measures) != 5 {
		t.Fatalf("unseen before/after: unseen %v, %d measures; want unseen and five", u.Unseen, len(u.Measures))
	}
	for _, m := range u.Measures {
		if m.Main {
			t.Errorf("unseen goal: %s is main", m.Key)
		}
	}
}

// Too few people for one measure empties that measure, not the panel.
func TestHelpMeasureBelowTheFloorIsEmpty(t *testing.T) {
	m := helpMeasure(domain.Comparison{Measure: rollup.MeasureLoops, People: 3}, 5, "with", "deploy-check", "W10 to W17")
	if m.Empty == "" || m.Headline != "" {
		t.Errorf("three people: %+v, want an empty measure with no numbers", m)
	}
}
