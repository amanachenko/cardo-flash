package ui

// The view builders: pure functions over the read ports, the floor and the week arithmetic
// (internal/app/rollup). Each builder answers exactly the screen named in UI.md and carries the
// volumes, the honest states and the approved copy into the view model.

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// Fetcher is the rollup read side the screens need (the rollup.Fetcher shape, declared by its
// consumer here per the port pattern). The SQLite adapter satisfies it.
type Fetcher interface {
	FleetSeries(ctx context.Context, from, to domain.Week) ([]domain.FleetWeek, error)
	Reach(ctx context.Context, week domain.Week) ([]domain.ArtifactWeek, error)
	ReachSeries(ctx context.Context, artifact, kind string, from, to domain.Week) ([]domain.ArtifactWeek, error)
	TeamWeeks(ctx context.Context, week domain.Week) ([]domain.TeamWeek, error)
	Delivery(ctx context.Context, week domain.Week) ([]domain.DeliveryWeek, error)
	PersonWeeks(ctx context.Context, pseudonym string, from, to domain.Week) ([]domain.PersonWeek, error)
	FirstUses(ctx context.Context, artifact, kind string) (map[string]domain.Week, error)
}

// VersionReader is the optional version_week read side: a store that has it can split the
// fleet by Claude Code version. Checked by type assertion, like SignalReader.
type VersionReader interface {
	VersionWeeks(ctx context.Context, from, to domain.Week) ([]domain.VersionWeek, error)
}

// AreaReader is the optional area_week read side.
type AreaReader interface {
	AreaWeeks(ctx context.Context, week domain.Week) ([]domain.AreaWeek, error)
}

// Enroller is the roster's read side plus the one assignment write (UI.md: POST /api/teams/roster
// assigns one team label). The rows carry code, team, last seen and sessions only.
type Enroller interface {
	EnrollmentSummary(ctx context.Context, week domain.Week) (domain.EnrollmentSummary, error)
	Roster(ctx context.Context) ([]RosterRow, error)
}

// SettingsReader reads the tunables the views need (floor, retention). SettingsStore satisfies it.
type SettingsReader interface {
	Get(ctx context.Context, key string) (string, error)
}

// The settings keys these builders read (SPEC: Settings).
const (
	KeyMinGroupSize = "min_group_size"
	KeyRetention    = "retention_days"
)

// seriesWeeks is the sparkline window: 12 weeks ending at the selected one.
const seriesWeeks = 12

// ---- helpers ------------------------------------------------------------------------------

// floor reads min_group_size (default 5, never below rollup.MinAllowedGroupSize = 5). The same
// holds on a demo database: one built by `cardo-flash import` holds real people's sessions.
func floor(ctx context.Context, s SettingsReader) int {
	if s == nil {
		return rollup.DefaultMinGroupSize
	}
	v, err := s.Get(ctx, KeyMinGroupSize)
	if err != nil {
		return rollup.DefaultMinGroupSize
	}
	return rollup.FloorOf(v)
}

// deliveryRows is the week's delivery rollup with the repository floor applied: every screen
// that names a repository reads it through here (P0-3).
func deliveryRows(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week) ([]domain.DeliveryWeek, error) {
	rows, err := f.Delivery(ctx, week)
	if err != nil {
		return nil, err
	}
	return rollup.Repos(rows, floor(ctx, s)), nil
}

// KeyDemoDB marks the demo database; live never carries it.
const KeyDemoDB = "demo_db"

// KeyDemoScenario names the invented scenario a demo database holds (`cardo-flash demo seed`);
// absent on imported transcripts and on live.
const KeyDemoScenario = "demo_scenario"

// KeyDemoMe is the pseudonym of the invented person whose private page an invented demo shows
// at /demo/me; absent on imported transcripts and on live, where only a person's own link opens
// their page.
const KeyDemoMe = "demo_me_pseudonym"

// WeekBefore reports whether week a is earlier than week b (ISO labels sort as strings).
func WeekBefore(a, b domain.Week) bool { return string(a) < string(b) }

// weekTag renders "2026-W45" as the short tag "W45".
func weekTag(w domain.Week) string {
	i := strings.IndexByte(string(w), '-')
	if i < 0 {
		return string(w)
	}
	return string(w)[i+1:]
}

// weekNumber renders "Week 45".
func weekNumber(w domain.Week) string { return "Week " + strings.TrimPrefix(weekTag(w), "W") }

// weekDates renders the week's date range ("3–9 November", "27 Oct–2 Nov"). Week arithmetic is
// on the Monday (rollup.Monday), never on label digits.
func weekDates(w domain.Week, long bool) string {
	m, err := rollup.Monday(w)
	if err != nil {
		return ""
	}
	sun := m.AddDate(0, 0, 6)
	if m.Month() == sun.Month() {
		if long {
			return fmt.Sprintf("%d–%d %s", m.Day(), sun.Day(), m.Month())
		}
		return fmt.Sprintf("%d–%d %s", m.Day(), sun.Day(), m.Month().String()[:3])
	}
	if long {
		return fmt.Sprintf("%d %s–%d %s", m.Day(), m.Month(), sun.Day(), sun.Month())
	}
	return fmt.Sprintf("%d %s–%d %s", m.Day(), m.Month().String()[:3], sun.Day(), sun.Month().String()[:3])
}

func money(v float64) string { return fmt.Sprintf("$%.2f", v) }

// moneyOrUnpriced names zero money while tokens ran as "unpriced models", never $0.00.
func moneyOrUnpriced(cost float64, turns int64) string {
	if cost == 0 && turns > 0 {
		return CopyUnpriced
	}
	return money(cost)
}
func oneDec(v float64) string { return fmt.Sprintf("%.1f", v) }
func comma(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	out := ""
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out += ","
		}
		out += s[i : i+1]
	}
	if neg {
		return "-" + out
	}
	return out
}
func pct(share float64) string { return fmt.Sprintf("%d%%", int(share*100+0.5)) }

