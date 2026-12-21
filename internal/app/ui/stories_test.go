package ui

import (
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/adoption"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestStoryRulesFireOnChangesNotLevels(t *testing.T) {
	rep := &adoption.Report{Artifacts: []adoption.Artifact{
		{Name: "acme-docs", Kind: "plugin", Scope: "org", Installed: 18, Loaded: 2},
		{Name: "test-writer", Kind: "skill", Scope: "home", Installed: 18, Loaded: 8},
		{Name: "tiny", Kind: "skill", Scope: "home", Installed: 3, Loaded: 0},
		{Name: "acme-standards-v1.md", Kind: "instructions", Scope: "org", Loaded: 3},
		{Name: "acme-standards-v2.md", Kind: "instructions", Scope: "org", Loaded: 15, FirstWeek: "2026-W43"},
		{Name: "home-rules-v1.md", Kind: "instructions", Scope: "home", Loaded: 6},
		{Name: "home-rules-v2.md", Kind: "instructions", Scope: "home", Loaded: 6},
	}}
	// Hooks run wherever a plugin is enabled: they make a hooks-only plugin used, not one people load.
	if got := unusedStories(rep, map[string]int{"acme-docs": 18}, 5, "2026-W47"); len(got) != 1 {
		t.Fatalf("hook runs hid an unused loadable plugin: %+v", got)
	}
	guard := &adoption.Report{Artifacts: []adoption.Artifact{{Name: "acme-guard", Kind: "plugin", Scope: "org", Installed: 20}}}
	if got := unusedStories(guard, map[string]int{"acme-guard": 20}, 5, "2026-W47"); len(got) != 0 {
		t.Fatalf("a hooks-only plugin running for everyone is not unused: %+v", got)
	}
	un := unusedStories(rep, nil, 5, "2026-W47")
	if len(un) != 1 || !strings.Contains(un[0].Title, "acme-docs is installed for 18, used by 2") {
		t.Fatalf("unused = %+v", un)
	}
	dr := driftStories(rep, "2026-W47")
	if len(dr) != 1 || !strings.Contains(dr[0].Title, "acme-standards-v1.md is still loaded by 3 people") || !strings.Contains(dr[0].Text, "since W43") {
		t.Fatalf("drift = %+v", dr)
	}
	rows := []ArtifactRow{
		{Name: "standup", Kind: "command", Scope: "org", People: 5, Trend: []float64{2, 4, 5}},
		{Name: "steady", Kind: "skill", Scope: "home", People: 9, Trend: []float64{9, 9, 9}},
		{Name: "init", Kind: "command", Scope: "builtin", People: 6, Trend: []float64{1, 6}},
	}
	cr := crossedStories(rows, 5, "2026-W47")
	if len(cr) != 1 || cr[0].Title != "standup reached 5 people" {
		t.Fatalf("crossed = %+v", cr)
	}

	// What changed: deltas, not levels; a steady name never "spreads"; a dropped name is reported.
	prev := []domain.ArtifactRow{{Artifact: "gone", Kind: "skill", Scope: "home", People: 6}, {Artifact: "steady", Kind: "skill", Scope: "home", People: 9}}
	c := changedColumns(rows, prev, domain.EnrollmentSummary{Enrolled: 18, JoinedWeek: 0}, 5)
	if len(c.Spread) != 1 || c.Spread[0].Name != "standup" || !strings.Contains(c.Spread[0].Sub, "crossed the floor") {
		t.Fatalf("spread = %+v", c.Spread)
	}
	if len(c.Quiet) != 1 || c.Quiet[0].Name != "gone" || c.Quiet[0].Right != "—" {
		t.Fatalf("quiet = %+v", c.Quiet)
	}
	if c.Enrolled[0].Name != "No one" {
		t.Fatalf("joined = %+v", c.Enrolled[0])
	}
}

func TestRetryStormNeedsASharpRiseOnVolume(t *testing.T) {
	e := &widgetEnv{week: "2026-W47", fleet: []domain.FleetWeek{{ToolCalls: 1000, FailedCalls: 40}, {ToolCalls: 1000, FailedCalls: 90}}}
	if s, ok := retryStorm(e); !ok || !strings.Contains(s.Title, "9.0 per 100") {
		t.Fatalf("storm = %+v %v", s, ok)
	}
	e.fleet[1].FailedCalls = 50
	if _, ok := retryStorm(e); ok {
		t.Fatal("a small rise fired a storm")
	}
}
