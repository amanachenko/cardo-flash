package ui

// The remaining screens: Artifacts, Artifact detail, the measure detail pages, Settings and the
// private /me. Same rules as view.go — volumes beside rates, honest states, the floor applied
// here and never in the reader.

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/adoption"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// ---- shared presentation helpers -----------------------------------------------------------

// timeOfDay renders a unix timestamp as a clock badge ("14:02").
func timeOfDay(unix int64) string {
	return time.Unix(unix, 0).UTC().Format("15:04")
}

// ago renders a duration in seconds as "2 h ago" / "just now".
func ago(sec int64) string {
	switch {
	case sec < 60:
		return "just now"
	case sec < 3600:
		return fmt.Sprintf("%d min ago", sec/60)
	case sec < 86400:
		return fmt.Sprintf("%d h ago", sec/3600)
	default:
		return fmt.Sprintf("%d d ago", sec/86400)
	}
}

// lastSeen renders a roster "last seen" cell: today shows the clock, yesterday says so.
func lastSeen(now, at int64) string {
	if at <= 0 {
		return CopyNotObserved
	}
	nowDay := time.Unix(now, 0).UTC().Truncate(24 * time.Hour)
	atDay := time.Unix(at, 0).UTC().Truncate(24 * time.Hour)
	days := int(nowDay.Sub(atDay).Hours() / 24)
	switch {
	case days <= 0:
		return timeOfDay(at)
	case days == 1:
		return "yesterday"
	default:
		return time.Unix(at, 0).UTC().Format("2 Jan")
	}
}

// scopeText is the origin pill's label; 'other' is the fold, never a name.
func scopeText(scope string) string {
	switch scope {
	case rollup.ScopeOrg:
		return "Org"
	case rollup.ScopeHome:
		return "Home-grown"
	case ScopeThird:
		return "Third-party"
	case rollup.ScopeBuiltin:
		return "Built-in"
	default:
		return "folded"
	}
}

// firstTag renders a first week ("2026-W38" -> "W38"); none is "—".
func firstTag(w domain.Week) string {
	if w == "" {
		return "—"
	}
	return weekTag(w)
}

// SignalReader is the optional read side of attributed spend and skill availability. The sqlite
// store implements it; a Fetcher without it leaves the columns at "—".
type SignalReader interface {
	ArtifactSignals(ctx context.Context, week domain.Week) (map[string]domain.ArtifactSignal, error)
	Friction(ctx context.Context, week domain.Week) (domain.Friction, error)
	WorkFacts(ctx context.Context, week domain.Week) (domain.WorkFacts, error)
}

// fillSignals sets each named row's attributed spend and, for skills, adoption: the people who
// used it out of the people who had it in context.
func fillSignals(ctx context.Context, f Fetcher, week domain.Week, rows []ArtifactRow) {
	for i := range rows {
		rows[i].Cost, rows[i].Adoption = "—", "—"
	}
	sr, ok := f.(SignalReader)
	if !ok {
		return
	}
	sig, err := sr.ArtifactSignals(ctx, week)
	if err != nil {
		return
	}
	for i := range rows {
		r := &rows[i]
		if r.IsOther {
			continue
		}
		kind := r.Kind
		x, ok := sig[kind+"\x00"+r.Name]
		if !ok && kind == "mcp" {
			x, ok = sig["mcp\x00"+r.Name]
		}
		if ok && x.CostUSD > 0 {
			r.Cost, r.CostUSD = money(x.CostUSD), x.CostUSD
		}
		if (kind == "skill" || kind == "plugin") && x.AvailablePeople > 0 {
			r.Adoption = fmt.Sprintf("%d of %d", r.People, x.AvailablePeople)
		}
	}
}

// rowHref is the artifact detail address (UI.md: /artifacts/{kind}/{name}).
func rowHref(r ArtifactRow) string {
	if r.IsOther {
		return "/artifacts/aggregate/other"
	}
	return "/artifacts/" + url.PathEscape(r.Kind) + "/" + url.PathEscape(r.Name)
}

// artifactRows builds the week's artifact rows the screens render: the floor applied, the fold
// into 'other', and each named row's 12-week people sparkline. The active count is the share
// denominator. Twelve cheap week queries beat one unindexed scan; every read stays a covering
// SEARCH (the page contract in BENCH.md).
func artifactRows(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, weeks []domain.Week, active int) ([]ArtifactRow, error) {
	reach, err := f.Reach(ctx, week)
	if err != nil {
		return nil, err
	}
	fl := floor(ctx, s)
	rows := rollup.Artifacts(reach, fl)
	tp := thirdPartyPattern(ctx, s)

	// The floor holds per week, as on the artifact's own page: a week a home-grown name had
	// fewer than fl people reads 0 in its sparkline, even when the name is shown this week.
	// Otherwise the early weeks of a spreading artifact would count its author.
	byWeek := map[domain.Week]map[string]int{}
	for _, w := range weeks {
		rw, err := f.Reach(ctx, w)
		if err != nil {
			continue
		}
		m := map[string]int{}
		for _, r := range rw {
			if r.IsBuiltin || r.IsOrg || r.People >= fl {
				m[r.Artifact+"\x00"+r.Kind] = r.People
			}
		}
		byWeek[w] = m
	}

	out := make([]ArtifactRow, 0, len(rows))
	for _, r := range rows {
		scope := shownScope(r.Scope, r.Artifact, tp)
		row := ArtifactRow{
			Name: r.Artifact, Kind: r.Kind, Scope: scope, ScopeText: scopeText(scope),
			KindIcon: kindIcon(r.Kind), People: r.People, Uses: r.Uses,
			Share: shareOf(r.People, active), First: firstTag(r.FirstWeek),
			IsOther: r.Scope == rollup.ScopeOther, Folded: r.Folded,
		}
		if row.IsOther {
			if r.Folded > 0 {
				row.Kind = fmt.Sprintf("%d artifacts", r.Folded)
			}
			row.First = "—"
		} else if r.FirstWeek == "" {
			row.First = "—"
		}
		row.Href = rowHref(row) + "?week=" + url.QueryEscape(string(week))
		if !row.IsOther {
			key := row.Name + "\x00" + row.Kind
			trend := make([]float64, 0, len(weeks))
			for _, w := range weeks {
				trend = append(trend, float64(byWeek[w][key]))
			}
			row.Trend = trend
			row.Dead = deadIn4Weeks(trend)
		}
		out = append(out, row)
	}
	fillSignals(ctx, f, week, out)
	return out, nil
}

