package github

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// DBTX is the storage handle this adapter needs — the shape *sql.DB and *sql.Tx both satisfy.
// The SQL stays local to this package (the delivery tables are this adapter's own rows) and the
// handle is passed at wiring time.
type DBTX interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error)
}

// Store is the delivery storage side on SQLite: commits and pull_requests rows, their session
// matches, and the delivery_week rollup. It implements the interfaces internal/app/delivery
// declares for its use cases (git sync, week rebuild, delivery view).
type Store struct {
	db DBTX
}

// NewStore wires the delivery tables around a storage handle.
func NewStore(db DBTX) *Store { return &Store{db: db} }

// SaveCommits appends commits that are not stored yet. A sync re-reads its window (crashes and
// retries are normal), so (repo, sha) is the identity and a repeat writes nothing. Lines are
// written NULL when unobserved: "not observed" is not zero.
func (s *Store) SaveCommits(ctx context.Context, commits []domain.Commit) error {
	if len(commits) == 0 {
		return nil
	}
	const stmt = `
INSERT OR IGNORE INTO commits (sha, repo, pseudonym, authored_at, lines_added, lines_removed, session_id, claude_assisted, source)
SELECT ?, ?, ?, ?, NULL, NULL, ?, ?, ?
WHERE NOT EXISTS (SELECT 1 FROM commits WHERE repo = ? AND sha = ?)`
	for _, c := range commits {
		var session any
		if c.SessionID != "" {
			session = c.SessionID
		}
		if _, err := s.db.ExecContext(ctx, stmt,
			c.SHA, c.Repo, nullable(c.Pseudonym), c.AuthoredAt, session, boolInt(c.ClaudeAssisted), c.Source,
			c.Repo, c.SHA); err != nil {
			return fmt.Errorf("save commit %s: %w", short(c.SHA), err)
		}
	}
	return nil
}

// SavePullRequests upserts PR rows by (repo, number): a PR seen again may have merged, closed or
// picked up a revert mark since, so the observed facts are replaced with the newest fetch.
func (s *Store) SavePullRequests(ctx context.Context, prs []domain.PullRequest) error {
	if len(prs) == 0 {
		return nil
	}
	const upd = `
UPDATE pull_requests SET
  pseudonym = CASE WHEN ? <> '' THEN ? ELSE pseudonym END,
  opened_at = CASE WHEN ? > 0 THEN ? ELSE opened_at END,
  merged_at = CASE WHEN ? > 0 THEN ? ELSE merged_at END,
  closed_at = CASE WHEN ? > 0 THEN ? ELSE closed_at END,
  state = ?, reverted = ?, claude_assisted = ?
WHERE repo = ? AND number = ?`
	const ins = `
INSERT OR IGNORE INTO pull_requests (number, repo, pseudonym, opened_at, merged_at, closed_at, state, reverted, claude_assisted, source)
SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
WHERE NOT EXISTS (SELECT 1 FROM pull_requests WHERE repo = ? AND number = ?)`
	for _, p := range prs {
		res, err := s.db.ExecContext(ctx, upd,
			nullable(p.Pseudonym), nullable(p.Pseudonym),
			p.OpenedAt, p.OpenedAt,
			p.MergedAt, p.MergedAt,
			p.ClosedAt, p.ClosedAt,
			p.State, boolInt(p.Reverted), boolInt(p.ClaudeAssisted),
			p.Repo, p.Number)
		if err != nil {
			return fmt.Errorf("update PR %s#%d: %w", short(p.Repo), p.Number, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			continue
		}
		var pseud any
		if p.Pseudonym != "" {
			pseud = p.Pseudonym
		}
		if _, err := s.db.ExecContext(ctx, ins,
			p.Number, p.Repo, pseud, orNull(p.OpenedAt), orNull(p.MergedAt), orNull(p.ClosedAt),
			p.State, boolInt(p.Reverted), boolInt(p.ClaudeAssisted), p.Source,
			p.Repo, p.Number); err != nil {
			return fmt.Errorf("insert PR %s#%d: %w", short(p.Repo), p.Number, err)
		}
	}
	return nil
}

// MatchSession returns the session a commit most plausibly belongs to: same pseudonym, the
// commit time inside the session's window (a running session counts as four hours). "Matched by
// repo + time when possible" (ENTITIES.md) is this — an approximate join, and "" when nothing
// matches, never a guess.
func (s *Store) MatchSession(ctx context.Context, pseudonym string, at int64) (string, error) {
	if pseudonym == "" {
		return "", nil
	}
	var id string
	err := s.db.QueryRowContext(ctx, `
SELECT session_id FROM sessions
WHERE pseudonym = ?
  AND started_at <= ?
  AND started_at >= ? - 86400
  AND (ended_at IS NULL AND started_at >= ? - 14400 OR ended_at IS NOT NULL AND ended_at >= ?)
ORDER BY ABS(started_at - ?)
LIMIT 1`, pseudonym, at, at, at, at, at).Scan(&id)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("match session: %w", err)
	}
	return id, nil
}

func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// PutStatus writes one sync health key (git.last_sync_at and friends) without an audit row — the
// machine counters pattern (settings_audit is for tunables, not for counters).
func (s *Store) PutStatus(ctx context.Context, key, value string) error {
	if !strings.HasPrefix(key, "git.") {
		return fmt.Errorf("git status key must start with git.: %q", key)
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

func orNull(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

var _ delivery.GitRowStore = (*Store)(nil)
var _ delivery.DeliveryStore = (*Store)(nil)
