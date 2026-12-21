// The ingest write side on real SQLite: batch inserts and upserts over the raw tables
// (schema.sql, transcribed from ENTITIES.md). The adapter owns upsert semantics per the port:
// a session seen again is merged, and a tool call seen from both the decision and the result side
// becomes one row. Outside InTx every method is one transaction; inside InTx the whole request
// shares one, so a batch is all-or-nothing at the SQLite level — which is what the tripwire's
// phase split promises before any of them run.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// execer is the shared shape of *sql.DB and *sql.Tx: every write below runs on either, so the
// same code serves the one-transaction-per-method path and the InTx path.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// SaveSession merges one session upsert. Merging rules, chosen so that whichever surface saw the
// session best wins: the pseudonym is written once and never lost, the earliest observed start
// wins (a metric's interval timestamp self-corrects against a real event time), the end time
// moves forward only, a service label is sticky, and the counters add up because metric
// datapoints arrive as deltas.
func (s *Store) SaveSession(ctx context.Context, sess domain.Session) error {
	return saveSession(ctx, s.db, sess)
}

// SaveMetricPoint records one OTLP counter datapoint once and applies it to the session counters.
// A retry of the same exporter batch has the same (session_id, metric, timestamp), so the INSERT
// OR IGNORE returns zero rows and the counters stay unchanged.
func (s *Store) SaveMetricPoint(ctx context.Context, p domain.MetricPoint) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		return saveMetricPoint(ctx, tx, p)
	})
}

func saveMetricPoint(ctx context.Context, e execer, p domain.MetricPoint) error {
	if p.SessionID == "" || p.Name == "" || p.TS <= 0 {
		return nil
	}
	res, err := e.ExecContext(ctx, `
INSERT OR IGNORE INTO session_metrics (session_id, name, ts, value, delta)
VALUES (?, ?, ?, ?, ?)`, p.SessionID, p.Name, p.TS, p.Value, boolInt(p.Delta))
	if err != nil {
		return fmt.Errorf("save metric point: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	switch p.Name {
	case "claude_code.commit.count":
		return applySessionCounter(ctx, e, "commits_count", p.SessionID, p.Value, p.Delta)
	case "claude_code.pull_request.count":
		return applySessionCounter(ctx, e, "prs_count", p.SessionID, p.Value, p.Delta)
	}
	return nil
}

// applySessionCounter updates one of the two metric counters. Delta adds; cumulative takes the
// larger value so a retry or a restarted exporter cannot lower the observed total.
func applySessionCounter(ctx context.Context, e execer, column, sessionID string, value int64, delta bool) error {
	var query string
	if delta {
		query = `UPDATE sessions SET ` + column + ` = ` + column + ` + ? WHERE session_id = ?`
	} else {
		query = `UPDATE sessions SET ` + column + ` = MAX(` + column + `, ?) WHERE session_id = ?`
	}
	if _, err := e.ExecContext(ctx, query, value, sessionID); err != nil {
		return fmt.Errorf("apply metric counter: %w", err)
	}
	return nil
}

func saveSession(ctx context.Context, e execer, sess domain.Session) error {
	var ended any
	if sess.EndedAt != 0 {
		ended = sess.EndedAt
	}
	actor := sess.ActorKind
	if actor != "service" {
		actor = "person"
	}
	source := sess.Source
	if source != "otel" && source != "hook" {
		source = "hook"
	}
	_, err := e.ExecContext(ctx, `
INSERT INTO sessions (session_id, pseudonym, team, started_at, ended_at, app_version, actor_kind, workflow, source, commits_count, prs_count)
VALUES (?, ?, NULL, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (session_id) DO UPDATE SET
  pseudonym     = CASE WHEN excluded.pseudonym <> '' THEN excluded.pseudonym ELSE sessions.pseudonym END,
  started_at    = CASE WHEN excluded.started_at = 0 THEN sessions.started_at
                       WHEN sessions.started_at = 0 THEN excluded.started_at
                       WHEN excluded.started_at < sessions.started_at THEN excluded.started_at
                       ELSE sessions.started_at END,
  ended_at      = CASE WHEN excluded.ended_at IS NULL THEN sessions.ended_at
                       WHEN sessions.ended_at IS NULL OR excluded.ended_at > sessions.ended_at THEN excluded.ended_at
                       ELSE sessions.ended_at END,
  app_version   = CASE WHEN excluded.app_version <> '' THEN excluded.app_version ELSE sessions.app_version END,
  actor_kind    = CASE WHEN excluded.actor_kind = 'service' THEN 'service' ELSE sessions.actor_kind END,
  workflow      = CASE WHEN excluded.workflow <> '' THEN excluded.workflow ELSE sessions.workflow END,
  source        = CASE WHEN excluded.source = 'otel' THEN 'otel' ELSE sessions.source END,
  commits_count = sessions.commits_count + excluded.commits_count,
  prs_count     = sessions.prs_count + excluded.prs_count`,
		sess.ID, sess.Pseudonym, sess.StartedAt, ended, sess.AppVersion, actor, sess.Workflow, source,
		sess.CommitsCount, sess.PRsCount)
	if err != nil {
		return fmt.Errorf("upsert session %s: %w", sess.ID, err)
	}
	// The roster's "last seen" is the latest session fact, not the last re-enrollment. A session
	// with no pseudonym yet (hook before OTLP) cannot touch an enrollment; the later OTLP batch
	// supplies the pseudonym and touches it then.
	if sess.Pseudonym != "" {
		seen := sess.StartedAt
		if sess.EndedAt > seen {
			seen = sess.EndedAt
		}
		if seen > 0 {
			if _, err := e.ExecContext(ctx, `
UPDATE enrollments
SET last_seen_at = CASE WHEN COALESCE(last_seen_at, 0) < ? THEN ? ELSE last_seen_at END
WHERE pseudonym = ?`, seen, seen, sess.Pseudonym); err != nil {
				return fmt.Errorf("touch enrollment %s: %w", sess.ID, err)
			}
		}
	}
	return nil
}

// SaveTurns inserts one row per model call. Turns are append-only: a model call is an event, not
// a state, so there is nothing to merge.
func (s *Store) SaveTurns(ctx context.Context, turns []domain.Turn) error {
	if len(turns) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		return saveTurns(ctx, tx, turns)
	})
}

