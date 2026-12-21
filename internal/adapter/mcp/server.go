// Package mcp is the read-only Model Context Protocol surface: agents read the same analytics the
// admin screens show, over streamable HTTP at /mcp behind the admin token.
//
// Every tool calls the view builders the JSON API calls (internal/app/ui, internal/app/delivery)
// and projects their result; the reader never applies the floor (ARCH.md), the builders do, so
// a group below min_group_size is folded into 'other' here exactly as on the screens. Nothing
// writes: v1 registers no tool that changes state, and settings_get never returns a secret.
package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// DeliveryViewer is the delivery view use case (the same one GET /api/delivery serves).
type DeliveryViewer interface {
	View(ctx context.Context, week domain.Week) (delivery.View, error)
}

// RolloutReader is the rollout table's read side.
type RolloutReader interface {
	Rollouts(ctx context.Context) ([]ui.RolloutRow, error)
}

// Deps is what the tools read. Each field is the same collaborator the UI routes get from cmd.
type Deps struct {
	Fetch    rollup.Fetcher
	Enroll   ui.Enroller
	Settings port.SettingsStore
	Delivery DeliveryViewer
	Rollouts RolloutReader
	Clock    port.Clock
	Version  string
}

// Server holds the MCP server and its deps.
type Server struct {
	deps Deps
	srv  *sdk.Server
}

// ToolNames is every tool v1 registers, in registration order.
var ToolNames = []string{
	"overview", "measure", "spend", "workflow", "artifacts_list", "artifact_detail",
	"delivery", "teams", "enrollment_summary", "rollouts", "settings_get",
}

// New builds the MCP server with every read tool and the two resources.
func New(deps Deps) *Server {
	version := deps.Version
	if version == "" {
		version = "dev"
	}
	s := &Server{deps: deps}
	s.srv = sdk.NewServer(&sdk.Implementation{Name: "cardo-flash", Title: "Cardo Flash analytics", Version: version},
		&sdk.ServerOptions{Instructions: instructions})
	s.addTools()
	s.addResources()
	return s
}

// Handler is the streamable HTTP handler. Stateless with JSON responses: every POST carries a
// whole request, so it works behind any reverse proxy without sticky sessions. The caller wraps
// it with the admin-token check. DNS-rebinding protection is off because the documented deploy
// is loopback behind a TLS proxy that forwards the public Host header; the bearer token, which a
// rebinding page cannot present, is the gate. Cross-origin browser requests are refused.
func (s *Server) Handler() http.Handler {
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return s.srv }, &sdk.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		DisableLocalhostProtection: true,
		MaxRequestBodyBytes:        1 << 20,
	})
	return http.NewCrossOriginProtection().Handler(h)
}

// MCP exposes the underlying server (tests connect an in-memory client to it).
func (s *Server) MCP() *sdk.Server { return s.srv }

const instructions = `Read-only analytics for a Claude Code fleet (cardo-flash). Every number is per week (ISO label like 2026-W45; omit for the current week) and per fleet, artifact, team or repository — never per person.
Privacy floor: a home-grown artifact or team used by fewer than min_group_size people (default 5) has no named row; artifacts fold into "other", teams have no row at all. Do not try to infer folded names.
Every rate carries its volume; "not observed" is not zero; zero spend with tokens means unpriced models.
Read flash://definitions for what each measure means and flash://privacy for the floor rules.`

// ---- inputs -------------------------------------------------------------------------------

// WeekIn is the optional week every tool accepts.
type WeekIn struct {
	Week string `json:"week,omitempty" jsonschema:"ISO week label such as 2026-W45; omit for the current week"`
}

// MeasureIn selects one Overview measure.
type MeasureIn struct {
	Key  string `json:"key" jsonschema:"measure key: active, sessions, spend, commits, prs, cpc, failed or loops"`
	Week string `json:"week,omitempty" jsonschema:"ISO week label such as 2026-W45; omit for the current week"`
}

