package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func split(with, without domain.SideSums) domain.SessionSplit {
	return domain.SessionSplit{With: with, Without: without}
}

// Each person is a pair of rates on the same weeks; a person with too few calls on either side
// stays out, and so do their calls.
func TestCompareSplitsPairsTheSamePeople(t *testing.T) {
	got := CompareSplits(MeasureFailed, []domain.SessionSplit{
		split(domain.SideSums{Calls: 100, Failed: 5}, domain.SideSums{Calls: 50, Failed: 5}),
		split(domain.SideSums{Calls: 200, Failed: 8}, domain.SideSums{Calls: 100, Failed: 12}),
		split(domain.SideSums{Calls: 300, Failed: 18}, domain.SideSums{Calls: 100, Failed: 9}),
		split(domain.SideSums{Calls: 10}, domain.SideSums{Calls: 500, Failed: 50}), // too few with it
	})
	if got.People != 3 {
		t.Fatalf("people = %d, want 3", got.People)
	}
	if got.RightValue != 5 || got.LeftValue != 10 {
		t.Errorf("middle person with %.1f without %.1f, want 5 and 10", got.RightValue, got.LeftValue)
	}
	if got.RightSums.Calls != 600 || got.LeftSums.Calls != 250 || got.RightSums.Failed != 31 || got.LeftSums.Failed != 26 {
		t.Errorf("volumes = %+v: only the people in the comparison count", got)
	}
	if len(got.Right) != 3 || len(got.Left) != 3 {
		t.Errorf("one dot per person on each side: %v %v", got.Right, got.Left)
	}
}

// Retry loops are rare: most people have none on a side, so the panel states all the loops over
// all the sessions of the people compared, not the middle person (who would read 0 on both).
func TestRetryLoopsArePooled(t *testing.T) {
	got := CompareSplits(MeasureLoops, []domain.SessionSplit{
		split(domain.SideSums{Calls: 50, Sessions: 10}, domain.SideSums{Calls: 200, Sessions: 40, Loops: 4}),
		split(domain.SideSums{Calls: 50, Sessions: 10, Loops: 1}, domain.SideSums{Calls: 200, Sessions: 40, Loops: 2}),
		split(domain.SideSums{Calls: 50, Sessions: 10}, domain.SideSums{Calls: 200, Sessions: 20}),
	})
	if got.People != 3 {
		t.Fatalf("people = %d, want 3", got.People)
	}
	if got.RightValue < 3.3 || got.RightValue > 3.34 || got.LeftValue != 6 {
		t.Errorf("with %.2f without %.2f per 100 sessions, want 3.33 and 6", got.RightValue, got.LeftValue)
	}
}

// A side rolled up before loops were kept per artifact is unknown, not zero: that person leaves
// the loops comparison and stays in the failed-calls one.
func TestUnrecordedSidesLeaveOnlyTheirMeasures(t *testing.T) {
	splits := []domain.SessionSplit{
		split(domain.SideSums{Calls: 50, Sessions: 10, Failed: 2, Unrecorded: true}, domain.SideSums{Calls: 200, Sessions: 40, Failed: 9, Loops: 4}),
		split(domain.SideSums{Calls: 50, Sessions: 10, Failed: 1}, domain.SideSums{Calls: 200, Sessions: 40, Failed: 8, Loops: 2}),
	}
	if n := CompareSplits(MeasureLoops, splits).People; n != 1 {
		t.Errorf("loops people = %d, want 1", n)
	}
	if n := CompareSplits(MeasureFailed, splits).People; n != 2 {
		t.Errorf("failed people = %d, want 2", n)
	}
}
