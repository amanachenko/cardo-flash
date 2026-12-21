package ui

// The Overview is a grid of widgets the owner picks (UI.md: 1. Overview). Each widget is one
// registry entry: an ID, a title, a one-line definition, the sizes it can take and a build
// function over the read ports. The layout — which widgets, in what order, at what size — is one
// JSON value in the settings table (key overview_layout), the same for every admin browser. With
// no saved layout the default reproduces the fixed Overview: readings, four measure cards, four
// compact measures, what changed and the week's artifacts.
//
// Widgets obey the screen rules: every rate carries its volume in the widget's note line, names
// below the floor fold into 'other' (through internal/app/rollup), and a signal the store does not
// record says so instead of drawing zeros.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/adoption"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// KeyOverviewLayout is the settings key holding the saved layout (JSON, see LayoutItem).
const KeyOverviewLayout = "overview_layout"

// WidgetSize is a widget's width on the Overview: S a third, M half, L the full row. Measures
// read sizes as forms: S a compact number, M a card with a sparkline, L the 12-week chart.
type WidgetSize string

const (
	SizeS WidgetSize = "S"
	SizeM WidgetSize = "M"
	SizeL WidgetSize = "L"
)

// LayoutItem is one placed widget.
type LayoutItem struct {
	ID   string     `json:"id"`
	Size WidgetSize `json:"size"`
}

// maxLayoutItems bounds a saved layout; a page of more widgets than this is a mistake.
const maxLayoutItems = 40

// WidgetDef is one registry entry.
type WidgetDef struct {
	ID            string
	Title         string
	Def           string // one-line definition: what it counts and what its volume is
	Icon          string
	Group         string // gallery section
	Sizes         []WidgetSize
	ShowWhenEmpty bool // drawn when the week has no sessions (the change columns, the artifacts)
	build         func(env *widgetEnv, w *Widget)
}

// Allows reports whether the widget can take the size.
func (d WidgetDef) Allows(s WidgetSize) bool {
	for _, x := range d.Sizes {
		if x == s {
			return true
		}
	}
	return false
}

// Widget is one built widget the Overview renders.
type Widget struct {
	ID    string
	Title string
	Def   string
	Icon  string
	Size  WidgetSize
	Kind  string // "measure" | "insights" | "changed" | "top" | "chart"
	Href  string // where the title links (a page or a drill-down)

	Stories []Story    // the story feed: what fired this week
	Measure *Measure   // Kind "measure"
	Line    *LineChart // Kind "measure" at L
	Chart   *ChartSpec // Kind "chart"
	Hint    string     // right of the title: the window and unit
	Vol     HTML       // under the chart: the volume every rate in it is computed from
	Legend  []LegendItem
	Empty   string // drawn instead of the chart when there is nothing to draw
}

// LegendItem is one swatch under a stacked chart.
type LegendItem struct {
	Label string
	Color string
}

// ChartSpec is a widget chart's data; the render step draws it with the matching web chart.
type ChartSpec struct {
	Type   string // "stack" | "area" | "line" | "bars" | "heat" | "funnel" | "progress" | "multiples" | "ba"
	Labels []string
	Series []SeriesData
	Fmt    string
	Line   LineChart
	Bars   []BarItem
	Rows   []string
	Cols   []string
	Cells  [][]float64 // NaN is a cell below the floor
	Steps  []FunnelStep
	Items  []ProgressItem
	Panels []PanelData
	BA     *BADots
	Marks  []ChartMark // "stack" and "area": the changes drawn as event lines
}

// SeriesData is one stacked layer.
type SeriesData struct {
	Name   string
	Color  string
	Values []float64
}

// FunnelStep is one funnel stage.
type FunnelStep struct {
	Label string
	Value float64
	Note  string
}

// ProgressItem is one N-of-M bar.
type ProgressItem struct {
	Label string
	Value float64
	Total float64
	Note  string
	// ValueText, when set, replaces "Value of Total" and the track is left unfilled: the value
	// is below the floor and must not be drawn.
	ValueText string
}

// PanelData is one small multiple.
type PanelData struct {
	Title  string
	Value  string
	Note   string
	Values []float64
	Color  string
	Href   string // the measure's own page, at the week on screen
}

// WidgetRun is a stretch of consecutive widgets that share a container: measure cards share the
// four-column card grid, compact measures the strip, other S and M widgets the twelve-column
// grid, and an L widget stands alone. The first run of a kind keeps the fixed Overview's id.
type WidgetRun struct {
	Kind  string // "measures" | "strip" | "grid" | "bare"
	ID    string
	Items []Widget
}

// GalleryItem is one registry entry as the customize panel lists it.
type GalleryItem struct {
	ID    string       `json:"id"`
	Title string       `json:"title"`
	Def   string       `json:"def"`
	Icon  string       `json:"icon"`
	Group string       `json:"group"`
	Sizes []WidgetSize `json:"sizes"`
}

// ---- registry -----------------------------------------------------------------------------

var registry []WidgetDef

func byID(id string) (WidgetDef, bool) {
	for _, d := range registry {
		if d.ID == id {
			return d, true
		}
	}
	return WidgetDef{}, false
}

// Gallery lists every widget for the customize panel, in registry order.
func Gallery() []GalleryItem {
	out := make([]GalleryItem, 0, len(registry))
	for _, d := range registry {
		out = append(out, GalleryItem{ID: d.ID, Title: d.Title, Def: d.Def, Icon: d.Icon, Group: d.Group, Sizes: d.Sizes})
	}
	return out
}

// DefaultLayout opens with the week's stories, then the eight numbers as one row of small
// charts, what changed, and the week's artifacts. Each measure is also a widget of its own, in
// the gallery.
func DefaultLayout() []LayoutItem {
	return []LayoutItem{{ID: "stories", Size: SizeL}, {ID: "measure-multiples", Size: SizeL},
		{ID: "changed", Size: SizeL}, {ID: "top-artifacts", Size: SizeL}}
}

var measureOrder = []string{KeyActive, KeySessions, KeySpend, KeyCommits, KeyPRs, KeyCPC, KeyFailed, KeyLoops}