// deadIn4Weeks says an artifact is dead when nothing was used in the last four weeks (UI.md:
// filter dead = no use in 4 weeks).
func deadIn4Weeks(trend []float64) bool {
	if len(trend) == 0 {
		return true
	}
	tail := trend
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	for _, v := range tail {
		if v > 0 {
			return false
		}
	}
	return true
}

// ---- Artifacts ----------------------------------------------------------------------------

// ArtifactsOpts are the screen's URL knobs.
type ArtifactsOpts struct {
	Filter string // all | org | home | builtin | dead
	Search string
	Sort   string // name | kind | people | share | uses | first
	Dir    int    // 1 | -1
}

// ArtifactsView builds the artifacts screen: the floor applied, below-floor home-grown names
// folded into one 'other' row, filters, and the top-8 reach chart.
func ArtifactsView(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, opts ArtifactsOpts) (Artifacts, error) {
	weeks := weeksBack(week, seriesWeeks)
	fleet, err := f.FleetSeries(ctx, week, week)
	if err != nil {
		return Artifacts{}, err
	}
	active := 0
	if len(fleet) > 0 {
		active = fleet[0].People
	}
	out, err := artifactRows(ctx, f, s, week, weeks, active)
	if err != nil {
		return Artifacts{}, err
	}

	v := Artifacts{
		WeekLabel: weekNumber(week), Week: week, Filter: opts.Filter, Search: opts.Search,
		Note: HTML(FloorFootnote(floor(ctx, s)) + " Click a row for reach, before/after and related entities."),
	}
	v.Filters = filterChips(opts)
	v.Heads = sortHeads(opts)
	v.Rows = filterAndSort(out, opts)

	// The chart is the top 8 named rows by people this week.
	chart := append([]ArtifactRow{}, out...)
	sort.SliceStable(chart, func(i, j int) bool { return chart[i].People > chart[j].People })
	for _, r := range chart {
		if r.IsOther || r.People <= 0 {
			continue
		}
		v.Chart = append(v.Chart, BarItem{Label: r.Name, Value: float64(r.People)})
		if len(v.Chart) == 8 {
			break
		}
	}
	v.ChartNote = fmt.Sprintf("top %d · %s", len(v.Chart), weekTag(week))
	if len(v.Chart) == 0 {
		v.ChartEmpty = "No artifact above the floor this week."
	}
	fillAdoption(ctx, f, s, week, active, &v)
	return v, nil
}

// fillAdoption adds the adoption columns (used in 2+ sessions, four-week retention, new adopters)
// and the skill funnel, from the app-level adoption report — the floor is applied there, so a
// folded name's figures only ever reach the 'other' row.
func fillAdoption(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, active int, v *Artifacts) {
	for i := range v.Rows {
		v.Rows[i].Repeat, v.Rows[i].Retained, v.Rows[i].New = "—", "—", "—"
	}
	r, ok := f.(adoption.Reader)
	if !ok {
		return
	}
	rep, err := adoption.Adoption(ctx, r, floor(ctx, s), week, adoption.Options{})
	if err != nil {
		return
	}
	byKey := map[string]adoption.Artifact{}
	for _, a := range rep.Artifacts {
		byKey[a.Kind+"\x00"+a.Name] = a
	}
	for i := range v.Rows {
		row := &v.Rows[i]
		if row.IsOther {
			continue // the table folds by this week's users; the adoption fold differs, so no mix
		}
		a, found := byKey[row.Kind+"\x00"+row.Name]
		if !found {
			continue
		}
		row.Repeat, row.Retained, row.New = ofPeople(a.Repeat, a.Loaded), ofPeople(a.Retained, a.Cohort), "+"+strconv.Itoa(a.New)
		if a.New == 0 {
			row.New = "0"
		}
	}
	fu := rep.Funnel
	if fu.Installed == 0 && fu.Loaded == 0 {
		return
	}
	of := func(a, b int, what string) string {
		if b <= 0 {
			return "—"
		}
		return fmt.Sprintf("%s of %s", pct(float64(a)/float64(b)), what)
	}
	v.Funnel = []FunnelStep{
		{Label: "Installed", Value: float64(fu.Installed), Note: of(fu.Installed, active, "active")},
		{Label: "Loaded", Value: float64(fu.Loaded), Note: of(fu.Loaded, fu.Installed, "installed")},
		{Label: "Used 2+ sessions", Value: float64(fu.Repeat), Note: of(fu.Repeat, fu.Loaded, "loaded")},
		{Label: "Came back", Value: float64(fu.Returning), Note: of(fu.Returning, fu.Loaded, "loaded")},
	}
	v.FunnelNote = fmt.Sprintf("skills · %s · distinct people across every skill · %d active", weekTag(week), active)
}

// ofPeople renders "12 of 14" with "—" when the base is empty (a rate with its volume).
func ofPeople(n, of int) string {
	if of <= 0 {
		return "—"
	}
	return fmt.Sprintf("%d of %d", n, of)
}

func filterChips(opts ArtifactsOpts) []FilterChip {
	keys := []struct{ key, label string }{
		{"ours", "Org and home-grown"}, {"org", "Org"}, {"home", "Home-grown"}, {"third", "Third-party"}, {"builtin", "Built-in"}, {"dead", "Dead"}, {"all", "All"},
	}
	out := make([]FilterChip, 0, len(keys))
	for _, k := range keys {
		out = append(out, FilterChip{
			Key: k.key, Label: k.label, Active: opts.Filter == k.key || (opts.Filter == "" && k.key == "ours"),
			Href: artifactsHref(k.key, opts.Search, opts.Sort, opts.Dir),
		})
	}
	return out
}

func artifactsHref(filter, search, sortKey string, dir int) string {
	q := url.Values{}
	if filter != "" && filter != "ours" {
		q.Set("filter", filter)
	}
	if search != "" {
		q.Set("q", search)
	}
	if sortKey != "" {
		q.Set("sort", sortKey)
		q.Set("dir", strconv.Itoa(dir))
	}
	s := q.Encode()
	if s == "" {
		return "/artifacts"
	}
	return "/artifacts?" + s
}

