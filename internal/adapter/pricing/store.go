package pricing

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// DBTX is the storage handle this adapter needs: the same shape the sqlc package generated for
// itself, so *sql.DB and *sql.Tx both fit. The adapter keeps its SQL local instead of touching
// internal/adapter/sqlite (that package owns its files) and takes the handle at wiring time.
type DBTX interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Store is the pricing_models table (ENTITIES.md) plus the sync health keys in settings. The
// health keys are machine counters and are written without an audit row — settings_audit records
// tunable changes made through SettingsStore.Set, and a per-sync audit line would bury them.
type Store struct {
	db DBTX
}

// NewStore wires the table around a storage handle.
func NewStore(db DBTX) *Store { return &Store{db: db} }

// UpsertPrices writes the price rows. Rows accumulate across sources (bundled and openrouter can
// both be present) and a later write of the same model_id replaces its rates — a sync that fails
// never reaches here, which is how "a failed sync keeps the old rows" is enforced by construction.
func (s *Store) UpsertPrices(ctx context.Context, prices []domain.ModelPrice) error {
	if len(prices) == 0 {
		return nil
	}
	const stmt = `
INSERT INTO pricing_models (model_id, prompt_per_token, completion_per_token, cache_read_per_token, cache_write_per_token, source, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (model_id) DO UPDATE SET
  prompt_per_token      = excluded.prompt_per_token,
  completion_per_token  = excluded.completion_per_token,
  cache_read_per_token  = excluded.cache_read_per_token,
  cache_write_per_token = excluded.cache_write_per_token,
  source                = excluded.source,
  updated_at            = excluded.updated_at`
	for _, p := range prices {
		var cacheRead, cacheWrite any
		if p.CacheRead > 0 {
			cacheRead = p.CacheRead
		}
		if p.CacheWrite > 0 {
			cacheWrite = p.CacheWrite
		}
		if _, err := s.db.ExecContext(ctx, stmt,
			p.ModelID, p.Prompt, p.Completion, cacheRead, cacheWrite, p.Source, p.UpdatedAt); err != nil {
			return fmt.Errorf("upsert price %q: %w", p.ModelID, err)
		}
	}
	return nil
}

// Prices returns every row in the table, both sources included.
func (s *Store) Prices(ctx context.Context) ([]domain.ModelPrice, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT model_id, prompt_per_token, completion_per_token,
       COALESCE(cache_read_per_token, 0), COALESCE(cache_write_per_token, 0), source, updated_at
FROM pricing_models`)
	if err != nil {
		return nil, fmt.Errorf("read prices: %w", err)
	}
	defer rows.Close()
	var out []domain.ModelPrice
	for rows.Next() {
		var p domain.ModelPrice
		if err := rows.Scan(&p.ModelID, &p.Prompt, &p.Completion, &p.CacheRead, &p.CacheWrite, &p.Source, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan price: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TableAge reports the number of rows and the newest updated_at in the table — what "the table is
// older than pricing_stale_after_hours" is read against.
func (s *Store) TableAge(ctx context.Context) (rows int, newest int64, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(MAX(updated_at), 0) FROM pricing_models`).Scan(&rows, &newest)
	if err != nil {
		return 0, 0, fmt.Errorf("price table age: %w", err)
	}
	return rows, newest, nil
}

// PutStatus writes one sync health key (pricing.last_sync_at and friends) without an audit row.
func (s *Store) PutStatus(ctx context.Context, key, value string) error {
	if !strings.HasPrefix(key, "pricing.") {
		return fmt.Errorf("pricing status key must start with pricing.: %q", key)
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO settings (key, value, updated_at) VALUES (?, ?, CAST(strftime('%s','now') AS INTEGER))
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value)
	if err != nil {
		return fmt.Errorf("write status %q: %w", key, err)
	}
	return nil
}