// ErrLayout marks a layout that cannot be saved.
var ErrLayout = errors.New("layout")

// ParseLayout validates a saved or posted layout: known IDs only, each once, an allowed size, at
// most maxLayoutItems. An empty value is the default layout.
func ParseLayout(raw string) ([]LayoutItem, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "default" {
		return DefaultLayout(), nil
	}
	var items []LayoutItem
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, fmt.Errorf("%w: not a JSON list of {id, size}: %v", ErrLayout, err)
	}
	if len(items) > maxLayoutItems {
		return nil, fmt.Errorf("%w: at most %d widgets", ErrLayout, maxLayoutItems)
	}
	seen := map[string]bool{}
	for i, it := range items {
		d, ok := byID(it.ID)
		if !ok {
			return nil, fmt.Errorf("%w: unknown widget %q", ErrLayout, it.ID)
		}
		if seen[it.ID] {
			return nil, fmt.Errorf("%w: widget %q twice", ErrLayout, it.ID)
		}
		seen[it.ID] = true
		if it.Size == "" {
			items[i].Size = d.Sizes[len(d.Sizes)-1]
		} else if !d.Allows(it.Size) {
			return nil, fmt.Errorf("%w: widget %q cannot be %s", ErrLayout, it.ID, it.Size)
		}
	}
	return items, nil
}

// LayoutJSON is the canonical stored form of a layout.
func LayoutJSON(items []LayoutItem) string {
	b, _ := json.Marshal(items)
	return string(b)
}

// savedLayout reads the stored layout; a missing or unreadable value is the default (a broken
// setting must never blank the first screen).
func savedLayout(ctx context.Context, s SettingsReader) []LayoutItem {
	if s == nil {
		return DefaultLayout()
	}
	v, err := s.Get(ctx, KeyOverviewLayout)
	if err != nil {
		return DefaultLayout()
	}
	items, err := ParseLayout(v)
	if err != nil {
		return DefaultLayout()
	}
	return items
}

// ---- build ----------------------------------------------------------------------------------

// WidgetReader is the optional raw-window read side the chart widgets need. The SQLite store
// implements it; a Fetcher without it leaves those widgets saying "not recorded".
type WidgetReader interface {
	ModelSpend(ctx context.Context, fromTS, toTS int64) ([]domain.DailyAmount, error)
	AttributedSpend(ctx context.Context, kind string, fromTS, toTS int64) ([]domain.DailyAmount, error)
	ToolStats(ctx context.Context, fromTS, toTS int64) ([]domain.ToolStat, error)
	ActivityHeat(ctx context.Context, fromTS, toTS int64) ([]domain.HeatCell, error)
	HookTime(ctx context.Context, fromTS, toTS int64) ([]domain.HookDay, error)
}

// widgetEnv is what every build function reads: the week, the fleet series, the overview already
// built, and lazily the adoption report and the raw-window reader.
type widgetEnv struct {
	ctx      context.Context
	clk      port.Clock
	f        Fetcher
	s        SettingsReader
	week     domain.Week
	weeks    []domain.Week
	fleet    []domain.FleetWeek
	sum      domain.EnrollmentSummary
	ov       *Overview
	floor    int
	adopt    *adoption.Report
	adoptErr error
	rows     []ArtifactRow  // the week's floored artifact rows with their 12-week reach
	hooks    map[string]int // hookPeople's answer, read once per page
	// changes are the timeline's changes for the charts' event lines, read once per page.
	changes     []marker
	changesRead bool
}

func (e *widgetEnv) reader() (WidgetReader, bool) {
	r, ok := e.f.(WidgetReader)
	return r, ok
}

// adoption reads the week's adoption report once per page.
func (e *widgetEnv) adoption() (*adoption.Report, error) {
	if e.adopt != nil || e.adoptErr != nil {
		return e.adopt, e.adoptErr
	}
	r, ok := e.f.(adoption.Reader)
	if !ok {
		e.adoptErr = errNotRecorded
		return nil, e.adoptErr
	}
	rep, err := adoption.Adoption(e.ctx, r, e.floor, e.week, adoption.Options{Weeks: len(e.weeks), Enrolled: e.sum.Enrolled})
	if err != nil {
		e.adoptErr = err
		return nil, err
	}
	e.adopt = &rep
	return e.adopt, nil
}

var errNotRecorded = errors.New("not recorded by this store")

// window is the raw-time span of the widget weeks: from the first Monday to the end of the week.
func (e *widgetEnv) window() (int64, int64) {
	from, _, err1 := rollup.WeekRange(e.weeks[0])
	_, to, err2 := rollup.WeekRange(e.week)
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	return from, to
}

// weekIndex maps a UTC day number onto its index in e.weeks (-1 outside).
func (e *widgetEnv) weekIndex(day int64) int {
	w := rollup.WeekOf(time.Unix(day*86400, 0).UTC())
	for i, x := range e.weeks {
		if x == w {
			return i
		}
	}
	return -1
}

// buildWidgets turns the layout into widgets and runs. Widgets that need a non-empty week are
// skipped on an empty one (the empty state is drawn instead).
func buildWidgets(env *widgetEnv, layout []LayoutItem) ([]Widget, []WidgetRun) {
	var ws []Widget
	for _, it := range layout {
		d, ok := byID(it.ID)
		if !ok {
			continue
		}
		if env.ov.Empty && !d.ShowWhenEmpty {
			continue
		}
		w := Widget{ID: d.ID, Title: d.Title, Def: d.Def, Icon: d.Icon, Size: it.Size, Kind: "chart"}
		d.build(env, &w)
		env.attachMarks(&w)
		ws = append(ws, w)
	}
	return ws, Runs(ws)
}

