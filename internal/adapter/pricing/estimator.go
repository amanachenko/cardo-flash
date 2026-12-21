package pricing

import (
	"context"
	"sync"

	"github.com/amanachenko/cardo-flash/internal/port"
)

// Estimator prices a turn from pricing_models when Claude Code's own cost metric is absent
// (SPEC: Costs). It is the ingest seam's implementation: estimated=1 when the model resolved,
// unpriced=1 and cost 0 when it did not — a missing model is never free.
//
// The table is cached briefly because the estimator runs per model call and the ingest path must
// not pay a query per turn; a sync's rows reach the cache within cacheTTL seconds.
type Estimator struct {
	store    *Store
	settings port.SettingsStore
	clock    port.Clock

	mu       sync.Mutex
	cache    *Table
	cacheAt  int64
	cacheTTL int64
}

// NewEstimator wires the estimator. cacheTTL is how long one loaded table serves (0 = 300s).
func NewEstimator(store *Store, settings port.SettingsStore, clock port.Clock, cacheTTL int64) *Estimator {
	if cacheTTL <= 0 {
		cacheTTL = 300
	}
	return &Estimator{store: store, settings: settings, clock: clock, cacheTTL: cacheTTL}
}

// Estimate prices one turn's tokens. The signature is deliberately free of a context: it runs on
// the ingest hot path (one call per model call), and a failed or slow refresh degrades to the
// cached table rather than to a wrong figure — an unpriced turn is honest, a guessed one is not.
//
//	cost > 0, estimated=true, unpriced=false  -> priced from the table
//	cost = 0, estimated=false, unpriced=true  -> model unknown to the table
//
// A genuinely free model (priced at 0 in the table) resolves with cost 0 and unpriced=false: it
// is priced, and free.
func (e *Estimator) Estimate(model string, input, output, cacheRead, cacheWrite int64) (cost float64, estimated, unpriced bool) {
	t := e.table()
	if t == nil {
		return 0, false, true
	}
	p, ok := t.Resolve(model)
	if !ok {
		return 0, false, true
	}
	return p.Cost(input, output, cacheRead, cacheWrite), true, false
}

// table returns the cached price table, refreshing it when the cache aged out. A refresh failure
// keeps the old table (the same promise the sync makes) and, with no table at all, leaves every
// turn unpriced.
func (e *Estimator) table() *Table {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock.Now().Unix()
	if e.cache != nil && now-e.cacheAt < e.cacheTTL {
		return e.cache
	}
	ctx := context.Background()
	rows, err := e.store.Prices(ctx)
	if err != nil || len(rows) == 0 {
		// The shipped table is the offline default. If the database has not been seeded yet
		// (fresh install, or a startup sync racing the first request), price from the embedded
		// list rather than marking every turn unpriced. A real database row still wins on the
		// next refresh.
		if rows, berr := Bundled(); berr == nil && len(rows) > 0 {
			e.cache = NewTable(rows, DefaultSource)
			e.cacheAt = now
			return e.cache
		}
		return e.cache // keep serving the old table; nil still means unpriced
	}
	e.cache = NewTable(rows, e.activeSource(ctx))
	e.cacheAt = now
	return e.cache
}

func (e *Estimator) activeSource(ctx context.Context) string {
	if e.settings == nil {
		return DefaultSource
	}
	v, err := e.settings.Get(ctx, KeySource)
	if err != nil || v == "" {
		return DefaultSource
	}
	return v
}