func saveTurns(ctx context.Context, e execer, turns []domain.Turn) error {
	rows := make([][]any, len(turns))
	for i, t := range turns {
		rows[i] = []any{t.SessionID, t.TS, t.PromptID, t.Model,
			t.InputTokens, t.OutputTokens, t.CacheReadTokens, t.CacheWriteTokens,
			t.CostUSD, boolInt(t.CostEstimated), boolInt(t.Unpriced), durationOrNULL(t.DurationMS)}
	}
	return insertRows(ctx, e, `
INSERT OR IGNORE INTO turns (session_id, ts, prompt_id, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated, unpriced, duration_ms)
VALUES `, rows)
}

// SaveToolCalls merges one row per tool_use_id. A call is seen twice — once on the decision side,
// once on the result side — and the merge is monotone: a fact once observed is never lost (the
// earliest timestamp wins, success and denial stick, a duration or wait is kept once known).
func (s *Store) SaveToolCalls(ctx context.Context, calls []domain.ToolCall) error {
	if len(calls) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		return saveToolCalls(ctx, tx, calls)
	})
}

func saveToolCalls(ctx context.Context, e execer, calls []domain.ToolCall) error {
	merge, err := e.PrepareContext(ctx, `
UPDATE tool_calls SET
  ts                 = CASE WHEN ? < ts THEN ? ELSE ts END,
  tool_name          = CASE WHEN ? <> '' THEN ? ELSE tool_name END,
  succeeded          = MAX(succeeded, ?),
  duration_ms        = CASE WHEN ? > 0 THEN ? ELSE duration_ms END,
  is_edit            = MAX(is_edit, ?),
  denied             = MAX(denied, ?),
  permission_wait_ms = CASE WHEN ? > 0 THEN ? ELSE permission_wait_ms END
WHERE session_id = ? AND tool_use_id = ? AND tool_use_id <> ''`)
	if err != nil {
		return err
	}
	defer merge.Close()
	insert, err := e.PrepareContext(ctx, `
INSERT OR IGNORE INTO tool_calls (session_id, ts, tool_use_id, tool_name, succeeded, duration_ms, is_edit, denied, permission_wait_ms)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer insert.Close()
	for _, c := range calls {
		res, err := merge.ExecContext(ctx,
			c.TS, c.TS,
			c.ToolName, c.ToolName,
			boolInt(c.Succeeded),
			c.DurationMS, c.DurationMS,
			boolInt(c.IsEdit),
			boolInt(c.Denied),
			c.PermissionWaitMS, c.PermissionWaitMS,
			c.SessionID, c.ToolUseID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := insert.ExecContext(ctx, c.SessionID, c.TS, c.ToolUseID, c.ToolName,
			boolInt(c.Succeeded), durationOrNULL(c.DurationMS), boolInt(c.IsEdit), boolInt(c.Denied),
			durationOrNULL(c.PermissionWaitMS)); err != nil {
			return err
		}
	}
	return nil
}

// SaveArtifactLoads appends artifact uses (counts and names only — never content or paths).
func (s *Store) SaveArtifactLoads(ctx context.Context, loads []domain.ArtifactLoad) error {
	if len(loads) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		return saveArtifactLoads(ctx, tx, loads)
	})
}

func saveArtifactLoads(ctx context.Context, e execer, loads []domain.ArtifactLoad) error {
	rows := make([][]any, len(loads))
	for i, l := range loads {
		rows[i] = []any{l.SessionID, l.TS, l.Kind, l.Name,
			nullableStr(l.FileKind), nullableStr(l.LoadReason), boolInt(l.IsOrg)}
	}
	return insertRows(ctx, e, `
INSERT OR IGNORE INTO artifact_loads (session_id, ts, kind, name, file_kind, load_reason, is_org)
VALUES `, rows)
}

// SaveContextEvents appends compactions and model switches.
func (s *Store) SaveContextEvents(ctx context.Context, events []domain.ContextEvent) error {
	if len(events) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		return saveContextEvents(ctx, tx, events)
	})
}

func saveContextEvents(ctx context.Context, e execer, events []domain.ContextEvent) error {
	rows := make([][]any, len(events))
	for i, e := range events {
		rows[i] = []any{e.SessionID, e.TS, e.Kind,
			intOrNULL(e.TokensBefore), intOrNULL(e.TokensAfter),
			intOrNULL(e.CacheReadTokens), intOrNULL(e.CacheWriteTokens), e.CostUSD}
	}
	return insertRows(ctx, e, `
INSERT OR IGNORE INTO context_events (session_id, ts, kind, tokens_before, tokens_after, cache_read_tokens, cache_write_tokens, cost_usd)
VALUES `, rows)
}

// SaveSignals writes attributed spend, context availability and hook runs. Costs and availability
// are idempotent on their identity; hook runs are append-only (an exporter retry of a hook run
// is rare and the panel reads them as a rate).
func (s *Store) SaveSignals(ctx context.Context, sig domain.Signals) error {
	if sig.Empty() {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error { return saveSignals(ctx, tx, sig) })
}

func saveSignals(ctx context.Context, e execer, sig domain.Signals) error {
	if len(sig.Costs) > 0 {
		rows := make([][]any, len(sig.Costs))
		for i, c := range sig.Costs {
			rows[i] = []any{c.SessionID, c.TS, c.PromptID, c.Model, c.Kind, c.Name, c.CostUSD, boolInt(c.Estimated)}
		}
		if err := insertRows(ctx, e, `
INSERT OR IGNORE INTO artifact_costs (session_id, ts, prompt_id, model, kind, name, cost_usd, estimated)
VALUES `, rows); err != nil {
			return err
		}
	}
	if len(sig.Available) > 0 {
		rows := make([][]any, len(sig.Available))
		for i, a := range sig.Available {
			rows[i] = []any{a.SessionID, a.TS, a.Kind, a.Name}
		}
		if err := insertRows(ctx, e, `
INSERT OR IGNORE INTO artifact_available (session_id, ts, kind, name)
VALUES `, rows); err != nil {
			return err
		}
	}
	if len(sig.Events) > 0 {
		rows := make([][]any, len(sig.Events))
		for i, ev := range sig.Events {
			rows[i] = []any{ev.SessionID, ev.TS, ev.Kind, ev.Label, ev.Value}
		}
		if err := insertRows(ctx, e, `
INSERT OR IGNORE INTO session_events (session_id, ts, kind, label, value)
VALUES `, rows); err != nil {
			return err
		}
	}
	if len(sig.Hooks) > 0 {
		rows := make([][]any, len(sig.Hooks))
		for i, h := range sig.Hooks {
			rows[i] = []any{h.SessionID, h.TS, h.Event, h.Source, h.DurationMS, boolInt(h.TimedOut), h.ContextChars}
		}
		if err := insertRows(ctx, e, `
INSERT INTO hook_runs (session_id, ts, event, source, duration_ms, timed_out, context_chars)
VALUES `, rows); err != nil {
			return err
		}
	}
	return nil
}

// SavePolicyEvents appends permission asks and decisions.
func (s *Store) SavePolicyEvents(ctx context.Context, events []domain.PolicyEvent) error {
	if len(events) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		return savePolicyEvents(ctx, tx, events)
	})
}

func savePolicyEvents(ctx context.Context, e execer, events []domain.PolicyEvent) error {
	rows := make([][]any, len(events))
	for i, e := range events {
		rows[i] = []any{e.SessionID, e.TS, nullableStr(e.ToolName),
			e.Decision, nullableStr(e.Source), durationOrNULL(e.WaitMS)}
	}
	return insertRows(ctx, e, `
INSERT OR IGNORE INTO policy_events (session_id, ts, tool_name, decision, source, wait_ms)
VALUES `, rows)
}

// insertRows issues the batch as chunked multi-row INSERTs inside one open transaction: one
// statement per insertChunkRows rows instead of one per row. The append-only tables pay a driver
// round trip per statement, and a million-event import is tens of thousands of those
// (import_test.go measures this path). The chunk keeps a statement far under SQLite's variable
// limit whatever the column count.
func insertRows(ctx context.Context, e execer, prefix string, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	cols := len(rows[0])
	placeholders := strings.Repeat("?,", cols-1) + "?"
	args := make([]any, 0, insertChunkRows*cols)
	for start := 0; start < len(rows); start += insertChunkRows {
		end := min(start+insertChunkRows, len(rows))
		args = args[:0]
		var b strings.Builder
		b.WriteString(prefix)
		for i := start; i < end; i++ {
			if i > start {
				b.WriteByte(',')
			}
			b.WriteByte('(')
			b.WriteString(placeholders)
			b.WriteByte(')')
			args = append(args, rows[i]...)
		}
		if _, err := e.ExecContext(ctx, b.String(), args...); err != nil {
			return err
		}
	}
	return nil
}

// insertChunkRows is the row count of one multi-row INSERT statement.
const insertChunkRows = 256

// NoteBatch records the ingest health line the Overview page shows (last hook, last OTLP batch,
// errors). These are machine counters in settings, written without an audit row — settings_audit
// records tunable changes made through SettingsStore.Set, and a per-batch audit line would bury
// them (the /healthz probe writes settings the same way).
func (s *Store) NoteBatch(ctx context.Context, surface string, at int64, events int, rejected bool) error {
	return noteBatch(ctx, s.db, surface, at, events, rejected)
}

func noteBatch(ctx context.Context, e execer, surface string, at int64, events int, rejected bool) error {
	if surface != "hook" && surface != "logs" && surface != "metrics" {
		return fmt.Errorf("unknown ingest surface %q", surface)
	}
	if err := setCounter(ctx, e, "ingest.last_"+surface+"_at", at, at, false); err != nil {
		return err
	}
	if surface == "logs" || surface == "metrics" {
		if err := setCounter(ctx, e, "ingest.last_otlp_at", at, at, false); err != nil {
			return err
		}
	}
	if rejected {
		if err := setCounter(ctx, e, "ingest.last_reject_at", at, at, false); err != nil {
			return err
		}
		return setCounter(ctx, e, "ingest.rejected_batches", 1, at, true)
	}
	return setCounter(ctx, e, "ingest."+surface+"_events", int64(events), at, true)
}

// setCounter writes one settings key: as a value, or as a running total when add is set. at is
// the batch's receive time and lands in updated_at.
func setCounter(ctx context.Context, e execer, key string, n, at int64, add bool) error {
	if add {
		_, err := e.ExecContext(ctx, `
INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT (key) DO UPDATE SET
  value      = CAST(CAST(settings.value AS INTEGER) + excluded.value AS TEXT),
  updated_at = excluded.updated_at`,
			key, strconv.FormatInt(n, 10), at)
		return err
	}
	_, err := e.ExecContext(ctx, `
INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, strconv.FormatInt(n, 10), at)
	return err
}