func sortHeads(opts ArtifactsOpts) []SortHead {
	keys := []struct {
		key, label string
		right      bool
	}{
		{"name", "Artifact", false}, {"kind", "Kind", false}, {"", "Scope", false},
		{"people", "People this week", true}, {"share", "Share of active", true}, {"", "12 weeks", true},
	}
	out := make([]SortHead, 0, len(keys))
	for _, k := range keys {
		h := SortHead{Key: k.key, Label: k.label, Right: k.right}
		if k.key != "" {
			dir := 1
			if opts.Sort == k.key {
				if opts.Dir == -1 {
					h.Dir = "↓"
				} else {
					h.Dir = "↑"
					dir = -1 // next click toggles
				}
			}
			h.Href = artifactsHref(opts.Filter, opts.Search, k.key, dir)
		}
		out = append(out, h)
	}
	return out
}

func filterAndSort(rows []ArtifactRow, opts ArtifactsOpts) []ArtifactRow {
	out := rows[:0:0]
	for _, r := range rows {
		switch opts.Filter {
		case "", "ours":
			// The default: the organization's own artifacts and the people's. Claude Code's built-in
			// commands and subagents, and public tools, are a click away under their own filters.
			if r.Scope == rollup.ScopeBuiltin || r.Scope == ScopeThird {
				continue
			}
		case "org":
			if r.Scope != rollup.ScopeOrg {
				continue
			}
		case "home":
			if r.Scope != rollup.ScopeHome {
				continue
			}
		case "third":
			if r.Scope != ScopeThird {
				continue
			}
		case "builtin":
			if r.Scope != rollup.ScopeBuiltin {
				continue
			}
		case "dead":
			if !r.Dead {
				continue
			}
		}
		if opts.Search != "" {
			q := strings.ToLower(opts.Search)
			if !strings.Contains(strings.ToLower(r.Name+" "+r.Kind), q) {
				continue
			}
		}
		out = append(out, r)
	}
	if opts.Sort == "" {
		return out
	}
	dir := opts.Dir
	if dir == 0 {
		dir = 1
	}
	sort.SliceStable(out, func(i, j int) bool {
		var less bool
		switch opts.Sort {
		case "name":
			less = out[i].Name < out[j].Name
		case "kind":
			less = out[i].Kind < out[j].Kind
		case "share":
			less = out[i].People < out[j].People
		case "uses":
			less = out[i].Uses < out[j].Uses
		case "first":
			less = out[i].First < out[j].First
		default: // people
			less = out[i].People < out[j].People
		}
		if dir < 0 {
			return !less
		}
		return less
	})
	return out
}

// kindIcon maps an artifact kind to its sprite icon.
func kindIcon(kind string) string {
	switch kind {
	case "command":
		return "i-command"
	case "skill":
		return "i-spark"
	case "subagent":
		return "i-users"
	case "plugin":
		return "i-box"
	case "mcp":
		return "i-box"
	case "instructions":
		return "i-file"
	default:
		return "i-box"
	}
}

// ---- Artifact detail ----------------------------------------------------------------------