// Runs groups consecutive widgets by container (see WidgetRun).
func Runs(ws []Widget) []WidgetRun {
	var runs []WidgetRun
	used := map[string]bool{}
	ids := map[string]string{"measures": "measures", "strip": "secondary"}
	for _, w := range ws {
		kind := "grid"
		switch {
		case w.Kind == "measure" && w.Size == SizeM:
			kind = "measures"
		case w.Kind == "measure" && w.Size == SizeS:
			kind = "strip"
		case w.Size == SizeL:
			kind = "bare"
		}
		if n := len(runs); n > 0 && runs[n-1].Kind == kind && kind != "bare" {
			runs[n-1].Items = append(runs[n-1].Items, w)
			continue
		}
		run := WidgetRun{Kind: kind, Items: []Widget{w}}
		if id := ids[kind]; id != "" && !used[kind] {
			run.ID = id
			used[kind] = true
		}
		runs = append(runs, run)
	}
	return runs
}

// ---- the registry ----------------------------------------------------------------------------

func init() {
	registry = []WidgetDef{
		{ID: "stories", Title: "This week", Icon: "i-spark", Group: "Overview", Sizes: []WidgetSize{SizeM, SizeL},
			Def:   "Six fixed rules pick these out every week, and each line is a template filled with the week's numbers: no AI model writes them. The rules: a rollout stalled, an install nobody uses, a name crossed the floor, an old instructions file still loaded, a team's spend jumped, a retry storm. A quiet week shows nothing.",
			build: buildStoryFeed},
		{ID: "insights", Title: "Readings", Icon: "i-spark", Group: "Overview", Sizes: []WidgetSize{SizeL},
			Def:   "Up to three derived readings on the week: what moved, by how much, and on what volume.",
			build: func(e *widgetEnv, w *Widget) { w.Kind = "insights" }},
	}
	measureDefs := map[string][2]string{
		KeyActive:   {"i-users", "Enrolled people with a session this week; enrolled is the volume."},
		KeySessions: {"i-activity", "Claude Code sessions this week; turns are the volume."},
		KeySpend:    {"i-dollar", "Model spend at the bundled or synced prices; turns are the volume."},
		KeyCommits:  {"i-commit", "Commits in the allowlisted repositories; sessions are the volume."},
		KeyPRs:      {"i-pr", "Pull requests merged this week; PRs opened are the volume."},
		KeyCPC:      {"i-calculator", "Spend divided by commits; commits are the volume."},
		KeyFailed:   {"i-alert", "Tool calls that returned an error, per 100; tool calls are the volume."},
		KeyLoops:    {"i-repeat", "Retry loops plus compactions per 100 sessions; sessions are the volume."},
	}
	titles := map[string]string{KeyActive: "Active people", KeySessions: "Sessions", KeySpend: "Spend", KeyCommits: "Commits",
		KeyPRs: "PRs merged", KeyCPC: "Cost per commit", KeyFailed: "Failed calls / 100", KeyLoops: "Loops + compactions"}
	for _, k := range measureOrder {
		k := k
		registry = append(registry, WidgetDef{ID: "m." + k, Title: titles[k], Icon: measureDefs[k][0], Group: "Measures",
			Def: measureDefs[k][1] + " S: the number · M: card with sparkline · L: 12-week chart.", Sizes: []WidgetSize{SizeS, SizeM, SizeL},
			build: func(e *widgetEnv, w *Widget) { buildMeasure(e, w, k) }})
	}
	registry = append(registry,
		WidgetDef{ID: "measure-multiples", Title: "Numbers, 12 weeks", Icon: "i-grid", Group: "Measures", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "The eight numbers as small charts on one time axis, each with this week's value and its volume. Each opens its own page: twelve weeks and the breakdown behind it.", build: buildMultiples},
		WidgetDef{ID: "changed", Title: "What changed", Icon: "i-activity", Group: "Overview", Sizes: []WidgetSize{SizeL}, ShowWhenEmpty: true,
			Def: "Home-grown artifacts that spread or went quiet, and new enrollments.", build: func(e *widgetEnv, w *Widget) { w.Kind = "changed" }},
		WidgetDef{ID: "top-artifacts", Title: "Artifacts this week", Icon: "i-box", Group: "Overview", Sizes: []WidgetSize{SizeL}, ShowWhenEmpty: true,
			Def: "The week's six most-reached artifacts with people, share and uses.", build: func(e *widgetEnv, w *Widget) { w.Kind = "top"; w.Href = "/artifacts" }},

		WidgetDef{ID: "spend-by-model", Title: "Spend by model", Icon: "i-dollar", Group: "Spend", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Weekly spend stacked by model over 12 weeks; turns are the volume.", build: buildSpendByModel},
		WidgetDef{ID: "cache-hit", Title: "Cache hit rate", Icon: "i-database", Group: "Spend", Sizes: []WidgetSize{SizeS, SizeM, SizeL},
			Def: "Share of input tokens read from the prompt cache, by week; input tokens are the volume.", build: buildCacheHit},
		WidgetDef{ID: "context-cost", Title: "Context cost", Icon: "i-database", Group: "Spend", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "This week's spend by how much context a prompt started with; prompts are the volume.", build: buildContextCost},
		WidgetDef{ID: "subagent-spend", Title: "Sub-agent spend", Icon: "i-users", Group: "Spend", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Weekly spend attributed to sub-agents, stacked by agent type; turns are the volume.", build: buildSubagentSpend},

		WidgetDef{ID: "tool-failures", Title: "Tool failure rate", Icon: "i-alert", Group: "Workflow", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Failed calls per 100 for the week's busiest tools; calls are the volume.", build: buildToolFailures},
		WidgetDef{ID: "permission-wait", Title: "Permission wait", Icon: "i-clock", Group: "Workflow", Sizes: []WidgetSize{SizeS, SizeM, SizeL},
			Def: "Minutes tool calls waited for a permission answer, by week; tool calls are the volume.", build: buildPermissionWait},
		WidgetDef{ID: "hook-time", Title: "Hook time", Icon: "i-clock", Group: "Workflow", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Minutes spent running hooks, by week and source; runs are the volume.", build: buildHookTime},
		WidgetDef{ID: "activity-heatmap", Title: "When the team works", Icon: "i-grid", Group: "Workflow", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Model turns by weekday and hour (UTC) over four weeks; hours with fewer people than the floor stay blank.", build: buildHeatmap},

		WidgetDef{ID: "adoption-funnel", Title: "Skill adoption funnel", Icon: "i-filter", Group: "Adoption", Sizes: []WidgetSize{SizeS, SizeM, SizeL},
			Def: "People with a skill installed, who loaded one, who used one in 2+ sessions, who came back.", build: buildFunnel},
		WidgetDef{ID: "top-skills", Title: "Top skills by reach", Icon: "i-users", Group: "Adoption", Sizes: []WidgetSize{SizeS, SizeM, SizeL},
			Def: "Skills by people who loaded them this week, with the share of active people.", build: buildTopSkills},
		WidgetDef{ID: "skill-spread", Title: "Skill spread", Icon: "i-activity", Group: "Adoption", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "New adopters per week: people loading a skill for the first time, stacked by skill.", build: buildSpread},
		WidgetDef{ID: "rollout-progress", Title: "Rollout progress", Icon: "i-check", Group: "Adoption", Sizes: []WidgetSize{SizeS, SizeM, SizeL},
			Def: "Each rolled-out artifact: people who have loaded it, of the people enrolled.", build: buildRollouts},
		WidgetDef{ID: "installed-unused", Title: "Installed, not used", Icon: "i-eye", Group: "Adoption", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Skills, plugins and org-wide MCP servers people have but did not use this week, with how many of them.", build: buildUnused},
		WidgetDef{ID: "artifact-before-after", Title: "Before / after an artifact", Icon: "i-repeat", Group: "Adoption", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Failed calls per 100 for its users, 4 weeks before vs after first use — the newest rollout, else the top org artifact.", build: buildBeforeAfterWidget},

		WidgetDef{ID: "spend-movers", Title: "What moved spend", Icon: "i-dollar", Group: "Sponsor", Sizes: []WidgetSize{SizeL}, ShowWhenEmpty: true,
			Def: "The changes behind the cost, with their dates: versions that read less from cache, the start-up cost of sessions, rollouts and hand entries.", build: buildSpendMovers},
		WidgetDef{ID: "rollout-effects", Title: "Rollouts: reach and effect", Icon: "i-check", Group: "Sponsor", Sizes: []WidgetSize{SizeM, SizeL}, ShowWhenEmpty: true,
			Def: "Each rollout: who it reached this week and its \"Did it help?\" main measure with the people behind it, with a warning when another change landed the same week; then the tools nobody rolled out that spread past the floor on their own.", build: buildRolloutEffects},
		WidgetDef{ID: "delivery-repos", Title: "Delivery by repository", Icon: "i-branch", Group: "Delivery", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Commits, merges, median merge time and reverts by repository this week; a repository under the floor folds into other.", build: buildDeliveryRepos},
		WidgetDef{ID: "denials-trend", Title: "Permission denials", Icon: "i-alert", Group: "Workflow", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Tool calls stopped by a permission, by week, with no names; all decisions are the volume.", build: buildDenialsTrend},

		WidgetDef{ID: "delivery-commits", Title: "Commits by repository", Icon: "i-branch", Group: "Delivery", Sizes: []WidgetSize{SizeM, SizeL},
			Def: "Weekly commits stacked by repository over 12 weeks; sessions are the volume.", build: buildDeliveryCommits},
	)
}

// ---- builders --------------------------------------------------------------------------------

func buildMeasure(e *widgetEnv, w *Widget, key string) {
	w.Kind = "measure"
	for i := range e.ov.Measures {
		if e.ov.Measures[i].Key != key {
			continue
		}
		m := e.ov.Measures[i]
		w.Measure = &m
		w.Href = m.Href
		if w.Size == SizeL {
			w.Line = &LineChart{Values: m.Trend, Labels: weekTags(e.weeks), Fmt: chartFmt(m.Unit), Color: m.Color,
				Unit: chartUnit(m), Label: m.Label + ", 12 weeks"}
			w.Hint = "12 weeks · " + chartUnit(m)
			w.Vol = m.Vol
		}
		return
	}
	w.Empty = CopyNotObserved
}

func buildMultiples(e *widgetEnv, w *Widget) {
	var ps []PanelData
	for _, m := range e.ov.Measures {
		ps = append(ps, PanelData{Title: m.Label, Value: m.ValueText, Note: plainVol(m.Vol), Values: m.Trend, Color: m.Color,
			Href: m.Href + "?week=" + string(e.week)})
	}
	w.Chart = &ChartSpec{Type: "multiples", Panels: ps}
	w.Hint = "12 weeks · " + weekTag(e.weeks[0]) + "–" + weekTag(e.week)
}

// plainVol strips the bold markup from a measure's volume line.
func plainVol(h HTML) string {
	return strings.NewReplacer("<b>", "", "</b>", "").Replace(string(h))
}

// topSeries keeps the n names with the largest totals and folds the rest into "other".
func topSeries(byName map[string][]float64, n int, otherLabel string) ([]SeriesData, []LegendItem) {
	type kv struct {
		name string
		tot  float64
	}
	var all []kv
	for k, v := range byName {
		t := 0.0
		for _, x := range v {
			t += x
		}
		all = append(all, kv{k, t})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].tot != all[j].tot {
			return all[i].tot > all[j].tot
		}
		return all[i].name < all[j].name
	})
	var out []SeriesData
	var other []float64
	for i, x := range all {
		if i < n && x.name != rollup.ScopeOther {
			out = append(out, SeriesData{Name: x.name, Values: byName[x.name]})
			continue
		}
		if other == nil {
			other = make([]float64, len(byName[x.name]))
		}
		for j, v := range byName[x.name] {
			other[j] += v
		}
	}
	if other != nil {
		out = append(out, SeriesData{Name: otherLabel, Values: other})
	}
	legend := make([]LegendItem, 0, len(out))
	for i := range out {
		out[i].Color = seriesColor(i)
		legend = append(legend, LegendItem{Label: out[i].Name, Color: out[i].Color})
	}
	return out, legend
}

func seriesColor(i int) string { return fmt.Sprintf("var(--series-%d)", i%8+1) }

func buildSpendByModel(e *widgetEnv, w *Widget) {
	r, ok := e.reader()
	if !ok {
		w.Empty = errNotRecorded.Error()
		return
	}
	from, to := e.window()
	rows, err := r.ModelSpend(e.ctx, from, to)
	if err != nil {
		w.Empty = "Could not read model spend."
		return
	}
	byName := map[string][]float64{}
	turns, spend := 0, 0.0
	for _, x := range rows {
		i := e.weekIndex(x.Day)
		if i < 0 {
			continue
		}
		if byName[x.Name] == nil {
			byName[x.Name] = make([]float64, len(e.weeks))
		}
		byName[x.Name][i] += x.CostUSD
		turns += x.Turns
		spend += x.CostUSD
	}
	if len(byName) == 0 {
		w.Empty = "No model turns in the last 12 weeks."
		return
	}
	series, legend := topSeries(byName, 4, "other models")
	w.Chart = &ChartSpec{Type: "area", Labels: weekTags(e.weeks), Series: series, Fmt: "money"}
	w.Legend = legend
	w.Hint = "12 weeks · USD"
	w.Href = "/spend?week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> over 12 weeks on <b>%s</b> turns", moneyOrUnpriced(spend, int64(turns)), comma(int64(turns))))
}

func buildCacheHit(e *widgetEnv, w *Widget) {
	vals := make([]float64, len(e.fleet))
	var tokens int64
	for i, f := range e.fleet {
		in := f.InputTokens + f.CacheReadTokens + f.CacheWriteTokens
		if in > 0 {
			vals[i] = 100 * float64(f.CacheReadTokens) / float64(in)
		}
	}
	cur := e.fleet[len(e.fleet)-1]
	tokens = cur.InputTokens + cur.CacheReadTokens + cur.CacheWriteTokens
	if tokens == 0 {
		w.Empty = "No input tokens this week — " + CopyNotObserved + "."
		return
	}
	w.Chart = &ChartSpec{Type: "line", Line: LineChart{Values: vals, Labels: weekTags(e.weeks), Fmt: "one", Color: "var(--series-5)", Unit: "%", Label: "cache hit rate, 12 weeks"}}
	w.Hint = "12 weeks · % of input"
	w.Vol = HTML(fmt.Sprintf("<b>%s%%</b> this week · <b>%s</b> of <b>%s</b> input tokens from cache", oneDec(vals[len(vals)-1]), compact(cur.CacheReadTokens), compact(tokens)))
}

func buildContextCost(e *widgetEnv, w *Widget) {
	sr, ok := e.f.(SignalReader)
	if !ok {
		w.Empty = errNotRecorded.Error()
		return
	}
	facts, err := sr.WorkFacts(e.ctx, e.week)
	if err != nil || len(facts.Context) == 0 {
		w.Empty = "No prompts with a recorded context this week."
		return
	}
	var bars []BarItem
	prompts, spend := 0, 0.0
	for _, c := range facts.Context {
		bars = append(bars, BarItem{Label: c.Label, Value: c.Cost})
		prompts += c.Prompts
		spend += c.Cost
	}
	w.Chart = &ChartSpec{Type: "bars", Bars: bars, Fmt: "money"}
	w.Hint = "this week · USD by starting context"
	w.Href = "/spend?week=" + string(e.week)
	parts := make([]string, 0, len(facts.Context))
	for _, c := range facts.Context {
		parts = append(parts, fmt.Sprintf("%s %s", esc(c.Label), comma(int64(c.Prompts))))
	}
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> on <b>%s</b> prompts · %s", money(spend), comma(int64(prompts)), strings.Join(parts, " · ")))
}

func buildSubagentSpend(e *widgetEnv, w *Widget) {
	r, ok := e.reader()
	if !ok {
		w.Empty = errNotRecorded.Error()
		return
	}
	from, to := e.window()
	rows, err := r.AttributedSpend(e.ctx, "subagent", from, to)
	if err != nil {
		w.Empty = "Could not read sub-agent spend."
		return
	}
	named := e.namedOfKind("subagent")
	byName := map[string][]float64{}
	turns, spend := 0, 0.0
	for _, x := range rows {
		i := e.weekIndex(x.Day)
		if i < 0 {
			continue
		}
		name := x.Name
		if !named[name] {
			name = rollup.ScopeOther // below the floor: the name never reaches the page
		}
		if byName[name] == nil {
			byName[name] = make([]float64, len(e.weeks))
		}
		byName[name][i] += x.CostUSD
		turns += x.Turns
		spend += x.CostUSD
	}
	if len(byName) == 0 {
		w.Empty = "No spend attributed to a sub-agent in the last 12 weeks."
		return
	}
	series, legend := topSeries(byName, 4, "other")
	w.Chart = &ChartSpec{Type: "stack", Labels: weekTags(e.weeks), Series: series, Fmt: "money"}
	w.Legend = legend
	w.Hint = "12 weeks · USD"
	w.Href = "/spend?week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> over 12 weeks on <b>%s</b> sub-agent turns", money(spend), comma(int64(turns))))
}

// namedOfKind is the set of names of one kind that the floor leaves named this week or in the
// window (the adoption report's named rows). Built-in and org names are always named.
func (e *widgetEnv) namedOfKind(kind string) map[string]bool {
	out := map[string]bool{}
	rep, err := e.adoption()
	if err != nil {
		return out
	}
	for _, a := range rep.Artifacts {
		if a.Kind == kind {
			out[a.Name] = true
		}
	}
	for _, wk := range rep.Spread {
		for name := range wk.ByName {
			if name != rollup.ScopeOther {
				out[name] = true
			}
		}
	}
	return out
}

func buildToolFailures(e *widgetEnv, w *Widget) {
	r, ok := e.reader()
	if !ok {
		w.Empty = errNotRecorded.Error()
		return
	}
	from, to, err := rollup.WeekRange(e.week)
	if err != nil {
		w.Empty = "Could not read tool calls."
		return
	}
	stats, err := r.ToolStats(e.ctx, from, to)
	if err != nil {
		w.Empty = "Could not read tool calls."
		return
	}
	named := e.namedOfKind("mcp")
	type agg struct{ calls, failed int }
	byTool := map[string]*agg{}
	var order []string
	total, failed := 0, 0
	for _, s := range stats {
		name := toolLabel(s.Tool, named)
		a := byTool[name]
		if a == nil {
			a = &agg{}
			byTool[name] = a
			order = append(order, name)
		}
		a.calls += s.Calls
		a.failed += s.Failed
		total += s.Calls
		failed += s.Failed
	}
	if total == 0 {
		w.Empty = "No tool calls this week — " + CopyNotObserved + "."
		return
	}
	sort.SliceStable(order, func(i, j int) bool { return byTool[order[i]].calls > byTool[order[j]].calls })
	if len(order) > 8 {
		order = order[:8]
	}
	var bars []BarItem
	for _, n := range order {
		a := byTool[n]
		bars = append(bars, BarItem{Label: fmt.Sprintf("%s (%s)", n, compact(int64(a.calls))), Value: 100 * float64(a.failed) / float64(a.calls)})
	}
	w.Chart = &ChartSpec{Type: "bars", Bars: bars, Fmt: "one"}
	w.Hint = "this week · failed per 100 calls"
	w.Href = "/measure/" + KeyFailed + "?week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> failed of <b>%s</b> tool calls · calls per tool in brackets", comma(int64(failed)), comma(int64(total))))
}

// toolLabel names a tool for the page: an MCP tool reads as its server, and a server the floor
// folds reads as "mcp: other".
func toolLabel(tool string, namedMCP map[string]bool) string {
	if !strings.HasPrefix(tool, "mcp__") {
		return tool
	}
	parts := strings.SplitN(tool, "__", 3)
	if len(parts) < 2 {
		return "mcp: other"
	}
	server := parts[1]
	if rest, ok := strings.CutPrefix(server, "plugin_"); ok {
		if i := strings.IndexByte(rest, '_'); i > 0 {
			rest = rest[i+1:]
		}
		server = rest
	}
	if namedMCP[server] {
		return "mcp: " + server
	}
	return "mcp: other"
}

func buildPermissionWait(e *widgetEnv, w *Widget) {
	vals := make([]float64, len(e.fleet))
	for i, f := range e.fleet {
		vals[i] = float64(f.PermissionWaitMS) / 60000
	}
	cur := e.fleet[len(e.fleet)-1]
	if cur.ToolCalls == 0 {
		w.Empty = "No tool calls this week — " + CopyNotObserved + "."
		return
	}
	waited := false
	for _, f := range e.fleet {
		waited = waited || f.PermissionWaitMS > 0
	}
	if !waited {
		// A flat zero would read as "nobody waits". The wait was measured with Claude Code's
		// PermissionRequest hook, which enroll no longer registers: its answer could approve a
		// tool call. Prompts are still counted, on Workflow, from Claude Code's telemetry.
		w.Empty = "Waits on permission prompts are not measured. How many prompts people answered is on Workflow, under Permission friction."
		return
	}
	w.Chart = &ChartSpec{Type: "line", Line: LineChart{Values: vals, Labels: weekTags(e.weeks), Fmt: "one", Color: "var(--series-7)", Unit: "min", Label: "permission wait, 12 weeks"}}
	w.Hint = "12 weeks · minutes"
	w.Href = "/workflow?week=" + string(e.week)
	per100 := 0.0
	if cur.ToolCalls > 0 {
		per100 = float64(cur.PermissionWaitMS) / 1000 / float64(cur.ToolCalls) * 100
	}
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> this week on <b>%s</b> tool calls · %s s per 100 calls", duration(cur.PermissionWaitMS), comma(int64(cur.ToolCalls)), oneDec(per100)))
}

func buildHookTime(e *widgetEnv, w *Widget) {
	r, ok := e.reader()
	if !ok {
		w.Empty = errNotRecorded.Error()
		return
	}
	from, to := e.window()
	rows, err := r.HookTime(e.ctx, from, to)
	if err != nil {
		w.Empty = "Could not read hook runs."
		return
	}
	// A source is named when, in some day of the window, at least floor people ran it — the
	// Workflow page's rule on a longer window. Smaller sources fold into "other".
	people := map[string]int{}
	for _, x := range rows {
		people[x.Source] = max(people[x.Source], x.People)
	}
	byName := map[string][]float64{}
	runs, ms := 0, int64(0)
	for _, x := range rows {
		i := e.weekIndex(x.Day)
		if i < 0 {
			continue
		}
		name := x.Source
		if people[name] < e.floor {
			name = rollup.ScopeOther
		}
		if byName[name] == nil {
			byName[name] = make([]float64, len(e.weeks))
		}
		byName[name][i] += float64(x.MS) / 60000
		runs += x.Runs
		ms += x.MS
	}
	if len(byName) == 0 {
		w.Empty = "No hook runs in the last 12 weeks."
		return
	}
	series, legend := topSeries(byName, 4, "other")
	w.Chart = &ChartSpec{Type: "stack", Labels: weekTags(e.weeks), Series: series, Fmt: "one"}
	w.Legend = legend
	w.Hint = "12 weeks · minutes"
	w.Href = "/spend?week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> over 12 weeks on <b>%s</b> hook runs", duration(ms), comma(int64(runs))))
}

