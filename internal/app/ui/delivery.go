package ui

import (
	"context"
	"fmt"
	"math"

	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// DeliveryScreen is the Delivery page: per repository and week, never per person. The week's
// numbers on their own, two weekly charts with the organization's changes drawn on them, and one
// table by repository.
type DeliveryScreen struct {
	Week  domain.Week
	Stats []Stat
	// Flow is the pull requests opened and merged each week; MergeTime the organization's median
	// hours from opened to merged. Both are empty when merges are not observed.
	Flow      MultiLine
	MergeTime MultiLine
	// NoMerges is said instead of the charts when only Claude Code's own counts exist: a
	// transcript sees a pull request opened, never merged.
	NoMerges string
	Repos    BreakdownTable
	// Note is the honest source note ("Counts from Claude Code; ..."); empty with a git adapter.
	Note string
	Foot string
}

// DeliveryScreenView builds the Delivery page from the week's delivery view and the weekly
// rollup rows. Every rate stands next to its volume: a median merge time next to the merged count,
// a share next to the commits.
func DeliveryScreenView(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, v delivery.View) DeliveryScreen {
	d := DeliveryScreen{Week: week, Note: v.Summary.CountsOnlyNote}
	m := v.Summary
	merged := !m.PRMerged.NotObserved

	d.Stats = []Stat{
		{Label: "Pull requests merged", Value: countText(m.PRMerged), Sub: subOr(m.PRMerged, fmt.Sprintf("of %s opened", comma(int64(m.PROpened.Value))))},
		{Label: "Median time to merge", Value: hoursOf(m.MedianMergeHours), Sub: subOr(m.MedianMergeHours, fmt.Sprintf("over %s merged", comma(int64(m.MedianMergeHours.Volume))))},
		{Label: "Reverted", Value: revertText(m.RevertRate), Sub: subOr(m.RevertRate, "merged pull requests")},
		{Label: "Claude-assisted commits", Value: deliveryShare(m.ClaudeAssisted), Sub: subOr(m.ClaudeAssisted, fmt.Sprintf("of %s commits", comma(int64(m.ClaudeAssisted.Volume))))},
		{Label: "Cost per commit", Value: costOf(m.CostPerCommit), Sub: costSub(m.CostPerCommit)},
	}

	if merged {
		d.Flow, d.MergeTime = deliveryCharts(ctx, f, week)
	} else {
		d.NoMerges = "Merges, time to merge and reverts need a git adapter: Settings, GitHub. Claude Code itself sees a pull request opened, never merged."
	}

	fl := floor(ctx, s)
	d.Repos = repoTable(v.Rows)
	d.Foot = fmt.Sprintf("Per repository, never per person. A repository fewer than %d people worked in that week is folded into %s. — is not observed, never 0: a repository with no merged pull request has no time to merge, and %s has none because medians do not add up. Reverts are found from the pull request title, so the count is approximate.",
		fl, rollup.OtherRepos, rollup.OtherRepos)
	return d
}

// deliveryCharts reads the organization's row of each of the twelve weeks up to week, from the
// first week with any. A week with no merged pull request has no median: the line breaks there.
func deliveryCharts(ctx context.Context, f Fetcher, week domain.Week) (MultiLine, MultiLine) {
	var labels []string
	var opened, merged, hours []float64
	for _, w := range weeksBack(week, seriesWeeks) {
		rows, err := f.Delivery(ctx, w)
		if err != nil {
			continue
		}
		var fleet *domain.DeliveryWeek
		for i := range rows {
			if rows[i].Repo == "" {
				fleet = &rows[i]
				break
			}
		}
		if fleet == nil && len(labels) == 0 {
			continue // before the first week with data
		}
		labels = append(labels, weekTag(w))
		if fleet == nil {
			opened, merged, hours = append(opened, math.NaN()), append(merged, math.NaN()), append(hours, math.NaN())
			continue
		}
		opened = append(opened, float64(fleet.PROpened))
		merged = append(merged, float64(fleet.PRMerged))
		h := math.NaN()
		if fleet.PRMerged > 0 {
			h = fleet.MedianMergeHours
		}
		hours = append(hours, h)
	}
	if len(labels) == 0 {
		return MultiLine{}, MultiLine{}
	}
	marks := marksOn(changes(ctx, f), labels)
	flow := MultiLine{Labels: labels, Fmt: "int", Unit: "pull requests", Label: "pull requests opened and merged per week", Marks: marks, H: 220,
		Series: []LineSeries{
			{Name: "opened", Color: "var(--series-1)", Values: opened},
			{Name: "merged", Color: "var(--series-4)", Values: merged},
		}}
	mt := MultiLine{Labels: labels, Fmt: "one", Label: "median hours from opened to merged per week", Marks: marks, H: 220,
		Series: []LineSeries{{Name: "median hours to merge", Color: "var(--series-3)", Values: hours}}}
	return flow, mt
}

// repoTable is the table by repository: commits with a bar, then one number per column. Each
// rate's volume is its own row's count: a median merge time beside the merged pull requests, a
// cost and a share beside the commits.
func repoTable(rows []delivery.Row) BreakdownTable {
	t := BreakdownTable{NameHead: "Repository", ValueHead: "Commits",
		MoreHeads: []string{"Merged", "Median merge", "Reverted", "Cost / commit", "Claude-assisted"},
		Empty:     "No repository rows this week."}
	top := 0.0
	for _, r := range rows {
		top = math.Max(top, r.Commits.Value)
	}
	for _, r := range rows {
		row := BreakdownRow{
			Name: r.Repo, Value: countText(r.Commits),
			More: []string{countText(r.PRMerged), hoursOf(r.MedianMergeHours), revertText(r.RevertRate), costOf(r.CostPerCommit), deliveryShare(r.ClaudeAssisted)},
			Tip:  fmt.Sprintf("%s pull requests opened · %s sessions", comma(int64(r.PROpened.Value)), comma(int64(r.Commits.Volume))),
		}
		if top > 0 {
			row.Bar = r.Commits.Value / top
		}
		if r.Repo == rollup.OtherRepos {
			row.Muted, row.Kind = true, "folded"
			row.Tip = "Repositories fewer than five people worked in this week, together · " + row.Tip
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

func countText(m delivery.Measure) string {
	if m.NotObserved {
		return "—"
	}
	return comma(int64(m.Value + 0.5))
}

func hoursOf(m delivery.Measure) string {
	if m.NotObserved {
		return "—"
	}
	return fmt.Sprintf("%.1f h", m.Value)
}

func deliveryShare(m delivery.Measure) string {
	if m.NotObserved {
		return "—"
	}
	return pct(m.Value)
}

// revertText is a count against its base ("2 of 31"): on one or two reverts a week a percentage
// says more than the data does.
func revertText(m delivery.Measure) string {
	if m.NotObserved {
		return "—"
	}
	return fmt.Sprintf("%d of %d", int(m.Value*m.Volume+0.5), int(m.Volume+0.5))
}

func costOf(m delivery.Measure) string {
	if m.NotObserved {
		if m.Label != "" {
			return m.Label
		}
		return "—"
	}
	return money(m.Value)
}

func costSub(m delivery.Measure) string {
	if m.NotObserved {
		return CopyNotObserved
	}
	s := fmt.Sprintf("over %s commits", comma(int64(m.Volume)))
	if m.Estimated {
		s += " · partly estimated"
	}
	return s
}

// subOr is a stat's line under the number, or "not observed" when there is no number.
func subOr(m delivery.Measure, sub string) string {
	if m.NotObserved {
		return CopyNotObserved
	}
	return sub
}