// shareOf is people over active, rendered as the share column.
func shareOf(people, active int) string {
	if active <= 0 {
		return "—"
	}
	return pct(float64(people) / float64(active))
}

// esc escapes a name into a fragment.
func esc(s string) string { return html.EscapeString(s) }

// weeksBack returns the labels [from, to] inclusive (at most 52 apart).
func weeksBack(to domain.Week, n int) []domain.Week {
	from, err := rollup.AddWeeks(to, -n+1)
	if err != nil {
		return []domain.Week{to}
	}
	out := []domain.Week{from}
	for w := from; w != to; {
		next, err := rollup.AddWeeks(w, 1)
		if err != nil || len(out) > 52 {
			break
		}
		out = append(out, next)
		w = next
	}
	return out
}

// fleetByWeek fills every week in the window; a week with no rows is a zero week (the sparkline
// draws what happened, and the current week's measures say "not observed" where nothing exists).
func fleetByWeek(series []domain.FleetWeek, weeks []domain.Week) []domain.FleetWeek {
	byWeek := map[domain.Week]domain.FleetWeek{}
	for _, fw := range series {
		byWeek[fw.Week] = fw
	}
	out := make([]domain.FleetWeek, 0, len(weeks))
	for _, w := range weeks {
		fw := byWeek[w]
		fw.Week = w
		out = append(out, fw)
	}
	return out
}

// trendOf plucks one measure's 12-week values from the fleet series.
func trendOf(weeks []domain.Week, fleet []domain.FleetWeek, f func(domain.FleetWeek) float64) []float64 {
	out := make([]float64, 0, len(fleet))
	for _, fw := range fleet {
		out = append(out, f(fw))
	}
	return out
}

// ---- Overview -----------------------------------------------------------------------------

// OverviewView builds the first screen: eight numbers with sparklines and volumes, the insight
// strip, the top artifacts, the change columns, and the health line. An empty fleet renders the
// enroll empty state instead of a grid of zeros.
func OverviewView(ctx context.Context, clk port.Clock, f Fetcher, e Enroller, s SettingsReader, week domain.Week) (Overview, error) {
	return OverviewWithLayout(ctx, clk, f, e, s, week, nil)
}