var weekdayLabels = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

func buildHeatmap(e *widgetEnv, w *Widget) {
	r, ok := e.reader()
	if !ok {
		w.Empty = errNotRecorded.Error()
		return
	}
	first := e.weeks[0]
	if len(e.weeks) >= 4 {
		first = e.weeks[len(e.weeks)-4]
	}
	from, _, err1 := rollup.WeekRange(first)
	_, to, err2 := rollup.WeekRange(e.week)
	if err1 != nil || err2 != nil {
		w.Empty = "Could not read turns."
		return
	}
	cells, err := r.ActivityHeat(e.ctx, from, to)
	if err != nil {
		w.Empty = "Could not read turns."
		return
	}
	// Every cell starts blank, and an hour with nobody stays blank like one with fewer than the
	// floor: drawn apart, a blank cell would say that one to four people worked that hour.
	grid := make([][]float64, 7)
	for i := range grid {
		grid[i] = make([]float64, 24)
		for h := range grid[i] {
			grid[i][h] = math.NaN()
		}
	}
	turns := 0
	for _, c := range cells {
		row := (c.Weekday + 6) % 7 // SQLite %w: 0 is Sunday; rows start on Monday
		if row < 0 || row > 6 || c.Hour < 0 || c.Hour > 23 {
			continue
		}
		turns += c.Turns
		if c.People < e.floor {
			continue
		}
		grid[row][c.Hour] = float64(c.Turns)
	}
	if turns == 0 {
		w.Empty = "No model turns in the last four weeks."
		return
	}
	cols := make([]string, 24)
	for h := range cols {
		cols[h] = fmt.Sprintf("%02d", h)
	}
	w.Chart = &ChartSpec{Type: "heat", Rows: weekdayLabels, Cols: cols, Cells: grid, Fmt: "int"}
	w.Hint = "4 weeks · turns · UTC"
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> turns in four weeks · an hour with fewer than %d people, none included, is left blank", comma(int64(turns)), e.floor))
}

