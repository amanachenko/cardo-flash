package httpd

// The five screens and the private page, rendered from the app/ui view models through the
// templates in web/. One handler per screen; every admin page is behind the admin
// token and selects no person: Settings shows team totals, never a code or a person.

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/web"
)

// tmplCache parses each screen's templates once.
var tmplCache sync.Map

// render executes one screen's template set against its page data. With web.Dev() the templates
// are parsed on every request, so an edit on disk shows on refresh.
func render(w http.ResponseWriter, name string, data any) {
	t, err := pageTemplate(name)
	if err != nil {
		http.Error(w, "page unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		// A template error after the headers is a broken page: surface it (never half-trust).
		http.Error(w, "render error: "+err.Error(), http.StatusInternalServerError)
	}
}

// pageTemplate is one screen's parsed template set, from the cache unless web.Dev().
func pageTemplate(name string) (*template.Template, error) {
	t, ok := tmplCache.Load(name)
	if !ok || web.Dev() {
		pt, err := web.Page(name)
		if err != nil {
			return nil, err
		}
		tmplCache.Store(name, pt)
		return pt, nil
	}
	return t.(*template.Template), nil
}

// renderBlock executes one named block of a screen's templates to a string: the part of a page
// an API hands to the page's script to put in place.
func renderBlock(page, block string, data any) (string, error) {
	t, err := pageTemplate(page)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, block, data); err != nil {
		return "", err
	}
	return b.String(), nil
}