// OverviewWithLayout is OverviewView with the widgets of the given layout instead of the saved
// one (nil: the saved one). The story checks read the Sponsor layout through it.
func OverviewWithLayout(ctx context.Context, clk port.Clock, f Fetcher, e Enroller, s SettingsReader, week domain.Week, layout []LayoutItem) (Overview, error) {
	weeks := weeksBack(week, seriesWeeks)
	series, err := f.FleetSeries(ctx, weeks[0], week)
	if err != nil {
		return Overview{}, err
	}
	fleet := fleetByWeek(series, weeks)
	cur := fleet[len(fleet)-1]
	prev := fleet[len(fleet)-2]

	sum, err := e.EnrollmentSummary(ctx, week)
	if err != nil {
		return Overview{}, err
	}

	v := Overview{
		WeekLabel: weekNumber(week),
		WeekDates: weekDates(week, true),
		Week:      week,
	}
	v.Sub = HTML(fmt.Sprintf("%s · <b>%s</b> active of <b>%s</b> enrolled · <b>%s</b> sessions",
		esc(weekDates(week, true)), comma(int64(cur.People)), comma(int64(sum.Enrolled)), comma(int64(cur.Sessions))))
	v.Empty = cur.Sessions == 0 && cur.Turns == 0 && cur.ToolCalls == 0
	v.HasEnrollments = sum.Enrolled > 0

	// Delivery facts the tiles show beside the numbers (opened PRs, median merge, repos).
	delRows, err := deliveryRows(ctx, f, s, week)
	if err != nil {
		return Overview{}, err
	}
	var fleetDel domain.DeliveryWeek
	repos := 0
	for _, d := range delRows {
		if d.Repo == "" {
			fleetDel = d
		} else {
			repos++
		}
	}

	v.Measures = overviewMeasures(cur, prev, sum, fleetDel, repos, week, fleet, weeks)
	v.Deltas = overviewDeltas(cur, prev)
	if !v.Empty {
		v.Insights = overviewInsights(cur, prev)
	}
	// Top artifacts and the change columns need the week's rows (the floor is applied there).
	rows, err := artifactRows(ctx, f, s, week, weeks, cur.People)
	if err != nil {
		return Overview{}, err
	}
	// The week's top artifacts: the team's own tools before Claude's built-in plumbing, then by
	// people and uses — never alphabetically, which put ccd_turn above the org's skills.
	cands := make([]ArtifactRow, 0, len(rows))
	for _, r := range rows {
		if !r.IsOther {
			cands = append(cands, r)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool {
		bi, bj := cands[i].Scope == rollup.ScopeBuiltin, cands[j].Scope == rollup.ScopeBuiltin
		if bi != bj {
			return !bi
		}
		if cands[i].People != cands[j].People {
			return cands[i].People > cands[j].People
		}
		return cands[i].Uses > cands[j].Uses
	})
	top := cands
	if len(top) > 6 {
		top = top[:6]
	}
	v.Top = top
	var prevRows []domain.ArtifactRow
	if prevReach, err := f.Reach(ctx, prev.Week); err == nil {
		prevRows = rollup.Artifacts(prevReach, floor(ctx, s))
	}
	v.Changed = changedColumns(rows, prevRows, sum, floor(ctx, s))

	v.Health = healthBlock(ctx, clk, s, cur)
	v.Work = workView(ctx, f, week)
	// The strongest lever in the data: spend follows the context a session carries.
	if v.Work != nil && v.Work.LongShare >= 0.3 && !v.Empty {
		v.Insights = append(v.Insights, Insight{Tone: "warn", Icon: "i-database", Title: "Long contexts drive spend",
			Text: fmt.Sprintf("Prompts that started over 400K tokens: %s of prompts, %s of spend. /compact or a fresh session resets the context.",
				pct(v.Work.LongPrompts), pct(v.Work.LongShare)),
			Measure: KeySpend, Href: "/spend?week=" + string(week)})
	}
	v.Insights = rankInsights(v.Insights)
	v.Sub = headline(week, cur, sum, v.Work)

	// The widgets the owner picked (the default layout is the fixed Overview above).
	env := &widgetEnv{ctx: ctx, clk: clk, f: f, s: s, week: week, weeks: weeks, fleet: fleet, sum: sum, ov: &v, floor: floor(ctx, s), rows: rows}
	v.Layout = layout
	if v.Layout == nil {
		v.Layout = savedLayout(ctx, s)
	}
	v.Widgets, v.Runs = buildWidgets(env, v.Layout)
	return v, nil
}

// overviewMeasures builds the eight tiles, each with its volume beside it. Every rate (failed
// / 100, loops / 100, cost per commit) carries the count it was computed from.
func overviewMeasures(cur, prev domain.FleetWeek, sum domain.EnrollmentSummary, del domain.DeliveryWeek, repos int, week domain.Week, fleet []domain.FleetWeek, weeks []domain.Week) []Measure {
	mk := func(key, icon, color, soft, label, sub, def, href string, trend []float64) Measure {
		// Every tile drills into its own measure page (opened in the drawer), except spend.
		href = "/measure/" + key
		if key == "spend" {
			href = "/spend" // one Spend page: its trend lives there
		}
		return Measure{Key: key, Icon: icon, Color: color, Soft: soft, Label: label, Sub: sub, Def: def, Href: href, Trend: trend, DeltaIcon: "i-minus", Primary: Primary[key]}
	}
	var out []Measure

	// 1. Active people.
	m := mk(KeyActive, "i-users", "var(--series-1)", "var(--series-1-soft)",
		"Active people", "Enrolled, seen this week",
		"Active people: counted from enrollment and a session in the week; no per-person view.", "#overview",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 { return float64(w.People) }))
	m.Value = float64(cur.People)
	m.Unit = UnitCount
	m.Volume = float64(sum.Enrolled)
	m.VolumeLabel = "enrolled"
	m.ValueText = strconv.Itoa(cur.People)
	m.Vol = HTML(fmt.Sprintf("<b>%s</b> enrolled · %s no data", comma(int64(sum.Enrolled)), comma(int64(sum.NoData))))
	m.DeltaText = fmt.Sprintf("%+d vs W%s", cur.People-prev.People, strings.TrimPrefix(weekTag(prev.Week), "W"))
	m.DeltaIcon = dirIcon(float64(cur.People - prev.People))
	out = append(out, m)

	// 2. Sessions.
	m = mk(KeySessions, "i-activity", "var(--series-2)", "var(--series-2-soft)",
		"Sessions", "Units of work",
		"Sessions: one Claude Code session; turns are the volume behind it.", "#overview",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 { return float64(w.Sessions) }))
	m.Value = float64(cur.Sessions)
	m.Unit = UnitCount
	m.Volume = float64(cur.Turns)
	m.VolumeLabel = "turns"
	m.ValueText = comma(int64(cur.Sessions))
	m.Vol = HTML(fmt.Sprintf("<b>%s</b> active · %s turns", comma(int64(cur.People)), comma(int64(cur.Turns))))
	m.DeltaText, m.DeltaGood, m.DeltaBad = deltaPct(float64(cur.Sessions), float64(prev.Sessions), prev.Sessions >= minPrevSessions, false, prev.Week)
	m.DeltaIcon = dirIcon(float64(cur.Sessions - prev.Sessions))
	out = append(out, m)

	// 3. Spend. Zero money with turns reads "unpriced models"; estimated money is named.
	m = mk(KeySpend, "i-dollar", "var(--series-3)", "var(--series-3-soft)",
		"Spend", "Est. share included",
		"Spend: model cost at the bundled or synced price table; unpriced models are never $0.00.", "#overview",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 { return w.CostUSD }))
	m.Value = cur.CostUSD
	m.Unit = UnitUSD
	m.Volume = float64(cur.Turns)
	m.VolumeLabel = "turns"
	m.Estimated = cur.CostEstimatedUSD > 0
	m.ValueText = money(cur.CostUSD)
	switch {
	case cur.CostUSD == 0 && cur.Turns > 0:
		m.Unpriced = true
		m.ValueText = "—" // zero money with tokens is "unpriced models", never $0.00
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> · %s turns", CopyUnpriced, comma(int64(cur.Turns))))
	case cur.CostEstimatedUSD > 0:
		share := 0.0
		if cur.CostUSD > 0 {
			share = cur.CostEstimatedUSD / cur.CostUSD
		}
		m.Vol = HTML(fmt.Sprintf("est. <b>%s</b> (%s) · %s turns", money(cur.CostEstimatedUSD), pct(share), comma(int64(cur.Turns))))
	default:
		m.Vol = HTML(fmt.Sprintf("%s turns", comma(int64(cur.Turns))))
	}
	m.DeltaText, m.DeltaGood, m.DeltaBad = deltaPct(cur.CostUSD, prev.CostUSD, prev.Sessions >= minPrevSessions, false, prev.Week)
	m.DeltaIcon = dirIcon(cur.CostUSD - prev.CostUSD)
	out = append(out, m)

	// 4. Commits.
	m = mk(KeyCommits, "i-commit", "var(--series-4)", "var(--series-4-soft)",
		"Commits", "Made from Claude Code",
		"Commits: git commits made from Claude Code sessions this week; per-repository detail needs a git adapter (Delivery).", "/delivery",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 { return float64(w.Commits) }))
	m.Value = float64(cur.Commits)
	m.Unit = UnitCount
	m.Volume = float64(cur.Sessions)
	m.VolumeLabel = "sessions"
	m.ValueText = comma(int64(cur.Commits))
	m.Vol = HTML(fmt.Sprintf("<b>%s</b> sessions", comma(int64(cur.Sessions))))
	if repos > 0 {
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> sessions · %d repos", comma(int64(cur.Sessions)), repos))
	}
	m.DeltaText, m.DeltaGood, m.DeltaBad = deltaPct(float64(cur.Commits), float64(prev.Commits), prev.Commits >= minPrevCommits, false, prev.Week)
	m.DeltaIcon = dirIcon(float64(cur.Commits - prev.Commits))
	out = append(out, m)

	// 5. PRs merged. Volume: PRs opened; the median comes from the delivery rollup.
	m = mk(KeyPRs, "i-pr", "var(--series-5)", "var(--series-5-soft)",
		"PRs opened", "From Claude Code",
		"PRs opened: pull requests Claude Code created this week; merges and time to merge need a git adapter (Delivery).", "/delivery",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 { return float64(w.PRs) }))
	m.Value = float64(cur.PRs)
	m.Unit = UnitCount
	m.Volume = float64(cur.Sessions)
	m.VolumeLabel = "sessions"
	m.ValueText = comma(int64(cur.PRs))
	if del.PRMerged > 0 {
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> merged · median %sh", comma(int64(del.PRMerged)), oneDec(del.MedianMergeHours)))
	} else {
		m.Vol = HTML(fmt.Sprintf("merges <b>%s</b> · %s sessions", CopyNotObserved, comma(int64(cur.Sessions))))
	}
	m.DeltaText, m.DeltaGood, m.DeltaBad = deltaPct(float64(cur.PRs), float64(prev.PRs), prev.PRs >= minPrevPRs, false, prev.Week)
	m.DeltaIcon = dirIcon(float64(cur.PRs - prev.PRs))
	out = append(out, m)

	// 6. Cost per commit — a rate: commits are its volume; no commits is "not observed".
	m = mk(KeyCPC, "i-calculator", "var(--series-6)", "var(--series-6-soft)",
		"Cost per commit", "Spend ÷ commits",
		"Cost per commit: estimated spend divided by commits; lower is better.", "/delivery",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 {
			if w.Commits == 0 {
				return 0
			}
			return w.CostUSD / float64(w.Commits)
		}))
	m.Unit = UnitUSD
	m.Volume = float64(cur.Commits)
	m.VolumeLabel = "commits"
	m.Estimated = cur.CostEstimatedUSD > 0
	switch {
	case cur.Commits == 0:
		m.NotObserved = true
		m.ValueText = "—"
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> · %s spend", CopyNotObserved, money(cur.CostUSD)))
	case cur.CostUSD == 0 && cur.Turns > 0:
		m.NotObserved = true
		m.Unpriced = true
		m.ValueText = "—"
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> · %s commits", CopyUnpriced, comma(int64(cur.Commits))))
	default:
		m.Value = cur.CostUSD / float64(cur.Commits)
		m.ValueText = money(m.Value)
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> commits · %s spend", comma(int64(cur.Commits)), money(cur.CostUSD)))
	}
	if prev.Commits >= minPrevCommits && cur.Commits > 0 && !(cur.CostUSD == 0 && cur.Turns > 0) {
		m.DeltaText, m.DeltaGood, m.DeltaBad = deltaPct(cur.CostUSD/float64(cur.Commits), prev.CostUSD/float64(prev.Commits), true, true, prev.Week)
		m.DeltaIcon = dirIcon(cur.CostUSD/float64(cur.Commits) - prev.CostUSD/float64(prev.Commits))
	} else {
		m.DeltaText = "—"
	}
	out = append(out, m)

	// 7. Failed calls / 100 — a rate: tool calls are its volume.
	m = mk(KeyFailed, "i-alert", "var(--series-7)", "var(--series-7-soft)",
		"Failed calls / 100", "Per 100 tool calls",
		"Failed calls: tool calls that returned an error, per 100 calls; lower is better.", "#overview",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 {
			if w.ToolCalls == 0 {
				return 0
			}
			return 100 * float64(w.FailedCalls) / float64(w.ToolCalls)
		}))
	m.Unit = UnitPer100
	m.Volume = float64(cur.ToolCalls)
	m.VolumeLabel = "tool calls"
	if cur.ToolCalls == 0 {
		m.NotObserved = true
		m.ValueText = "—"
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> tool calls", CopyNotObserved))
	} else {
		m.Value = 100 * float64(cur.FailedCalls) / float64(cur.ToolCalls)
		m.ValueText = oneDec(m.Value)
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> tool calls", comma(int64(cur.ToolCalls))))
		m.DeltaText, m.DeltaGood, m.DeltaBad = deltaPct(m.Value, prevRate(prev.FailedCalls, prev.ToolCalls), prev.ToolCalls >= minPrevToolCalls, true, prev.Week)
		m.DeltaIcon = dirIcon(m.Value - prevRate(prev.FailedCalls, prev.ToolCalls))
	}
	out = append(out, m)

	// 8. Loops + compactions / 100 sessions — a rate: sessions are its volume.
	m = mk(KeyLoops, "i-repeat", "var(--series-8)", "var(--series-8-soft)",
		"Loops + compactions", "Per 100 sessions",
		"Retry loops plus context compactions, per 100 sessions; lower is better.", "#overview",
		trendOf(weeks, fleet, func(w domain.FleetWeek) float64 {
			if w.Sessions == 0 {
				return 0
			}
			return 100 * float64(w.Loops+w.Compactions) / float64(w.Sessions)
		}))
	m.Unit = UnitPer100
	m.Volume = float64(cur.Sessions)
	m.VolumeLabel = "sessions"
	if cur.Sessions == 0 {
		m.NotObserved = true
		m.ValueText = "—"
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> sessions", CopyNotObserved))
	} else {
		m.Value = 100 * float64(cur.Loops+cur.Compactions) / float64(cur.Sessions)
		m.ValueText = oneDec(m.Value)
		loops := int(cur.Loops)
		comp := int(cur.Compactions)
		m.Vol = HTML(fmt.Sprintf("<b>%s</b> sessions · %d loops · %d compactions", comma(int64(cur.Sessions)), loops, comp))
		prevV := prevRate(prev.Loops+prev.Compactions, prev.Sessions)
		m.DeltaText, m.DeltaGood, m.DeltaBad = deltaPct(m.Value, prevV, prev.Sessions >= minPrevSessions, true, prev.Week)
		m.DeltaIcon = dirIcon(m.Value - prevV)
	}
	out = append(out, m)
	return out
}