// tx runs fn in one transaction.
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// nullableStr maps the empty string onto NULL: an absent fact is stored absent, never as a
// zero-length name.
func nullableStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// intOrNULL maps 0 onto NULL for the columns where 0 means "not observed" (ENTITIES.md token
// counts).
func intOrNULL(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func durationOrNULL(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

// InTx runs one request's whole write against one open transaction (port.SessionWriter): the
// batch commits together or not at all. The methods on Store keep their own transactions for
// callers outside an InTx.
func (s *Store) InTx(ctx context.Context, fn func(port.SessionWriter) error) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		return fn(&txStore{tx: tx})
	})
}

// txStore is a SessionWriter bound to one open transaction.
type txStore struct{ tx *sql.Tx }

func (t *txStore) InTx(_ context.Context, fn func(port.SessionWriter) error) error {
	return fn(t) // already in one
}

func (t *txStore) SaveSession(ctx context.Context, sess domain.Session) error {
	return saveSession(ctx, t.tx, sess)
}

func (t *txStore) SaveMetricPoint(ctx context.Context, p domain.MetricPoint) error {
	return saveMetricPoint(ctx, t.tx, p)
}

func (t *txStore) SaveTurns(ctx context.Context, turns []domain.Turn) error {
	if len(turns) == 0 {
		return nil
	}
	return saveTurns(ctx, t.tx, turns)
}

func (t *txStore) SaveToolCalls(ctx context.Context, calls []domain.ToolCall) error {
	if len(calls) == 0 {
		return nil
	}
	return saveToolCalls(ctx, t.tx, calls)
}

func (t *txStore) SaveArtifactLoads(ctx context.Context, loads []domain.ArtifactLoad) error {
	if len(loads) == 0 {
		return nil
	}
	return saveArtifactLoads(ctx, t.tx, loads)
}

func (t *txStore) SaveContextEvents(ctx context.Context, events []domain.ContextEvent) error {
	if len(events) == 0 {
		return nil
	}
	return saveContextEvents(ctx, t.tx, events)
}

func (t *txStore) SavePolicyEvents(ctx context.Context, events []domain.PolicyEvent) error {
	if len(events) == 0 {
		return nil
	}
	return savePolicyEvents(ctx, t.tx, events)
}

func (t *txStore) SaveSignals(ctx context.Context, sig domain.Signals) error {
	if sig.Empty() {
		return nil
	}
	return saveSignals(ctx, t.tx, sig)
}

func (t *txStore) NoteBatch(ctx context.Context, surface string, at int64, events int, rejected bool) error {
	return noteBatch(ctx, t.tx, surface, at, events, rejected)
}