// overviewPage renders `/`: the eight numbers with sparklines and volumes, the health line and
// the enroll empty state.
func (s *UIServer) overviewPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	vm, err := ui.OverviewView(ctx, s.deps.Clock, s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week)
	if err != nil {
		http.Error(w, "overview: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	chrome := s.chrome("overview", week, active, artifacts, deliveries, "cardo-flash — "+vm.WeekLabel, "overview")
	data := overviewPage{
		Chrome:          chrome,
		VM:              vm,
		Measures:        measureViews(vm.Measures),
		Top:             artifactRowViews(vm.Top),
		FloorNote:       ui.FloorFootnote(ui.Floor(r.Context(), s.deps.Settings)),
		EnrollEmptyCopy: ui.CopyEmptyOverview,
		Runs:            widgetRuns(vm.Runs, chrome.WeekTag),
		Gallery:         ui.Gallery(),
		LayoutJSON:      ui.LayoutJSON(vm.Layout),
		DefaultJSON:     ui.LayoutJSON(ui.DefaultLayout()),
		SponsorJSON:     ui.LayoutJSON(ui.SponsorLayout()),
	}
	render(w, pageOverview, data)
}

// spendPage renders /spend: where the money goes.
func (s *UIServer) spendPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	vm, err := ui.SpendView(ctx, s.deps.Fetch, s.deps.Settings, week)
	if err != nil {
		http.Error(w, "spend: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := spendPage{
		Chrome: s.chrome("spend", week, active, artifacts, deliveries, "cardo-flash — Spend", "spend"),
		VM:     vm,
	}
	if len(vm.Trend.Values) > 1 {
		data.TrendSVG = lineSVG(vm.Trend)
	}
	if len(vm.Versions.Labels) > 1 {
		data.VersionSVG = multiLineSVG(vm.Versions)
	}
	if len(vm.Start.Labels) > 1 {
		data.StartSVG = multiLineSVG(vm.Start)
	}
	render(w, pageSpend, data)
}

// workflowPage renders /workflow: how the team works with the agent.
func (s *UIServer) workflowPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	vm, err := ui.WorkflowView(ctx, s.deps.Fetch, s.deps.Settings, week)
	if err != nil {
		http.Error(w, "workflow: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := workflowPage{
		Chrome: s.chrome("workflow", week, active, artifacts, deliveries, "cardo-flash — Friction", "friction"),
		VM:     vm,
	}
	if len(vm.LoopTrend.Values) > 1 {
		data.LoopSVG = lineSVG(vm.LoopTrend)
	}
	render(w, pageWorkflow, data)
}

// artifactsPage renders /artifacts: the floor applied, filters, and the 'other' fold.
func (s *UIServer) artifactsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	q := r.URL.Query()
	dir := 1
	if q.Get("dir") == "-1" {
		dir = -1
	}
	vm, err := ui.ArtifactsView(ctx, s.deps.Fetch, s.deps.Settings, week, ui.ArtifactsOpts{
		Filter: q.Get("filter"), Search: q.Get("q"), Sort: q.Get("sort"), Dir: dir,
	})
	if err != nil {
		http.Error(w, "artifacts: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := artifactsPage{
		Chrome: s.chrome("artifacts", week, active, artifacts, deliveries,
			"cardo-flash — Artifacts", "artifacts"),
		VM:        vm,
		Rows:      artifactRowViews(vm.Rows),
		ChartSVG:  barSVG(vm.Chart, "people using each artifact", "int", ""),
		FunnelSVG: funnelSVG(vm.Funnel, "skill adoption funnel"),
	}
	render(w, pageArtifacts, data)
}

// artifactDetailPage renders /artifacts/{kind}/{name}: reach, before/after, volumes.
func (s *UIServer) artifactDetailPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	kind, name := r.PathValue("kind"), r.PathValue("name")
	vm, err := ui.ArtifactDetailView(ctx, s.deps.Clock, s.deps.Fetch, s.deps.Settings, week, kind, name)
	if err != nil {
		http.Error(w, "artifact: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := artifactPage{
		Chrome: s.chrome("artifacts", week, active, artifacts, deliveries,
			"cardo-flash — "+vm.Name, "artifacts / "+kind+" / "+vm.Name),
		VM: vm,
	}
	if len(vm.Reach.Values) > 1 {
		data.ReachSVG = lineSVG(vm.Reach)
	}
	if vm.BA.N > 0 {
		data.BAPrimarySVG = baSVG(vm.BA.Primary.Dots)
		data.BASecSVG = baSVG(vm.BA.Secondary.Dots)
	}
	for _, m := range vm.Help.Measures {
		var svg web.SVG
		if m.Empty == "" {
			svg = helpSVG(m.Dots)
		}
		data.HelpSVGs = append(data.HelpSVGs, svg)
	}
	render(w, pageArtifact, data)
}

// measureDetailPage renders /measure/{key}: the chart, the reading and the breakdown behind one
// of the eight numbers (the drill-down, as an addressable page).
func (s *UIServer) measureDetailPage(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("key") == "spend" {
		target := "/spend"
		if q := r.URL.RawQuery; q != "" {
			target += "?" + q
		}
		http.Redirect(w, r, target, http.StatusMovedPermanently)
		return
	}
	ctx := r.Context()
	week := s.weekParam(r)
	key := r.PathValue("key")
	vm, err := ui.MeasureDetailView(ctx, s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week, key)
	if err != nil {
		http.Error(w, "measure: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := measurePage{
		Chrome: s.chrome("overview", week, active, artifacts, deliveries,
			"cardo-flash — "+vm.Title, "overview / "+key),
		VM:       vm,
		ChartSVG: lineSVG(vm.Chart),
	}
	if vm.Breakdown != nil && len(vm.Breakdown.Items) > 0 {
		data.BreakdownSVG = barSVG(vm.Breakdown.Items, vm.Breakdown.Title, vm.Breakdown.Fmt, vm.Color)
	}
	render(w, pageMeasure, data)
}

// deliveryPage renders /delivery: commits and PRs per repository, every rate with its volume.
func (s *UIServer) deliveryPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	v, err := s.deps.Delivery.View(ctx, week)
	if err != nil {
		http.Error(w, "delivery: "+err.Error(), http.StatusInternalServerError)
		return
	}
	vm := ui.DeliveryScreenView(ctx, s.deps.Fetch, s.deps.Settings, week, v)
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := deliveryPage{
		Chrome: s.chrome("delivery", week, active, artifacts, deliveries,
			"cardo-flash — Delivery", "delivery"),
		SyncTag: "github · " + deliverySyncLabel(ctx, s),
		VM:      vm,
	}
	if len(vm.Flow.Labels) > 0 {
		data.FlowSVG = multiLineSVG(vm.Flow)
		data.MergeSVG = multiLineSVG(vm.MergeTime)
	}
	render(w, pageDelivery, data)
}

// deliverySyncLabel is the honest sync state in the delivery header. An invented demo's git rows
// were made up with it, never synced.
func deliverySyncLabel(ctx context.Context, s *UIServer) string {
	if s.deps.Demo.Active && s.deps.Demo.Invented {
		return "invented"
	}
	v, err := s.deps.Settings.Get(ctx, keyGitLastSync)
	if err != nil || strings.TrimSpace(v) == "" {
		return "adapter off"
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
		return "synced " + timeOfDay(n)
	}
	return ui.CopyNotObserved
}

// settingsPage renders /settings: every tunable and status, secrets as set/unset only.
func (s *UIServer) settingsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	vm, err := s.settingsVM(ctx, week, s.linkBase(r))
	if err != nil {
		http.Error(w, "settings: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := settingsPage{
		Chrome: s.chrome("settings", week, active, artifacts, deliveries,
			"cardo-flash — Settings", "settings"),
		VM:         vm,
		RosterNote: ui.RosterNote(ui.Floor(r.Context(), s.deps.Settings)),
		Notice:     r.URL.Query().Get("notice"),
	}
	render(w, pageSettings, data)
}

// mePage renders the /me shell: no data in the HTML at all — the token lives in the URL fragment
// and the page loads its figures from /api/me with it.
func (s *UIServer) mePage(w http.ResponseWriter, r *http.Request) {
	week := s.weekParam(r)
	data := mePage{
		Chrome: s.chrome("me", week, "·", "·", "·", "cardo-flash — Your week", "your page"),
		VM: ui.Me{
			Code: "p-••••", WeekLabel: ui.WeekNumber(week),
			Stored: ui.CopyMeStored, Remove: ui.CopyMeRemove,
		},
		SuggestionNote: ui.CopySuggestionNote,
	}
	render(w, pageMe, data)
}

// demoMePage renders /demo/me on an invented demo: the private page of the one invented person
// the scenario names, so the owner can show what an engineer sees on their own link. Anywhere
// else (live data, imported transcripts) it does not exist: there a person's page opens only with
// their own link.
func (s *UIServer) demoMePage(w http.ResponseWriter, r *http.Request) {
	if !s.deps.Demo.Active || !s.deps.Demo.Invented {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	code, err := s.deps.Settings.Get(ctx, ui.KeyDemoMe)
	if err != nil || strings.TrimSpace(code) == "" {
		http.NotFound(w, r)
		return
	}
	week := s.weekParam(r)
	vm, err := ui.MeView(ctx, s.deps.Fetch, s.deps.Settings, week, code)
	if err != nil {
		http.Error(w, "me: "+err.Error(), http.StatusInternalServerError)
		return
	}
	render(w, pageMe, mePage{
		Chrome:         s.chrome("me", week, "·", "·", "·", "cardo-flash — Your week", "your page"),
		VM:             vm,
		SuggestionNote: ui.CopySuggestionNote,
		Filled:         true,
		TrendSVGs:      meTrendSVGs(vm.Trends),
	})
}

// settingsVM gathers the Settings screen's facts. Secret values never enter it — only set/unset.
func (s *UIServer) settingsVM(ctx context.Context, week domain.Week, serverURL string) (ui.Settings, error) {
	get := func(key string) string {
		v, _ := s.deps.Settings.Get(ctx, key)
		return v
	}
	roster, err := s.deps.Enroll.Roster(ctx)
	if err != nil {
		return ui.Settings{}, err
	}
	sum, err := s.deps.Enroll.EnrollmentSummary(ctx, week)
	if err != nil {
		return ui.Settings{}, err
	}
	unassigned := 0
	for _, r := range roster {
		if r.Team == "" {
			unassigned++
		}
	}
	rollouts, err := s.deps.Rollouts.Rollouts(ctx)
	if err != nil {
		return ui.Settings{}, err
	}
	var invites []domain.EnrollInvite
	if s.deps.Invites != nil {
		invites, err = s.deps.Invites.ListEnrollInvites(ctx)
		if err != nil {
			return ui.Settings{}, err
		}
	}
	floorN, _ := strconv.Atoi(get(ui.KeyMinGroupSize))
	if floorN < rollup.MinAllowedGroupSize {
		floorN = rollup.DefaultMinGroupSize // unset or out of range: the floor in force is the default
	}
	retention := 90
	if raw := get(ui.KeyRetention); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			retention = n
		}
	}
	pricing := s.deps.Pricing.Status(ctx)
	gitAt, _ := strconv.ParseInt(strings.TrimSpace(get(keyGitLastSync)), 10, 64)

	in := ui.SettingsInputs{
		ServerURL: serverURL, PublicURL: get(keyPublicURL), ServerID: s.deps.Cfg.ServerID,
		AdminSet: s.effectiveToken(ctx) != "",
		Design:   s.design(),
		Roster:   roster, Enrolled: sum.Enrolled, Active: sum.Active, Unassigned: unassigned,
		Floor: floorN, Retention: retention,
		OrgPatterns: get(keyOrgArtifacts), ThirdParty: get(ui.KeyThirdParty),
		Rollouts:      rollouts,
		PricingSource: pricing.Source, PricingAt: pricing.LastSyncAt, PricingRows: pricing.Rows,
		PricingStale: pricing.Stale,
		GitProvider:  get(keyGitProvider), GitTokenSet: strings.TrimSpace(get(keyGitToken)) != "",
		GitRepos: get(keyGitRepos), CommitSource: get("commit_source"), GitAt: gitAt,
		Invites: invites,
	}
	return ui.SettingsView(ctx, s.deps.Clock, in), nil
}

