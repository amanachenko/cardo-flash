package ui

// The Spend and Workflow pages: what used to crowd the Overview, each on the page whose question
// it answers. Spend: where the money goes. Workflow: how the team works with the agent. Both read
// the same signals the Overview's insights come from; neither names a person.

import (
	"context"
	"fmt"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// SpendPage is /spend.
type SpendPage struct {
	Week      domain.Week
	WeekLabel string
	Sub       HTML
	Empty     bool
	// Trend is spend per week over the series window (what /measure/spend used to draw).
	Trend LineChart
	// TeamTable is spend by area, each area's teams under it, at or above the floor: spend with its
	// change on last week, the share of input read from cache, and the model calls behind it.
	TeamTable BreakdownTable
	TeamsNote string
	// Versions is the share of input read from cache by Claude Code version and week;
	// VersionTable is this week's versions with the requests behind each share.
	Versions MultiLine
	// VersionsLine names the versions that read clearly less from cache than the rest.
	VersionsLine HTML
	VersionTable BreakdownTable
	VersionsNote string
	// Start is the median tokens a session starts with by set of MCP servers called and week
	//; StartLine compares this week with the window's first; StartTable is this week's sets.
	Start      MultiLine
	StartLine  HTML
	StartTable BreakdownTable
	StartNote  string
	// ModelTable is this week's spend by model: the share of spend, with the model calls behind it.
	ModelTable BreakdownTable
}

// WorkflowPage is /workflow: how the work runs, by tool and step, never by team (friction is
// compared on tools, rules and repositories; a team's prompts and failures are not a column).
type WorkflowPage struct {
	Week      domain.Week
	WeekLabel string
	Sub       HTML
	Empty     bool
	// Loops is the repeated-failure block: retry loops (a run of three or more failed calls of one
	// tool, nothing in between) this week against last, and their weekly trend.
	LoopLine  HTML
	LoopTrend LineChart
	// LoopTable is the same loops by the tool that failed and the repository: fix the step.
	// A session with no commit reads "repository unknown" and comes last.
	LoopTable     BreakdownTable
	LoopStepsNote string
	// DenialLine is the tool calls a permission stopped, the prompts a person answered, and the time
	// spent waiting on prompts where an older enrollment measured it;
	// DenialTable is the stopped calls by tool.
	DenialLine  HTML
	DenialTable BreakdownTable
	// HookLine and HookTable are the time hooks added this week, by plugin; empty when no hook ran.
	HookLine  HTML
	HookTable BreakdownTable
}

// SpendView builds /spend for one week.
func SpendView(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week) (SpendPage, error) {
	v := SpendPage{Week: week, WeekLabel: weekNumber(week)}
	weeks := weeksBack(week, seriesWeeks)
	fleet, err := f.FleetSeries(ctx, weeks[0], week)
	if err != nil {
		return v, err
	}
	byWeek := fleetByWeek(fleet, weeks)
	cur, prev := byWeek[len(byWeek)-1], byWeek[len(byWeek)-2]
	v.Empty = cur.Turns == 0
	chg := compare(cur.CostUSD, prev.CostUSD, prev.Sessions >= minPrevSessions)
	est := ""
	if cur.CostEstimatedUSD > 0 && cur.CostUSD > 0 {
		est = fmt.Sprintf(" · %s estimated from token prices", pct(cur.CostEstimatedUSD/cur.CostUSD))
	}
	v.Sub = HTML(fmt.Sprintf("%s · <b>%s</b> on <b>%s</b> model calls · %s vs last week%s",
		esc(weekDates(week, true)), moneyOrUnpriced(cur.CostUSD, int64(cur.Turns)), comma(int64(cur.Turns)), esc(chg.text()), esc(est)))
	// The weekly trend, from the first week with spend: a flat line of empty weeks before the data
	// starts says nothing.
	var vals []float64
	var labels []string
	for _, fw := range byWeek {
		if len(vals) == 0 && fw.Turns == 0 {
			continue
		}
		vals = append(vals, fw.CostUSD)
		labels = append(labels, weekTag(fw.Week))
	}
	med := median(vals)
	v.Trend = LineChart{Values: vals, Labels: labels, Fmt: "money", Color: "var(--series-1)", Unit: "USD",
		Label: "spend per week", Ref: &med, Marks: marksOn(changes(ctx, f), labels), H: 220}
	v.TeamTable, v.TeamsNote = spendTable(ctx, f, s, week)
	v.Versions, v.VersionsLine, v.VersionTable, v.VersionsNote = spendVersions(ctx, f, s, weeks)
	v.Start, v.StartLine, v.StartTable, v.StartNote = spendStartTokens(ctx, f, s, weeks)
	v.Versions.H, v.Start.H = 220, 220

	sr, ok := f.(SignalReader)
	if !ok {
		return v, nil
	}
	w, err := sr.WorkFacts(ctx, week)
	if err != nil {
		return v, err
	}
	v.ModelTable = modelTable(w.Models)
	return v, nil
}

// modelTable is spend by model: each model's share of the week's spend, the model calls behind
// it, and the spend itself on hover. Five models at most; the rest are one muted row.
func modelTable(models []domain.ModelRow) BreakdownTable {
	t := BreakdownTable{NameHead: "Model", ValueHead: "Share of spend", VolumeHead: "Model calls"}
	var spend float64
	for _, m := range models {
		spend += m.Cost
	}
	var rest domain.ModelRow
	for i, m := range models {
		if i >= 5 {
			rest.Cost += m.Cost
			rest.Turns += m.Turns
			continue
		}
		t.Rows = append(t.Rows, modelRow(m.Model, m, spend, false))
	}
	if rest.Turns > 0 {
		t.Rows = append(t.Rows, modelRow(fmt.Sprintf("%d more models", len(models)-5), rest, spend, true))
	}
	return t
}

func modelRow(name string, m domain.ModelRow, spend float64, muted bool) BreakdownRow {
	r := BreakdownRow{Name: name, Value: "—", Volume: comma(int64(m.Turns)), Muted: muted,
		Tip: moneyOrUnpriced(m.Cost, int64(m.Turns))}
	if spend > 0 {
		r.Value, r.Bar = pct(m.Cost/spend), m.Cost/spend
	}
	return r
}

// WorkflowView builds /workflow for one week.
func WorkflowView(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week) (WorkflowPage, error) {
	v := WorkflowPage{Week: week, WeekLabel: weekNumber(week)}
	weeks := weeksBack(week, 2)
	fleet, err := f.FleetSeries(ctx, weeks[0], week)
	if err != nil {
		return v, err
	}
	byWeek := fleetByWeek(fleet, weeks)
	cur := byWeek[len(byWeek)-1]
	v.Empty = cur.Sessions == 0
	v.Sub = HTML(fmt.Sprintf("%s · <b>%s</b> sessions · <b>%s</b> tool calls · <b>%s</b> failed per 100",
		esc(weekDates(week, true)), comma(int64(cur.Sessions)), comma(int64(cur.ToolCalls)), oneDec(prevRate(cur.FailedCalls, cur.ToolCalls))))
	v.LoopLine, v.LoopTrend = loopsView(ctx, f, week)
	if v.LoopLine != "" {
		v.LoopTable, v.LoopStepsNote = loopSteps(ctx, f, s, week)
	}
	sr, ok := f.(SignalReader)
	if !ok {
		return v, nil
	}
	fr, err := sr.Friction(ctx, week)
	if err != nil {
		return v, err
	}
	v.DenialLine, v.DenialTable = denials(fr, cur, floor(ctx, s))
	v.HookLine, v.HookTable = hookTime(fr, floor(ctx, s))
	return v, nil
}

// denials is Workflow's permission friction: the tool calls a permission stopped, by whom (a
// rule, the person, auto mode), the time spent waiting on prompts, and the stopped calls by tool.
// In an auto-mode fleet few calls stop or wait, so a low number here is not a success on its own.
func denials(fr domain.Friction, cur domain.FleetWeek, fl int) (HTML, BreakdownTable) {
	t := BreakdownTable{NameHead: "Tool", ValueHead: "Stopped", Empty: "No tool call was stopped by a permission this week."}
	if fr.Decisions == 0 {
		return "", t
	}
	denied := 0
	parts := make([]string, 0, len(fr.Denials))
	for _, d := range fr.Denials {
		denied += d.Count
		label := map[string]string{"config": "by rules", "user": "by people", "auto": "by auto mode"}[d.Name]
		if label == "" {
			label = "other"
		}
		parts = append(parts, fmt.Sprintf("%d %s", d.Count, label))
	}
	line := fmt.Sprintf("<b>%s</b> of <b>%s</b> tool calls stopped by a permission", comma(int64(denied)), comma(int64(fr.Decisions)))
	if len(parts) > 0 {
		line += " (" + esc(strings.Join(parts, ", ")) + ")"
	}
	if fr.Prompted > 0 {
		line += fmt.Sprintf(" · <b>%s</b> permission prompts a person answered", comma(int64(fr.Prompted)))
	}
	if cur.PermissionWaitMS > 0 {
		line += fmt.Sprintf(" · <b>%s</b> waiting on permission prompts", duration(cur.PermissionWaitMS))
	}
	tools := rollup.DeniedTools(fr.DeniedTools, fl, 6)
	top := 0
	for _, d := range tools {
		top = max(top, d.Count)
	}
	for _, d := range tools {
		t.Rows = append(t.Rows, BreakdownRow{Name: toolName(d.Name), Value: comma(int64(d.Count)),
			Bar: float64(d.Count) / float64(max(top, 1))})
	}
	return HTML(line), t
}

// toolName reads an MCP tool as its server ("mcp__plugin_acme_jira__search" → "mcp: jira").
func toolName(name string) string {
	if !strings.HasPrefix(name, "mcp__") {
		return name
	}
	parts := strings.SplitN(name, "__", 3)
	if len(parts) < 2 {
		return name
	}
	server := parts[1]
	if rest, ok := strings.CutPrefix(server, "plugin_"); ok {
		if i := strings.IndexByte(rest, '_'); i > 0 {
			rest = rest[i+1:] // plugin_<plugin>_<server> → <server>
		}
		server = rest
	}
	return "mcp: " + server
}

// hookTime is the time hooks added this week, by plugin: a source fewer than floor people ran
// folds into one muted "other" row. Hooks cost waiting, not tokens.
func hookTime(fr domain.Friction, fl int) (HTML, BreakdownTable) {
	t := BreakdownTable{NameHead: "Plugin", ValueHead: "Time added", VolumeHead: "Runs"}
	if fr.HookRuns == 0 {
		return "", t
	}
	line := HTML(fmt.Sprintf("<b>%s</b> hook runs added <b>%s</b> of waiting this week · <b>%d</b> timed out",
		comma(int64(fr.HookRuns)), duration(fr.HookMS), fr.HookTimeouts))
	var other domain.HookSource
	var shown []domain.HookSource
	for _, h := range fr.Sources {
		if h.People < fl || len(shown) == 5 {
			other.Runs += h.Runs
			other.MS += h.MS
			other.Timeouts += h.Timeouts
			other.Chars += h.Chars
			continue
		}
		shown = append(shown, h)
	}
	row := func(name string, h domain.HookSource, muted bool) BreakdownRow {
		tip := compact(h.Chars) + " characters of context added"
		if h.Timeouts > 0 {
			tip += fmt.Sprintf(" · %d timed out", h.Timeouts)
		}
		return BreakdownRow{Name: name, Bar: float64(h.MS), Value: duration(h.MS), Volume: comma(int64(h.Runs)), Tip: tip, Muted: muted}
	}
	for _, h := range shown {
		t.Rows = append(t.Rows, row(h.Source, h, false))
	}
	if other.Runs > 0 {
		t.Rows = append(t.Rows, row(fmt.Sprintf("other (below %d people)", fl), other, true))
	}
	t.Rows = scaleBars(t.Rows)
	return line, t
}

// loopsView is Workflow's repeated-failure block: a test that fails until it passes, a command
// retried in a row. Loops count runs, so one flaky command shows as a rise here before it shows
// in the failure rate.
func loopsView(ctx context.Context, f Fetcher, week domain.Week) (HTML, LineChart) {
	weeks := weeksBack(week, 8)
	fleet, err := f.FleetSeries(ctx, weeks[0], week)
	if err != nil {
		return "", LineChart{}
	}
	byWeek := fleetByWeek(fleet, weeks)
	var vals []float64
	var labels []string
	for _, fw := range byWeek {
		if len(vals) == 0 && fw.Sessions == 0 {
			continue
		}
		vals = append(vals, float64(fw.Loops))
		labels = append(labels, weekTag(fw.Week))
	}
	cur, prev := byWeek[len(byWeek)-1], byWeek[len(byWeek)-2]
	if cur.Sessions == 0 {
		return "", LineChart{}
	}
	line := HTML(fmt.Sprintf("<b>%d</b> retry loops this week, <b>%d</b> last week, on %s tool calls",
		cur.Loops, prev.Loops, comma(int64(cur.ToolCalls))))
	med := median(vals)
	trend := LineChart{Values: vals, Labels: labels, Fmt: "int", Color: "var(--series-1)", Unit: "loops",
		Label: "retry loops per week", Ref: &med, Marks: marksOn(changes(ctx, f), labels), H: 220}
	return line, trend
}
