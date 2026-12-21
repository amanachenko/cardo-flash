// Hand-written storage plumbing in the generated package: opening the one SQLite file with the
// SPEC.md pragmas, applying schema.sql at startup, and the health probe that proves a real
// write/read round-trip. The generated files (db.go, models.go, querier.go, queries.sql.go) are
// never edited by hand; schema changes go in schema.sql first, then `sqlc generate`.
package sqlite

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go SQLite; CGO_ENABLED=0 stays static
)

//go:embed schema.sql
var schemaFS embed.FS

// schemaVersion is stamped into PRAGMA user_version after schema.sql is applied. It starts the
// migration history; there is no migration chain (SPEC: refused).
const schemaVersion = 1

// Store is the one SQLite file. It carries no repository methods: those live
// with the features that need them, next to the sqlc queries they use.
type Store struct {
	db *sql.DB
}

// Open creates or opens the database at path and applies schema.sql. Two things cannot live in a
// schema file (ARCH.md): the pragmas and the order between them. The per-connection pragmas ride
// the DSN so every pooled connection gets them; page_size and journal_mode are applied once at
// startup on one connection, page_size first — SQLite silently ignores page_size once the file is
// in WAL mode, and modernc's _pragma cannot set page_size at all. WAL itself is a file-header
// property, so later connections inherit it.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	dsn := fmt.Sprintf("file:%s?"+
		"_pragma=busy_timeout(5000)&"+
		"_pragma=synchronous(NORMAL)&"+
		"_pragma=temp_store(MEMORY)&"+
		"_pragma=cache_size(-65536)&"+
		"_pragma=mmap_size(268435456)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("connect %s: %w", path, err)
	}
	defer conn.Close()

	// Order matters here: page_size before the WAL conversion, everything before the first table.
	for _, pragma := range []string{
		"PRAGMA page_size = 8192", // effective on a fresh or empty file only; a no-op otherwise
		"PRAGMA journal_mode = WAL",
	} {
		if _, err := conn.ExecContext(context.Background(), pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", pragma, err)
		}
	}
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("read embedded schema: %w", err)
	}
	// Before the schema: its indexes may name a column an older table does not have yet.
	if err := addMissingColumns(context.Background(), conn); err != nil {
		db.Close()
		return nil, err
	}
	if err := refreshCoverIndexes(context.Background(), conn); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := conn.ExecContext(context.Background(), string(schema)); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := dedupeRawAndIndex(context.Background(), conn); err != nil {
		db.Close()
		return nil, err
	}
	// Older releases wrote the rotated admin token into settings_audit in clear text. Redact
	// every secret-shaped audit row now, before a page or an export can expose it. The current
	// value in `settings` stays untouched: that is the live secret, protected by the 0600 config
	// and the data-dir permissions.
	if err := scrubSecretAudit(context.Background(), conn); err != nil {
		db.Close()
		return nil, err
	}
	if err := forgetInviteUsers(context.Background(), conn); err != nil {
		db.Close()
		return nil, err
	}
	var userVersion int
	if err := conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&userVersion); err != nil {
		db.Close()
		return nil, fmt.Errorf("read user_version: %w", err)
	}
	if userVersion == 0 {
		if _, err := conn.ExecContext(context.Background(), fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
			db.Close()
			return nil, fmt.Errorf("stamp user_version: %w", err)
		}
	}
	// The database carries pseudonyms and settings; the directory is 0700, but the file itself
	// must not be readable through a wider umask or a copied backup path.
	restrictSQLiteFiles(path)
	return &Store{db: db}, nil
}

// restrictSQLiteFiles tightens the live database and its WAL sidecars. They are created by
// SQLite with the process umask, so an explicit chmod is the only portable guarantee.
func restrictSQLiteFiles(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Chmod(p, 0o600); err != nil && !os.IsNotExist(err) {
			// A missing sidecar is normal before the first write. Any other failure is left to
			// the caller's directory protection; Open should not fail because chmod raced close.
			_ = err
		}
	}
}

// Close runs PRAGMA optimize and closes the file (SPEC: pragmas).
func (s *Store) Close() error {
	_, _ = s.db.Exec("PRAGMA optimize")
	return s.db.Close()
}

