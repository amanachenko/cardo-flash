package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// P0-3: a repository is named only when five or more people worked in it that week.
func TestReposFoldBelowTheFloor(t *testing.T) {
	rows := []domain.DeliveryWeek{
		{Repo: "", Commits: 30},
		{Repo: "payments-api", Commits: 20, People: 6, MedianMergeHours: 5},
		{Repo: "mobile-app", Commits: 7, People: 4, MedianMergeHours: 9, Sessions: 3},
		{Repo: "scratch", Commits: 3, People: 1, Sessions: 2},
		{Repo: "legacy", Commits: 1}, // an older rollup with no people recorded
	}
	got := Repos(rows, 5)
	if len(got) != 3 || got[0].Repo != "" || got[1].Repo != "payments-api" {
		t.Fatalf("rows = %+v", got)
	}
	o := got[2]
	if o.Repo != OtherRepos || o.Commits != 11 || o.Sessions != 5 || o.People != 4 || !o.NoMedian {
		t.Fatalf("other = %+v; want summed counts, the largest group, no median", o)
	}
}

func TestFloorOfNeverGoesBelowFive(t *testing.T) {
	for v, want := range map[string]int{"": 5, "1": 5, "3": 5, "4": 5, "5": 5, "7": 7} {
		if got := FloorOf(v); got != want {
			t.Errorf("FloorOf(%q) = %d, want %d", v, got, want)
		}
	}
}
