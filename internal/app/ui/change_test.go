package ui

import (
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestChangeText(t *testing.T) {
	for _, c := range []struct {
		cur, prev float64
		ok        bool
		want      string
	}{
		{10, 0, true, "new"},
		{0, 0, true, "—"},
		{10, 5, false, "—"},
		{12, 10, true, "+20.0%"},
		{140, 10, true, "×14"},
		{5, 10, true, "-50.0%"},
	} {
		if got := compare(c.cur, c.prev, c.ok).text(); got != c.want {
			t.Errorf("compare(%v,%v,%v) = %q, want %q", c.cur, c.prev, c.ok, got, c.want)
		}
	}
	if g, b := compare(105, 100, true).tone(false); g || b {
		t.Error("a 5% move must read as steady")
	}
}

func week(w string, sessions int, cost float64, tools, failed, commits int) domain.FleetWeek {
	return domain.FleetWeek{Week: domain.Week(w), Sessions: sessions, CostUSD: cost, ToolCalls: tools, FailedCalls: failed, Commits: commits}
}

func TestInsightsSayWhatTheNumbersSay(t *testing.T) {
	// Both fell, spend faster: never "work is growing".
	ins := overviewInsights(week("2026-W47", 7, 60, 400, 12, 40), week("2026-W46", 11, 145, 500, 10, 30))
	if ins[0].Title != "Spend fell faster than work" || ins[0].Tone != "good" {
		t.Errorf("both down: %+v", ins[0])
	}
	if !strings.Contains(ins[0].Text, "-58.6%") {
		t.Errorf("text should carry the real change: %q", ins[0].Text)
	}
	// Opposite directions.
	ins = overviewInsights(week("2026-W47", 5, 200, 400, 4, 10), week("2026-W46", 10, 100, 400, 4, 10))
	if ins[0].Title != "Spend rose while work fell" {
		t.Errorf("opposite: %+v", ins[0])
	}
	// One session last week: no percentages, one notice instead.
	ins = overviewInsights(week("2026-W34", 9, 300, 900, 9, 4), week("2026-W33", 1, 1, 5, 0, 1))
	for _, i := range ins {
		if strings.Contains(i.Text, "%") && !strings.Contains(i.Text, "per 100") {
			t.Errorf("thin prior week must not produce a percentage: %+v", i)
		}
	}
	if ins[0].Title != "Too little last week to compare" {
		t.Errorf("want the notice first, got %+v", ins[0])
	}
}