// ArtifactsIn filters the artifacts table.
type ArtifactsIn struct {
	Week   string `json:"week,omitempty" jsonschema:"ISO week label such as 2026-W45; omit for the current week"`
	Filter string `json:"filter,omitempty" jsonschema:"scope filter: ours (default: org and home-grown), org, home, third, builtin, dead or all"`
	Kind   string `json:"kind,omitempty" jsonschema:"artifact kind to keep, e.g. skill, command, agent, mcp, plugin, hook; the 'other' fold row is always kept"`
	Search string `json:"search,omitempty" jsonschema:"substring match on the artifact name"`
	Sort   string `json:"sort,omitempty" jsonschema:"name, kind, people (default), share, uses or first"`
}

// ArtifactIn names one artifact.
type ArtifactIn struct {
	Kind string `json:"kind" jsonschema:"artifact kind as listed by artifacts_list (use aggregate with name other for the fold)"`
	Name string `json:"name" jsonschema:"artifact name as listed by artifacts_list"`
	Week string `json:"week,omitempty" jsonschema:"ISO week label such as 2026-W45; omit for the current week"`
}

// NoIn is for tools without arguments.
type NoIn struct{}

var measureKeys = []string{ui.KeyActive, ui.KeySessions, ui.KeySpend, ui.KeyCommits, ui.KeyPRs, ui.KeyCPC, ui.KeyFailed, ui.KeyLoops}

// week resolves the optional label: valid ISO week or the clock's current week.
func (s *Server) week(label string) (domain.Week, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return ui.CurrentWeek(s.deps.Clock.Now()), nil
	}
	if _, err := ui.WeekShift(domain.Week(label), 0); err != nil {
		return "", fmt.Errorf("week %q is not an ISO week label like 2026-W45", label)
	}
	return domain.Week(label), nil
}

func text(format string, a ...any) *sdk.CallToolResult {
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: fmt.Sprintf(format, a...)}}}
}

func readOnly(title string) *sdk.ToolAnnotations {
	f := false
	return &sdk.ToolAnnotations{Title: title, ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: &f, OpenWorldHint: &f}
}

// ---- tools --------------------------------------------------------------------------------

func (s *Server) addTools() {
	sdk.AddTool(s.srv, &sdk.Tool{Name: "overview", Annotations: readOnly("Overview"),
		Description: "The week's eight headline numbers (active people, sessions, spend, commits, PRs merged, cost per commit, failed calls/100, loops+compactions/100 sessions) with volumes, 12-week trends, derived insights, top artifacts, what changed, and data health. Same data as the Overview screen."},
		s.overview)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "measure", Annotations: readOnly("Measure detail"),
		Description: "One measure's detail: 12-week series with median, a reading sentence, and the breakdown behind it (teams, artifacts or repositories, after the privacy floor). Keys: " + strings.Join(measureKeys, ", ") + "."},
		s.measure)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "spend", Annotations: readOnly("Spend"),
		Description: "Model spend for the week and cost per commit, each with its 12-week series and per-repository breakdown. Zero money with tokens is 'unpriced models', never $0."},
		s.spend)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "workflow", Annotations: readOnly("Workflow friction"),
		Description: "Workflow friction: failed tool calls per 100 tool calls and retry loops + compactions per 100 sessions, each with its 12-week series and volume."},
		s.workflow)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "artifacts_list", Annotations: readOnly("Artifacts"),
		Description: "Artifacts (skills, commands, agents, MCP servers, plugins, hooks) used in the week: people, share of active, uses, first week, 12-week trend. Home-grown names below the floor are folded into one 'other' row. Filter by scope or kind."},
		s.artifacts)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "artifact_detail", Annotations: readOnly("Artifact detail"),
		Description: "One artifact: weekly reach and the before/after comparison (failed calls and cost per 100 tool calls, 4 weeks before vs after each person's first use; direction, not proof). A name below the floor returns the 'other' aggregate instead."},
		s.artifactDetail)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "delivery", Annotations: readOnly("Delivery"),
		Description: "Per-repository delivery for the week: commits, PRs opened/merged, median time to merge, revert rate, cost per commit, Claude-assisted share, each with its volume. Never per person."},
		s.delivery)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "teams", Annotations: readOnly("Teams"),
		Description: "People per team for the week (a team below the floor has no row) plus roster counts. No pseudonyms."},
		s.teams)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "enrollment_summary", Annotations: readOnly("Enrollment"),
		Description: "Roster counts: enrolled, active this week, enrolled but sent nothing, removed, team labels, enrolled this week."},
		s.enrollment)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "rollouts", Annotations: readOnly("Rollouts"),
		Description: "The rollout table: which artifacts arrived when, org-mandated or chosen, with the owner's note."},
		s.rollouts)
	sdk.AddTool(s.srv, &sdk.Tool{Name: "settings_get", Annotations: readOnly("Settings"),
		Description: "Non-secret settings: floor (min_group_size), retention, org artifact patterns, pricing source, git provider and repos, last git sync. Secrets are reported as set/unset only."},
		s.settings)
}

