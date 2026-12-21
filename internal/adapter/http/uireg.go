package httpd

// The UI routes: the five screens, the private page and the JSON/form API behind them.
// RegisterUI mounts them on the server's mux the same way RegisterDelivery does; cmd wires the
// real stores in. Every admin route is behind the admin token; /me is behind its own bearer.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// The settings keys this surface reads and writes (SPEC: Settings). Secrets are write-only: the
// screen shows set/unset and the audit rows are redacted by the store.
const (
	keyAdminToken   = "admin_token"
	keyPublicURL    = "public_url"
	keyMinGroupSize = "min_group_size"
	keyRetention    = "retention_days"
	keyOrgArtifacts = "org_artifacts"
	keyGitProvider  = "git_provider"
	keyGitToken     = "git_token"
	keyGitRepos     = "git_repos"
	keyGitLastSync  = "git.last_sync_at"
)

// SettingsRW is the tunables store (port.SettingsStore shape): Get/Set, with Set writing the
// audit row. The SQLite adapter satisfies it.
type SettingsRW interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value, actor string) error
}

// RolloutStore is the rollout table (Artifacts › Rollouts and changes: add, edit, delete).
type RolloutStore interface {
	Rollouts(ctx context.Context) ([]ui.RolloutRow, error)
	PutRollout(ctx context.Context, r ui.RolloutRow) error
	DeleteRollout(ctx context.Context, artifact, kind string) error
}

// TimelineStore is the hand-entry side of the timeline. A RolloutStore that also has it
// gets the timeline page and the Settings section; checked by type assertion.
type TimelineStore interface {
	ui.TimelineSource
	AddTimelineEntry(ctx context.Context, e ui.TimelineEntry) (int64, error)
	DeleteTimelineEntry(ctx context.Context, id int64) error
}

// LinkStore resolves the bearer token of a person's own page. Nothing on the admin surface can
// mint, list or revoke one: each person gets their link when they enroll and asks for a new one
// from their own machine (enroll.go).
type LinkStore interface {
	ResolvePersonalToken(ctx context.Context, token string) (string, error)
}

// InviteStore is the developer-invite side of Settings: mint a one-time link, list its state,
// revoke it. It never exposes a stored token or hash.
type InviteStore interface {
	MintEnrollInvite(ctx context.Context, label string, ttl time.Duration) (raw, id string, err error)
	ListEnrollInvites(ctx context.Context) ([]domain.EnrollInvite, error)
	RevokeEnrollInvite(ctx context.Context, id string) error
}

// Exporter writes a consistent database copy (VACUUM INTO).
type Exporter interface {
	ExportDB(ctx context.Context, path string) error
}

// Hasher hashes an email at receipt for the team CSV upload, to the same code its enrollment
// has; the address itself is never stored (the ingest hashers do this too).
type Hasher interface {
	Hash(actorID string) (string, error)
}

// TeamAssigner labels one enrollment with a team and an area, from the email,team,area CSV.
type TeamAssigner interface {
	AssignTeam(ctx context.Context, code, team string) error
	AssignArea(ctx context.Context, code, area string) error
}

// UIDeps is everything the UI surface needs; cmd wires the real implementations in. Every field
// is an interface declared by its consumer here (the package's pattern).
type UIDeps struct {
	Fetch    ui.Fetcher
	Enroll   ui.Enroller
	Settings SettingsRW
	Rollouts RolloutStore
	Links    LinkStore
	Invites  InviteStore
	Teams    TeamAssigner
	Exporter Exporter
	Hasher   Hasher
	Delivery DeliveryViewer
	Pricing  PricingStatusReader
	Clock    port.Clock
	Cfg      platform.Config
	Version  string
	Demo     DemoInfo
	// MCP is the read-only MCP streamable HTTP handler (internal/adapter/mcp). Mounted at /mcp
	// behind the admin token when set.
	MCP http.Handler
}

// UIServer serves the screens. It holds the deps and the config because every page reads them.
type UIServer struct {
	deps UIDeps
}