func prevRate(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return 100 * float64(part) / float64(whole)
}

// deltaPct renders "+2.3% vs W44". Lower is better when inverse is set. prevOK
// says whether last week had the volume to compare against; without it the delta is "—".
func deltaPct(cur, prev float64, prevOK, inverse bool, prevWeek domain.Week) (text string, good, bad bool) {
	c := compare(cur, prev, prevOK)
	if !c.ok() {
		return c.text(), false, false
	}
	good, bad = c.tone(inverse)
	return c.text() + " vs W" + strings.TrimPrefix(weekTag(prevWeek), "W"), good, bad
}

func dirIcon(d float64) string {
	switch {
	case d > 0:
		return "i-arrow-up"
	case d < 0:
		return "i-arrow-down"
	default:
		return "i-minus"
	}
}

func overviewDeltas(cur, prev domain.FleetWeek) []Delta {
	chip := func(label string, c change, inverse bool) Delta {
		good, bad := c.tone(inverse)
		return Delta{Text: label + " " + c.text(), Good: good, Bad: bad}
	}
	return []Delta{
		chip("people", compare(float64(cur.People), float64(prev.People), prev.People > 0), false),
		chip("spend", compare(cur.CostUSD, prev.CostUSD, prev.Sessions >= minPrevSessions), true),
		chip("commits", compare(float64(cur.Commits), float64(prev.Commits), prev.Commits >= minPrevCommits), false),
		chip("failed", compare(prevRate(cur.FailedCalls, cur.ToolCalls), prevRate(prev.FailedCalls, prev.ToolCalls), prev.ToolCalls >= minPrevToolCalls), true),
	}
}