func (s *Server) overview(ctx context.Context, _ *sdk.CallToolRequest, in WeekIn) (*sdk.CallToolResult, OverviewOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, OverviewOut{}, err
	}
	v, err := ui.OverviewView(ctx, s.deps.Clock, s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week)
	if err != nil {
		return nil, OverviewOut{}, err
	}
	out := overviewOut(v)
	if out.Empty {
		return text("%s: no sessions yet.", week), out, nil
	}
	parts := make([]string, 0, len(out.Measures))
	for _, m := range out.Measures {
		val := m.ValueText
		if m.NotObserved {
			val = ui.CopyNotObserved
		}
		parts = append(parts, fmt.Sprintf("%s %s", m.Label, val))
	}
	return text("%s (%s): %s.", week, out.WeekDates, strings.Join(parts, "; ")), out, nil
}

func (s *Server) measureDetail(ctx context.Context, week domain.Week, key string) (MeasureDetailOut, error) {
	v, err := ui.MeasureDetailView(ctx, s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week, key)
	if err != nil {
		return MeasureDetailOut{}, err
	}
	return measureDetailOut(v), nil
}

func (s *Server) measure(ctx context.Context, _ *sdk.CallToolRequest, in MeasureIn) (*sdk.CallToolResult, MeasureDetailOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, MeasureDetailOut{}, err
	}
	key := strings.TrimSpace(in.Key)
	known := false
	for _, k := range measureKeys {
		known = known || k == key
	}
	if !known {
		return nil, MeasureDetailOut{}, fmt.Errorf("unknown measure %q; use one of %s", key, strings.Join(measureKeys, ", "))
	}
	out, err := s.measureDetail(ctx, week, key)
	if err != nil {
		return nil, MeasureDetailOut{}, err
	}
	return text("%s, %s: %s", out.Title, week, out.Reading), out, nil
}

func (s *Server) spend(ctx context.Context, _ *sdk.CallToolRequest, in WeekIn) (*sdk.CallToolResult, SpendOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, SpendOut{}, err
	}
	sp, err := s.measureDetail(ctx, week, ui.KeySpend)
	if err != nil {
		return nil, SpendOut{}, err
	}
	cpc, err := s.measureDetail(ctx, week, ui.KeyCPC)
	if err != nil {
		return nil, SpendOut{}, err
	}
	return text("%s spend: %s Cost per commit: %s", week, sp.Reading, cpc.Reading), SpendOut{Spend: sp, CostPerCommit: cpc}, nil
}

func (s *Server) workflow(ctx context.Context, _ *sdk.CallToolRequest, in WeekIn) (*sdk.CallToolResult, WorkflowOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, WorkflowOut{}, err
	}
	failed, err := s.measureDetail(ctx, week, ui.KeyFailed)
	if err != nil {
		return nil, WorkflowOut{}, err
	}
	loops, err := s.measureDetail(ctx, week, ui.KeyLoops)
	if err != nil {
		return nil, WorkflowOut{}, err
	}
	return text("%s failed calls: %s Loops and compactions: %s", week, failed.Reading, loops.Reading),
		WorkflowOut{FailedCalls: failed, Loops: loops}, nil
}

