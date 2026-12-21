package rollup

import (
	"sort"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Before/after semantics (SPEC: Before/after; UI.md: Artifact detail), ported from
// Cardo's sql/clickhouse/018_gold_enablement_review.sql and rewritten over the rollups: for one
// artifact, each person's own four weeks before their first use against their own four weeks
// after it, the first-use week excluded. The measures are the person's whole work in those weeks
// (person_week), not artifact-scoped calls — before first use there are no artifact-scoped calls
// to measure. Primary = failed calls / 100 tool calls; secondary = cost / 100 tool calls.

// Windows returns the two four-week windows around a first-use week: before = weeks -4..-1,
// after = weeks +1..+4. The first-use week is excluded from both — it is the week the artifact
// arrived mid-stream and would blur the comparison.
func Windows(first domain.Week) (before [2]domain.Week, after [2]domain.Week, err error) {
	if before[0], err = AddWeeks(first, -4); err != nil {
		return
	}
	if before[1], err = AddWeeks(first, -1); err != nil {
		return
	}
	if after[0], err = AddWeeks(first, 1); err != nil {
		return
	}
	after[1], err = AddWeeks(first, 4)
	return
}

// PersonWindows is one person's two windows of person_week rows around their first use. The rows
// are the person's own weeks; a window with no rows means the person was not active in it.
type PersonWindows struct {
	Before []domain.PersonWeek
	After  []domain.PersonWeek
}

// AssembleBeforeAfter turns the per-person windows into the comparison the screen renders: one
// anonymous point per person, the pooled median of those points, n people, and the volumes every
// rate was computed from. A person enters the comparison only with data in both windows and tool
// calls on both sides — a rate needs a denominator, and a dot without one cannot be drawn.
// Volumes are pooled over exactly the people in the comparison.
func AssembleBeforeAfter(artifact, kind string, windows []PersonWindows) domain.BeforeAfter {
	result := domain.BeforeAfter{Artifact: artifact, Kind: kind}
	for _, w := range windows {
		before, okBefore := sumWeeks(w.Before)
		after, okAfter := sumWeeks(w.After)
		if !okBefore || !okAfter || before.ToolCalls == 0 || after.ToolCalls == 0 {
			continue
		}
		result.Points = append(result.Points, domain.PersonPoint{
			FailedPer100Before: rate100(float64(before.FailedCalls), before.ToolCalls),
			FailedPer100After:  rate100(float64(after.FailedCalls), after.ToolCalls),
			CostPer100Before:   rate100(before.CostUSD, before.ToolCalls),
			CostPer100After:    rate100(after.CostUSD, after.ToolCalls),
		})
		result.Volumes.ToolCallsBefore += before.ToolCalls
		result.Volumes.ToolCallsAfter += after.ToolCalls
		result.Volumes.FailedBefore += before.FailedCalls
		result.Volumes.FailedAfter += after.FailedCalls
		result.Volumes.CostUSDBefore += before.CostUSD
		result.Volumes.CostUSDAfter += after.CostUSD
		result.Volumes.CostEstUSDBefore += before.CostEstimatedUSD
		result.Volumes.CostEstUSDAfter += after.CostEstimatedUSD
	}
	result.People = len(result.Points)

	// The pooled median of the per-person points: the line the dots are read against.
	failB := make([]float64, 0, len(result.Points))
	failA := make([]float64, 0, len(result.Points))
	costB := make([]float64, 0, len(result.Points))
	costA := make([]float64, 0, len(result.Points))
	for _, p := range result.Points {
		failB = append(failB, p.FailedPer100Before)
		failA = append(failA, p.FailedPer100After)
		costB = append(costB, p.CostPer100Before)
		costA = append(costA, p.CostPer100After)
	}
	result.Median = domain.PersonPoint{
		FailedPer100Before: median(failB),
		FailedPer100After:  median(failA),
		CostPer100Before:   median(costB),
		CostPer100After:    median(costA),
	}

	// The two pooled measures per window, each with the volume it came from (a rate without its
	// volume is not a metric). The pooled rate is the rate of the pooled sums — the median above
	// is the person-weighted read, this one is the call-weighted read.
	result.Before = []domain.Metric{
		{Name: "failed_per_100", Value: rate100(float64(result.Volumes.FailedBefore), result.Volumes.ToolCallsBefore),
			Volume: float64(result.Volumes.ToolCallsBefore), Unit: "per-100"},
		{Name: "cost_per_100", Value: rate100(result.Volumes.CostUSDBefore, result.Volumes.ToolCallsBefore),
			Volume: float64(result.Volumes.ToolCallsBefore), Unit: "usd",
			Estimated: result.Volumes.CostEstUSDBefore > 0},
	}
	result.After = []domain.Metric{
		{Name: "failed_per_100", Value: rate100(float64(result.Volumes.FailedAfter), result.Volumes.ToolCallsAfter),
			Volume: float64(result.Volumes.ToolCallsAfter), Unit: "per-100"},
		{Name: "cost_per_100", Value: rate100(result.Volumes.CostUSDAfter, result.Volumes.ToolCallsAfter),
			Volume: float64(result.Volumes.ToolCallsAfter), Unit: "usd",
			Estimated: result.Volumes.CostEstUSDAfter > 0},
	}
	return result
}

// sumWeeks pools one window's person_week rows. ok reports the window had any data at all.
func sumWeeks(rows []domain.PersonWeek) (domain.PersonWeek, bool) {
	var sum domain.PersonWeek
	if len(rows) == 0 {
		return sum, false
	}
	for _, r := range rows {
		sum.ToolCalls += r.ToolCalls
		sum.FailedCalls += r.FailedCalls
		sum.CostUSD += r.CostUSD
		sum.CostEstimatedUSD += r.CostEstimatedUSD
	}
	return sum, true
}

// rate100 is "per 100 tool calls": 100 × numerator / calls. A zero denominator is not a rate.
func rate100(numerator float64, calls int) float64 {
	if calls <= 0 {
		return 0
	}
	return 100 * numerator / float64(calls)
}

// median is the pooled median: the middle value, or the mean of the two middle values. This is
// the same definition the before/after panel draws its median line with.
func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := make([]float64, len(values))
	copy(sorted, values)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}
