package httpd

// The render step: page data shapes for the templates, the chart drawing calls (web.SVG), and
// the chrome every screen shares.
// The view models come from internal/app/ui; this file only turns them into what the templates
// write. No screen here selects a person — the only per-person surface in the product is /api/me.

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/web"
)

// The template names, one per screen.
const (
	pageOverview  = "overview"
	pageArtifacts = "artifacts"
	pageArtifact  = "artifact"
	pageDelivery  = "delivery"
	pageSettings  = "settings"
	pageMe        = "me"
	pageMeasure   = "measure"
	pageSpend     = "spend"
	pageWorkflow  = "workflow"
	pageTimeline  = "timeline"
	pageNotColl   = "notcollected"
	pageRegistry  = "registry"
	pageChange    = "change"
)

// changePage is /artifacts/rollouts/{id}: one recorded change and whether it helped.
type changePage struct {
	web.Chrome
	VM       ui.ChangePage
	HelpSVGs []web.SVG
}

// registryPage is /artifacts/rollouts: the organization's rollouts and recorded changes.
type registryPage struct {
	web.Chrome
	VM                                  ui.RegistryPage
	Notice                              string
	InfoRollouts, InfoChanges, InfoGoal string
}

type timelinePage struct {
	web.Chrome
	VM       ui.TimelinePage
	LanesSVG web.SVG
}

type measureView struct {
	ui.Measure
	SparkSVG web.SVG
}

type artifactRowView struct {
	ui.ArtifactRow
	SparkSVG web.SVG
}

type overviewPage struct {
	web.Chrome
	VM              ui.Overview
	Measures        []measureView
	Top             []artifactRowView
	FloorNote       string
	EnrollEmptyCopy string
	Runs            []widgetRunView
	Gallery         []ui.GalleryItem
	LayoutJSON      string // the current layout, for the customize panel
	DefaultJSON     string // the default layout, for "Reset"
	SponsorJSON     string // the Sponsor layout, for "Sponsor layout"
}

// widgetView is one built widget with its drawing.
type widgetView struct {
	ui.Widget
	SparkSVG web.SVG // measure at S or M
	ChartSVG web.SVG // measure at L, every chart widget
	WeekTag  string  // the measure card's week chip
}

type widgetRunView struct {
	Kind  string
	ID    string
	Items []widgetView
}

type artifactsPage struct {
	web.Chrome
	VM        ui.Artifacts
	FunnelSVG web.SVG
	ChartSVG  web.SVG
	Rows      []artifactRowView
}

type artifactPage struct {
	web.Chrome
	VM           ui.ArtifactDetail
	ReachSVG     web.SVG
	BAPrimarySVG web.SVG
	BASecSVG     web.SVG
	HelpSVGs     []web.SVG // "Did it help?": the paired dots, one per measure (empty for a measure with none)
}

// InfoUnseen is the ⓘ on "Did it help?" when Cardo Flash does not see what the artifact is for.
func (artifactPage) InfoUnseen() string { return ui.InfoUnseen }

type spendPage struct {
	web.Chrome
	VM         ui.SpendPage
	TrendSVG   web.SVG
	VersionSVG web.SVG
	StartSVG   web.SVG
}

type workflowPage struct {
	web.Chrome
	VM      ui.WorkflowPage
	LoopSVG web.SVG
}

type measurePage struct {
	web.Chrome
	VM           ui.MeasureDetail
	ChartSVG     web.SVG
	BreakdownSVG web.SVG
}

type deliveryPage struct {
	web.Chrome
	SyncTag  string
	VM       ui.DeliveryScreen
	FlowSVG  web.SVG
	MergeSVG web.SVG
}

type settingsPage struct {
	web.Chrome
	VM         ui.Settings
	RosterNote string
	Notice     string
}

type mePage struct {
	web.Chrome
	VM             ui.Me
	SuggestionNote string
	// Filled is the invented demo's /demo/me: the page is rendered with one invented person's
	// figures, and app.js fetches nothing.
	Filled bool
	// TrendSVGs are the switch's charts, one per VM.Trends entry (empty for an empty trend).
	TrendSVGs []web.SVG
}

