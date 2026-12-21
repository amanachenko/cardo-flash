package main

// The delivery/pricing stack and the screen surface, wired over one SQLite file. Kept out of
// main.go so the wiring is one call: cmd stays flags, subcommands and wiring, and every adapter
// here plugs into a port declared by its consumer. The same stack is built a second time over
// demo.db when demo mode is available, and once more by `import` to rebuild the demo rollups.

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	adaptergithub "github.com/amanachenko/cardo-flash/internal/adapter/github"
	adapterhttp "github.com/amanachenko/cardo-flash/internal/adapter/http"
	adaptermcp "github.com/amanachenko/cardo-flash/internal/adapter/mcp"
	adapteropenrouter "github.com/amanachenko/cardo-flash/internal/adapter/openrouter"
	adapterpricing "github.com/amanachenko/cardo-flash/internal/adapter/pricing"
	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	adapterdelivery "github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// stack is the per-database service set: pricing, cost estimation, delivery and the rollup
// builder. It has no routes and starts no goroutines.
type stack struct {
	store     *sqlite.Store
	priceSync *adapterpricing.Syncer
	estimator *adapterpricing.Estimator
	delivery  adapterdelivery.Service
	builder   *rollup.Builder
}

func newStack(store *sqlite.Store, hasher *pseudonym.Hasher) stack {
	clock := platform.Clock{}
	ghStore := adaptergithub.NewStore(store.DB())
	priceStore := adapterpricing.NewStore(store.DB())
	priceSync := adapterpricing.NewSyncer(priceStore, store, clock,
		adapterpricing.BundledSource{}, adapteropenrouter.New("", nil))
	estimator := adapterpricing.NewEstimator(priceStore, store, clock, 300)
	deliverySvc := adapterdelivery.New(ghStore, ghStore, &lazyGit{settings: store, hasher: hasher}, store, clock)
	// The delivery page is rebuilt beside the core five tables. Without this extra rebuild a
	// successful GitHub sync would sit in commits/pull_requests and never reach the screen.
	builder := rollup.NewBuilder(store, clock, store, deliverySvc)
	return stack{store: store, priceSync: priceSync, estimator: estimator, delivery: deliverySvc, builder: builder}
}

// mountUI registers the screens, the delivery/pricing API and the read-only MCP surface of one
// stack on mux.
func mountUI(mux *http.ServeMux, st stack, hasher *pseudonym.Hasher, cfg platform.Config, version string, demo adapterhttp.DemoInfo) *adapterhttp.UIServer {
	store := st.store
	var clock port.Clock = platform.Clock{}
	if demo.Invented {
		clock = demoClock(store)
	}
	// The read-only MCP surface reads through the same builders and stores as the screens.
	mcpServer := adaptermcp.New(adaptermcp.Deps{
		Fetch: store, Enroll: store, Settings: store, Delivery: st.delivery, Rollouts: store,
		Clock: clock, Version: version,
	})
	uiServer := adapterhttp.RegisterUI(mux, adapterhttp.UIDeps{
		Fetch: store, Enroll: store, Settings: store, Rollouts: store,
		Links: store, Teams: store, Invites: store, Exporter: store, Hasher: hasher,
		Delivery: st.delivery, Pricing: st.priceSync,
		Clock: clock, Cfg: cfg, Version: version, Demo: demo,
		MCP: mcpServer.Handler(),
	})
	// The delivery/pricing JSON API is admin-only, the same token source as the screens.
	adapterhttp.RegisterDelivery(mux, st.delivery, st.delivery, st.priceSync, st.priceSync, uiServer.TokenSource())
	return uiServer
}

// demoClock is the screens' clock over an invented dataset: the moment its last session ended, so
// the pages open on the dataset's last week instead of an empty current one. The history always
// ends with the week before it was seeded; a dataset seeded weeks ago still opens where it ends.
func demoClock(store *sqlite.Store) port.Clock {
	var last sql.NullInt64
	_ = store.DB().QueryRow(`SELECT MAX(COALESCE(ended_at, started_at)) FROM sessions`).Scan(&last)
	if !last.Valid || last.Int64 == 0 {
		return platform.Clock{}
	}
	return fixedClock(time.Unix(last.Int64, 0))
}

type fixedClock time.Time

func (c fixedClock) Now() time.Time { return time.Time(c) }

// wireDeliveryAndUI mounts the delivery, pricing and UI routes on the server's mux and enforces
// the bind guard (UI.md: loopback by default; --bind 0.0.0.0 requires --token). cmd is the only
// place that starts background work, so this stays a wiring function with no goroutines.
func wireDeliveryAndUI(handler *adapterhttp.Server, st stack, hasher *pseudonym.Hasher, cfg platform.Config, version string, demo adapterhttp.DemoInfo) (*adapterhttp.UIServer, error) {
	uiServer := mountUI(handler.Mux(), st, hasher, cfg, version, demo)
	if err := adapterhttp.LoopbackOrToken(cfg.Bind, cfg.AdminToken); err != nil {
		return nil, err
	}
	return uiServer, nil
}

// lazyGit builds the GitHub client per sync call with the token as it stands in Settings: a
// rotated token applies on the next sync without a restart, and the token never sits in a struct
// field, an error or a log line.
type lazyGit struct {
	settings port.SettingsStore
	hasher   *pseudonym.Hasher
}

func (g *lazyGit) src(ctx context.Context) port.GitSource {
	token, _ := g.settings.Get(ctx, adapterdelivery.KeyGitToken)
	return adaptergithub.New("", token, g.hasher, nil)
}

func (g *lazyGit) Commits(ctx context.Context, repo string, since int64) ([]domain.Commit, error) {
	return g.src(ctx).Commits(ctx, repo, since)
}

func (g *lazyGit) PullRequests(ctx context.Context, repo string, since int64) ([]domain.PullRequest, error) {
	return g.src(ctx).PullRequests(ctx, repo, since)
}