func buildFunnel(e *widgetEnv, w *Widget) {
	rep, err := e.adoption()
	if err != nil {
		w.Empty = "Adoption is " + errNotRecorded.Error() + "."
		return
	}
	f := rep.Funnel
	if f.Installed == 0 && f.Loaded == 0 {
		w.Empty = "No skill was in anyone's context this week — " + CopyNotObserved + "."
		return
	}
	of := func(a, b int) string {
		if b <= 0 {
			return "—"
		}
		return fmt.Sprintf("%s of %d", pct(float64(a)/float64(b)), b)
	}
	w.Chart = &ChartSpec{Type: "funnel", Steps: []FunnelStep{
		{Label: "Installed", Value: float64(f.Installed), Note: of(f.Installed, e.ov.activePeople())},
		{Label: "Loaded", Value: float64(f.Loaded), Note: of(f.Loaded, f.Installed)},
		{Label: "Used 2+ sessions", Value: float64(f.Repeat), Note: of(f.Repeat, f.Loaded)},
		{Label: "Came back", Value: float64(f.Returning), Note: of(f.Returning, f.Loaded)},
	}}
	w.Hint = "this week · people"
	w.Href = "/artifacts?filter=all&q=&week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("distinct people across every skill · <b>%d</b> active this week · came back: also loaded one in the 4 weeks before", e.ov.activePeople()))
}

