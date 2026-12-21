package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestWindowsExcludeTheFirstUseWeek(t *testing.T) {
	before, after, err := Windows("2026-W45")
	if err != nil {
		t.Fatal(err)
	}
	if before[0] != "2026-W41" || before[1] != "2026-W44" {
		t.Errorf("before = %s..%s, want W41..W44", before[0], before[1])
	}
	if after[0] != "2026-W46" || after[1] != "2026-W49" {
		t.Errorf("after = %s..%s, want W46..W49", after[0], after[1])
	}
	// The first-use week itself is in neither window.
	for _, w := range [4]domain.Week{before[0], before[1], after[0], after[1]} {
		if w == "2026-W45" {
			t.Error("the first-use week leaked into a window")
		}
	}
}

// weekRow builds one person_week row with just the columns the comparison reads.
func weekRow(week domain.Week, calls, failed int, cost float64) domain.PersonWeek {
	return domain.PersonWeek{Week: week, ToolCalls: calls, FailedCalls: failed, CostUSD: cost}
}

func TestAssembleBeforeAfterDirectionsAndVolumes(t *testing.T) {
	// Three people: two improve after first use, one gets worse. The comparison must report
	// both directions, the right n, and the volumes every rate came from.
	windows := []PersonWindows{
		{ // improves: 50 -> 10 failed per 100
			Before: []domain.PersonWeek{weekRow("2026-W41", 20, 10, 4), weekRow("2026-W42", 20, 10, 4)},
			After:  []domain.PersonWeek{weekRow("2026-W46", 20, 2, 8), weekRow("2026-W47", 20, 2, 8)},
		},
		{ // improves: 40 -> 20
			Before: []domain.PersonWeek{weekRow("2026-W41", 20, 8, 4)},
			After:  []domain.PersonWeek{weekRow("2026-W46", 20, 4, 8)},
		},
		{ // worsens: 10 -> 40
			Before: []domain.PersonWeek{weekRow("2026-W41", 20, 2, 4)},
			After:  []domain.PersonWeek{weekRow("2026-W46", 20, 8, 8)},
		},
		{ // no calls before -> no rate, never a dot
			Before: []domain.PersonWeek{weekRow("2026-W41", 0, 0, 0)},
			After:  []domain.PersonWeek{weekRow("2026-W46", 20, 0, 8)},
		},
		{ // no rows after -> not in the comparison
			Before: []domain.PersonWeek{weekRow("2026-W41", 20, 5, 4)},
		},
	}
	got := AssembleBeforeAfter("review-bot", "command", windows)

	if got.People != 3 || len(got.Points) != 3 {
		t.Fatalf("n = %d, points = %d, want 3 of 5 people", got.People, len(got.Points))
	}
	improved := 0
	for _, p := range got.Points {
		if p.FailedPer100After < p.FailedPer100Before {
			improved++
		}
	}
	if improved != 2 {
		t.Errorf("improved = %d people, want 2 of 3", improved)
	}
	// Exact per-person points, first person's pair.
	p := got.Points[0]
	if p.FailedPer100Before != 50 || p.FailedPer100After != 10 {
		t.Errorf("first point failed rates = %.1f -> %.1f, want 50 -> 10", p.FailedPer100Before, p.FailedPer100After)
	}
	if p.CostPer100Before != 20 || p.CostPer100After != 40 {
		t.Errorf("first point cost rates = %.1f -> %.1f, want 20 -> 40", p.CostPer100Before, p.CostPer100After)
	}

	// Volumes: pooled over exactly the people in the comparison.
	if got.Volumes.ToolCallsBefore != 40+20+20 || got.Volumes.ToolCallsAfter != 40+20+20 {
		t.Errorf("tool call volumes = %d before / %d after, want 80 / 80",
			got.Volumes.ToolCallsBefore, got.Volumes.ToolCallsAfter)
	}
	if got.Volumes.FailedBefore != 10+10+8+2 || got.Volumes.FailedAfter != 2+2+4+8 {
		t.Errorf("failed volumes = %d before / %d after, want 30 / 16",
			got.Volumes.FailedBefore, got.Volumes.FailedAfter)
	}
	if got.Volumes.CostUSDBefore != 4+4+4+4 || got.Volumes.CostUSDAfter != 8+8+8+8 {
		t.Errorf("cost volumes = %.0f before / %.0f after, want 16 / 32",
			got.Volumes.CostUSDBefore, got.Volumes.CostUSDAfter)
	}

	// Pooled median across the three points: before median of (50, 40, 10) = 40;
	// after median of (10, 20, 40) = 20.
	if got.Median.FailedPer100Before != 40 || got.Median.FailedPer100After != 20 {
		t.Errorf("median failed = %.1f -> %.1f, want 40 -> 20",
			got.Median.FailedPer100Before, got.Median.FailedPer100After)
	}

	// The pooled measures carry their volumes (a rate without its volume is not a metric).
	if len(got.Before) != 2 || len(got.After) != 2 {
		t.Fatalf("pooled measures = %+v / %+v", got.Before, got.After)
	}
	if got.Before[0].Name != "failed_per_100" || got.Before[0].Value != 3000.0/80.0 {
		t.Errorf("pooled before failed = %+v", got.Before[0])
	}
	if got.Before[0].Volume != 80 || got.After[0].Volume != 80 {
		t.Errorf("pooled volumes = %.0f / %.0f, want 80 / 80", got.Before[0].Volume, got.After[0].Volume)
	}
	if got.Before[1].Name != "cost_per_100" || got.Before[1].Volume != 80 {
		t.Errorf("pooled before cost = %+v", got.Before[1])
	}
}

func TestAssembleBeforeAfterEmpty(t *testing.T) {
	got := AssembleBeforeAfter("nothing", "skill", nil)
	if got.People != 0 || len(got.Points) != 0 {
		t.Errorf("empty comparison = %+v", got)
	}
	if got.Median != (domain.PersonPoint{}) {
		t.Errorf("empty median = %+v, want zero", got.Median)
	}
}

func TestAssembleBeforeAfterMedianOfEvenCount(t *testing.T) {
	windows := []PersonWindows{
		{Before: []domain.PersonWeek{weekRow("w", 10, 1, 0)}, After: []domain.PersonWeek{weekRow("w", 10, 5, 0)}},
		{Before: []domain.PersonWeek{weekRow("w", 10, 3, 0)}, After: []domain.PersonWeek{weekRow("w", 10, 7, 0)}},
	}
	got := AssembleBeforeAfter("x", "skill", windows)
	// before rates 10, 30 -> median 20; after 50, 70 -> median 60.
	if got.Median.FailedPer100Before != 20 || got.Median.FailedPer100After != 60 {
		t.Errorf("even median = %.1f -> %.1f, want 20 -> 60",
			got.Median.FailedPer100Before, got.Median.FailedPer100After)
	}
}
