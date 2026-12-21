package ui

import (
	"strings"
	"testing"
)

// Each area's row comes first with its own teams under it; a team whose area is not shown
// follows unindented; without areas the team rows are unchanged.
func TestNestRowsPutsTeamsUnderTheirArea(t *testing.T) {
	areas := []BreakdownRow{{Name: "Payments"}, {Name: "Data"}}
	teams := []BreakdownRow{{Name: "checkout"}, {Name: "etl"}, {Name: "ledger"}, {Name: "solo"}}
	areaOf := map[string]string{"checkout": "Payments", "ledger": "Payments", "etl": "Data", "solo": "Tiny"}
	var got []string
	for _, r := range nestRows(areas, teams, areaOf) {
		name := r.Name
		if r.Indent {
			name = "  " + name
		}
		got = append(got, name)
	}
	if want := "Payments|  checkout|  ledger|Data|  etl|solo"; strings.Join(got, "|") != want {
		t.Fatalf("rows = %s, want %s", strings.Join(got, "|"), want)
	}
	if rows := nestRows(nil, teams, areaOf); len(rows) != 4 || rows[0].Indent {
		t.Fatalf("without areas the team rows must be unchanged: %+v", rows)
	}
	if got := groupsHidden(1, 5, 5); got != "1 area and 5 teams are not shown, so that nothing shown, or worked out by subtraction, is about fewer than 5 people; a small team still counts in its area." {
		t.Errorf("hidden copy = %q", got)
	}
}