// ArtifactDetailView builds /artifacts/{kind}/{name}: reach with the first week marked, the
// before/after panel (per-person dots and the pooled median), and the volumes behind every
// number. The 'other' fold gets the aggregate page, never a name.
func ArtifactDetailView(ctx context.Context, clk port.Clock, f Fetcher, s SettingsReader, week domain.Week, kind, name string) (ArtifactDetail, error) {
	v := ArtifactDetail{
		Name: name, Kind: kind, Week: week,
		WeekLabel:    weekNumber(week),
		Note:         HTML(ArtifactsNote(floor(ctx, s))),
		SessionsHref: "/measure/sessions",
	}
	if name == "other" || kind == "aggregate" {
		return aggregateDetail(ctx, f, s, week, v)
	}

	weeks := weeksBack(week, seriesWeeks)
	reach, err := f.ReachSeries(ctx, name, kind, weeks[0], week)
	if err != nil {
		return ArtifactDetail{}, err
	}
	// A home-grown name below the floor answers exactly as a name nobody used: one page for
	// both. Two different answers would let anyone typing names into the address learn which
	// small artifacts exist, and so what one person installed.
	fr := floor(ctx, s)
	if len(reach) == 0 {
		return notFoundDetail(v), nil
	}
	cur := reach[len(reach)-1]
	if !cur.IsBuiltin && !cur.IsOrg && cur.People < fr {
		return notFoundDetail(v), nil
	}

	fleet, err := f.FleetSeries(ctx, weeks[0], week)
	if err != nil {
		return ArtifactDetail{}, err
	}
	activeByWeek := map[domain.Week]int{}
	for _, fw := range fleet {
		activeByWeek[fw.Week] = fw.People
	}

	shown := shownScope(scopeOf(cur), name, thirdPartyPattern(ctx, s))
	v.Sub = HTML(fmt.Sprintf("<b>%s</b> · %s · first used <b>%s</b> · <b>%d</b> people this week · <b>%s</b> uses",
		esc(kind), strings.ToLower(scopeText(shown)), esc(firstTag(cur.FirstWeek)),
		cur.People, comma(int64(cur.Uses))))
	v.ScopeText = strings.ToLower(scopeText(shown))
	v.FirstWeek = firstTag(cur.FirstWeek)
	v.ReachHint = fmt.Sprintf("People who used it each week; %d were active this week. The dotted lines are the organization's changes; hover a week to name them.", activeByWeek[week])

	// A continuous week axis from the first week with data: a week nobody used the artifact is
	// a zero on the line, not a gap the line jumps over as if the weeks were adjacent.
	peopleBy := make(map[domain.Week]int, len(reach))
	for _, r := range reach {
		peopleBy[r.Week] = r.People
	}
	// The floor holds per week, not only for the current one: a week the artifact was home-grown
	// and below the floor is hidden from the chart and the table, even when the name is shown
	// today (a command registered later, a skill that grew). Otherwise the early weeks of a
	// spreading artifact would count its author.
	nameable := make(map[domain.Week]bool, len(reach))
	for _, r := range reach {
		nameable[r.Week] = r.IsBuiltin || r.IsOrg || r.People >= fr
	}
	values := make([]float64, 0, len(weeks))
	labels := make([]string, 0, len(weeks))
	firstIdx := -1
	started := false
	for _, w := range weeks {
		if !started && (!nameable[w] || peopleBy[w] == 0) {
			continue
		}
		started = true
		if _, seen := nameable[w]; seen && !nameable[w] {
			continue // a below-floor week inside the series: no point, never a zero
		}
		if w == cur.FirstWeek && firstIdx < 0 {
			firstIdx = len(values)
		}
		values = append(values, float64(peopleBy[w]))
		labels = append(labels, weekTag(w))
	}
	med := median(values)
	var marks []ChartMark
	if firstIdx >= 0 {
		marks = append(marks, ChartMark{Index: firstIdx, Label: "first week anyone used it", Kind: "first"})
	}
	v.Reach = LineChart{
		Values: values, Labels: labels, Fmt: "int", Color: "var(--series-1)", Unit: "people",
		Label: "people using " + name, Ref: &med, Marks: append(marks, marksOn(changes(ctx, f), labels)...),
	}
	for _, r := range reach {
		row := ReachRow{
			Week: weekTag(r.Week), Dates: weekDates(r.Week, false), People: r.People,
			Share:  shareOf(r.People, activeByWeek[r.Week]),
			Volume: fmt.Sprintf("%d active", activeByWeek[r.Week]),
			First:  r.Week == cur.FirstWeek,
		}
		if !nameable[r.Week] {
			row.People, row.Share, row.Below = 0, "—", fmt.Sprintf("under %d", fr)
		}
		v.ReachRows = append(v.ReachRows, row)
	}

	// Before/after: four weeks before each person's first use against the four after.
	windows, err := rollup.FetchWindows(ctx, f, name, kind)
	if err != nil {
		return ArtifactDetail{}, err
	}
	ba := rollup.AssembleBeforeAfter(name, kind, windows)
	v.BA = buildBeforeAfter(ba, fr)
	v.BA.Warning = rolloutWarning(ctx, f, kind, name)
	goal := rolloutGoal(ctx, f, name, kind)
	if kind == "instructions" {
		v.Help = helpBefore(windows, fr, name, kind, goal, v.BA.Warning)
	} else {
		v.Help = helpWith(ctx, f, fr, week, cur.FirstWeek, name, kind, goal)
	}
	v.Stats = artifactStats(ctx, f, week, cur, name, kind, activeByWeek[week])
	changes := ArtifactChanges(ctx, f, kind, name)
	v.Stats = withLastChange(v.Stats, changes, week)
	v.ChangeLinks = changeLinks(changes, week)
	v.Registered = registered(ctx, f, name, kind)
	v.RolloutHref, v.ChangeHref = RegistryHref("rollout", kind, name), RegistryHref("change", kind, name)
	v.Decision = decisionLine(ctx, f, week, name, kind, cur.People, activeByWeek[week])
	v.Teams, v.TeamNote, v.Areas, v.AreaNote, v.AreaTable = adoptionGroups(ctx, f, s, week, name, kind)
	if kind == "instructions" && cur.IsOrg {
		v.Versions, v.VersionsNote, v.VersionTable = versionsByArea(ctx, f, s, week, name)
	}

	v.Volumes = []KV{
		{Key: "People", Val: HTML(fmt.Sprintf("%d of %d active (%s)", cur.People, activeByWeek[week], shareOf(cur.People, activeByWeek[week])))},
		{Key: "Uses", Val: HTML(fmt.Sprintf("%s this week", comma(int64(cur.Uses))))},
	}
	if ba.People < fr {
		return v, nil // pooled volumes of fewer people than the floor describe those people
	}
	v.Volumes = append(v.Volumes, []KV{
		{Key: "Tool calls", Val: HTML(fmt.Sprintf("%s before · %s after (4+4 weeks around first use)",
			comma(int64(ba.Volumes.ToolCallsBefore)), comma(int64(ba.Volumes.ToolCallsAfter))))},
		{Key: "Failed calls", Val: HTML(fmt.Sprintf("%d before · %d after", ba.Volumes.FailedBefore, ba.Volumes.FailedAfter))},
		{Key: "Cost (est.)", Val: HTML(fmt.Sprintf("%s before · %s after (cost_estimated)",
			money(ba.Volumes.CostUSDBefore), money(ba.Volumes.CostUSDAfter)))},
	}...)
	return v, nil
}

// RolloutLister is implemented by stores that keep the rollout list.
type RolloutLister interface {
	Rollouts(ctx context.Context) ([]RolloutRow, error)
}

// decisionLine gathers what an operator decides an artifact from, from the screens that used to
// hold it separately: the rollout entry (Settings), installed vs used (Artifacts), hook time and
// spend (Spend). A fact the store does not have is left out, never shown as zero.
func decisionLine(ctx context.Context, f Fetcher, week domain.Week, name, kind string, using, active int) []KV {
	var out []KV
	orgMCP := false // an MCP server rolled out to everyone: installed means the whole roster
	if rl, ok := f.(RolloutLister); ok {
		if rs, err := rl.Rollouts(ctx); err == nil {
			for _, r := range rs {
				if r.Artifact == name && r.Kind == kind {
					orgMCP = kind == "mcp" && r.Mode == "org"
					how := "rolled out to the org"
					if r.Mode == "chosen" {
						how = "chosen by teams (its spread is a vote)"
					}
					val := fmt.Sprintf("%s · %s", esc(r.Arrived), how)
					if r.Note != "" {
						val += " · " + esc(r.Note)
					}
					out = append(out, KV{Key: "Rollout", Val: HTML(val)})
				}
			}
		}
	}
	sr, ok := f.(SignalReader)
	if !ok {
		return out
	}
	used := fmt.Sprintf("<b>%d</b> of %d active this week", using, active)
	if ec, ok := f.(enrollmentCounter); ok && orgMCP {
		if sum, err := ec.EnrollmentSummary(ctx, week); err == nil && sum.Enrolled > 0 {
			out = append(out, KV{Key: "Installed", Val: HTML(fmt.Sprintf("<b>%d</b> enrolled · rolled out to everyone (Claude Code does not report which MCP servers a session has)", sum.Enrolled))})
			out = append(out, KV{Key: "Used", Val: HTML(fmt.Sprintf("<b>%d</b> of the %d who have it (%s)", using, sum.Enrolled, shareOf(using, sum.Enrolled)))})
			return append(out, frictionLines(ctx, sr, week, name)...)
		}
	}
	if sig, err := sr.ArtifactSignals(ctx, week); err == nil {
		if a := sig[kind+"\x00"+name]; a.AvailablePeople > 0 {
			out = append(out, KV{Key: "Installed", Val: HTML(fmt.Sprintf("<b>%d</b> people had it in their sessions", a.AvailablePeople))})
			used = fmt.Sprintf("<b>%d</b> of the %d who had it (%s)", using, a.AvailablePeople, shareOf(using, a.AvailablePeople))
		}
		out = append(out, KV{Key: "Used", Val: HTML(used)})
		if a := sig[kind+"\x00"+name]; a.CostUSD > 0 {
			out = append(out, KV{Key: "Spend", Val: HTML(fmt.Sprintf("<b>%s</b> this week on calls it ran", money(a.CostUSD)))})
		}
	} else {
		out = append(out, KV{Key: "Used", Val: HTML(used)})
	}
	return append(out, frictionLines(ctx, sr, week, name)...)
}

