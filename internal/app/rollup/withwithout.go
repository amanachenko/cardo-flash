package rollup

import (
	"context"
	"sort"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// MinSplitCalls is the fewest tool calls a person needs on each side, with and without the
// artifact, to enter a with/without comparison: below it one failed call moves their rate by
// several points and the dot says more about chance than about the artifact.
const MinSplitCalls = 20

// The measures a "Did it help?" panel can compare. Each is a rate per person and side; the panel
// states the middle person's rate, except for retry loops and compactions, which are rare enough
// that most people have none on a side: those state all the loops over all the sessions of the
// people compared.
const (
	MeasureFailed      = "failed"      // failed tool calls per 100 tool calls
	MeasureLoops       = "loops"       // retry loops per 100 sessions
	MeasureCompactions = "compactions" // compactions per 100 sessions
	MeasureCost        = "cost"        // cost per prompt
	MeasureStart       = "start"       // tokens every session starts with
)

// MeasureOrder is the order the panel lists its measures in after the main one.
var MeasureOrder = []string{MeasureLoops, MeasureFailed, MeasureCompactions, MeasureCost, MeasureStart}

// Pooled says whether a measure's two numbers are pooled over the people compared rather than
// the middle person's.
func Pooled(measure string) bool {
	return measure == MeasureLoops || measure == MeasureCompactions
}

// rateOf is one side's rate for a measure; false when the side cannot give one (no sessions, no
// prompts, or the measure was not recorded for one of its weeks).
func rateOf(measure string, s domain.SideSums) (float64, bool) {
	switch measure {
	case MeasureFailed:
		return rate100(float64(s.Failed), s.Calls), s.Calls > 0
	case MeasureLoops:
		return rate100(float64(s.Loops), s.Sessions), s.Sessions > 0 && !s.Unrecorded
	case MeasureCompactions:
		return rate100(float64(s.Compactions), s.Sessions), s.Sessions > 0 && !s.Unrecorded
	case MeasureCost:
		if s.Turns <= 0 {
			return 0, false
		}
		return s.CostUSD / float64(s.Turns), true
	case MeasureStart:
		if s.Sessions <= 0 || s.Unrecorded {
			return 0, false
		}
		return float64(s.StartTokens) / float64(s.Sessions), true
	}
	return 0, false
}

// ComparePairs compares one measure over pairs of sides, one pair per person (left: without or
// before; right: with or after). A person enters with minCalls tool calls or more on each side
// and a rate on both; the sums are pooled over exactly the people who entered.
func ComparePairs(measure string, pairs [][2]domain.SideSums, minCalls int) domain.Comparison {
	out := domain.Comparison{Measure: measure}
	for _, p := range pairs {
		l, r := p[0], p[1]
		if l.Calls < minCalls || r.Calls < minCalls {
			continue
		}
		lv, lok := rateOf(measure, l)
		rv, rok := rateOf(measure, r)
		if !lok || !rok {
			continue
		}
		out.Left = append(out.Left, lv)
		out.Right = append(out.Right, rv)
		addSums(&out.LeftSums, l)
		addSums(&out.RightSums, r)
	}
	out.People = len(out.Left)
	if Pooled(measure) {
		out.LeftValue, _ = rateOf(measure, out.LeftSums)
		out.RightValue, _ = rateOf(measure, out.RightSums)
	} else {
		out.LeftValue, out.RightValue = median(out.Left), median(out.Right)
	}
	return out
}

// CompareSplits compares one measure over with/without splits: each person's sessions that used
// the artifact against their other sessions in the same weeks. Unlike before/after, the two sides
// share their weeks, so a release, a rollout or a busy week lands on both.
func CompareSplits(measure string, splits []domain.SessionSplit) domain.Comparison {
	pairs := make([][2]domain.SideSums, 0, len(splits))
	for _, s := range splits {
		pairs = append(pairs, [2]domain.SideSums{s.Without, s.With})
	}
	return ComparePairs(measure, pairs, MinSplitCalls)
}

// BeforeAfterPairs turns each person's two windows around their first use into a pair of sides:
// all their work in the four weeks before, and in the four weeks after. A window with no rows is
// a side with nothing in it, and ComparePairs leaves that person out.
func BeforeAfterPairs(windows []PersonWindows) [][2]domain.SideSums {
	out := make([][2]domain.SideSums, 0, len(windows))
	for _, w := range windows {
		out = append(out, [2]domain.SideSums{sideOf(w.Before), sideOf(w.After)})
	}
	return out
}

func sideOf(rows []domain.PersonWeek) domain.SideSums {
	var s domain.SideSums
	for _, r := range rows {
		s.Sessions += r.Sessions
		s.Turns += r.Turns
		s.Calls += r.ToolCalls
		s.Failed += r.FailedCalls
		s.Loops += r.Loops
		s.Compactions += r.Compactions
		s.StartTokens += r.ContextStartTokens
		s.CostUSD += r.CostUSD
	}
	return s
}

func addSums(dst *domain.SideSums, s domain.SideSums) {
	dst.Sessions += s.Sessions
	dst.Turns += s.Turns
	dst.Calls += s.Calls
	dst.Failed += s.Failed
	dst.Loops += s.Loops
	dst.Compactions += s.Compactions
	dst.StartTokens += s.StartTokens
	dst.CostUSD += s.CostUSD
}

// FetchWindows reads each person's two windows of person_week rows around their first use of one
// artifact, in pseudonym order. A first-use week outside the ISO range is skipped rather than
// windowed.
func FetchWindows(ctx context.Context, f Fetcher, artifact, kind string) ([]PersonWindows, error) {
	firsts, err := f.FirstUses(ctx, artifact, kind)
	if err != nil {
		return nil, err
	}
	people := make([]string, 0, len(firsts))
	for p := range firsts {
		people = append(people, p)
	}
	sort.Strings(people)
	windows := make([]PersonWindows, 0, len(people))
	for _, p := range people {
		before, after, err := Windows(firsts[p])
		if err != nil {
			continue
		}
		bRows, err := f.PersonWeeks(ctx, p, before[0], before[1])
		if err != nil {
			return nil, err
		}
		aRows, err := f.PersonWeeks(ctx, p, after[0], after[1])
		if err != nil {
			return nil, err
		}
		windows = append(windows, PersonWindows{Before: bRows, After: aRows})
	}
	return windows, nil
}
