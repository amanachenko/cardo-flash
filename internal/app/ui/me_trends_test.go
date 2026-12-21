package ui

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// versionFetcher serves one person's session versions; nothing else is read from it.
type versionFetcher struct {
	Fetcher
	versions []domain.SessionVersion
}

func (f versionFetcher) PersonSessionVersions(context.Context, string, int64, int64) ([]domain.SessionVersion, error) {
	return f.versions, nil
}

func threeWeeks(t *testing.T) []domain.Week {
	t.Helper()
	return []domain.Week{"2026-W13", "2026-W14", "2026-W15"}
}

// The page opens on cost per session; a week with no session has no point rather than a zero, and
// the line is read against the person's own median, never anyone else's.
func TestMeTrendsOpenOnCostPerSessionAndLeaveEmptyWeeksOut(t *testing.T) {
	weeks := threeWeeks(t)
	history := []domain.PersonWeek{
		{Week: weeks[0], Sessions: 10, Turns: 100, CostUSD: 14, ContextStartTokens: 500_000, Compactions: 15, ToolCalls: 200, FailedCalls: 20},
		{Week: weeks[1]}, // on holiday
		{Week: weeks[2], Sessions: 4, Turns: 40, CostUSD: 3, ContextStartTokens: 320_000, Compactions: 2, ToolCalls: 80, FailedCalls: 4},
	}
	trends := meTrends(context.Background(), versionFetcher{}, mapSettings{}, "me", weeks, history)
	var keys []string
	for _, tr := range trends {
		keys = append(keys, tr.Key)
	}
	if strings.Join(keys, ",") != "cost,start,compactions,failed" || !trends[0].Main || trends[1].Main {
		t.Fatalf("trends = %v; cost per session is the main one and comes first", keys)
	}
	cost := trends[0].Chart.Series[0].Values
	if cost[0] != 1.4 || !math.IsNaN(cost[1]) || cost[2] != 0.75 {
		t.Errorf("cost per session = %v, want [1.4 NaN 0.75]", cost)
	}
	if *trends[0].Chart.Ref != (1.4+0.75)/2 {
		t.Errorf("own median = %v, want the middle of the weeks that had sessions", *trends[0].Chart.Ref)
	}
	if h := string(trends[0].Headline); !strings.Contains(h, "<b>$0.75</b> per session in W15") || !strings.Contains(h, "your own median <b>$1.07</b>") {
		t.Errorf("headline = %q", h)
	}
	if trends[0].Chart.RefText != "$1.07" {
		t.Errorf("median line label = %q, want the headline's own $1.07", trends[0].Chart.RefText)
	}
	if h := string(trends[1].Headline); !strings.Contains(h, "<b>80k</b>") || trends[1].Chart.RefText != "65k" {
		t.Errorf("tokens at start: headline %q, median label %q; want 80k and 65k", h, trends[1].Chart.RefText)
	}
	if trends[0].Volume != "4 sessions this week" || trends[3].Volume != "80 tool calls this week" {
		t.Errorf("volumes = %q / %q", trends[0].Volume, trends[3].Volume)
	}
	if v := trends[1].Chart.Series[0].Values[2]; v != 80_000 {
		t.Errorf("tokens at session start in W15 = %v, want 80,000 per session", v)
	}
}

// Claude Code ships most weeks, so a version change gets a line only when the person moved onto
// or off a version the organization's data shows reads less from cache.
func TestPersonVersionMarksOnlyWhereTheVersionMatters(t *testing.T) {
	weeks := threeWeeks(t)
	at := func(w domain.Week) int64 {
		start, _, err := rollup.WeekRange(w)
		if err != nil {
			t.Fatal(err)
		}
		return start + 3600
	}
	f := versionFetcher{versions: []domain.SessionVersion{
		{StartedAt: at(weeks[0]), Version: "2.1.80"},
		{StartedAt: at(weeks[1]), Version: "2.1.85"},
		{StartedAt: at(weeks[1]) + 60, Version: "2.1.85"},
		{StartedAt: at(weeks[1]) + 120, Version: "2.1.80"},
		{StartedAt: at(weeks[2]), Version: "2.1.110"},
	}}
	marks := personVersionMarks(context.Background(), f, "me", weeks, map[string]bool{"2.1.85": true})
	if len(marks) != 2 || marks[0].Index != 1 || marks[0].Short != "2.1.85" || marks[1].Index != 2 || marks[1].Short != "2.1.110" {
		t.Fatalf("marks = %+v, want onto 2.1.85 in W14 and off it in W15", marks)
	}
	if !strings.Contains(marks[0].Label, "reads less from cache") {
		t.Errorf("label = %q", marks[0].Label)
	}
	if got := personVersionMarks(context.Background(), f, "me", weeks, nil); len(got) != 0 {
		t.Errorf("no version reads less from cache, yet %d lines", len(got))
	}
}
