package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// every rate carries its volume (SPEC); a count is its own volume (0).
func TestOverviewRatesCarryTheirVolumes(t *testing.T) {
	metrics := OverviewMetrics(domain.FleetWeek{
		Week: "2026-W45", People: 7, Sessions: 20, Turns: 100,
		CostUSD: 40, CostEstimatedUSD: 10,
		ToolCalls: 200, FailedCalls: 30, Loops: 4, Compactions: 2,
		Commits: 5, PRs: 3,
	})
	byName := map[string]domain.Metric{}
	for _, m := range metrics {
		byName[m.Name] = m
	}
	if len(metrics) != 8 {
		t.Fatalf("got %d metrics, want 8: %+v", len(metrics), metrics)
	}
	checks := []struct {
		name   string
		value  float64
		volume float64
	}{
		{"spend", 40, 100},  // volume: turns
		{"commits", 5, 20},  // volume: sessions
		{"prs", 3, 20},      // volume: sessions
		{"cpc", 8, 5},       // spend / commits; volume: commits
		{"failed", 15, 200}, // 100 * 30/200; volume: tool calls
		{"loops", 30, 20},   // 100 * (4+2)/20; volume: sessions
	}
	for _, c := range checks {
		m := byName[c.name]
		if m.Value != c.value {
			t.Errorf("%s value = %v, want %v", c.name, m.Value, c.value)
		}
		if m.Volume != c.volume {
			t.Errorf("%s volume = %v, want %v (a rate without its volume is not a metric)",
				c.name, m.Volume, c.volume)
		}
	}
	if byName["spend"].Estimated != true {
		t.Error("spend mixes estimated money and must say so")
	}
	if byName["active"].Value != 7 || byName["active"].Volume != 0 {
		t.Errorf("active = %+v", byName["active"])
	}
}

func TestOverviewSaysNotObservedNeverZero(t *testing.T) {
	metrics := OverviewMetrics(domain.FleetWeek{Week: "2026-W45", People: 1, Sessions: 0, Turns: 4, CostUSD: 1})
	byName := map[string]domain.Metric{}
	for _, m := range metrics {
		byName[m.Name] = m
	}
	if !byName["cpc"].NotObserved || byName["cpc"].Value != 0 {
		t.Errorf("cost per commit with no commits = %+v, want NotObserved", byName["cpc"])
	}
	if !byName["failed"].NotObserved {
		t.Errorf("failed with no tool calls = %+v, want NotObserved", byName["failed"])
	}
	if !byName["loops"].NotObserved {
		t.Errorf("loops with no sessions = %+v, want NotObserved", byName["loops"])
	}
}

func TestPersonMetricsCarryVolumes(t *testing.T) {
	metrics := PersonMetrics(domain.PersonWeek{
		Pseudonym: "p", Week: "2026-W45", Sessions: 4, Turns: 20, CostUSD: 8, CostEstimatedUSD: 2,
		ToolCalls: 40, FailedCalls: 4, Loops: 1, Compactions: 1, ContextStartTokens: 12000,
		Commits: 2, PRs: 1,
	})
	if len(metrics) != 8 {
		t.Fatalf("got %d metrics, want 8", len(metrics))
	}
	byName := map[string]domain.Metric{}
	for _, m := range metrics {
		byName[m.Name] = m
	}
	if byName["failed"].Value != 10 || byName["failed"].Volume != 40 {
		t.Errorf("failed = %+v, want 10 per 100 of 40 calls", byName["failed"])
	}
	if byName["spend"].Volume != 20 || byName["commits"].Volume != 4 {
		t.Errorf("spend/commits volumes = %.0f / %.0f, want 20 turns / 4 sessions",
			byName["spend"].Volume, byName["commits"].Volume)
	}
	if byName["context_start"].Value != 12000 || byName["context_start"].Volume != 4 {
		t.Errorf("context_start = %+v", byName["context_start"])
	}

	empty := PersonMetrics(domain.PersonWeek{Pseudonym: "p", Week: "2026-W45"})
	for _, m := range empty {
		if m.Name == "failed" && !m.NotObserved {
			t.Errorf("empty person week: failed = %+v, want NotObserved", m)
		}
	}
}
