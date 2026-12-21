package ui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// MCPSetReader is the optional mcp_set_week read side.
type MCPSetReader interface {
	MCPSetWeeks(ctx context.Context, from, to domain.Week) ([]domain.MCPSetWeek, error)
}

// maxSetLines is how many MCP-server sets get a line on the start-tokens chart: the busiest of
// the window. Every set at or above the floor still gets its row.
const maxSetLines = 5

// maxSetRows is how many sets the start-tokens panel lists this week; the rest are summed.
const maxSetRows = 6

// setName is how a set reads on screen.
func setName(servers string) string {
	switch servers {
	case "":
		return "no MCP server called"
	case rollup.OtherSets:
		return servers
	}
	return strings.ReplaceAll(servers, ",", " + ")
}

// spendStartTokens is Spend's "Tokens every session starts with" section: the median tokens
// a session's first request carried, one line per set of MCP servers the sessions called, by
// week; the line under it compares this week with the window's first week for the busiest set;
// and this week's sets as a breakdown, each median with the sessions behind it. A set fewer than floor people called in a
// week folds into "other sets", which has no median.
func spendStartTokens(ctx context.Context, f Fetcher, s SettingsReader, weeks []domain.Week) (MultiLine, HTML, BreakdownTable, string) {
	st := BreakdownTable{NameHead: "MCP servers called", ValueHead: "Median start", VolumeHead: "Sessions"}
	mr, ok := f.(MCPSetReader)
	if !ok || len(weeks) == 0 {
		return MultiLine{}, "", st, ""
	}
	raw, err := mr.MCPSetWeeks(ctx, weeks[0], weeks[len(weeks)-1])
	if err != nil || len(raw) == 0 {
		return MultiLine{}, "", st, ""
	}
	fl := floor(ctx, s)
	rows := rollup.MCPSets(raw, fl)

	idx := map[domain.Week]int{}
	for i, w := range weeks {
		idx[w] = i
	}
	first := len(weeks)
	busy := map[string]int{}
	cell := map[string][]float64{}
	for _, r := range rows {
		i, ok := idx[r.Week]
		if !ok {
			continue
		}
		first = min(first, i)
		if r.NoMedian {
			continue
		}
		busy[r.Servers] += r.Sessions
		if cell[r.Servers] == nil {
			cell[r.Servers] = make([]float64, len(weeks))
			for k := range cell[r.Servers] {
				cell[r.Servers][k] = math.NaN()
			}
		}
		cell[r.Servers][i] = float64(r.StartP50)
	}
	if first == len(weeks) {
		return MultiLine{}, "", st, ""
	}
	sets := make([]string, 0, len(busy))
	for k := range busy {
		sets = append(sets, k)
	}
	sort.Slice(sets, func(i, j int) bool {
		if busy[sets[i]] != busy[sets[j]] {
			return busy[sets[i]] > busy[sets[j]]
		}
		return sets[i] < sets[j]
	})
	if len(sets) > maxSetLines {
		sets = sets[:maxSetLines]
	}
	ml := MultiLine{Fmt: "axis", Unit: "tokens", Label: "median tokens a session starts with, by set of MCP servers called and week"}
	for _, w := range weeks[first:] {
		ml.Labels = append(ml.Labels, weekTag(w))
	}
	ml.Marks = marksOn(changes(ctx, f), ml.Labels)
	for k, set := range sets {
		ml.Series = append(ml.Series, LineSeries{Name: setName(set), Color: fmt.Sprintf("var(--series-%d)", k%8+1), Values: cell[set][first:]})
	}

	week := weeks[len(weeks)-1]
	var line HTML
	if len(sets) > 0 {
		top := sets[0]
		vals := cell[top]
		from, to := -1, len(weeks)-1
		for i := first; i < len(vals); i++ {
			if !math.IsNaN(vals[i]) {
				from = i
				break
			}
		}
		if from >= 0 && from < to && !math.IsNaN(vals[to]) {
			called := "no MCP server"
			if top != "" {
				called = setName(top)
			}
			line = HTML(fmt.Sprintf("Sessions that called %s started with <b>%s</b> tokens this week (median), against <b>%s</b> in %s · %s sessions this week.",
				esc(called), comma(int64(vals[to])), comma(int64(vals[from])), esc(weekTag(weeks[from])), comma(int64(sessionsOf(rows, week, top)))))
		}
	}
	moreSets, moreSessions := 0, 0
	for _, r := range rows {
		if r.Week != week {
			continue
		}
		if len(st.Rows) == maxSetRows && !r.NoMedian {
			moreSets++
			moreSessions += r.Sessions
			continue
		}
		row := BreakdownRow{Name: setName(r.Servers), Value: "—", Volume: comma(int64(r.Sessions)),
			Tip: people(r.People), Muted: r.NoMedian}
		if !r.NoMedian {
			row.Value, row.Bar = comma(r.StartP50), float64(r.StartP50)
		} else {
			row.Tip = fmt.Sprintf("sets under %d people each", fl)
		}
		st.Rows = append(st.Rows, row)
	}
	if moreSets > 0 {
		st.Rows = append(st.Rows, BreakdownRow{Name: fmt.Sprintf("%d more sets", moreSets), Value: "—", Muted: true,
			Volume: comma(int64(moreSessions)), Tip: fmt.Sprintf("each at or above %d people", fl)})
	}
	st.Rows = scaleBars(st.Rows)
	note := fmt.Sprintf("Sessions record the MCP servers they called, not the ones they loaded: a set is the servers used. A set fewer than %d people used in a week folds into “other sets”, with no median.", fl)
	return ml, line, st, note
}

// sessionsOf is the sessions of one set in one week, 0 when the set has no row.
func sessionsOf(rows []domain.MCPSetWeek, week domain.Week, set string) int {
	for _, r := range rows {
		if r.Week == week && r.Servers == set && !r.NoMedian {
			return r.Sessions
		}
	}
	return 0
}
