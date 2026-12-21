package sqlite

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
)

// A roster with areas loads; an area at the floor has a row, one below it has none, and a
// team row carries its area.
func TestAreasRollUpAndKeepTheFloor(t *testing.T) {
	s := openTestStore(t)
	for i, p := range []string{"a1", "a2", "a3", "a4", "a5", "b1", "b2", "b3"} {
		team, area := "checkout", "Payments"
		switch {
		case i >= 5:
			team, area = "ios", "Mobile"
		case i >= 3:
			team = "ledger"
		}
		enroll(t, s, p, team)
		if err := s.AssignArea(fixCtx, p, area); err != nil {
			t.Fatal(err)
		}
		seedWeek(t, s, fixWeek, p, 4, 1, 1)
	}
	rebuild(t, s, fixWeek)

	areas, err := s.AreaWeeks(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	got := rollup.Areas(areas, rollup.DefaultMinGroupSize)
	if len(got) != 1 || got[0].Area != "Payments" || got[0].People != 5 || got[0].Teams != 2 || got[0].ToolCalls != 20 {
		t.Fatalf("areas at the floor = %+v; want Payments only (5 people, 2 teams)", got)
	}
	teams, err := s.TeamWeeks(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	for _, tw := range teams {
		want := map[string]string{"checkout": "Payments", "ledger": "Payments", "ios": "Mobile"}[tw.Team]
		if tw.Area != want {
			t.Errorf("team %s area = %q, want %q", tw.Team, tw.Area, want)
		}
	}
	facts, err := s.AreaFacts(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 2 || facts[0].Team != "Payments" || facts[0].People != 5 || facts[0].ToolCalls != 20 {
		t.Errorf("area facts = %+v", facts)
	}
	if a, err := s.PersonArea(fixCtx, "b1"); err != nil || a != "Mobile" {
		t.Errorf("person area = %q, %v", a, err)
	}
	if err := s.AssignArea(fixCtx, "nobody", "X"); err == nil {
		t.Error("an unknown code must be refused")
	}
}
