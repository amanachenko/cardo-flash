package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// deliveryFetcher serves the organization's delivery rows by week; the Delivery page reads
// nothing else from the fetcher.
type deliveryFetcher struct {
	Fetcher
	weeks map[domain.Week][]domain.DeliveryWeek
}

func (f deliveryFetcher) Delivery(_ context.Context, w domain.Week) ([]domain.DeliveryWeek, error) {
	return f.weeks[w], nil
}

func measure(v, vol float64) delivery.Measure { return delivery.Measure{Value: v, Volume: vol} }

func TestDeliveryScreenPutsEachMeasureNextToItsVolume(t *testing.T) {
	week := domain.Week("2026-W17")
	f := deliveryFetcher{weeks: map[domain.Week][]domain.DeliveryWeek{
		"2026-W16": {{Repo: "", PROpened: 40, PRMerged: 30, MedianMergeHours: 20}},
		"2026-W17": {{Repo: "", PROpened: 39, PRMerged: 31, MedianMergeHours: 18.7}},
	}}
	v := delivery.View{Week: week, Summary: delivery.Summary{
		PROpened: measure(39, 39), PRMerged: measure(31, 39), MedianMergeHours: measure(18.7, 31),
		RevertRate: measure(2.0/31, 31), ClaudeAssisted: measure(0.83, 313), CostPerCommit: measure(3.24, 313),
	}, Rows: []delivery.Row{
		{Repo: "example/api", Commits: measure(64, 120), PROpened: measure(6, 6), PRMerged: measure(7, 6),
			MedianMergeHours: measure(18.7, 7), RevertRate: measure(1.0/7, 7), CostPerCommit: measure(1.2, 64), ClaudeAssisted: measure(0.86, 64)},
		{Repo: rollup.OtherRepos, Commits: measure(33, 40), PROpened: measure(2, 2), PRMerged: measure(1, 2),
			MedianMergeHours: delivery.Measure{NotObserved: true}, RevertRate: measure(0, 1), CostPerCommit: measure(0.92, 33), ClaudeAssisted: measure(0.7, 33)},
	}}
	d := DeliveryScreenView(context.Background(), f, mapSettings{}, week, v)

	got := map[string]string{}
	for _, s := range d.Stats {
		got[s.Label] = s.Value + " | " + s.Sub
	}
	for label, want := range map[string]string{
		"Pull requests merged":    "31 | of 39 opened",
		"Median time to merge":    "18.7 h | over 31 merged",
		"Reverted":                "2 of 31 | merged pull requests",
		"Claude-assisted commits": "83% | of 313 commits",
		"Cost per commit":         "$3.24 | over 313 commits",
	} {
		if got[label] != want {
			t.Errorf("stat %q = %q, want %q", label, got[label], want)
		}
	}
	if strings.Join(d.Flow.Labels, ",") != "W16,W17" || len(d.Flow.Series) != 2 {
		t.Errorf("the weekly chart starts at the first week with data and draws opened and merged: %v", d.Flow.Labels)
	}
	if d.MergeTime.Series[0].Values[1] != 18.7 {
		t.Errorf("hours to merge in W17 = %v", d.MergeTime.Series[0].Values)
	}
	for _, r := range d.Repos.Rows {
		if len(r.More) != len(d.Repos.MoreHeads) {
			t.Fatalf("%s has %d cells for %d headings", r.Name, len(r.More), len(d.Repos.MoreHeads))
		}
	}
	other := d.Repos.Rows[1]
	if !other.Muted || other.More[1] != "—" || other.More[2] != "0 of 1" {
		t.Errorf("other repositories: muted, no median (medians do not add up), reverts as a count: %+v", other)
	}
}

// Without a git adapter Claude Code sees pull requests opened, never merged: the page says so in
// place of the charts, and no merge figure reads as a zero.
func TestDeliveryScreenWithoutMergesSaysSo(t *testing.T) {
	no := delivery.Measure{NotObserved: true}
	v := delivery.View{Summary: delivery.Summary{PROpened: measure(9, 9), PRMerged: no, MedianMergeHours: no, RevertRate: no,
		ClaudeAssisted: no, CostPerCommit: measure(1.5, 20), CountsOnlyNote: delivery.CountsOnlyNote}}
	d := DeliveryScreenView(context.Background(), deliveryFetcher{}, mapSettings{}, "2026-W17", v)
	if d.NoMerges == "" || len(d.Flow.Labels) != 0 {
		t.Error("without merges the page must say why instead of drawing the charts")
	}
	for _, s := range d.Stats[:4] {
		if s.Value != "—" || s.Sub != CopyNotObserved {
			t.Errorf("stat %q = %q / %q, want — / not observed", s.Label, s.Value, s.Sub)
		}
	}
	if d.Note != delivery.CountsOnlyNote {
		t.Errorf("note = %q", d.Note)
	}
}
