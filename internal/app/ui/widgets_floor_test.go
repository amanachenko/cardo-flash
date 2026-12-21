package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/adoption"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// P0-2: a home-grown skill installed for five and loaded by three is kept named by the adoption
// floor (installed reaches it). None of the three Overview widgets may show it beside the 3.
func floorEnv() *widgetEnv {
	rep := &adoption.Report{
		Week: "2026-W17",
		Artifacts: []adoption.Artifact{
			{Name: "deploy-check", Kind: "skill", Scope: rollup.ScopeHome, Installed: 30, Loaded: 22},
			{Name: "notes-to-self", Kind: "skill", Scope: rollup.ScopeHome, Installed: 5, Loaded: 3},
			{Name: "review", Kind: "skill", Scope: rollup.ScopeOrg, Installed: 60, Loaded: 2},
		},
		Spread: []adoption.WeekAdopters{
			{Week: "2026-W16", ByName: map[string]int{"deploy-check": 4, "notes-to-self": 2}},
			{Week: "2026-W17", ByName: map[string]int{"deploy-check": 6, "notes-to-self": 1, "review": 1}},
		},
	}
	return &widgetEnv{
		ctx: context.Background(), week: "2026-W17", weeks: []domain.Week{"2026-W16", "2026-W17"},
		floor: 5, adopt: rep, ov: &Overview{Measures: []Measure{{Key: KeyActive, Value: 60}}},
	}
}

func TestTopSkillsKeepsTheFloor(t *testing.T) {
	var w Widget
	buildTopSkills(floorEnv(), &w)
	if w.Chart == nil {
		t.Fatalf("no chart: %q", w.Empty)
	}
	for _, b := range w.Chart.Bars {
		if strings.HasPrefix(b.Label, "notes-to-self") {
			t.Fatalf("a skill 3 people loaded is named: %+v", b)
		}
	}
	if len(w.Chart.Bars) != 2 {
		t.Fatalf("bars = %+v; the org skill and the 22-person skill stay named", w.Chart.Bars)
	}
}

func TestSpreadKeepsTheFloor(t *testing.T) {
	var w Widget
	buildSpread(floorEnv(), &w)
	if w.Chart == nil {
		t.Fatalf("no chart: %q", w.Empty)
	}
	var names []string
	for _, s := range w.Chart.Series {
		names = append(names, s.Name)
	}
	got := strings.Join(names, ",")
	if strings.Contains(got, "notes-to-self") || !strings.Contains(got, "other") {
		t.Fatalf("series = %s; notes-to-self folds into other", got)
	}
}

func TestUnusedKeepsTheFloor(t *testing.T) {
	var w Widget
	buildUnused(floorEnv(), &w)
	if w.Chart == nil {
		t.Fatalf("no chart: %q", w.Empty)
	}
	for _, it := range w.Chart.Items {
		if it.Label != "notes-to-self" {
			continue
		}
		if it.Value != 0 || it.ValueText != "<5 of 5" || strings.Contains(it.Note, "2") {
			t.Fatalf("the loaded count below the floor shows: %+v", it)
		}
	}
	if strings.Contains(string(w.Vol), "idle: 40") {
		t.Fatalf("the idle total still counts the masked row: %s", w.Vol)
	}

	// Installed below the floor: not named at all.
	e := floorEnv()
	e.adopt.Artifacts[1].Installed = 4
	var w2 Widget
	buildUnused(e, &w2)
	for _, it := range w2.Chart.Items {
		if it.Label == "notes-to-self" {
			t.Fatalf("a skill installed for 4 is named: %+v", it)
		}
	}
}