// overviewInsights reads the week against the previous one. Every insight states what the
// numbers say, including when both move the same way, and none is drawn from a week too thin to
// compare with: then the strip says so once instead of inventing a trend.
func overviewInsights(cur, prev domain.FleetWeek) []Insight {
	pw := "W" + strings.TrimPrefix(weekTag(prev.Week), "W")
	var out []Insight

	// 1. Spend against work (sessions).
	spend := compare(cur.CostUSD, prev.CostUSD, prev.Sessions >= minPrevSessions)
	work := compare(float64(cur.Sessions), float64(prev.Sessions), prev.Sessions >= minPrevSessions)
	if spend.ok() && work.ok() {
		sp, wk := spend.pct(), work.pct()
		tone, title := "info", "Spend and work moved together"
		switch {
		case sp > 0 && wk < 0:
			tone, title = "bad", "Spend rose while work fell"
		case sp < 0 && wk > 0:
			tone, title = "good", "Spend fell while work grew"
		case sp-wk > steadyPct && sp > 0:
			tone, title = "warn", "Spend is growing faster than work"
		case wk-sp > steadyPct && wk > 0:
			tone, title = "good", "Work is growing faster than spend"
		case sp-wk > steadyPct:
			tone, title = "warn", "Work fell faster than spend"
		case wk-sp > steadyPct:
			tone, title = "good", "Spend fell faster than work"
		case sp < 0 && wk < 0:
			title = "Spend and work both fell"
		case sp > 0 && wk > 0:
			title = "Spend and work both grew"
		}
		out = append(out, Insight{Tone: tone, Icon: "i-activity", Title: title,
			Text:    fmt.Sprintf("Spend %s, sessions %s vs %s.", spend.text(), work.text(), pw),
			Measure: KeySpend})
	}

	// 2. Failures, in points per 100 calls: a rate's change is a difference, not a ratio of ratios.
	if cur.ToolCalls >= minPrevToolCalls && prev.ToolCalls >= minPrevToolCalls {
		now, was := prevRate(cur.FailedCalls, cur.ToolCalls), prevRate(prev.FailedCalls, prev.ToolCalls)
		d := now - was
		tone, title := "info", "Failures are steady"
		switch {
		case d >= steadyPoints:
			tone, title = "bad", "Failures are up"
		case d <= -steadyPoints:
			tone, title = "good", "Failures are down"
		}
		out = append(out, Insight{Tone: tone, Icon: "i-alert", Title: title,
			Text: fmt.Sprintf("%s failed per 100 calls, %s in %s (%+.1f pts), on %s calls.",
				oneDec(now), oneDec(was), pw, d, comma(int64(cur.ToolCalls))),
			Measure: KeyFailed})
	}

	// 3. Cost per commit.
	switch {
	case cur.Commits == 0:
		out = append(out, Insight{Tone: "info", Icon: "i-calculator", Title: "Cost per commit " + CopyNotObserved,
			Text: fmt.Sprintf("No commits observed this week on %s spend.", moneyOrUnpriced(cur.CostUSD, int64(cur.Turns))), Measure: KeyCPC})
	case cur.CostUSD == 0 && cur.Turns > 0:
		out = append(out, Insight{Tone: "info", Icon: "i-calculator", Title: "Cost per commit " + CopyUnpriced,
			Text: fmt.Sprintf("%s per commit on %s commits.", CopyUnpriced, comma(int64(cur.Commits))), Measure: KeyCPC})
	case cur.Commits >= minPrevCommits && prev.Commits >= minPrevCommits:
		cpc, pcpc := cur.CostUSD/float64(cur.Commits), prev.CostUSD/float64(prev.Commits)
		c := compare(cpc, pcpc, true)
		good, bad := c.tone(true)
		tone, title := "info", "Cost per commit is steady"
		if good {
			tone, title = "good", "Cost per commit is down"
		} else if bad {
			tone, title = "bad", "Cost per commit is up"
		}
		out = append(out, Insight{Tone: tone, Icon: "i-calculator", Title: title,
			Text: fmt.Sprintf("%s per commit, %s in %s (%s).", money(cpc), money(pcpc), pw, c.text()), Measure: KeyCPC})
	}

	if !(spend.ok() && work.ok()) && prev.Sessions < minPrevSessions {
		out = append([]Insight{{Tone: "info", Icon: "i-activity", Title: "Too little last week to compare",
			Text:    fmt.Sprintf("%s had %d sessions; changes show from %d.", pw, prev.Sessions, minPrevSessions),
			Measure: KeySessions}}, out...)
	}
	return out
}