// ProbeWriteRead is the health check behind /healthz: one real write, one read on a fresh
// transaction, one delete. It answers the question install.sh asks — "did a row make it through
// the pager and come back?" — not "is a port open?" (the read-back shape from
// Cardo's internal/launcher/readback.go: send, read back, delete). The probe key is deleted in
// the same call, so probes never accumulate in settings.
func (s *Store) ProbeWriteRead(ctx context.Context) error {
	nonce, err := probeNonce()
	if err != nil {
		return err
	}
	const key = "_health_probe"
	if _, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO settings (key, value, updated_at) VALUES (?, ?, CAST(strftime('%s','now') AS INTEGER))`,
		key, nonce); err != nil {
		return fmt.Errorf("probe write: %w", err)
	}
	var got string
	if err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&got); err != nil {
		return fmt.Errorf("probe read: %w", err)
	}
	if got != nonce {
		return fmt.Errorf("probe read: got %q, want %q", got, nonce)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("probe delete: %w", err)
	}
	return nil
}

// probeNonce is a per-probe value so the read can only pass by reading this probe's own row back.
func probeNonce() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("probe nonce: %w", err)
	}
	return fmt.Sprintf("%x", b), nil
}

// dedupeRawAndIndex makes the append-only surfaces idempotent. Older databases were written
// without these identities, so duplicates are collapsed first; the unique indexes then make a
// retried OTLP batch a no-op instead of inflated turns, artifact uses or policy events. The
// operation is idempotent, runs inside Open, and uses only indexed/grouped SQL.
func dedupeRawAndIndex(ctx context.Context, conn *sql.Conn) error {
	dedupe := []string{
		`DELETE FROM turns WHERE id NOT IN (
		   SELECT MIN(id) FROM turns
		   GROUP BY session_id, ts, COALESCE(prompt_id, ''), COALESCE(model, ''))`,
		`DELETE FROM artifact_loads WHERE id NOT IN (
		   SELECT MIN(id) FROM artifact_loads
		   GROUP BY session_id, ts, kind, name)`,
		`DELETE FROM context_events WHERE id NOT IN (
		   SELECT MIN(id) FROM context_events
		   GROUP BY session_id, ts, kind)`,
		`DELETE FROM policy_events WHERE id NOT IN (
		   SELECT MIN(id) FROM policy_events
		   GROUP BY session_id, ts, decision, COALESCE(tool_name, ''), COALESCE(source, ''))`,
		`DELETE FROM commits WHERE id NOT IN (
		   SELECT MIN(id) FROM commits GROUP BY repo, sha)`,
		`DELETE FROM pull_requests WHERE id NOT IN (
		   SELECT MIN(id) FROM pull_requests GROUP BY repo, number)`,
		`DELETE FROM tool_calls WHERE tool_use_id <> '' AND id NOT IN (
		   SELECT MIN(id) FROM tool_calls WHERE tool_use_id <> ''
		   GROUP BY session_id, tool_use_id)`,
	}
	for _, stmt := range dedupe {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("dedupe raw: %w", err)
		}
	}
	indexes := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_turns_identity
		 ON turns (session_id, ts, COALESCE(prompt_id, ''), COALESCE(model, ''))`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_artifact_loads_identity
		 ON artifact_loads (session_id, ts, kind, name)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_context_events_identity
		 ON context_events (session_id, ts, kind)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_policy_events_identity
		 ON policy_events (session_id, ts, decision, COALESCE(tool_name, ''), COALESCE(source, ''))`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_commits_repo_sha
		 ON commits (repo, sha)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_pull_requests_repo_number
		 ON pull_requests (repo, number)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS ux_tool_calls_identity
		 ON tool_calls (session_id, tool_use_id) WHERE tool_use_id <> ''`,
	}
	for _, stmt := range indexes {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create idempotency index: %w", err)
		}
	}
	return nil
}

// addedColumns are columns schema.sql gained after its first release. CREATE TABLE IF NOT EXISTS
// never adds a column to a table that already exists, and there is no migration chain
// (schemaVersion), so each one is added here when the table lacks it. Every entry must be
// nullable or carry a constant default; readers treat NULL as "not recorded".
var addedColumns = []struct{ table, column, decl string }{
	{"delivery_week", "people", "INTEGER"},
	{"enrollments", "area", "TEXT"},
	{"team_week", "area", "TEXT"},
	{"artifact_person_week", "loops", "INTEGER"},
	{"artifact_person_week", "compactions", "INTEGER"},
	{"artifact_person_week", "context_start_tokens", "INTEGER"},
	{"rollouts", "goal", "TEXT"},
	{"timeline_entries", "target", "TEXT"},
	{"timeline_entries", "goal", "TEXT"},
	{"personal_tokens", "key_hash", "TEXT"},
	{"enroll_invites", "reservation", "TEXT"},
	{"delivery_week", "spend_people", "INTEGER"},
}

// coverIndexes are covering indexes that gained a column after their first release. CREATE INDEX
// IF NOT EXISTS keeps an older index as it was, so one that lacks its newest column is dropped
// before the schema runs, and the schema builds it again whole.
var coverIndexes = []struct{ index, column string }{
	{"idx_delivery_week_cover", "spend_people"},
}

// refreshCoverIndexes drops each covering index that lacks its newest column. Idempotent.
func refreshCoverIndexes(ctx context.Context, conn *sql.Conn) error {
	for _, c := range coverIndexes {
		var exists, has int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, c.index).Scan(&exists); err != nil {
			return fmt.Errorf("inspect %s: %w", c.index, err)
		}
		if exists == 0 {
			continue
		}
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_index_info(?) WHERE name = ?`, c.index, c.column).Scan(&has); err != nil {
			return fmt.Errorf("inspect %s.%s: %w", c.index, c.column, err)
		}
		if has > 0 {
			continue
		}
		if _, err := conn.ExecContext(ctx, "DROP INDEX "+c.index); err != nil {
			return fmt.Errorf("drop %s: %w", c.index, err)
		}
	}
	return nil
}

// addMissingColumns brings an older database's tables up to schema.sql. It runs before the
// schema, so a table that does not exist yet is skipped (schema.sql creates it whole). Idempotent.
func addMissingColumns(ctx context.Context, conn *sql.Conn) error {
	for _, c := range addedColumns {
		var exists int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, c.table).Scan(&exists); err != nil {
			return fmt.Errorf("inspect %s: %w", c.table, err)
		}
		if exists == 0 {
			continue
		}
		var n int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.column).Scan(&n); err != nil {
			return fmt.Errorf("inspect %s.%s: %w", c.table, c.column, err)
		}
		if n > 0 {
			continue
		}
		if _, err := conn.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c.table, c.column, c.decl)); err != nil {
			return fmt.Errorf("add %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}