// RegisterUI mounts the UI routes: pages under the admin token, /me and /api/me under their own
// bearer, and the write endpoints as POST + token. Assets are embedded and unauthenticated.
func RegisterUI(mux *http.ServeMux, deps UIDeps) *UIServer {
	s := &UIServer{deps: deps}
	token := s.tokenSource()

	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetsFS()))))
	mux.HandleFunc("GET /login", loginPage)
	mux.HandleFunc("POST /login", loginPost(token))

	mux.HandleFunc("GET /{$}", requireAdmin(token, s.overviewPage))
	mux.HandleFunc("GET /artifacts", requireAdmin(token, s.artifactsPage))
	mux.HandleFunc("GET /artifacts/rollouts", requireAdmin(token, s.registryPage))
	mux.HandleFunc("GET /artifacts/rollouts/{id}", requireAdmin(token, s.changePage))
	mux.HandleFunc("GET /artifacts/{kind}/{name}", requireAdmin(token, s.artifactDetailPage))
	mux.HandleFunc("GET /measure/{key}", requireAdmin(token, s.measureDetailPage))
	mux.HandleFunc("GET /delivery", requireAdmin(token, s.deliveryPage))
	mux.HandleFunc("GET /spend", requireAdmin(token, s.spendPage))
	mux.HandleFunc("GET /workflow", requireAdmin(token, s.workflowPage))
	mux.HandleFunc("GET /settings", requireAdmin(token, s.settingsPage))
	mux.HandleFunc("GET /timeline", requireAdmin(token, s.timelinePage))
	mux.HandleFunc("GET /numbers", requireAdmin(token, s.numbersPage))
	mux.HandleFunc("GET /me", s.mePage)
	mux.HandleFunc("GET /demo/me", requireAdmin(token, s.demoMePage))
	mux.HandleFunc("GET /not-collected", s.notCollectedPage)

	mux.HandleFunc("GET /api/overview", requireAdmin(token, s.apiOverview))
	mux.HandleFunc("GET /api/artifacts", requireAdmin(token, s.apiArtifacts))
	mux.HandleFunc("GET /api/artifacts/{kind}/{name}", requireAdmin(token, s.apiArtifactDetail))
	mux.HandleFunc("GET /api/measure/{key}", requireAdmin(token, s.apiMeasure))
	mux.HandleFunc("GET /api/enrollments/summary", requireAdmin(token, s.apiEnrollmentsSummary))
	mux.HandleFunc("GET /api/teams/roster", requireAdmin(token, s.apiRoster))
	mux.HandleFunc("POST /api/teams", requirePostToken(token, s.apiTeamsCSV))
	mux.HandleFunc("GET /api/rollouts", requireAdmin(token, s.apiRollouts))
	mux.HandleFunc("POST /api/rollouts", requirePostToken(token, s.apiRolloutPut))
	mux.HandleFunc("POST /api/rollouts/delete", requirePostToken(token, s.apiRolloutDeleteForm))
	mux.HandleFunc("DELETE /api/rollouts/{artifact}/{kind}", requirePostToken(token, s.apiRolloutDelete))
	mux.HandleFunc("POST /api/timeline", requirePostToken(token, s.apiTimelineAdd))
	mux.HandleFunc("POST /api/timeline/delete", requirePostToken(token, s.apiTimelineDelete))
	mux.HandleFunc("POST /api/enroll-invites", requirePostToken(token, s.apiMintInvite))
	mux.HandleFunc("POST /api/enroll-invites/revoke", requirePostToken(token, s.apiRevokeInviteForm))
	mux.HandleFunc("POST /api/settings/export", requirePostToken(token, s.apiExport))
	mux.HandleFunc("POST /api/settings/{group}", requirePostToken(token, s.apiSettingsGroup))
	mux.HandleFunc("GET /api/me", s.apiMe)
	if deps.MCP != nil {
		// Streamable HTTP: POST carries requests; the handler answers GET/DELETE itself.
		mux.HandleFunc("/mcp", requireAdmin(token, deps.MCP.ServeHTTP))
	}
	return s
}

// tokenSource resolves the effective admin token: the rotated one when Settings carries an
// override, else the install-time token. Secrets never leave this function.
func (s *UIServer) tokenSource() TokenSource {
	return func(ctx context.Context) string {
		return s.effectiveToken(ctx)
	}
}

// TokenSource exposes the same admin-token source to the delivery/pricing route set. It is a
// function, not the token: the caller cannot read the secret without a request context.
func (s *UIServer) TokenSource() TokenSource { return s.tokenSource() }

func (s *UIServer) effectiveToken(ctx context.Context) string {
	if s.deps.Demo.Token != nil {
		// The demo stack's own settings table is not the owner's: the live token is the token.
		return s.deps.Demo.Token(ctx)
	}
	if s.deps.Settings != nil {
		if v, err := s.deps.Settings.Get(ctx, keyAdminToken); err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return strings.TrimSpace(s.deps.Cfg.AdminToken)
}

// weekParam reads ?week= as an ISO label; anything else is the current week.
func (s *UIServer) weekParam(r *http.Request) domain.Week {
	q := strings.TrimSpace(r.URL.Query().Get("week"))
	if q != "" {
		if _, err := ui.WeekShift(domain.Week(q), 0); err == nil {
			return domain.Week(q)
		}
	}
	return ui.CurrentWeek(s.deps.Clock.Now())
}

// navCounts are the rail's numbers: active people, artifact rows, repos.
func (s *UIServer) navCounts(ctx context.Context, week domain.Week) (string, string, string) {
	active, artifacts, delivery := "·", "·", "·"
	if fleet, err := s.deps.Fetch.FleetSeries(ctx, week, week); err == nil && len(fleet) > 0 {
		active = strconv.Itoa(fleet[0].People)
	}
	if rows, err := s.deps.Fetch.Reach(ctx, week); err == nil {
		artifacts = strconv.Itoa(len(rows))
	}
	if rows, err := s.deps.Fetch.Delivery(ctx, week); err == nil {
		repos := 0
		for _, r := range rows {
			if r.Repo != "" {
				repos++
			}
		}
		delivery = strconv.Itoa(repos)
		if repos == 0 {
			delivery = "—" // no git adapter rows: not observed, not zero
		}
	}
	return active, artifacts, delivery
}

// newToken mints a 32-byte hex token (the same shape init prints).
func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