// people renders "1 person" / "3 people".
func people(n int) string {
	if n == 1 {
		return "1 person"
	}
	return fmt.Sprintf("%d people", n)
}

// rankInsights keeps the three that most need a look: problems first, then warnings, then good
// news, then plain readings. Every insight gets the address it opens.
func rankInsights(in []Insight) []Insight {
	rank := map[string]int{"bad": 0, "warn": 1, "good": 2, "info": 3}
	sort.SliceStable(in, func(i, j int) bool { return rank[in[i].Tone] < rank[in[j].Tone] })
	for i := range in {
		if in[i].Href == "" {
			in[i].Href = "/measure/" + in[i].Measure
			if in[i].Measure == "spend" {
				in[i].Href = "/spend"
			}
		}
	}
	if len(in) > 3 {
		in = in[:3]
	}
	return in
}

// headline is the week in one sentence: what it cost, how much work, by how many.
func headline(week domain.Week, cur domain.FleetWeek, sum domain.EnrollmentSummary, w *WorkView) HTML {
	s := fmt.Sprintf("%s · <b>%s</b> on <b>%s</b> sessions by <b>%d</b> of %d people · <b>%s</b> commits",
		esc(weekDates(week, true)), moneyOrUnpriced(cur.CostUSD, int64(cur.Turns)), comma(int64(cur.Sessions)),
		cur.People, sum.Enrolled, comma(int64(cur.Commits)))
	if w != nil && len(w.Models) > 0 {
		s += " · mostly <b>" + esc(w.Models[0].Name) + "</b>"
	}
	return HTML(s)
}

// workView reads how the team worked this week, when the store records it.
func workView(ctx context.Context, f Fetcher, week domain.Week) *WorkView {
	sr, ok := f.(SignalReader)
	if !ok {
		return nil
	}
	w, err := sr.WorkFacts(ctx, week)
	if err != nil || (len(w.Models) == 0 && len(w.Surfaces) == 0 && w.WaitN == 0) {
		return nil
	}
	return workViewFrom(w)
}

// workViewFrom turns the week's work facts into rows the pages render.
func workViewFrom(w domain.WorkFacts) *WorkView {
	v := &WorkView{}
	var spend float64
	turns := 0
	for _, m := range w.Models {
		spend += m.Cost
		turns += m.Turns
	}
	for i, m := range w.Models {
		if i == 5 {
			break
		}
		right := "—"
		if spend > 0 {
			right = pct(m.Cost / spend)
		}
		sub := fmt.Sprintf("%s turns (%s) · %s", comma(int64(m.Turns)), pct(float64(m.Turns)/float64(max(turns, 1))), moneyOrUnpriced(m.Cost, int64(m.Turns)))
		v.Models = append(v.Models, ChangeRow{Href: "/spend", Name: m.Model, Sub: sub, Right: right})
	}
	total := 0
	for _, x := range w.Surfaces {
		total += x.Count
	}
	for _, x := range w.Surfaces {
		v.Surfaces = append(v.Surfaces, ChangeRow{Href: "/measure/sessions", Name: x.Name,
			Sub: fmt.Sprintf("%d sessions", x.Count), Right: pct(float64(x.Count) / float64(max(total, 1)))})
	}
	if w.WaitN > 0 {
		v.WaitLine = HTML(fmt.Sprintf("median <b>%s</b> · p90 <b>%s</b> agent time per prompt (first call to last), on <b>%s</b> prompts",
			duration(w.WaitP50MS), duration(w.WaitP90MS), comma(int64(w.WaitN))))
	}
	ptotal := 0
	for _, x := range w.Prompts {
		ptotal += x.Count
	}
	for _, x := range w.Prompts {
		v.Prompts = append(v.Prompts, ChangeRow{Href: "/measure/sessions", Name: x.Name,
			Sub: fmt.Sprintf("%s prompts", comma(int64(x.Count))), Right: pct(float64(x.Count) / float64(max(ptotal, 1)))})
	}
	for _, x := range w.APIErrors {
		v.Errors = append(v.Errors, ChangeRow{Href: "/measure/failed", Name: "HTTP " + x.Name, Sub: "API errors", Right: strconv.Itoa(x.Count)})
	}
	parts := make([]string, 0, len(w.Effort))
	for _, x := range w.Effort {
		parts = append(parts, fmt.Sprintf("%s %d", x.Name, x.Count))
	}
	if len(parts) > 0 {
		v.Effort = "Effort by session: " + strings.Join(parts, " · ")
	}
	var cspend float64
	cprompts := 0
	for _, c := range w.Context {
		cspend += c.Cost
		cprompts += c.Prompts
	}
	if cspend > 0 {
		for _, c := range w.Context {
			avg := 0.0
			if c.Prompts > 0 {
				avg = c.Cost / float64(c.Prompts)
			}
			v.Context = append(v.Context, ChangeRow{Href: "/spend", Name: c.Label,
				Sub: fmt.Sprintf("%s prompts · %s each", comma(int64(c.Prompts)), money(avg)), Right: pct(c.Cost / cspend)})
		}
		if last := w.Context[len(w.Context)-1]; last.Label == "over 400K" {
			v.LongShare, v.LongPrompts = last.Cost/cspend, float64(last.Prompts)/float64(max(cprompts, 1))
			v.ContextNote = fmt.Sprintf("Prompts that started over 400K tokens were %s of prompts and %s of spend.",
				pct(v.LongPrompts), pct(v.LongShare))
		}
	}
	return v
}