func (s *Server) artifacts(ctx context.Context, _ *sdk.CallToolRequest, in ArtifactsIn) (*sdk.CallToolResult, ArtifactsOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, ArtifactsOut{}, err
	}
	sortKey := in.Sort
	if sortKey == "" {
		sortKey = "people"
	}
	dir := 1
	if sortKey == "people" || sortKey == "uses" || sortKey == "share" {
		dir = -1
	}
	v, err := ui.ArtifactsView(ctx, s.deps.Fetch, s.deps.Settings, week, ui.ArtifactsOpts{
		Filter: in.Filter, Search: in.Search, Sort: sortKey, Dir: dir,
	})
	if err != nil {
		return nil, ArtifactsOut{}, err
	}
	filter := v.Filter
	if filter == "" {
		filter = "ours" // the view's default: org and home-grown, as the Artifacts page opens
	}
	out := ArtifactsOut{Week: week, Filter: filter, Kind: in.Kind, Rows: []ArtifactOut{}, TopChart: bars(v.Chart),
		ChartNote: v.ChartNote, Note: plain(v.Note)}
	named, folded := 0, 0
	for _, r := range v.Rows {
		// The kind filter runs on the builder's floored rows; the fold row is kept so a folded
		// group never disappears silently.
		if in.Kind != "" && !r.IsOther && !strings.EqualFold(r.Kind, in.Kind) {
			continue
		}
		out.Rows = append(out.Rows, artifactOut(r))
		if r.IsOther {
			folded = r.Folded
		} else {
			named++
		}
	}
	return text("%s: %d named artifacts; %d names folded into other (below the floor).", week, named, folded), out, nil
}

func (s *Server) artifactDetail(ctx context.Context, _ *sdk.CallToolRequest, in ArtifactIn) (*sdk.CallToolResult, ArtifactDetailOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, ArtifactDetailOut{}, err
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Kind) == "" {
		return nil, ArtifactDetailOut{}, fmt.Errorf("kind and name are required (see artifacts_list)")
	}
	v, err := ui.ArtifactDetailView(ctx, s.deps.Clock, s.deps.Fetch, s.deps.Settings, week, in.Kind, in.Name)
	if err != nil {
		return nil, ArtifactDetailOut{}, err
	}
	out := artifactDetailOut(v)
	switch {
	case out.NotFound:
		return text("Not found in the retained window (it may be below the floor or past retention)."), out, nil
	case out.Aggregate:
		return text("%s: below the floor; showing the 'other' aggregate.", week), out, nil
	}
	n := 0
	if out.BeforeAfter != nil {
		n = out.BeforeAfter.N
	}
	return text("%s (%s), %s: %s; before/after n=%d.", out.Name, out.Kind, week, out.Summary, n), out, nil
}

func (s *Server) delivery(ctx context.Context, _ *sdk.CallToolRequest, in WeekIn) (*sdk.CallToolResult, delivery.View, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, delivery.View{}, err
	}
	if s.deps.Delivery == nil {
		return nil, delivery.View{}, fmt.Errorf("delivery view unavailable")
	}
	v, err := s.deps.Delivery.View(ctx, week)
	if err != nil {
		return nil, delivery.View{}, err
	}
	if v.Rows == nil {
		v.Rows = []delivery.Row{}
	}
	return text("%s: %d repositories; %.0f commits, %.0f PRs merged.", week, len(v.Rows), v.Summary.Commits.Value, v.Summary.PRMerged.Value), v, nil
}