// enrollmentCounter is the roster count read (the SQLite store has it).
type enrollmentCounter interface {
	EnrollmentSummary(ctx context.Context, week domain.Week) (domain.EnrollmentSummary, error)
}

// frictionLines is an artifact's hook time this week, when its hooks ran.
func frictionLines(ctx context.Context, sr SignalReader, week domain.Week, name string) []KV {
	var out []KV
	if fr, err := sr.Friction(ctx, week); err == nil {
		for _, h := range fr.Sources {
			if h.Source == name {
				val := fmt.Sprintf("<b>%s</b> this week over %s runs", duration(h.MS), comma(int64(h.Runs)))
				if h.Timeouts > 0 {
					val += fmt.Sprintf(" · %d timed out", h.Timeouts)
				}
				out = append(out, KV{Key: "Hook time", Val: HTML(val)})
			}
		}
	}
	return out
}

func scopeOf(r domain.ArtifactWeek) string {
	if r.IsBuiltin {
		return rollup.ScopeBuiltin
	}
	if r.IsOrg {
		return rollup.ScopeOrg
	}
	return rollup.ScopeHome
}

// aggregateDetail is the 'other' page: the aggregate counts, no name, no before/after.
func aggregateDetail(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, v ArtifactDetail) (ArtifactDetail, error) {
	reach, err := f.Reach(ctx, week)
	if err != nil {
		return ArtifactDetail{}, err
	}
	rows := rollup.Artifacts(reach, floor(ctx, s))
	var other *domain.ArtifactRow
	for i := range rows {
		if rows[i].Scope == rollup.ScopeOther {
			other = &rows[i]
		}
	}
	v.Aggregate = true
	v.Name = "other"
	v.Sub = HTML(fmt.Sprintf("<b>aggregate</b> · home-grown names below the floor of %d · the names are not stored in the page", floor(ctx, s)))
	v.ReachHint = "folded aggregate · no name to mark"
	v.BA.Empty = CopyBAFolded
	v.BA.Caption = ""
	if other == nil {
		v.ReachEmpty = "Nothing is folded this week: every home-grown name is at or above the floor."
		v.Volumes = []KV{
			{Key: "Artifacts folded", Val: "0"},
			{Key: "Floor", Val: HTML(fmt.Sprintf("%d people · set in Settings", floor(ctx, s)))},
		}
		return v, nil
	}
	v.ReachEmpty = fmt.Sprintf("No name to show. The aggregate still counts: <b>%d</b> people, <b>%s</b> uses this week. The floor exists so a name cannot be traced to a handful of people. The floor is set in Settings; it cannot go below %d.",
		other.People, comma(int64(other.Uses)), rollup.MinAllowedGroupSize)
	v.Volumes = []KV{
		{Key: "Artifacts folded", Val: HTML(strconv.Itoa(other.Folded))},
		{Key: "People", Val: HTML(fmt.Sprintf("%d in the largest folded group", other.People))},
		{Key: "Uses", Val: HTML(fmt.Sprintf("%s this week", comma(int64(other.Uses))))},
		{Key: "Floor", Val: HTML(fmt.Sprintf("%d people · set in Settings", floor(ctx, s)))},
	}
	return v, nil
}

// notFoundDetail is the artifact page for a name with nothing to show: unknown, below the floor or
// older than retention. It says all three are possible and does not say which, and it does not
// repeat the name it was asked for.
func notFoundDetail(v ArtifactDetail) ArtifactDetail {
	v.NotFound = true
	v.Name = "not found"
	v.Sub = HTML("<b>not found</b> · no such artifact in this window")
	v.ReachHint = "nothing to reach"
	v.ReachEmpty = "No artifact with this name in the retained window. It may be below the floor, or older than the 90-day retention."
	v.Volumes = []KV{{Key: "People", Val: "—"}, {Key: "Uses", Val: "—"}}
	return v
}

// pairOrder sorts one panel's dots by their own values, before first, keeping each person's two
// dots together. The store reads people in pseudonym order; drawn or sent in that order, the
// same position would be the same person in every panel, and one recognised dot would give away
// that person's other measures too.
func pairOrder(before, after []float64) ([]float64, []float64) {
	n := min(len(before), len(after))
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		if before[idx[a]] != before[idx[b]] {
			return before[idx[a]] < before[idx[b]]
		}
		return after[idx[a]] < after[idx[b]]
	})
	ob, oa := make([]float64, n), make([]float64, n)
	for i, j := range idx {
		ob[i], oa[i] = before[j], after[j]
	}
	return ob, oa
}