// frictionView reads the week's hook runs and permission denials, when the store records them.
func frictionView(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week) *FrictionView {
	sr, ok := f.(SignalReader)
	if !ok {
		return nil
	}
	fr, err := sr.Friction(ctx, week)
	if err != nil || (fr.HookRuns == 0 && fr.Decisions == 0) {
		return nil
	}
	fl := floor(ctx, s)
	v := &FrictionView{}
	if fr.HookRuns > 0 {
		v.HookLine = HTML(fmt.Sprintf("<b>%s</b> hook runs · <b>%s</b> spent · <b>%d</b> timed out · <b>%s</b> characters of context added",
			comma(int64(fr.HookRuns)), duration(fr.HookMS), fr.HookTimeouts, compact(fr.ContextChars)))
		var other domain.HookSource
		for _, h := range fr.Sources {
			if h.People < fl {
				other.Runs += h.Runs
				other.MS += h.MS
				other.Timeouts += h.Timeouts
				other.Chars += h.Chars
				continue
			}
			if len(v.Sources) < 5 {
				v.Sources = append(v.Sources, hookRow(h.Source, h))
			}
		}
		if other.Runs > 0 {
			v.Sources = append(v.Sources, hookRow(fmt.Sprintf("other (below %d people)", fl), other))
		}
	}
	if fr.Decisions > 0 {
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
		v.DenialLine = HTML(fmt.Sprintf("<b>%d</b> of <b>%s</b> tool calls stopped by a permission", denied, comma(int64(fr.Decisions))))
		if len(parts) > 0 {
			v.DenialLine += HTML(" · " + esc(strings.Join(parts, " · ")))
		}
		if fr.Prompted > 0 {
			v.DenialLine += HTML(fmt.Sprintf(" · <b>%s</b> permission prompts a person answered", comma(int64(fr.Prompted))))
		}
		for _, t := range rollup.DeniedTools(fr.DeniedTools, fl, 6) {
			name := t.Name
			if strings.HasPrefix(name, "mcp__") { // an MCP tool reads as its server
				if parts := strings.SplitN(name, "__", 3); len(parts) >= 2 {
					server := parts[1]
					if rest, ok := strings.CutPrefix(server, "plugin_"); ok {
						if i := strings.IndexByte(rest, '_'); i > 0 {
							rest = rest[i+1:] // plugin_<plugin>_<server> → <server>
						}
						server = rest
					}
					name = "mcp: " + server
				}
			}
			v.Tools = append(v.Tools, ChangeRow{Href: "/measure/failed", Name: name, Sub: "denied", Right: strconv.Itoa(t.Count)})
		}
	}
	return v
}

func hookRow(name string, h domain.HookSource) ChangeRow {
	sub := fmt.Sprintf("%s runs · %s", comma(int64(h.Runs)), compact(h.Chars)+" chars")
	if h.Timeouts > 0 {
		sub += fmt.Sprintf(" · %d timed out", h.Timeouts)
	}
	return ChangeRow{Href: "#overview", Name: name, Sub: sub, Right: duration(h.MS)}
}

// duration renders milliseconds as "850 ms", "4.2 s", "3.1 min" or "1.4 h".
func duration(ms int64) string {
	switch {
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 60_000:
		return fmt.Sprintf("%.1f s", float64(ms)/1000)
	case ms < 3_600_000:
		return fmt.Sprintf("%.1f min", float64(ms)/60_000)
	}
	return fmt.Sprintf("%.1f h", float64(ms)/3_600_000)
}