// timeOfDay renders a unix timestamp as a clock label for the sync hints.
func timeOfDay(unix int64) string {
	return fmt.Sprintf("%02d:%02d", (unix/3600)%24, (unix/60)%60)
}

// numbersPage answers the old /numbers: the eight numbers are a row of small charts on the
// Overview now, so a saved link lands there, at the same week.
func (s *UIServer) numbersPage(w http.ResponseWriter, r *http.Request) {
	to := "/"
	if wk := r.URL.Query().Get("week"); wk != "" {
		to = "/?week=" + url.QueryEscape(wk)
	}
	http.Redirect(w, r, to, http.StatusMovedPermanently)
}

// timelinePage renders /timeline: rollouts, recorded changes and hand entries by day.
func (s *UIServer) timelinePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	ts, ok := s.deps.Rollouts.(TimelineStore)
	if !ok {
		http.NotFound(w, r)
		return
	}
	vm, err := ui.TimelineView(ctx, s.deps.Fetch, s.deps.Settings, ts, week)
	if err != nil {
		http.Error(w, "timeline: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	render(w, pageTimeline, timelinePage{
		Chrome:   s.chrome("timeline", week, active, artifacts, deliveries, "cardo-flash — Timeline", "timeline"),
		VM:       vm,
		LanesSVG: lanesSVG(vm.Lanes),
	})
}

