package rollup

import (
	"context"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// fakeFetcher returns canned rollups and records the windows Compare asks for.
type fakeFetcher struct {
	firsts   map[string]domain.Week
	weeks    map[string][]domain.PersonWeek
	requests []string
}

func (f *fakeFetcher) FleetSeries(context.Context, domain.Week, domain.Week) ([]domain.FleetWeek, error) {
	return nil, nil
}
func (f *fakeFetcher) Reach(context.Context, domain.Week) ([]domain.ArtifactWeek, error) {
	return nil, nil
}
func (f *fakeFetcher) ReachSeries(context.Context, string, string, domain.Week, domain.Week) ([]domain.ArtifactWeek, error) {
	return nil, nil
}
func (f *fakeFetcher) TeamWeeks(context.Context, domain.Week) ([]domain.TeamWeek, error) {
	return nil, nil
}
func (f *fakeFetcher) Delivery(context.Context, domain.Week) ([]domain.DeliveryWeek, error) {
	return nil, nil
}
func (f *fakeFetcher) FirstUses(context.Context, string, string) (map[string]domain.Week, error) {
	return f.firsts, nil
}

func (f *fakeFetcher) PersonWeeks(_ context.Context, p string, from, to domain.Week) ([]domain.PersonWeek, error) {
	f.requests = append(f.requests, string(from)+".."+string(to))
	return f.weeks[p+"|"+string(from)], nil // one canned window per (person, from) is enough here
}

func TestCompareWindowsEveryPersonAroundTheirOwnFirstUse(t *testing.T) {
	f := &fakeFetcher{
		firsts: map[string]domain.Week{
			"p2": "2026-W20",
			"p1": "2026-W45", // deliberately out of order: points come out sorted by pseudonym
		},
		weeks: map[string][]domain.PersonWeek{
			"p2|2026-W16": {weekRow("2026-W16", 10, 5, 2)}, // before W20: W16..W19
			"p2|2026-W21": {weekRow("2026-W21", 10, 1, 2)}, // after W20: W21..W24
			"p1|2026-W41": {weekRow("2026-W41", 20, 4, 4)}, // before W45: W41..W44
			"p1|2026-W46": {weekRow("2026-W46", 20, 8, 4)}, // after W45: W46..W49
		},
	}
	got, err := Compare(context.Background(), f, "review-bot", "command")
	if err != nil {
		t.Fatal(err)
	}
	if got.People != 2 {
		t.Fatalf("people = %d, want 2", got.People)
	}
	want := []string{"2026-W16..2026-W19", "2026-W21..2026-W24",
		"2026-W41..2026-W44", "2026-W46..2026-W49"}
	if len(f.requests) != 4 {
		t.Fatalf("window fetches = %v, want 4 (two per person)", f.requests)
	}
	// Compare fetches in pseudonym order: p1 first.
	if f.requests[0] != want[2] || f.requests[1] != want[3] || f.requests[2] != want[0] || f.requests[3] != want[1] {
		t.Errorf("window fetches = %v, want p1's then p2's", f.requests)
	}
	// p2 improves (50 -> 10), p1 worsens (20 -> 40).
	if got.Points[0].FailedPer100Before != 20 || got.Points[0].FailedPer100After != 40 {
		t.Errorf("p1 point = %+v", got.Points[0])
	}
	if got.Points[1].FailedPer100Before != 50 || got.Points[1].FailedPer100After != 10 {
		t.Errorf("p2 point = %+v", got.Points[1])
	}
}