func (s *Server) teams(ctx context.Context, _ *sdk.CallToolRequest, in WeekIn) (*sdk.CallToolResult, TeamsOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, TeamsOut{}, err
	}
	// The active-people page builds the team breakdown through the floor; reuse it.
	v, err := ui.MeasureDetailView(ctx, s.deps.Fetch, s.deps.Enroll, s.deps.Settings, week, ui.KeyActive)
	if err != nil {
		return nil, TeamsOut{}, err
	}
	out := TeamsOut{Week: week, Floor: ui.Floor(ctx, s.deps.Settings), Teams: []TeamOut{}, Notes: []string{}}
	if v.Breakdown != nil {
		for _, b := range v.Breakdown.Items {
			out.Teams = append(out.Teams, TeamOut{Team: b.Label, People: int(b.Value)})
		}
		out.Notes = append(out.Notes, v.Breakdown.Note)
	}
	if len(out.Teams) == 0 {
		out.Notes = append(out.Notes, ui.CopyFloorTeam)
	}
	if sum, err := s.deps.Enroll.EnrollmentSummary(ctx, week); err == nil {
		out.Enrolled, out.Active, out.NoData, out.TeamsAssigned = sum.Enrolled, sum.Active, sum.NoData, sum.Teams
	}
	return text("%s: %d team rows at or above the floor of %d; %d enrolled, %d active.", week, len(out.Teams), out.Floor, out.Enrolled, out.Active), out, nil
}

func (s *Server) enrollment(ctx context.Context, _ *sdk.CallToolRequest, in WeekIn) (*sdk.CallToolResult, EnrollmentOut, error) {
	week, err := s.week(in.Week)
	if err != nil {
		return nil, EnrollmentOut{}, err
	}
	sum, err := s.deps.Enroll.EnrollmentSummary(ctx, week)
	if err != nil {
		return nil, EnrollmentOut{}, err
	}
	out := EnrollmentOut{Week: week, Enrolled: sum.Enrolled, Active: sum.Active, NoData: sum.NoData,
		Removed: sum.Removed, Teams: sum.Teams, EnrolledWeek: sum.EnrolledWeek}
	return text("%s: %d enrolled, %d active, %d sent nothing.", week, out.Enrolled, out.Active, out.NoData), out, nil
}

func (s *Server) rollouts(ctx context.Context, _ *sdk.CallToolRequest, _ NoIn) (*sdk.CallToolResult, RolloutsOut, error) {
	out := RolloutsOut{Rollouts: []RolloutOut{}}
	if s.deps.Rollouts == nil {
		return text("No rollout table."), out, nil
	}
	rows, err := s.deps.Rollouts.Rollouts(ctx)
	if err != nil {
		return nil, RolloutsOut{}, err
	}
	for _, r := range rows {
		out.Rollouts = append(out.Rollouts, RolloutOut{Artifact: r.Artifact, Kind: r.Kind, Arrived: r.Arrived, Mode: r.Mode, Note: r.Note, Goal: r.Goal})
	}
	return text("%d rollout rows.", len(out.Rollouts)), out, nil
}

// The non-secret settings keys settings_get reads. Token keys are never read for their value.
const (
	keyPublicURL   = "public_url"
	keyRetention   = "retention_days"
	keyOrgArtifact = "org_artifacts"
	keyPricing     = "pricing_source"
	keyGitProvider = "git_provider"
	keyGitRepos    = "git_repos"
	keyGitLastSync = "git.last_sync_at"
	keyGitToken    = "git_token"
)

func (s *Server) settings(ctx context.Context, _ *sdk.CallToolRequest, _ NoIn) (*sdk.CallToolResult, SettingsOut, error) {
	get := func(k string) string {
		v, err := s.deps.Settings.Get(ctx, k)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(v)
	}
	out := SettingsOut{
		Version: s.deps.Version, PublicURL: get(keyPublicURL), MinGroupSize: ui.Floor(ctx, s.deps.Settings),
		RetentionDays: get(keyRetention), OrgArtifacts: get(keyOrgArtifact),
		PricingSource: get(keyPricing), GitProvider: get(keyGitProvider), GitRepos: get(keyGitRepos),
		GitLastSync: get(keyGitLastSync), GitTokenSet: get(keyGitToken) != "",
	}
	return text("Floor %d; retention_days %s; pricing_source %s.", out.MinGroupSize, orDash(out.RetentionDays), orDash(out.PricingSource)), out, nil
}

func orDash(s string) string {
	if s == "" {
		return "default"
	}
	return s
}