// The private page's ⓘ notes. The page says each thing in a few words and keeps the why behind
// the mark beside it, like every other screen.
func (mePage) InfoDemo() string   { return ui.InfoMeDemo }
func (mePage) InfoLink() string   { return ui.InfoMeLink }
func (mePage) InfoStored() string { return ui.InfoMeStored }
func (mePage) InfoRemove() string { return ui.InfoMeRemove }

// meTrendSVGs draws one chart per trend of the person's page.
func meTrendSVGs(trends []ui.MeTrend) []web.SVG {
	out := make([]web.SVG, len(trends))
	for i, t := range trends {
		if t.Empty == "" {
			out[i] = multiLineSVG(t.Chart)
		}
	}
	return out
}

// chrome builds the shared shell: rail counts, week picker and the enroll command.
func (s *UIServer) chrome(active string, week domain.Week, navActive, navArtifacts, navDelivery, title, crumb string) web.Chrome {
	prev, next := weekURLs(week)
	if !ui.WeekBefore(week, ui.CurrentWeek(s.deps.Clock.Now())) {
		next = "" // the future has no data: the › button is disabled on the current week
	}
	dbTag := "DB —"
	dbPath := s.deps.Cfg.DataDir + "/cardo-flash.db"
	if s.deps.Demo.DBPath != "" {
		dbPath = s.deps.Demo.DBPath
	}
	if fi, err := os.Stat(dbPath); err == nil {
		dbTag = "DB " + fmt.Sprintf("%.0f MB", float64(fi.Size())/(1024*1024))
	}
	return web.Chrome{
		Title: title, Crumb: crumb, CrumbLinks: crumbLinks(crumb), Active: active,
		NavActive: navActive, NavArtifacts: navArtifacts, NavDelivery: navDelivery,
		ServerName: s.serverName(),
		ServerID:   s.deps.Cfg.ServerID,
		WeekLabel:  weekNumber(week), WeekDates: weekDatesShort(week), WeekTag: weekTag(week),
		WeekPrev: prev, WeekNext: next,
		DBTag: dbTag, Version: s.deps.Version,
		Demo: s.deps.Demo.Active, DemoAvailable: s.deps.Demo.Available || s.deps.Demo.Active,
		DemoName: s.deps.Demo.Name, DemoTitle: s.deps.Demo.Title, DemoInvented: s.deps.Demo.Invented,
		DemoChoices:  demoChoices(s.deps.Demo.Choices),
		ShowDelivery: s.gitConnected() || (navDelivery != "·" && navDelivery != "—"),
		Design:       s.design(),
	}
}

// design reads the server-wide look (ui_design). Every page shell reads it on each request, so a
// saved change shows on the next page load.
func (s *UIServer) design() string {
	if s.deps.Demo.Design != nil {
		return ui.DesignOf(s.deps.Demo.Design())
	}
	if s.deps.Settings == nil {
		return ui.DesignClassic
	}
	v, _ := s.deps.Settings.Get(context.Background(), ui.KeyUIDesign)
	return ui.DesignOf(v)
}

// DesignSource is the live server's design reader, handed to each demo so a demo page shows the
// look chosen in Settings.
func (s *UIServer) DesignSource() func() string { return s.design }

// gitConnected reports whether commits come from a git adapter (merges, reverts observed).
func (s *UIServer) gitConnected() bool {
	if s.deps.Settings == nil {
		return false
	}
	v, err := s.deps.Settings.Get(context.Background(), "commit_source")
	return err == nil && v == "git"
}

func demoChoices(cs []DemoChoice) []web.DemoChoice {
	out := make([]web.DemoChoice, len(cs))
	for i, c := range cs {
		out[i] = web.DemoChoice{Name: c.Name, Title: c.Title, Label: demoLabel(c)}
	}
	return out
}

// demoLabel is the picker's text for a dataset. A seeded organization reads "Invented data ·
// Acme" (the title up to its colon): the picker is the marker that no number on the page is real,
// so it says so in two words rather than in a box over every page. Imported transcripts are real
// history, only not live: "Demo · " and their title.
func demoLabel(c DemoChoice) string {
	if c.Name == "transcripts" {
		return "Demo · " + c.Title
	}
	short, _, _ := strings.Cut(c.Title, ":")
	return "Invented data · " + strings.TrimSpace(short)
}