// buildBeforeAfter maps the comparison onto the two panels the screen draws. Each dot is one
// person; the accent lines are the pooled medians; every rate keeps its volume in the note. Below
// the floor nothing is drawn: a dot or a median would stand for identifiable people.
func buildBeforeAfter(ba domain.BeforeAfter, fl int) BeforeAfter {
	out := BeforeAfter{N: ba.People, Caption: CopyBACaption}
	if ba.People == 0 {
		out.Empty = "No person has four weeks of data on both sides of their first use yet."
		out.Caption = ""
		return out
	}
	// Below the floor even a pooled median describes a handful of identifiable people: no chart,
	// no rate, only the count and why.
	if ba.People < fl {
		out.Empty = fmt.Sprintf(CopyBATooFew, ba.People, fl)
		out.Caption = ""
		return out
	}
	dotsNote := fmt.Sprintf("%d dots", ba.People)
	fb, fa := median(failedBefore(ba)), median(failedAfter(ba))
	failB, failA := pairOrder(failedBefore(ba), failedAfter(ba))
	costB, costA := pairOrder(costBefore(ba), costAfter(ba))
	out.Primary = BAPanel{
		Title: "Primary · failed calls / 100 tool calls", Icon: "i-alert",
		Dots: BADots{Before: failB, After: failA, MedB: fb, MedA: fa, Prefix: "",
			Label: "before and after, failed calls per 100"},
	}
	failChg := 0.0
	if fb > 0 {
		failChg = (fa/fb - 1) * 100
	}
	out.Primary.Note = HTML(fmt.Sprintf(
		"n = <b>%d</b> people · %s · <b>%s</b> tool calls before · <b>%s</b> after · %d failed before · %d failed after · pooled median %s → %s <span class=\"pill %s\">%+.0f%%</span>",
		ba.People, dotsNote, comma(int64(ba.Volumes.ToolCallsBefore)), comma(int64(ba.Volumes.ToolCallsAfter)),
		ba.Volumes.FailedBefore, ba.Volumes.FailedAfter, oneDec(fb), oneDec(fa), pillFor(failChg <= 0), failChg))

	cb, ca := median(costBefore(ba)), median(costAfter(ba))
	out.Secondary = BAPanel{
		Title: "Secondary · cost / 100 tool calls", Icon: "i-calculator",
		Dots: BADots{Before: costB, After: costA, MedB: cb, MedA: ca, Prefix: "$",
			Label: "before and after, cost per 100 tool calls"},
	}
	costChg := 0.0
	if cb > 0 {
		costChg = (ca/cb - 1) * 100
	}
	estName := ""
	if ba.Volumes.CostEstUSDBefore > 0 || ba.Volumes.CostEstUSDAfter > 0 {
		estName = " (part estimated from token prices)"
	}
	out.Secondary.Note = HTML(fmt.Sprintf(
		"n = <b>%d</b> people · same windows · pooled median %s → %s <span class=\"pill %s\">%+.0f%%</span> · %s before · %s after%s",
		ba.People, money(cb), money(ca), pillFor(costChg <= 0), costChg,
		money(ba.Volumes.CostUSDBefore), money(ba.Volumes.CostUSDAfter), estName))
	return out
}

func pillFor(good bool) string {
	if good {
		return "good"
	}
	return "bad"
}

func failedBefore(ba domain.BeforeAfter) []float64 {
	out := make([]float64, 0, len(ba.Points))
	for _, p := range ba.Points {
		out = append(out, p.FailedPer100Before)
	}
	return out
}
func failedAfter(ba domain.BeforeAfter) []float64 {
	out := make([]float64, 0, len(ba.Points))
	for _, p := range ba.Points {
		out = append(out, p.FailedPer100After)
	}
	return out
}
func costBefore(ba domain.BeforeAfter) []float64 {
	out := make([]float64, 0, len(ba.Points))
	for _, p := range ba.Points {
		out = append(out, p.CostPer100Before)
	}
	return out
}
func costAfter(ba domain.BeforeAfter) []float64 {
	out := make([]float64, 0, len(ba.Points))
	for _, p := range ba.Points {
		out = append(out, p.CostPer100After)
	}
	return out
}

