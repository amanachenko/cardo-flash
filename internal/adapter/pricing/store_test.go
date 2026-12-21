package pricing

// The pricing sync and estimator against real SQLite: the bundled source works offline, the
// opt-in source updates the table, and a failed sync keeps the old rows and says stale.

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "pricing.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	schema, err := os.ReadFile(filepath.Join("..", "..", "adapter", "sqlite", "schema.sql"))
	if err != nil {
		t.Fatalf("read schema.sql: %v", err)
	}
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

type fakeClock struct{ t time.Time }

func (c fakeClock) Now() time.Time { return c.t }

// dbSettings is a SettingsStore over the same settings table the status keys are written to —
// in production port.SettingsStore is the SQLite store and Get reads those rows back.
type dbSettings struct{ db *sql.DB }

func (s dbSettings) Get(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s dbSettings) Set(ctx context.Context, key, value, _ string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 0)
ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

type fakeSource struct {
	prices []domain.ModelPrice
	err    error
	calls  int
}

func (f *fakeSource) PriceList(context.Context) ([]domain.ModelPrice, error) {
	f.calls++
	return f.prices, f.err
}

func TestBundledSyncWorksWithoutNetwork(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)
	bundled, err := Bundled()
	if err != nil {
		t.Fatal(err)
	}
	remote := &fakeSource{err: errors.New("must never be called")}
	sync := NewSyncer(store, dbSettings{db: db}, fakeClock{t: time.Unix(1000, 0)}, &fakeSource{prices: bundled}, remote)

	st, err := sync.Sync(context.Background())
	if err != nil {
		t.Fatalf("bundled sync: %v", err)
	}
	if remote.calls != 0 {
		t.Errorf("the remote source was called %d times with pricing_source unset — no outbound call unless the owner sets the source", remote.calls)
	}
	if st.Source != "bundled" || st.Stale || st.Rows == 0 {
		t.Errorf("status = %+v, want a fresh bundled table", st)
	}
	rows, err := store.Prices(context.Background())
	if err != nil || len(rows) != len(bundled) {
		t.Fatalf("stored %d rows (%v), want %d", len(rows), err, len(bundled))
	}
	for _, r := range rows {
		if r.Source != "bundled" || r.UpdatedAt != 1000 {
			t.Errorf("row %s: source=%s updated=%d, want bundled/1000", r.ModelID, r.Source, r.UpdatedAt)
		}
	}
}

func TestOpenRouterSyncUpdatesTheTable(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)
	ctx := context.Background()
	remote := &fakeSource{prices: []domain.ModelPrice{
		{ModelID: "anthropic/claude-sonnet-4.5", Prompt: 0.000004, Completion: 0.000020},
	}}
	settings := dbSettings{db: db}
	if err := settings.Set(ctx, KeySource, "openrouter", "test"); err != nil {
		t.Fatal(err)
	}
	sync := NewSyncer(store, settings, fakeClock{t: time.Unix(2000, 0)}, &fakeSource{prices: nil}, remote)

	st, err := sync.Sync(context.Background())
	if err != nil {
		t.Fatalf("openrouter sync: %v", err)
	}
	if remote.calls != 1 {
		t.Errorf("remote calls = %d, want 1", remote.calls)
	}
	if st.Source != "openrouter" || st.Stale || st.Rows != 1 {
		t.Errorf("status = %+v, want one fresh openrouter row", st)
	}
	rows, _ := store.Prices(context.Background())
	if len(rows) != 1 || rows[0].Source != "openrouter" || rows[0].ModelID != "anthropic/claude-sonnet-4.5" {
		t.Errorf("rows = %+v, want the openrouter row", rows)
	}
}

func TestFailedSyncKeepsOldRowsAndMarksStale(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)
	ctx := context.Background()
	if err := store.UpsertPrices(ctx, []domain.ModelPrice{
		{ModelID: "claude-sonnet-4-5", Prompt: 0.000003, Completion: 0.000015, Source: "bundled", UpdatedAt: 1000},
	}); err != nil {
		t.Fatal(err)
	}
	remote := &fakeSource{err: errors.New("dial tcp: connection refused")}
	settings := dbSettings{db: db}
	if err := settings.Set(ctx, KeySource, "openrouter", "test"); err != nil {
		t.Fatal(err)
	}
	sync := NewSyncer(store, settings, fakeClock{t: time.Unix(9000, 0)}, &fakeSource{}, remote)

	st, err := sync.Sync(ctx)
	if err == nil {
		t.Fatal("a failed sync must report the failure")
	}
	rows, _ := store.Prices(ctx)
	if len(rows) != 1 || rows[0].ModelID != "claude-sonnet-4-5" {
		t.Fatalf("rows = %+v, want the old rows kept", rows)
	}
	if !st.Stale {
		t.Error("a failed sync must leave the table marked stale")
	}
	if st.LastError == "" {
		t.Error("a failed sync must name the failure (sanitized)")
	}
	// The badge is on the status read side too, not only on the sync response.
	if !sync.Status(ctx).Stale {
		t.Error("Status must show stale after a failed sync")
	}
}

func TestStaleAfterHours(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)
	ctx := context.Background()
	settings := dbSettings{db: db}
	if err := settings.Set(ctx, KeyStaleHours, "72", "test"); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: time.Unix(1000, 0)}
	sync := NewSyncer(store, settings, clock, &fakeSource{prices: []domain.ModelPrice{
		{ModelID: "m", Prompt: 1e-6, Completion: 1e-6},
	}}, nil)

	if _, err := sync.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if sync.Status(ctx).Stale {
		t.Error("a just-written table is not stale")
	}
	clock.t = clock.t.Add(73 * time.Hour)
	if !sync.Status(ctx).Stale {
		t.Error("a table older than pricing_stale_after_hours must read stale")
	}
}

func TestEstimatorPricesAndUnprices(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)
	ctx := context.Background()
	if err := store.UpsertPrices(ctx, []domain.ModelPrice{
		{ModelID: "claude-sonnet-4-5", Prompt: 0.000003, Completion: 0.000015, Source: "bundled", UpdatedAt: 1},
	}); err != nil {
		t.Fatal(err)
	}
	est := NewEstimator(store, dbSettings{db: db}, fakeClock{t: time.Unix(10, 0)}, 300)

	cost, estimated, unpriced := est.Estimate("claude-sonnet-4-5-20250929", 1000, 200, 0, 0)
	if !estimated || unpriced {
		t.Fatalf("estimated=%v unpriced=%v, want a priced turn", estimated, unpriced)
	}
	if want := 0.000003*1000 + 0.000015*200; cost != want {
		t.Errorf("cost = %v, want %v", cost, want)
	}

	cost, estimated, unpriced = est.Estimate("no-such-model", 1000, 200, 0, 0)
	if cost != 0 || estimated || !unpriced {
		t.Errorf("unknown model: cost=%v estimated=%v unpriced=%v, want 0/false/true", cost, estimated, unpriced)
	}
}