// crumbPages are the screens a crumb part can name; a part names its own page.
var crumbPages = map[string]string{
	"overview": "/", "artifacts": "/artifacts", "spend": "/spend",
	"friction": "/workflow", "timeline": "/timeline", "delivery": "/delivery", "settings": "/settings",
	"rollouts and changes": "/artifacts/rollouts",
}

// crumbLinks turns "artifacts / command / deploy-check" into links for every part but the last,
// which is the page itself: artifacts opens the list, command opens the list filtered to
// commands.
func crumbLinks(crumb string) []web.CrumbLink {
	parts := strings.Split(crumb, " / ")
	out := make([]web.CrumbLink, len(parts))
	for i, p := range parts {
		out[i].Text = p
		if i == len(parts)-1 {
			continue
		}
		if href, ok := crumbPages[p]; ok {
			out[i].Href = href
		} else if i == 1 && parts[0] == "artifacts" {
			out[i].Href = "/artifacts?filter=all&q=" + url.QueryEscape(p)
		}
	}
	return out
}

// serverName is the rail's server label: the public host's first label when one is configured (a proxied
// install binds 0.0.0.0, which says nothing), else the bind address.
func (s *UIServer) serverName() string {
	if u, err := url.Parse(strings.TrimSpace(s.deps.Cfg.PublicURL)); err == nil && u.Hostname() != "" {
		// The rail box fits a short label beside the server id: the first host label, or the
		// whole address when the host is an IP (its first label "127" says nothing).
		if net.ParseIP(u.Hostname()) != nil {
			return u.Host
		}
		return strings.SplitN(u.Hostname(), ".", 2)[0]
	}
	return net.JoinHostPort(s.deps.Cfg.Bind, strconv.Itoa(s.deps.Cfg.Port))
}

// serverURL is the page and enroll base URL. A configured public_url wins over the bind
// address; the bind address is only a fallback for a local, unproxied install.
func (s *UIServer) serverURL() string {
	if base := strings.TrimRight(strings.TrimSpace(s.deps.Cfg.PublicURL), "/"); base != "" {
		return base
	}
	return "http://" + net.JoinHostPort(s.deps.Cfg.Bind, strconv.Itoa(s.deps.Cfg.Port))
}

// linkBase is the URL shown in a page or a once-page. It prefers the owner's public_url setting,
// then the config public URL, then the request's forwarded host. The request fallback is what
// makes a link minted behind Caddy usable even before the owner fills in Settings.
func (s *UIServer) linkBase(r *http.Request) string {
	if s.deps.Settings != nil {
		if v, err := s.deps.Settings.Get(r.Context(), keyPublicURL); err == nil {
			if base := strings.TrimRight(strings.TrimSpace(v), "/"); base != "" {
				return base
			}
		}
	}
	if base := strings.TrimRight(strings.TrimSpace(s.deps.Cfg.PublicURL), "/"); base != "" {
		return base
	}
	return requestBaseURL(r)
}

// assetsFS is the embedded asset subtree served under /assets/.
func assetsFS() fs.FS { return web.Assets() }

// lineSVG draws one trend chart.
func lineSVG(c ui.LineChart) web.SVG {
	opts := web.LineOpts{
		Label: c.Label, Color: c.Color, Unit: c.Unit, Fmt: c.Fmt,
		Ref: c.Ref, Marks: webMarks(c.Marks), H: c.H,
	}
	return web.LineChart(c.Values, c.Labels, opts)
}

// multiLineSVG draws a several-series line chart.
func multiLineSVG(c ui.MultiLine) web.SVG {
	series := make([]web.Series, 0, len(c.Series))
	for _, s := range c.Series {
		series = append(series, web.Series{Name: s.Name, Color: s.Color, Values: s.Values})
	}
	return web.MultiLineChart(c.Labels, series, web.LineOpts{Label: c.Label, Unit: c.Unit, Fmt: c.Fmt, Marks: webMarks(c.Marks), H: c.H, Ref: c.Ref, RefText: c.RefText})
}