// median is the pooled middle (Go — SQLite has no MEDIAN).
func median(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

// ---- measure detail -----------------------------------------------------------------------

// MeasureDetailView builds one measure's addressable page: the 12-week chart with its median,
// the reading sentence, and the breakdown that explains the number.
func MeasureDetailView(ctx context.Context, f Fetcher, e Enroller, s SettingsReader, week domain.Week, key string) (MeasureDetail, error) {
	weeks := weeksBack(week, seriesWeeks)
	series, err := f.FleetSeries(ctx, weeks[0], week)
	if err != nil {
		return MeasureDetail{}, err
	}
	fleet := fleetByWeek(series, weeks)
	cur := fleet[len(fleet)-1]
	prev := fleet[len(fleet)-2]
	sum, _ := e.EnrollmentSummary(ctx, week)

	var fleetDel domain.DeliveryWeek
	repos := 0
	if delRows, err := deliveryRows(ctx, f, s, week); err == nil {
		for _, d := range delRows {
			if d.Repo == "" {
				fleetDel = d
			} else {
				repos++
			}
		}
	}
	var m Measure
	for _, x := range overviewMeasures(cur, prev, sum, fleetDel, repos, week, fleet, weeks) {
		if x.Key == key {
			m = x
		}
	}
	v := MeasureDetail{
		WeekLabel: weekNumber(week),
		Key:       key, Icon: m.Icon, Color: m.Color, Title: m.Label, Week: week,
		Chart: LineChart{
			Values: m.Trend, Labels: weekTags(weeks), Fmt: chartFmt(m.Unit), Color: m.Color,
			Unit: chartUnit(m), Label: m.Label, Marks: marksOn(changes(ctx, f), weekTags(weeks)),
		},
	}
	if v.Title == "" {
		v.Title = key
	}
	med := median(m.Trend)
	v.Chart.Ref = &med
	v.ChartHint = fmt.Sprintf("12 weeks · %s · median %s", chartUnit(m), chartValue(m.Unit, med))
	v.Meta = HTML(fmt.Sprintf("%s · <b>%s</b> · volume %s", esc(weekDates(week, true)), esc(m.ValueText), string(m.Vol)))
	v.Reading = readingFor(key, cur, prev, sum)
	v.Notes = append(v.Notes, HTML(esc(m.Def)))

	switch key {
	case KeyActive:
		v.Breakdown, v.Tables = teamBreakdown(ctx, f, s, week)
		if v.Breakdown == nil || len(v.Breakdown.Items) == 0 {
			// A team below the floor has no row at all — say why, once.
			v.Notes = append([]HTML{HTML(CopyFloorTeam)}, v.Notes...)
		}
	case KeySessions:
		v.Breakdown = artifactBreakdown(ctx, f, s, week, "Sessions by artifact", func(r domain.ArtifactRow) float64 {
			return float64(r.Sessions)
		})
	case KeyCommits:
		v.Breakdown, v.Tables = repoBreakdown(ctx, f, s, week, "Commits by repository", "int", func(d domain.DeliveryWeek) float64 {
			return float64(d.Commits)
		}, repoCommitTable)
	case KeyPRs:
		v.Breakdown, v.Tables = repoBreakdown(ctx, f, s, week, "Merged PRs by repository", "int", func(d domain.DeliveryWeek) float64 {
			return float64(d.PRMerged)
		}, repoPRTable)
	case KeyCPC:
		v.Breakdown, v.Tables = repoBreakdown(ctx, f, s, week, "Cost per commit by repository", "money", func(d domain.DeliveryWeek) float64 {
			if d.Commits == 0 || d.CostHidden {
				return 0
			}
			return d.CostUSD / float64(d.Commits)
		}, repoCostTable)
		v.Notes = append(v.Notes, HTML("Cost is the estimated share of the spend; unpriced models are excluded, never $0.00."))
	case KeySpend:
		v.Notes = append(v.Notes, HTML("Spend is model cost at the bundled or synced price table; a model missing from both is "+CopyUnpriced+", never $0.00."))
	case KeyFailed, KeyLoops:
		v.Notes = append(v.Notes, HTML("Counts only; no names, prompts or code. A session is not a person."))
	}
	return v, nil
}

func weekTags(weeks []domain.Week) []string {
	out := make([]string, 0, len(weeks))
	for _, w := range weeks {
		out = append(out, weekTag(w))
	}
	return out
}

func chartFmt(unit string) string {
	switch unit {
	case UnitUSD:
		return "money"
	case UnitPer100, UnitShare, UnitHours:
		return "one"
	default:
		return "int"
	}
}

func chartUnit(m Measure) string {
	switch m.Unit {
	case UnitUSD:
		if m.Key == KeyCPC {
			return "USD / commit"
		}
		return "USD"
	case UnitPer100:
		return "per 100"
	case UnitShare:
		return "share"
	case UnitHours:
		return "hours"
	default:
		return "count"
	}
}

func chartValue(unit string, v float64) string {
	switch unit {
	case UnitUSD:
		return money(v)
	case UnitPer100, UnitShare, UnitHours:
		return oneDec(v)
	default:
		return comma(int64(v + 0.5))
	}
}

func readingFor(key string, cur, prev domain.FleetWeek, sum domain.EnrollmentSummary) string {
	switch key {
	case KeyActive:
		return fmt.Sprintf("%d active of %d enrolled; %d have sent nothing this week.",
			cur.People, sum.Enrolled, sum.NoData)
	case KeySessions:
		return fmt.Sprintf("%s sessions from %d people; %s turns.", comma(int64(cur.Sessions)), cur.People, comma(int64(cur.Turns)))
	case KeySpend:
		ok := prev.Sessions >= minPrevSessions
		spend := compare(cur.CostUSD, prev.CostUSD, ok)
		sessions := compare(float64(cur.Sessions), float64(prev.Sessions), ok)
		per := "—"
		if cur.Commits > 0 {
			per = money(cur.CostUSD / float64(cur.Commits))
		}
		return fmt.Sprintf("Spend %s while sessions %s; %s per commit.", spend.text(), sessions.text(), per)
	case KeyCommits:
		return fmt.Sprintf("%s commits; %s sessions.", comma(int64(cur.Commits)), comma(int64(cur.Sessions)))
	case KeyPRs:
		return fmt.Sprintf("%d opened from Claude Code; %s sessions behind them.", cur.PRs, comma(int64(cur.Sessions)))
	case KeyCPC:
		if cur.Commits == 0 {
			return fmt.Sprintf("Not observed this week; %s spend on no commits.", money(cur.CostUSD))
		}
		if cur.CostUSD == 0 && cur.Turns > 0 {
			return fmt.Sprintf("%s per commit on %s commits.", CopyUnpriced, comma(int64(cur.Commits)))
		}
		return fmt.Sprintf("%s per commit on %s commits; %s spend.", money(cur.CostUSD/float64(cur.Commits)), comma(int64(cur.Commits)), money(cur.CostUSD))
	case KeyFailed:
		return fmt.Sprintf("%s failed calls per 100; %d failed of %s calls.",
			oneDec(prevRate(cur.FailedCalls, cur.ToolCalls)), cur.FailedCalls, comma(int64(cur.ToolCalls)))
	default:
		return fmt.Sprintf("%s per 100 sessions; %d loops and %d compactions.",
			oneDec(prevRate(cur.Loops+cur.Compactions, cur.Sessions)), cur.Loops, cur.Compactions)
	}
}

func teamBreakdown(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week) (*Breakdown, []Table) {
	teams, err := f.TeamWeeks(ctx, week)
	if err != nil {
		return nil, nil
	}
	fl := floor(ctx, s)
	teamOn, areaOn, all := teamWeekShown(ctx, f, week, teams, fl)
	var named []domain.TeamWeek
	for _, t := range teams {
		if teamOn[t.Team] {
			named = append(named, t)
		}
	}
	var areas []domain.AreaWeek
	for _, a := range all {
		if areaOn[a.Area] {
			areas = append(areas, a)
		}
	}
	items := make([]BarItem, 0, len(areas)+len(named))
	rows := make([][]HTML, 0, len(areas)+len(named))
	// The area is the main group; each team at or above the floor follows as "area › team".
	for _, a := range areas {
		items = append(items, BarItem{Label: a.Area, Value: float64(a.People)})
		rows = append(rows, []HTML{HTML(esc(a.Area)), HTML(strconv.Itoa(a.People)), HTML("area")})
		for _, t := range named {
			if t.Area == a.Area {
				items = append(items, BarItem{Label: a.Area + " › " + t.Team, Value: float64(t.People)})
				rows = append(rows, []HTML{HTML(esc(a.Area + " › " + t.Team)), HTML(strconv.Itoa(t.People)), HTML("team")})
			}
		}
	}
	shownArea := map[string]bool{}
	for _, a := range areas {
		shownArea[a.Area] = true
	}
	for _, t := range named {
		if !shownArea[t.Area] {
			items = append(items, BarItem{Label: t.Team, Value: float64(t.People)})
			rows = append(rows, []HTML{HTML(esc(t.Team)), HTML(strconv.Itoa(t.People)), HTML("team")})
		}
	}
	title, note, tableTitle, col := "People by team", fmt.Sprintf("A team is shown only when nothing shown, or worked out by subtraction, is about fewer than %d people.", fl), "Teams", "Team"
	if len(areas) > 0 {
		title, tableTitle, col = "People by area and team", "Areas and teams", "Group"
		note = fmt.Sprintf("An area or team is shown only when nothing shown, or worked out by subtraction, is about fewer than %d people; a small team still counts in its area.", fl)
	}
	b := &Breakdown{Title: title, Icon: "i-users", Hint: fmt.Sprintf("this week · %d rows", len(items)),
		Items: items, Fmt: "int", Note: note}
	return b, []Table{{Title: tableTitle, Cols: []string{col, "People", "Rendered"}, Rows: rows}}
}

// teamWeekShown decides which of the week's teams and areas may be named, as the Teams page
// does: the floor, and complementary suppression, so the fleet minus the shown groups, and an
// area minus its shown teams, cover nobody or at least the floor. It returns the week's area
// rows too (none when no area has a name).
func teamWeekShown(ctx context.Context, f Fetcher, week domain.Week, teams []domain.TeamWeek, fl int) (teamOn, areaOn map[string]bool, areas []domain.AreaWeek) {
	if ar, ok := f.(AreaReader); ok {
		if rows, err := ar.AreaWeeks(ctx, week); err == nil && namedAreas(rows) {
			areas = rows
		}
	}
	tg := make([]rollup.Group, 0, len(teams))
	for _, t := range teams {
		tg = append(tg, rollup.Group{Name: t.Team, Parent: t.Area, People: t.People})
	}
	ag := make([]rollup.Group, 0, len(areas))
	for _, a := range areas {
		ag = append(ag, rollup.Group{Name: a.Area, People: a.People})
	}
	teamOn, areaOn = shownBy(tg, ag, fl)
	return teamOn, areaOn, areas
}

// namedAreas reports whether any area row has a name: without one the page shows teams alone.
func namedAreas(rows []domain.AreaWeek) bool {
	for _, r := range rows {
		if r.Area != "" {
			return true
		}
	}
	return false
}

func artifactBreakdown(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, title string, val func(domain.ArtifactRow) float64) *Breakdown {
	reach, err := f.Reach(ctx, week)
	if err != nil {
		return nil
	}
	rows := rollup.Artifacts(reach, floor(ctx, s))
	items := make([]BarItem, 0, len(rows))
	for _, r := range rows {
		if r.Scope == rollup.ScopeOther {
			continue
		}
		if v := val(r); v > 0 {
			items = append(items, BarItem{Label: r.Artifact, Value: v})
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Value > items[j].Value })
	if len(items) > 8 {
		items = items[:8]
	}
	if len(items) == 0 {
		return nil
	}
	return &Breakdown{Title: title, Icon: "i-box", Hint: fmt.Sprintf("this week · %d rows", len(items)),
		Items: items, Fmt: "int", Note: "Counts only; no names, prompts or code."}
}

func repoBreakdown(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, title, fmtKind string, val func(domain.DeliveryWeek) float64, table func([]domain.DeliveryWeek) []Table) (*Breakdown, []Table) {
	rows, err := deliveryRows(ctx, f, s, week)
	if err != nil {
		return nil, nil
	}
	items := make([]BarItem, 0, len(rows))
	for _, d := range rows {
		if d.Repo == "" {
			continue
		}
		if v := val(d); v > 0 {
			items = append(items, BarItem{Label: d.Repo, Value: v})
		}
	}
	if len(items) == 0 {
		return nil, table(rows)
	}
	return &Breakdown{Title: title, Icon: "i-branch", Hint: fmt.Sprintf("this week · %d rows", len(items)),
		Items: items, Fmt: fmtKind, Note: CopyRevertNote}, table(rows)
}

func repoCommitTable(rows []domain.DeliveryWeek) []Table {
	out := make([][]HTML, 0, len(rows))
	for _, d := range rows {
		if d.Repo == "" {
			continue
		}
		out = append(out, []HTML{HTML(esc(d.Repo)), HTML(comma(int64(d.Commits))),
			HTML(comma(int64(d.PRMerged))), HTML(mergeCell(d))})
	}
	return []Table{{Title: "Repositories", Cols: []string{"Repo", "Commits", "Merged", "Median"}, Rows: out}}
}

func repoPRTable(rows []domain.DeliveryWeek) []Table {
	out := make([][]HTML, 0, len(rows))
	for _, d := range rows {
		if d.Repo == "" {
			continue
		}
		out = append(out, []HTML{HTML(esc(d.Repo)), HTML(comma(int64(d.PROpened))), HTML(comma(int64(d.PRMerged))),
			HTML(mergeCell(d)), HTML(revertCell(d))})
	}
	return []Table{{Title: "Pull requests", Cols: []string{"Repo", "Opened", "Merged", "Median", "Revert"}, Rows: out}}
}

func repoCostTable(rows []domain.DeliveryWeek) []Table {
	out := make([][]HTML, 0, len(rows))
	for _, d := range rows {
		if d.Repo == "" {
			continue
		}
		cell := CopyNotObserved
		switch {
		case d.CostHidden:
			cell = CopySpendUnderFloor
		case d.Commits > 0:
			cell = moneyOrUnpriced(d.CostUSD/float64(d.Commits), 0)
			if d.CostUSD == 0 {
				cell = CopyUnpriced
			}
		}
		out = append(out, []HTML{HTML(esc(d.Repo)), HTML(comma(int64(d.Commits))), HTML(cell)})
	}
	return []Table{{Title: "Cost per commit", Cols: []string{"Repo", "Commits", "Cost / commit"}, Rows: out}}
}

func mergeCell(d domain.DeliveryWeek) HTML {
	if d.PRMerged == 0 || d.NoMedian {
		return HTML("<span class=\"muted\">—</span>")
	}
	return HTML(oneDec(d.MedianMergeHours) + "h")
}

func revertCell(d domain.DeliveryWeek) HTML {
	if d.PRMerged == 0 {
		return HTML("<span class=\"muted\">" + CopyNotObserved + "</span>")
	}
	return HTML(fmt.Sprintf("%d%%", int(100*float64(d.Reverted)/float64(d.PRMerged)+0.5)))
}