// activePeople is the week's active count from the first measure.
func (o *Overview) activePeople() int {
	for _, m := range o.Measures {
		if m.Key == KeyActive {
			return int(m.Value)
		}
	}
	return 0
}

func buildTopSkills(e *widgetEnv, w *Widget) {
	rep, err := e.adoption()
	if err != nil {
		w.Empty = "Adoption is " + errNotRecorded.Error() + "."
		return
	}
	active := e.ov.activePeople()
	var bars []BarItem
	people := 0
	for _, a := range rep.Artifacts {
		if a.Kind != "skill" || a.Loaded == 0 || !rollup.NamedByUse(a.Scope, a.Loaded, e.floor) {
			continue
		}
		bars = append(bars, BarItem{Label: fmt.Sprintf("%s (%s)", a.Name, shareOf(a.Loaded, active)), Value: float64(a.Loaded)})
		people += a.Loaded
		if len(bars) == 8 {
			break
		}
	}
	if len(bars) == 0 {
		w.Empty = fmt.Sprintf("No skill reached %d people this week.", e.floor)
		return
	}
	w.Chart = &ChartSpec{Type: "bars", Bars: bars, Fmt: "int"}
	w.Hint = "this week · people"
	w.Href = "/artifacts?filter=all&week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("people who loaded each skill, share of <b>%d</b> active in brackets · names below %d people fold into other", active, e.floor))
}