// lanesSVG draws the Timeline's picture.
func lanesSVG(l ui.TimelineLanes) web.SVG {
	lanes := make([]web.Lane, 0, len(l.Lanes))
	for _, ln := range l.Lanes {
		wl := web.Lane{Name: ln.Name}
		for _, d := range ln.Dots {
			wl.Dots = append(wl.Dots, web.LaneDot{Pos: d.Pos, Label: d.Label, Tip: d.Tip, Href: d.Href, Warn: d.Warn, Alert: d.Alert})
		}
		lanes = append(lanes, wl)
	}
	return web.TimelineChart(l.Labels, lanes, "changes by week: Claude Code, rollouts, recorded changes, hand entries")
}

// webMarks hands a chart's event lines to the drawing.
func webMarks(ms []ui.ChartMark) []web.Mark {
	out := make([]web.Mark, 0, len(ms))
	for _, m := range ms {
		out = append(out, web.Mark{Index: m.Index, Label: m.Label, Short: m.Short, Kind: m.Kind})
	}
	return out
}

// sparkSVG draws one sparkline.
func sparkSVG(trend []float64, color string) web.SVG {
	if color == "" {
		color = "var(--accent)"
	}
	return web.Spark(trend, 128, 34, color)
}

// helpSVG draws the "Did it help?" dots, shorter than the old before/after panels.
func helpSVG(d ui.BADots) web.SVG {
	return web.BeforeAfterChart(web.BAData{
		Before: d.Before, After: d.After, MedianBefore: d.MedB, MedianAfter: d.MedA,
		Prefix: d.Prefix, Label: d.Label, Left: d.Left, Right: d.Right, H: 230,
		RefWord: d.RefWord, Fmt: d.Fmt,
	})
}

// baSVG draws one before/after dot panel.
func baSVG(d ui.BADots) web.SVG {
	return web.BeforeAfterChart(web.BAData{
		Before: d.Before, After: d.After,
		MedianBefore: d.MedB, MedianAfter: d.MedA,
		Prefix: d.Prefix, Label: d.Label, Left: d.Left, Right: d.Right,
	})
}

// barSVG draws one breakdown bar chart.
func barSVG(items []ui.BarItem, label, fmtKind, color string) web.SVG {
	wItems := make([]web.BarItem, 0, len(items))
	for _, it := range items {
		wItems = append(wItems, web.BarItem{Label: it.Label, Value: it.Value})
	}
	return web.HBarChart(wItems, web.BarOpts{Label: label, Fmt: fmtKind, Color: color}) // one measure, one colour
}

// measureViews wraps the tiles with their sparklines.
func measureViews(ms []ui.Measure) []measureView {
	out := make([]measureView, 0, len(ms))
	for _, m := range ms {
		out = append(out, measureView{Measure: m, SparkSVG: sparkSVG(m.Trend, m.Color)})
	}
	return out
}

// artifactRowViews wraps the artifact rows with their sparklines.
func artifactRowViews(rows []ui.ArtifactRow) []artifactRowView {
	out := make([]artifactRowView, 0, len(rows))
	for _, r := range rows {
		color := "var(--series-1)"
		svg := web.SVG("")
		if len(r.Trend) > 1 {
			svg = web.Spark(r.Trend, 96, 26, color)
		}
		out = append(out, artifactRowView{ArtifactRow: r, SparkSVG: svg})
	}
	return out
}

// weekDatesShort renders "3–9 Nov" for the topbar (app/ui owns the formatting).
func weekDatesShort(w domain.Week) string { return ui.WeekDates(w, false) }

// weekURLs are the previous/next week links for the picker.
func weekURLs(w domain.Week) (string, string) {
	return "?week=" + weekShift(w, -1), "?week=" + weekShift(w, 1)
}

func weekShift(w domain.Week, n int) string {
	next, err := ui.WeekShift(w, n)
	if err != nil {
		return string(w)
	}
	return string(next)
}

func weekNumber(w domain.Week) string { return ui.WeekNumber(w) }
func weekTag(w domain.Week) string    { return ui.WeekTag(w) }