// registryPage renders /artifacts/rollouts: the rollouts and the recorded changes, with the forms
// that add to them. A query prefills a form for one artifact (its page's "Record a change" and
// "Register as a rollout"). On a demo the forms show but are disabled: writes go to the live data.
func (s *UIServer) registryPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	ts, ok := s.deps.Rollouts.(TimelineStore)
	if !ok {
		http.NotFound(w, r)
		return
	}
	vm, err := ui.RegistryView(ctx, s.deps.Fetch, s.deps.Settings, ts, week, ui.PrefillFrom(r.URL.Query()))
	if err != nil {
		http.Error(w, "rollouts and changes: "+err.Error(), http.StatusInternalServerError)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	render(w, pageRegistry, registryPage{
		Chrome: s.chrome("artifacts", week, active, artifacts, deliveries, "cardo-flash — Rollouts and changes", "artifacts / rollouts and changes"),
		VM:     vm, Notice: r.URL.Query().Get("notice"),
		InfoRollouts: ui.InfoRollouts, InfoChanges: ui.InfoChanges, InfoGoal: ui.InfoGoal,
	})
}

// changePage renders /artifacts/rollouts/{id}: one recorded change, and whether the sessions it
// touched went better in the weeks after it than in the four before.
func (s *UIServer) changePage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	week := s.weekParam(r)
	ts, ok := s.deps.Rollouts.(TimelineStore)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	vm, err := ui.ChangeView(ctx, s.deps.Fetch, s.deps.Settings, ts, week, id)
	if err != nil {
		http.Error(w, "change: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if vm.NotFound {
		http.NotFound(w, r)
		return
	}
	active, artifacts, deliveries := s.navCounts(ctx, week)
	data := changePage{
		Chrome: s.chrome("artifacts", week, active, artifacts, deliveries, "cardo-flash — "+vm.Title, "artifacts / rollouts and changes / "+vm.Title),
		VM:     vm,
	}
	for _, m := range vm.Help.Measures {
		var svg web.SVG
		if m.Empty == "" {
			svg = helpSVG(m.Dots)
		}
		data.HelpSVGs = append(data.HelpSVGs, svg)
	}
	render(w, pageChange, data)
}

// notCollectedPage renders /not-collected: fixed text, open without the admin token like
// /me, with the same bare chrome (no admin navigation).
func (s *UIServer) notCollectedPage(w http.ResponseWriter, r *http.Request) {
	c := s.chrome("me", s.weekParam(r), "·", "·", "·", "cardo-flash — What we don't collect", "not collected")
	c.NoWeek = true
	render(w, pageNotColl, struct{ web.Chrome }{c})
}