func buildSpread(e *widgetEnv, w *Widget) {
	rep, err := e.adoption()
	if err != nil {
		w.Empty = "Adoption is " + errNotRecorded.Error() + "."
		return
	}
	// skills maps each named skill to whether it may keep its name here: a home-grown skill
	// fewer than floor people loaded this week folds into "other" with the rest.
	skills := map[string]bool{}
	for _, a := range rep.Artifacts {
		if a.Kind == "skill" {
			skills[a.Name] = rollup.NamedByUse(a.Scope, a.Loaded, e.floor)
		}
	}
	byName := map[string][]float64{}
	total := 0
	for i, wk := range rep.Spread {
		for name, c := range wk.ByName {
			if name != rollup.ScopeOther {
				named, isSkill := skills[name]
				if !isSkill {
					continue
				}
				if !named {
					name = rollup.ScopeOther
				}
			}
			if byName[name] == nil {
				byName[name] = make([]float64, len(rep.Spread))
			}
			byName[name][i] += float64(c)
			total += c
		}
	}
	if total == 0 {
		w.Empty = "Nobody loaded a skill for the first time in the last 12 weeks."
		return
	}
	series, legend := topSeries(byName, 4, "other")
	labels := make([]string, len(rep.Spread))
	for i, wk := range rep.Spread {
		labels[i] = weekTag(wk.Week)
	}
	w.Chart = &ChartSpec{Type: "stack", Labels: labels, Series: series, Fmt: "int"}
	w.Legend = legend
	w.Hint = "12 weeks · first-time users"
	w.Href = "/artifacts?filter=all&week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> first loads of a skill in 12 weeks · one person counts once per skill", comma(int64(total))))
}

func buildRollouts(e *widgetEnv, w *Widget) {
	rep, err := e.adoption()
	if err != nil {
		w.Empty = "Adoption is " + errNotRecorded.Error() + "."
		return
	}
	if len(rep.Rollouts) == 0 {
		w.Empty = "No rollouts yet: register one on Artifacts › Rollouts and changes."
		w.Href = "/settings#settings-artifacts"
		return
	}
	hooks := e.hookPeople()
	var items []ProgressItem
	for i, r := range rep.Rollouts {
		if i == 6 {
			break
		}
		items = append(items, ProgressItem{Label: r.Name, Value: float64(rolloutUse(r, hooks)), Total: float64(r.Enrolled),
			Note: fmt.Sprintf("%s · arrived %s", r.Kind, r.Arrived)})
	}
	w.Chart = &ChartSpec{Type: "progress", Items: items}
	w.Hint = "people who have loaded it · of enrolled"
	w.Href = "/settings#settings-artifacts"
	w.Vol = HTML(fmt.Sprintf("<b>%d</b> enrolled · a person counts once they load it, any week up to %s; a hooks-only plugin counts the people its hooks ran for this week", e.sum.Enrolled, esc(weekTag(e.week))))
}