// widgetWidth is the drawing width of a widget's chart: each size draws at its own scale so the
// labels stay readable in a third of the row.
func widgetWidth(size ui.WidgetSize) (float64, float64) {
	switch size {
	case ui.SizeS:
		return 380, 210
	case ui.SizeM:
		return 580, 240
	}
	return 1160, 260
}

// widgetRuns draws every widget of the layout.
func widgetRuns(runs []ui.WidgetRun, weekTag string) []widgetRunView {
	out := make([]widgetRunView, 0, len(runs))
	for _, r := range runs {
		rv := widgetRunView{Kind: r.Kind, ID: r.ID}
		for _, w := range r.Items {
			wv := widgetViewOf(w)
			wv.WeekTag = weekTag
			rv.Items = append(rv.Items, wv)
		}
		out = append(out, rv)
	}
	return out
}

func widgetViewOf(w ui.Widget) widgetView {
	v := widgetView{Widget: w}
	if w.Measure != nil {
		v.SparkSVG = sparkSVG(w.Measure.Trend, w.Measure.Color)
	}
	if w.Line != nil {
		v.ChartSVG = lineSVG(*w.Line)
	}
	c := w.Chart
	if c == nil {
		return v
	}
	width, height := widgetWidth(w.Size)
	switch c.Type {
	case "stack", "area":
		series := make([]web.Series, 0, len(c.Series))
		for _, x := range c.Series {
			series = append(series, web.Series{Name: x.Name, Color: x.Color, Values: x.Values})
		}
		v.ChartSVG = web.StackedChart(c.Labels, series, web.StackOpts{Label: w.Title, Fmt: c.Fmt, W: width, H: height, Area: c.Type == "area", Marks: webMarks(c.Marks)})
	case "line":
		l := c.Line
		v.ChartSVG = web.WidgetLine(l.Values, l.Labels, web.LineOpts{Label: l.Label, Color: l.Color, Unit: l.Unit, Fmt: l.Fmt, Marks: webMarks(l.Marks)}, width, height)
	case "bars":
		items := make([]web.BarItem, 0, len(c.Bars))
		for _, it := range c.Bars {
			items = append(items, web.BarItem{Label: it.Label, Value: it.Value})
		}
		v.ChartSVG = web.WidgetBars(items, web.BarOpts{Label: w.Title, Fmt: c.Fmt, Colors: web.SERIES}, width)
	case "heat":
		v.ChartSVG = web.Heatmap(c.Rows, c.Cols, c.Cells, web.HeatOpts{Label: w.Title, Fmt: c.Fmt, W: width})
	case "funnel":
		steps := make([]web.FunnelStep, 0, len(c.Steps))
		for _, s := range c.Steps {
			steps = append(steps, web.FunnelStep{Label: s.Label, Value: s.Value, Note: s.Note})
		}
		v.ChartSVG = web.Funnel(steps, w.Title, width)
	case "progress":
		items := make([]web.ProgressItem, 0, len(c.Items))
		for _, it := range c.Items {
			items = append(items, web.ProgressItem{Label: it.Label, Value: it.Value, Total: it.Total, Note: it.Note, ValueText: it.ValueText})
		}
		v.ChartSVG = web.Progress(items, w.Title, width)
	case "multiples":
		ps := make([]web.Panel, 0, len(c.Panels))
		for _, p := range c.Panels {
			ps = append(ps, web.Panel{Title: p.Title, Value: p.Value, Note: p.Note, Values: p.Values, Color: p.Color, Href: p.Href})
		}
		v.ChartSVG = web.SmallMultiples(ps)
	case "ba":
		if c.BA != nil {
			v.ChartSVG = baSVG(*c.BA)
		}
	}
	return v
}

// funnelSVG draws a funnel at a half-row width (the Artifacts pair).
func funnelSVG(steps []ui.FunnelStep, label string) web.SVG {
	if len(steps) == 0 {
		return ""
	}
	ws := make([]web.FunnelStep, 0, len(steps))
	for _, s := range steps {
		ws = append(ws, web.FunnelStep{Label: s.Label, Value: s.Value, Note: s.Note})
	}
	return web.Funnel(ws, label, 580)
}