// compact renders a count as 950, 12.3K or 4.1M.
func compact(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 1_000_000:
		return fmt.Sprintf("%.1fK", float64(n)/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
}

// changedColumns reports this week's changes, not levels: artifacts that gained or lost people
// since last week, the ones that crossed the floor, and who joined. Org and home-grown names
// both count (built-ins are Claude Code's own plumbing); a home-grown name shows only at or above
// the floor, and one that fell below it says so without a number.
func changedColumns(rows []ArtifactRow, prevRows []domain.ArtifactRow, sum domain.EnrollmentSummary, fl int) Changed {
	var c Changed
	type moved struct {
		row   ChangeRow
		delta int
	}
	var up, down []moved
	var crossed []ChangeRow
	seen := map[string]bool{}
	for _, r := range rows {
		if r.IsOther || r.Scope == rollup.ScopeBuiltin {
			continue
		}
		seen[r.Kind+"\x00"+r.Name] = true
		if len(r.Trend) < 2 {
			continue
		}
		prev := int(r.Trend[len(r.Trend)-2])
		d := r.People - prev
		switch {
		case r.People >= fl && prev < fl:
			// No change figure: it would give last week's count under the floor back.
			crossed = append(crossed, ChangeRow{Href: r.Href, Name: r.Name, Kind: r.Kind,
				Sub: fmt.Sprintf("%s · crossed the floor of %d", r.Kind, fl), Right: fmt.Sprint(r.People)})
		case d > 0:
			up = append(up, moved{ChangeRow{Href: r.Href, Name: r.Name, Kind: r.Kind,
				Sub: fmt.Sprintf("%s · %s now", r.Kind, people(r.People)), Right: fmt.Sprintf("+%d", d)}, d})
		case d < 0:
			down = append(down, moved{ChangeRow{Href: r.Href, Name: r.Name, Kind: r.Kind,
				Sub: fmt.Sprintf("%s · %s now", r.Kind, people(r.People)), Right: fmt.Sprintf("−%d", -d)}, -d})
		}
	}
	// Named last week, gone from this week's named rows: no one used it, or it fell below the floor.
	for _, p := range prevRows {
		if p.Scope == rollup.ScopeOther || p.Scope == rollup.ScopeBuiltin || seen[p.Kind+"\x00"+p.Artifact] {
			continue
		}
		r := ArtifactRow{Name: p.Artifact, Kind: p.Kind}
		cr := ChangeRow{Href: rowHref(r), Name: p.Artifact, Kind: p.Kind, Sub: p.Kind + " · fell below the floor", Right: "—"}
		if p.Scope == rollup.ScopeOrg {
			cr.Sub, cr.Right = p.Kind+" · no one this week", fmt.Sprintf("−%d", p.People)
		}
		down = append(down, moved{cr, p.People})
	}
	sort.SliceStable(up, func(i, j int) bool { return up[i].delta > up[j].delta })
	sort.SliceStable(down, func(i, j int) bool { return down[i].delta > down[j].delta })
	c.Spread = append(c.Spread, crossed...)
	for _, m := range up {
		if len(c.Spread) == 3 {
			break
		}
		c.Spread = append(c.Spread, m.row)
	}
	if len(c.Spread) > 3 {
		c.Spread = c.Spread[:3]
	}
	for _, m := range down {
		if len(c.Quiet) == 3 {
			break
		}
		c.Quiet = append(c.Quiet, m.row)
	}
	if len(c.Spread) == 0 {
		c.SpreadNote = "No artifact gained people since last week."
	}
	if len(c.Quiet) == 0 {
		c.QuietNote = "No artifact lost people since last week."
	}
	joined := ChangeRow{Href: "/settings#settings-teams", Name: people(sum.JoinedWeek), Sub: "joined this week", Right: fmt.Sprintf("%d total", sum.Enrolled)}
	if sum.JoinedWeek == 0 {
		joined.Name, joined.Sub = "No one", "joined this week"
	}
	c.Enrolled = []ChangeRow{
		joined,
		{Href: "/settings#settings-teams", Name: people(sum.NoData), Sub: "enrolled, no data this week", Right: "roster →"},
		{Href: "/settings#settings-teams", Name: "Roster", Sub: "assign teams", Right: "open →"},
	}
	c.EnrollTotal = fmt.Sprintf("%d total", sum.Enrolled)
	return c
}

func healthBlock(ctx context.Context, clk port.Clock, s SettingsReader, cur domain.FleetWeek) Health {
	get := func(key string) string {
		if s == nil {
			return ""
		}
		v, _ := s.Get(ctx, key)
		return v
	}
	ts := func(v string) string {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || n <= 0 {
			return CopyNotObserved
		}
		return timeOfDay(n)
	}
	retention := "90 days"
	if v := get(KeyRetention); v != "" {
		retention = v + " days"
	}
	rows := []HealthRow{
		{Key: "Health", Value: HTML(fmt.Sprintf(
			"last hook <b>%s</b> · last OTLP batch <b>%s</b> · last git sync <b>%s</b> · last pricing sync <b>%s</b> · errors in 24 h <b>%d</b>",
			ts(get("ingest.last_hook_at")), ts(get("ingest.last_otlp_at")),
			ts(get("git.last_sync_at")), pricingSyncAgo(clk, get("pricing.last_sync_at")),
			errors24h(clk, get("ingest.last_reject_at"), get("ingest.rejected_batches"))))},
	}
	rollupAt := get("rollup.last_built_at")
	dataAsOf := ts(rollupAt)
	if dataAsOf == CopyNotObserved {
		dataAsOf = ts(get("ingest.last_hook_at"))
	}
	return Health{
		DataAsOf: dataAsOf,
		Volume: fmt.Sprintf("%s sessions this week · retention %s · weekly rollups kept forever",
			comma(int64(cur.Sessions)), retention),
		Rows: rows,
	}
}

// errors24h reports the reject counter when the last rejection is inside 24 h, else 0.
func errors24h(clk port.Clock, lastRejectAt, rejected string) int {
	n, err := strconv.ParseInt(strings.TrimSpace(lastRejectAt), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	if clk.Now().Unix()-n > 24*3600 {
		return 0
	}
	c, _ := strconv.Atoi(strings.TrimSpace(rejected))
	return c
}

// pricingSyncAgo renders "2 h ago" style from a unix timestamp.
func pricingSyncAgo(clk port.Clock, v string) string {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n <= 0 {
		return CopyNotObserved
	}
	return ago(clk.Now().Unix() - n)
}