func buildUnused(e *widgetEnv, w *Widget) {
	rep, err := e.adoption()
	if err != nil {
		w.Empty = "Adoption is " + errNotRecorded.Error() + "."
		return
	}
	hooks := e.hookPeople()
	rows := make([]adoption.Artifact, 0)
	folded := 0
	for _, a := range rep.Artifacts {
		a.Loaded = pluginUse(a, hooks) // a hooks-only plugin is used through its hooks
		if a.Installed == 0 || a.Unused() == 0 {
			continue
		}
		// A home-grown name is named only once the floor of people load it: being installed for
		// five is not enough, since the few who load it would be the ones it names.
		if !rollup.NamedByUse(a.Scope, a.Loaded, e.floor) {
			folded++
			continue
		}
		rows = append(rows, a)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Unused() > rows[j].Unused() })
	if len(rows) == 0 {
		w.Empty = "Everything installed was loaded by the people who have it."
		return
	}
	var items []ProgressItem
	unused := 0
	for i, a := range rows {
		unused += a.Unused()
		if i < 6 {
			items = append(items, ProgressItem{Label: a.Name, Value: float64(a.Loaded), Total: float64(a.Installed),
				Note: fmt.Sprintf("%d have it and did not load it", a.Unused())})
		}
	}
	w.Chart = &ChartSpec{Type: "progress", Items: items}
	w.Hint = "this week · loaded of installed · installed means in a session's context, or rolled out to everyone for an MCP server"
	w.Href = "/artifacts?filter=all&week=" + string(e.week)
	vol := fmt.Sprintf("<b>%d</b> with idle installs · person-item pairs idle: %d", len(rows), unused)
	if folded > 0 {
		vol += fmt.Sprintf(" · home-grown names fewer than %d people load are not named", e.floor)
	}
	w.Vol = HTML(vol)
}

func buildBeforeAfterWidget(e *widgetEnv, w *Widget) {
	rep, err := e.adoption()
	if err != nil {
		w.Empty = "Adoption is " + errNotRecorded.Error() + "."
		return
	}
	// The newest rollout with users, else the most-loaded org artifact, else the most-loaded named.
	name, kind := "", ""
	for _, r := range rep.Rollouts {
		if r.People > 0 {
			name, kind = r.Name, r.Kind
			break
		}
	}
	if name == "" {
		for _, a := range rep.Artifacts {
			if a.Scope == rollup.ScopeOrg && a.Loaded > 0 {
				name, kind = a.Name, a.Kind
				break
			}
		}
	}
	if name == "" {
		for _, a := range rep.Artifacts {
			if a.Scope != rollup.ScopeBuiltin && a.Loaded > 0 {
				name, kind = a.Name, a.Kind
				break
			}
		}
	}
	if name == "" {
		w.Empty = "No artifact to compare yet."
		return
	}
	d, err := ArtifactDetailView(e.ctx, e.clk, e.f, e.s, e.week, kind, name)
	if err != nil || d.NotFound {
		w.Empty = "Could not build the comparison."
		return
	}
	w.Title = "Before / after " + name
	w.Href = "/artifacts/" + url.PathEscape(kind) + "/" + url.PathEscape(name)
	w.Hint = "failed calls / 100 · per person"
	if d.BA.Empty != "" {
		w.Empty = d.BA.Empty
		return
	}
	dots := d.BA.Primary.Dots
	w.Chart = &ChartSpec{Type: "ba", BA: &dots}
	w.Vol = d.BA.Primary.Note
	if d.BA.Caption != "" {
		w.Vol += HTML(" · " + esc(d.BA.Caption))
	}
}

func buildDeliveryCommits(e *widgetEnv, w *Widget) {
	byName := map[string][]float64{}
	commits, sessions := 0, 0
	for i, wk := range e.weeks {
		rows, err := deliveryRows(e.ctx, e.f, e.s, wk)
		if err != nil {
			w.Empty = "Could not read delivery."
			return
		}
		for _, d := range rows {
			if d.Repo == "" {
				continue // the fleet row; repositories carry the split
			}
			if byName[d.Repo] == nil {
				byName[d.Repo] = make([]float64, len(e.weeks))
			}
			byName[d.Repo][i] += float64(d.Commits)
			commits += d.Commits
			sessions += d.Sessions
		}
	}
	if commits == 0 {
		w.Empty = "No commits observed in the last 12 weeks — turn on a git adapter in Settings."
		w.Href = "/settings#settings-delivery"
		return
	}
	series, legend := topSeries(byName, 4, "other repositories")
	for i := range legend {
		legend[i].Label = shortRepo(legend[i].Label)
		series[i].Name = legend[i].Label
	}
	w.Chart = &ChartSpec{Type: "stack", Labels: weekTags(e.weeks), Series: series, Fmt: "int"}
	w.Legend = legend
	w.Hint = "12 weeks · commits"
	w.Href = "/delivery?week=" + string(e.week)
	w.Vol = HTML(fmt.Sprintf("<b>%s</b> commits on <b>%s</b> sessions over 12 weeks", comma(int64(commits)), comma(int64(sessions))))
}

// shortRepo drops the host from "github.com/acme/api".
func shortRepo(r string) string {
	if parts := strings.SplitN(r, "/", 2); len(parts) == 2 && strings.Contains(parts[0], ".") {
		return parts[1]
	}
	return r
}

func buildStoryFeed(e *widgetEnv, w *Widget) {
	w.Stories = buildStories(e)
	w.Hint = weekTag(e.week) + " · vs " + weekTag(e.fleet[max(len(e.fleet)-2, 0)].Week)
	if len(w.Stories) == 0 {
		w.Empty = "Nothing crossed a line this week: no stalled rollout, idle install, floor crossing, instructions drift, spend jump or retry storm."
	}
}
