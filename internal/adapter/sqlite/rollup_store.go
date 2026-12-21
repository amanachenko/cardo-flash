// The weekly rollup rebuild, retention trim and VACUUM on real SQLite (rollup.Store). The
// rebuild is delete + insert the touched weeks in one transaction and one pass over raw per
// rollup table — idempotent by construction, so a missed or repeated pass changes nothing, and
// one pass over raw no matter how many weeks a batch touched. Everything a screen reads is
// derived here from raw and kept forever; retention removes raw rows only.
//
// The pass is shaped around a few temporary tables. wk_sessions is the span's person sessions
// with their week labels — a real table with a real primary key, so every join below is an index
// probe instead of an automatic index build per statement. sess_stats is one row per session: its
// sums, its retry loops, its starting context. ap_sess is the shared artifact/session grain both
// artifact rollups aggregate from. The rollups join those at their own grain and no statement
// touches a fact table twice. Every GROUP BY that can be is a prefix of a WITHOUT ROWID primary
// key scan order, so SQLite skips its temp sorter (the whole-span sort the single-UNION form
// needed was the rebuild's most expensive step; measured in BENCH.md).
//
// Retry loops are computed in Go, not SQL: a loop is a run over the call ORDER, and the window-
// function form re-sorts every call twice per rebuild (measured at 2.7 s for 400k calls on a
// 10-core arm64 laptop, the single most expensive step of the pass). One ordered index scan and a state
// machine in Go does the same in well under a second; the acceptance test pins the semantics.
//
// Grain decisions the schema leaves open, fixed here:
//
//   - A session is counted in the week it started (started_at), for every rollup table. A session
//     crossing Monday midnight lands whole in one week — deterministic and rebuildable.
//   - artifact_person_week's turns/tool_calls/failed_calls/cost_usd/loops/compactions/
//     context_start_tokens are the person's totals in the sessions that used the artifact (attribution, not accounting: a session using two artifacts
//     is attributed to both). uses counts loads; sessions counts distinct sessions.
//   - is_builtin is 1 when any load of that name that week was file_kind='builtin' (floor.go: "a
//     name any load marked as builtin is Claude Code's own"); is_org is MAX(loads.is_org).
//   - teams is the count of distinct non-empty enrollments.team labels among the artifact's
//     people that week — every label counts, including one too small to be named (Cardo's view 018).
//   - loops are runs of >= 3 consecutive failed calls of one tool in a session, with no other
//     call in between (Cardo's view 018 gold_tool_loops_weekly; SPEC: Retry loops).
//   - context_start_tokens is the sum over the person's sessions of the tokens their first turn
//     saw (input + cache read + cache write) — the context every request of the session pays
//     again (Cardo's view 018 gold_setup_context_weekly). Sessions with no turns contribute 0.
//   - permission_wait_ms is the sum over the person's sessions of MAX(call-side wait, policy-side
//     wait): the two sides can describe the same wait and it must not be counted twice.
//   - A team label is read from enrollments at rebuild time ("teams are a label on enrollments").
//     Frozen weeks are never rebuilt, so their labels freeze with their rollups.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Compile-time proof: the adapter is the storage side the rollup builder drives.
var (
	_ rollup.Store   = (*Store)(nil)
	_ rollup.Fetcher = (*Store)(nil)
)

// weekRange is one week's label and its [start, end) in unix seconds.
type weekRange struct {
	week       string
	start, end int64
}

// rebuildStmt is one rebuild statement and the parameters its skeleton needs.
type rebuildStmt struct {
	name string
	sql  string
	// weekValues: the statement's weeks(week, lo, hi) VALUES rows and the span bounds come
	// first (per week: label, lo, hi; then the span's lo and hi).
	weekValues bool
	// labels is how many IN lists of week labels the statement carries after that.
	labels int
}

// RebuildWeeks rebuilds the core rollups for the given weeks in one transaction: the weeks' rows
// are deleted and re-inserted from raw in one pass, then artifact_first_seen is recomputed from
// the rollups that are kept forever (so first use survives retention and is re-derived, never
// stored twice).
func (s *Store) RebuildWeeks(ctx context.Context, weeks []domain.Week) error {
	if len(weeks) == 0 {
		return nil
	}
	ranges, err := weekRanges(weeks)
	if err != nil {
		return err
	}
	labels := make([]any, len(ranges))
	for i, r := range ranges {
		labels[i] = r.week
	}
	if err := s.tx(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{
			"person_week", "artifact_person_week", "artifact_week", "team_week", "area_week", "version_week", "mcp_set_week", "loop_week",
			"repo_person_week",
		} {
			if _, err := tx.ExecContext(ctx,
				`DELETE FROM `+table+` WHERE week IN (`+placeholders(len(labels))+`)`,
				labels...); err != nil {
				return fmt.Errorf("rebuild %v: %w", weeks, err)
			}
		}
		for _, ddl := range []string{wkSessionsDDL, sessStatsDDL, sessSumsDDL, sessLoopsDDL, apSessDDL} {
			if _, err := tx.ExecContext(ctx, ddl); err != nil {
				return fmt.Errorf("rebuild temp tables: %w", err)
			}
		}
		// The weeks' person sessions: the one place the raw side is bounded.
		wk := rebuildStmt{"wk_sessions", wkSessionsFill, true, 0}
		if _, err := tx.ExecContext(ctx, renderSQL(wk, ranges), insArgs(wk, ranges, labels)...); err != nil {
			return fmt.Errorf("rebuild wk_sessions for %v: %w", weeks, err)
		}
		// Retry loops from the call order (see the package comment: one ordered scan, no windows).
		if err := fillSessLoops(ctx, tx); err != nil {
			return fmt.Errorf("rebuild sess_loops for %v: %w", weeks, err)
		}
		// Per-session sums: one sorter-free pass per fact table, then the assembly.
		if err := fillSessStats(ctx, tx); err != nil {
			return fmt.Errorf("rebuild sess_stats for %v: %w", weeks, err)
		}
		for _, ins := range []rebuildStmt{
			{"sess_start_context", updateSessStart, false, 0},
			{"person_week", insertPersonWeek, false, 0},
			{"ap_sess", apSessFill, false, 0},
			{"artifact_person_week", insertArtifactPersonWeek, false, 0},
			{"artifact_week", insertArtifactWeek, false, 2},
			{"team_week", insertTeamWeek, false, 1},
			{"area_week", insertAreaWeek, false, 1},
			{"version_week", insertVersionWeek, false, 1},
			{"loop_week", insertLoopWeek, false, 0},
			{"repo_person_week", insertRepoPersonWeek, false, 0},
		} {
			if _, err := tx.ExecContext(ctx, renderSQL(ins, ranges), insArgs(ins, ranges, labels)...); err != nil {
				return fmt.Errorf("rebuild %s for %v: %w", ins.name, weeks, err)
			}
		}
		if err := fillMCPSetWeek(ctx, tx); err != nil {
			return fmt.Errorf("rebuild mcp_set_week for %v: %w", weeks, err)
		}
		return recomputeFirstSeen(ctx, tx)
	}); err != nil {
		return err
	}
	// The Overview's "data as of" line reads this machine counter (no audit row — it is a
	// machine stamp, not a tunable): a successful rebuild records when the rollups last changed.
	now := time.Now().Unix()
	return setCounter(ctx, s.db, "rollup.last_built_at", now, now, false)
}

// weekRanges validates and deduplicates the weeks into disjoint [start, end) ranges in label
// order (labels sort chronologically as strings — week.go).
func weekRanges(weeks []domain.Week) ([]weekRange, error) {
	seen := map[string]bool{}
	out := make([]weekRange, 0, len(weeks))
	for _, w := range weeks {
		if seen[string(w)] {
			continue
		}
		seen[string(w)] = true
		start, end, err := rollup.WeekRange(w)
		if err != nil {
			return nil, err
		}
		out = append(out, weekRange{week: string(w), start: start, end: end})
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].week < out[j-1].week; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// placeholders renders n positional placeholders: "?, ?, ?".
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// renderSQL fills a rebuild statement's skeleton: the week VALUES rows and the IN lists.
func renderSQL(ins rebuildStmt, ranges []weekRange) string {
	sql := ins.sql
	if ins.weekValues {
		values := make([]string, len(ranges))
		for i := range ranges {
			values[i] = "(?, ?, ?)"
		}
		sql = strings.Replace(sql, "VALUES %s", "VALUES "+strings.Join(values, ", "), 1)
	}
	for i := 1; i <= ins.labels; i++ {
		sql = strings.ReplaceAll(sql, fmt.Sprintf("%%[%d]s", i), placeholders(len(ranges)))
	}
	return sql
}

// insArgs assembles one rebuild statement's parameters in textual order.
func insArgs(ins rebuildStmt, ranges []weekRange, labels []any) []any {
	args := make([]any, 0, len(ranges)*3+2+ins.labels*len(labels))
	if ins.weekValues {
		for _, r := range ranges {
			args = append(args, r.week, r.start, r.end)
		}
		args = append(args, ranges[0].start, ranges[len(ranges)-1].end)
	}
	for i := 0; i < ins.labels; i++ {
		args = append(args, labels...)
	}
	return args
}

// ---- temporary tables -------------------------------------------------------------------

// wkSessionsDDL/Fill: the span's person sessions with their week label. A session joins exactly
// one weeks VALUES row (the weeks are disjoint), so the label comes from the same range seek that
// bounds the scan. Parameters: label, lo, hi per week, then the span's lo and hi.
const wkSessionsDDL = `CREATE TEMP TABLE IF NOT EXISTS wk_sessions (
  session_id TEXT PRIMARY KEY, pseudonym TEXT, week TEXT, started_at INTEGER,
  commits_count INTEGER, prs_count INTEGER
);
DELETE FROM wk_sessions`

const wkSessionsFill = `WITH weeks(week, lo, hi) AS (VALUES %s)
INSERT INTO wk_sessions (session_id, pseudonym, week, started_at, commits_count, prs_count)
SELECT s.session_id, s.pseudonym, v.week, s.started_at, s.commits_count, s.prs_count
FROM sessions s INDEXED BY idx_sessions_started
JOIN weeks v ON s.started_at >= v.lo AND s.started_at < v.hi
WHERE s.actor_kind = 'person' AND s.pseudonym <> '' AND s.started_at >= ? AND s.started_at < ?`

// sessStatsDDL: one row per session in the span, assembled by fillSessStats from the per-table
// sums tables. Every person session gets its row (a load-only session is all zeros), so the
// artifact rollups never drop a session for having no turns.
const sessStatsDDL = `CREATE TEMP TABLE IF NOT EXISTS sess_stats (
  session_id TEXT PRIMARY KEY, turns INTEGER, input_tokens INTEGER, output_tokens INTEGER,
  cache_read_tokens INTEGER, cache_write_tokens INTEGER, cost_usd REAL, cost_estimated_usd REAL,
  calls INTEGER, failed INTEGER, loops INTEGER, compactions INTEGER,
  wait_call INTEGER, wait_policy INTEGER, start_context INTEGER
);
DELETE FROM sess_stats`

// sessSumsDDL: the per-fact-table sums fillSessStats keeps before assembling sess_stats. Each
// table is aggregated on its own session-ordered index, so every GROUP BY session_id is an
// index-order stream with no sorter — one UNION over all fact tables needs a temp b-tree for the
// whole span instead (measured; the sort was the rebuild's most expensive step).
const sessSumsDDL = `CREATE TEMP TABLE IF NOT EXISTS turn_sums (
  session_id TEXT PRIMARY KEY, turns INTEGER, input_tokens INTEGER, output_tokens INTEGER,
  cache_read_tokens INTEGER, cache_write_tokens INTEGER, cost_usd REAL, cost_estimated_usd REAL
);
DELETE FROM turn_sums;
CREATE TEMP TABLE IF NOT EXISTS call_sums (
  session_id TEXT PRIMARY KEY, calls INTEGER, failed INTEGER, wait_call INTEGER
);
DELETE FROM call_sums;
CREATE TEMP TABLE IF NOT EXISTS ctx_sums (
  session_id TEXT PRIMARY KEY, compactions INTEGER
);
DELETE FROM ctx_sums;
CREATE TEMP TABLE IF NOT EXISTS pol_sums (
  session_id TEXT PRIMARY KEY, wait_policy INTEGER
);
DELETE FROM pol_sums`

// apSessDDL: one row per (week, artifact, kind, person, session) — the grain both artifact
// rollups aggregate from, carrying the load flags and the session's workload sums. The primary
// key is the artifact_person_week key extended with session_id, so every GROUP BY below is a
// prefix of the PK scan order and SQLite skips its sorter (proven in the rebuild benchmarks).
const apSessDDL = `CREATE TEMP TABLE IF NOT EXISTS ap_sess (
  week TEXT, artifact TEXT, kind TEXT, pseudonym TEXT, session_id TEXT,
  uses INTEGER, is_org INTEGER, is_builtin INTEGER,
  turns INTEGER, calls INTEGER, failed INTEGER, cost_usd REAL,
  loops INTEGER, compactions INTEGER, start_context INTEGER,
  PRIMARY KEY (week, artifact, kind, pseudonym, session_id)
) WITHOUT ROWID;
DELETE FROM ap_sess`

// sessLoopsDDL: retry loops per session, filled from the call order in Go.
const sessLoopsDDL = `CREATE TEMP TABLE IF NOT EXISTS sess_loops (
  session_id TEXT PRIMARY KEY, loops INTEGER
);
DELETE FROM sess_loops;
CREATE TEMP TABLE IF NOT EXISTS sess_tool_loops (
  session_id TEXT, tool_name TEXT, loops INTEGER, PRIMARY KEY (session_id, tool_name)
);
DELETE FROM sess_tool_loops`

// queryExec is the shared shape of *sql.Tx and *sql.Conn: the loops pass reads and writes on
// whichever one holds the rebuild's connection.
type queryExec interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// fillSessLoops counts retry loops over the call order: runs of >= 3 consecutive failed calls of
// one tool in a session, with no other call in between (Cardo's view 018 gold_tool_loops_weekly). The
// scan is the (session_id, ts, rowid) index order — exactly the order the definition needs, no
// sort. Only sessions with loops are written.
func fillSessLoops(ctx context.Context, tx queryExec) error {
	rows, err := tx.QueryContext(ctx, `
SELECT c.session_id, c.tool_name, c.succeeded
FROM tool_calls c INDEXED BY idx_tool_calls_session_ts
ORDER BY c.session_id, c.ts, c.id`)
	if err != nil {
		return err
	}
	defer rows.Close()

	type loopRow struct {
		session string
		loops   int
	}
	var found []loopRow
	// byTool is the same loops by the tool that failed, one entry per session and tool.
	type toolLoop struct {
		session, tool string
	}
	byTool := map[toolLoop]int{}
	session := ""
	prevTool := ""
	prevFailed := false
	runFails := 0
	closeRun := func() {
		if runFails >= 3 {
			byTool[toolLoop{session, prevTool}]++
			if len(found) > 0 && found[len(found)-1].session == session {
				found[len(found)-1].loops++
			} else {
				found = append(found, loopRow{session: session, loops: 1})
			}
		}
	}
	for rows.Next() {
		var sid, tool string
		var succeeded int64
		if err := rows.Scan(&sid, &tool, &succeeded); err != nil {
			return err
		}
		if sid != session {
			if session != "" {
				closeRun()
			}
			session, prevTool, prevFailed, runFails = sid, "", false, 0
		}
		failed := succeeded == 0
		continues := failed && prevFailed && tool == prevTool
		if !continues {
			closeRun()
			runFails = 0
			if failed {
				runFails = 1
			}
		} else {
			runFails++
		}
		prevTool, prevFailed = tool, failed
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if session != "" {
		closeRun()
	}

	const chunk = 500
	for start := 0; start < len(found); start += chunk {
		end := min(start+chunk, len(found))
		var b strings.Builder
		b.WriteString(`INSERT OR REPLACE INTO sess_loops (session_id, loops) VALUES `)
		args := make([]any, 0, (end-start)*2)
		for i := start; i < end; i++ {
			if i > start {
				b.WriteByte(',')
			}
			b.WriteString("(?, ?)")
			args = append(args, found[i].session, found[i].loops)
		}
		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			return err
		}
	}
	for k, n := range byTool {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sess_tool_loops (session_id, tool_name, loops) VALUES (?, ?, ?)`,
			k.session, k.tool, n); err != nil {
			return err
		}
	}
	return nil
}

// ---- rebuild statements -----------------------------------------------------------------

// fillSessStats assembles one sess_stats row per span session from the per-table sums. Each
// fact table is aggregated on its own session-ordered index (GROUP BY session_id with no
// sorter), then one assembly INSERT walks wk_sessions and probes the sums tables by primary key.
// The single-UNION form this replaces had to sort the whole span's fact rows in one temp b-tree
// — the rebuild's most expensive step (measured in BENCH.md).
//
// Every session in the span gets its row here — a session that only loaded an artifact (no
// turns, no calls) is all zeros instead of missing, so the artifact rollups count its loads.
func fillSessStats(ctx context.Context, tx queryExec) error {
	stmts := []string{
		`INSERT INTO turn_sums (session_id, turns, input_tokens, output_tokens,
  cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated_usd)
SELECT t.session_id, COUNT(*), SUM(t.input_tokens), SUM(t.output_tokens),
  SUM(t.cache_read_tokens), SUM(t.cache_write_tokens), SUM(t.cost_usd),
  SUM(CASE WHEN t.cost_estimated = 1 THEN t.cost_usd ELSE 0 END)
FROM turns t INDEXED BY idx_turns_session
JOIN wk_sessions w ON w.session_id = t.session_id
GROUP BY t.session_id`,
		`INSERT INTO call_sums (session_id, calls, failed, wait_call)
SELECT c.session_id, COUNT(*), SUM(1 - c.succeeded), SUM(COALESCE(c.permission_wait_ms, 0))
FROM tool_calls c INDEXED BY idx_tool_calls_session_ts
JOIN wk_sessions w ON w.session_id = c.session_id
GROUP BY c.session_id`,
		`INSERT INTO ctx_sums (session_id, compactions)
SELECT e.session_id, SUM(CASE WHEN e.kind = 'compaction' THEN 1 ELSE 0 END)
FROM context_events e INDEXED BY idx_context_events_session
JOIN wk_sessions w ON w.session_id = e.session_id
GROUP BY e.session_id`,
		`INSERT INTO pol_sums (session_id, wait_policy)
SELECT p.session_id, SUM(COALESCE(p.wait_ms, 0))
FROM policy_events p INDEXED BY idx_policy_events_session
JOIN wk_sessions w ON w.session_id = p.session_id
GROUP BY p.session_id`,
		`INSERT INTO sess_stats (session_id, turns, input_tokens, output_tokens,
  cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated_usd, calls, failed, loops,
  compactions, wait_call, wait_policy, start_context)
SELECT w.session_id,
  COALESCE(tn.turns, 0), COALESCE(tn.input_tokens, 0), COALESCE(tn.output_tokens, 0),
  COALESCE(tn.cache_read_tokens, 0), COALESCE(tn.cache_write_tokens, 0),
  COALESCE(tn.cost_usd, 0), COALESCE(tn.cost_estimated_usd, 0),
  COALESCE(cn.calls, 0), COALESCE(cn.failed, 0),
  COALESCE(sl.loops, 0), COALESCE(en.compactions, 0),
  COALESCE(cn.wait_call, 0), COALESCE(pn.wait_policy, 0), 0
FROM wk_sessions w
LEFT JOIN turn_sums tn ON tn.session_id = w.session_id
LEFT JOIN call_sums cn ON cn.session_id = w.session_id
LEFT JOIN ctx_sums en ON en.session_id = w.session_id
LEFT JOIN pol_sums pn ON pn.session_id = w.session_id
LEFT JOIN sess_loops sl ON sl.session_id = w.session_id`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

// insertLoopWeek: retry loops by the tool that failed and the repository the session committed
// to. A session's repository comes from commits.session_id; a session with no commit is ”
// ("repository unknown"). A session that committed to several repositories takes the first by
// name. people is distinct people per row, for the floor.
const insertLoopWeek = `
INSERT INTO loop_week (week, tool, repo, loops, sessions, people)
SELECT w.week, l.tool_name, COALESCE(r.repo, ''), SUM(l.loops), COUNT(DISTINCT w.session_id), COUNT(DISTINCT w.pseudonym)
FROM sess_tool_loops l
JOIN wk_sessions w ON w.session_id = l.session_id
LEFT JOIN (SELECT c.session_id, MIN(c.repo) AS repo FROM commits c
           WHERE c.session_id IN (SELECT session_id FROM sess_tool_loops) GROUP BY c.session_id) r
  ON r.session_id = l.session_id
GROUP BY w.week, l.tool_name, COALESCE(r.repo, '')`

// insertRepoPersonWeek: one row per repository, person and week for the sessions that committed
// to the repository (commits.session_id), with their sums from sess_stats. A session that
// committed to two repositories counts in both, as a session counts for every artifact it loaded.
const insertRepoPersonWeek = `
INSERT INTO repo_person_week (week, repo, pseudonym, sessions, turns, tool_calls, failed_calls,
  cost_usd, loops, compactions, context_start_tokens)
SELECT w.week, r.repo, w.pseudonym,
  COUNT(*),
  COALESCE(SUM(st.turns), 0),
  COALESCE(SUM(st.calls), 0),
  COALESCE(SUM(st.failed), 0),
  COALESCE(SUM(st.cost_usd), 0),
  COALESCE(SUM(st.loops), 0),
  COALESCE(SUM(st.compactions), 0),
  COALESCE(SUM(st.start_context), 0)
FROM (SELECT DISTINCT c.session_id, c.repo FROM commits c
      WHERE c.session_id IN (SELECT session_id FROM wk_sessions)) r
JOIN wk_sessions w ON w.session_id = r.session_id
LEFT JOIN sess_stats st ON st.session_id = w.session_id
GROUP BY w.week, r.repo, w.pseudonym`

// updateSessStart fills each session's starting context (the tokens its first turn saw) as a
// follow-up UPDATE: the correlated LIMIT 1 is an index seek per session, and inside the UNION it
// cost ~3 s at 1M rows (measured, BENCH.md); after the fact it is an index seek over the small
// temp table. Sessions with no turns keep 0.
const updateSessStart = `UPDATE sess_stats SET start_context = COALESCE(
  (SELECT t.input_tokens + t.cache_read_tokens + t.cache_write_tokens
   FROM turns t INDEXED BY idx_turns_session
   WHERE t.session_id = sess_stats.session_id
   ORDER BY t.ts, t.id LIMIT 1), 0)`

// insertPersonWeek: one row per person per week (ENTITIES.md person_week). Service runs are out
// at wk_sessions, so a person here is a person.
const insertPersonWeek = `
INSERT INTO person_week (pseudonym, week, sessions, active_days, turns, input_tokens, output_tokens,
  cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated_usd, tool_calls, failed_calls,
  loops, compactions, permission_wait_ms, context_start_tokens, commits, prs)
SELECT
  w.pseudonym, w.week,
  COUNT(*),
  COUNT(DISTINCT date(w.started_at, 'unixepoch')),
  COALESCE(SUM(st.turns), 0),
  COALESCE(SUM(st.input_tokens), 0),
  COALESCE(SUM(st.output_tokens), 0),
  COALESCE(SUM(st.cache_read_tokens), 0),
  COALESCE(SUM(st.cache_write_tokens), 0),
  COALESCE(SUM(st.cost_usd), 0),
  COALESCE(SUM(st.cost_estimated_usd), 0),
  COALESCE(SUM(st.calls), 0),
  COALESCE(SUM(st.failed), 0),
  COALESCE(SUM(st.loops), 0),
  COALESCE(SUM(st.compactions), 0),
  COALESCE(SUM(MAX(COALESCE(st.wait_call, 0), COALESCE(st.wait_policy, 0))), 0),
  COALESCE(SUM(st.start_context), 0),
  SUM(w.commits_count),
  SUM(w.prs_count)
FROM wk_sessions w
LEFT JOIN sess_stats st ON st.session_id = w.session_id
GROUP BY w.week, w.pseudonym`

// apSessFill builds the shared artifact/session grain: one row per (week, artifact, kind, person,
// session) with the load flags and that session's workload sums. The GROUP BY is the table's
// whole primary key, so the insert pays one sort and every later GROUP BY over ap_sess is a
// prefix of the PK scan order — no sorter (see apSessDDL).
const apSessFill = `
INSERT INTO ap_sess (week, artifact, kind, pseudonym, session_id, uses, is_org, is_builtin,
  turns, calls, failed, cost_usd, loops, compactions, start_context)
SELECT w.week, al.name, al.kind, w.pseudonym, al.session_id,
  COUNT(*),
  MAX(al.is_org), MAX(CASE WHEN al.file_kind = 'builtin' THEN 1 ELSE 0 END),
  st.turns, st.calls, st.failed, st.cost_usd, st.loops, st.compactions, st.start_context
FROM artifact_loads al INDEXED BY idx_artifact_loads_session
JOIN wk_sessions w ON w.session_id = al.session_id
JOIN sess_stats st ON st.session_id = al.session_id
GROUP BY w.week, al.name, al.kind, w.pseudonym, al.session_id`

// insertArtifactPersonWeek: one row per artifact, person and week (ENTITIES.md
// artifact_person_week), aggregated from ap_sess — the uses and session counts come from the
// loads; the workload columns are the person's totals in the sessions that used the artifact
// (attribution). GROUP BY is the ap_sess PK minus session_id: a prefix of the PK scan order, so
// no sorter.
const insertArtifactPersonWeek = `
INSERT INTO artifact_person_week (week, artifact, kind, pseudonym, uses, sessions, turns,
  tool_calls, failed_calls, cost_usd, loops, compactions, context_start_tokens)
SELECT
  s.week, s.artifact, s.kind, s.pseudonym,
  SUM(s.uses),
  COUNT(*),
  SUM(s.turns),
  SUM(s.calls),
  SUM(s.failed),
  SUM(s.cost_usd),
  SUM(s.loops),
  SUM(s.compactions),
  SUM(s.start_context)
FROM ap_sess s
GROUP BY s.week, s.artifact, s.kind, s.pseudonym`

// insertArtifactWeek: one row per artifact and week (ENTITIES.md artifact_week). people is the
// count of the artifact_person_week rows (the watch: reach from artifact_person_week, never
// count(DISTINCT) over raw); first_week is MIN over the rollup kept forever, so it survives
// retention; teams counts every label its people carry. The driver scan is artifact_person_week
// in PK (week, artifact, kind, pseudonym) order, so the GROUP BY (week, artifact, kind) is a
// prefix again — no sorter. Parameters: the week labels for the two artifact_person_week IN
// lists (the teams subquery and the outer scan).
const insertArtifactWeek = `
INSERT INTO artifact_week (week, artifact, kind, is_org, is_builtin, people, sessions, uses,
  teams, first_week)
SELECT
  ap.week, ap.artifact, ap.kind,
  COALESCE(l.is_org, 0),
  COALESCE(l.is_builtin, 0),
  COUNT(*),
  SUM(ap.sessions),
  SUM(ap.uses),
  COALESCE(t.teams, 0),
  (SELECT MIN(ap2.week) FROM artifact_person_week ap2
    WHERE ap2.artifact = ap.artifact AND ap2.kind = ap.kind)
FROM artifact_person_week ap
LEFT JOIN (
  SELECT s.week AS week, s.artifact AS artifact, s.kind AS kind,
         MAX(s.is_org) AS is_org,
         MAX(s.is_builtin) AS is_builtin
  FROM ap_sess s
  GROUP BY s.week, s.artifact, s.kind
) l ON l.week = ap.week AND l.artifact = ap.artifact AND l.kind = ap.kind
LEFT JOIN (
  SELECT ap2.week AS week, ap2.artifact AS artifact, ap2.kind AS kind,
         COUNT(DISTINCT e.team) AS teams
  FROM artifact_person_week ap2
  JOIN enrollments e ON e.pseudonym = ap2.pseudonym
  WHERE ap2.week IN (%[1]s) AND e.team IS NOT NULL AND e.team <> ''
  GROUP BY ap2.week, ap2.artifact, ap2.kind
) t ON t.week = ap.week AND t.artifact = ap.artifact AND t.kind = ap.kind
WHERE ap.week IN (%[2]s)
GROUP BY ap.week, ap.artifact, ap.kind`

// insertTeamWeek: one row per team label per week (ENTITIES.md team_week), summed from the person
// rollup. The team floor drops rows at read time only — the rollup publishes every team, so a
// floor change needs no rebuild and a small team is not merged into anything. Parameters: the
// week labels for the person_week IN list.
const insertTeamWeek = `
INSERT INTO team_week (week, team, area, people, sessions, cost_usd, tool_calls, failed_calls, loops,
  compactions)
SELECT
  pw.week, e.team, MAX(NULLIF(e.area, '')),
  COUNT(*),
  SUM(pw.sessions),
  SUM(pw.cost_usd),
  SUM(pw.tool_calls),
  SUM(pw.failed_calls),
  SUM(pw.loops),
  SUM(pw.compactions)
FROM person_week pw
JOIN enrollments e ON e.pseudonym = pw.pseudonym
WHERE pw.week IN (%[1]s) AND e.team IS NOT NULL AND e.team <> ''
GROUP BY pw.week, e.team`

// insertVersionWeek: one row per Claude Code version per week, summed from the session
// stats the rebuild already holds. Requests are the API turns; file reads are Read calls and
// edits are calls Claude Code flagged as edits, both read from tool_calls for the span's sessions
// only. A session that sent no version counts under "unknown". Parameters: the week labels.
const insertVersionWeek = `
INSERT INTO version_week (week, version, people, sessions, requests, input_tokens,
  cache_read_tokens, cache_write_tokens, output_tokens, tool_calls, file_reads, edits)
SELECT
  w.week, COALESCE(NULLIF(s.app_version, ''), 'unknown'),
  COUNT(DISTINCT w.pseudonym),
  COUNT(*),
  SUM(st.turns),
  SUM(st.input_tokens),
  SUM(st.cache_read_tokens),
  SUM(st.cache_write_tokens),
  SUM(st.output_tokens),
  SUM(st.calls),
  SUM(COALESCE(tc.reads, 0)),
  SUM(COALESCE(tc.edits, 0))
FROM wk_sessions w
JOIN sessions s ON s.session_id = w.session_id
JOIN sess_stats st ON st.session_id = w.session_id
LEFT JOIN (
  SELECT c.session_id, SUM(c.tool_name = 'Read') AS reads, SUM(c.is_edit) AS edits
  FROM tool_calls c
  WHERE c.session_id IN (SELECT session_id FROM wk_sessions)
  GROUP BY c.session_id
) tc ON tc.session_id = w.session_id
WHERE w.week IN (%[1]s)
GROUP BY w.week, COALESCE(NULLIF(s.app_version, ''), 'unknown')`

// insertAreaWeek: one row per area label per week, summed from the person rollup the same way
// insertTeamWeek is; teams counts the team labels seen in the area. Parameters: the week labels
// for the person_week IN list.
const insertAreaWeek = `
INSERT INTO area_week (week, area, teams, people, sessions, cost_usd, tool_calls, failed_calls,
  loops, compactions)
SELECT
  pw.week, e.area,
  COUNT(DISTINCT NULLIF(e.team, '')),
  COUNT(*),
  SUM(pw.sessions),
  SUM(pw.cost_usd),
  SUM(pw.tool_calls),
  SUM(pw.failed_calls),
  SUM(pw.loops),
  SUM(pw.compactions)
FROM person_week pw
JOIN enrollments e ON e.pseudonym = pw.pseudonym
WHERE pw.week IN (%[1]s) AND e.area IS NOT NULL AND e.area <> ''
GROUP BY pw.week, e.area`

// recomputeFirstSeen rebuilds artifact_first_seen whole from artifact_week: the first week a name
// was used and whether it is org or builtin anywhere. Both sources are rollups kept forever, so
// this is re-derivable after any trim and idempotent after any rebuild.
func recomputeFirstSeen(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM artifact_first_seen`); err != nil {
		return fmt.Errorf("rebuild artifact_first_seen: %w", err)
	}
	_, err := tx.ExecContext(ctx, `
INSERT INTO artifact_first_seen (artifact, kind, first_week, is_org, is_builtin)
SELECT artifact, kind, MIN(week), MAX(is_org), MAX(is_builtin)
FROM artifact_week
GROUP BY artifact, kind`)
	if err != nil {
		return fmt.Errorf("rebuild artifact_first_seen: %w", err)
	}
	return nil
}

// TrimRaw deletes raw rows older than before (unix seconds) and reports per table. before=0 keeps
// everything and says so. Rollups are never touched — a rollup from day 91 still answers the page.
//
// Events are trimmed through their session (the indexed path: a doomed session's rows go with it),
// then a timestamp sweep catches rows that never had a session; sessions themselves go last. PRs
// are kept while any of their timestamps is recent — a PR opened long ago and merged yesterday is
// current work.
func (s *Store) TrimRaw(ctx context.Context, before int64) (rollup.TrimReport, error) {
	report := rollup.TrimReport{Rows: map[string]int64{}}
	if before <= 0 {
		return report, nil // keep everything and say so: no rows, days unknown to this side
	}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		doomed := `SELECT session_id FROM sessions WHERE started_at < ?`
		for table, sweep := range map[string]string{
			"turns":              `ts < ?`,
			"tool_calls":         `ts < ?`,
			"artifact_loads":     `ts < ?`,
			"context_events":     `ts < ?`,
			"policy_events":      `ts < ?`,
			"artifact_costs":     `ts < ?`,
			"artifact_available": `ts < ?`,
			"hook_runs":          `ts < ?`,
			"session_events":     `ts > 0 AND ts < ?`, // traits carry ts 0: they go with their session
			"session_metrics":    `ts < ?`,
		} {
			n1, err := execRows(ctx, tx, `DELETE FROM `+table+` WHERE session_id IN (`+doomed+`)`, before)
			if err != nil {
				return err
			}
			n2, err := execRows(ctx, tx, `DELETE FROM `+table+` WHERE `+sweep, before)
			if err != nil {
				return err
			}
			report.Rows[table] = n1 + n2
		}
		var err error
		if report.Rows["commits"], err = execRows(ctx, tx,
			`DELETE FROM commits WHERE authored_at < ?`, before); err != nil {
			return err
		}
		if report.Rows["pull_requests"], err = execRows(ctx, tx,
			`DELETE FROM pull_requests WHERE COALESCE(opened_at, 0) < ?
			  AND COALESCE(merged_at, 0) < ? AND COALESCE(closed_at, 0) < ?`,
			before, before, before); err != nil {
			return err
		}
		if report.Rows["sessions"], err = execRows(ctx, tx,
			`DELETE FROM sessions WHERE started_at < ?`, before); err != nil {
			return err
		}
		return nil
	})
	return report, err
}

// execRows runs one statement and reports the rows it changed.
func execRows(ctx context.Context, tx *sql.Tx, query string, args ...any) (int64, error) {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RawSpan reports the earliest and latest raw event times through the sessions index (MIN/MAX are
// index seeks, never a scan). 0/0 on empty storage. Sessions bound their events, so the span
// covers every week a rebuild can need.
func (s *Store) RawSpan(ctx context.Context) (first, last int64, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MIN(started_at), 0), COALESCE(MAX(started_at), 0)
		 FROM sessions INDEXED BY idx_sessions_started WHERE started_at > 0`).Scan(&first, &last)
	return first, last, err
}

// vacuumKey is the machine counter recording the last VACUUM (settings, no audit row — it is not
// a tunable).
const vacuumKey = "vacuum.last_at"

// LastVacuum returns the unix seconds of the last VACUUM, 0 when never.
func (s *Store) LastVacuum(ctx context.Context) (int64, error) {
	value, err := s.Get(ctx, vacuumKey)
	if err != nil {
		return 0, err
	}
	return SettingInt64(value), nil
}

// NoteVacuum records a VACUUM run as a machine counter.
func (s *Store) NoteVacuum(ctx context.Context, at int64) error {
	return setCounter(ctx, s.db, vacuumKey, at, at, false)
}

// Vacuum reclaims the pages the trim freed. Optional and slow; the builder runs it weekly. It
// cannot run inside a transaction, so it does not.
func (s *Store) Vacuum(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `VACUUM`)
	return err
}

// SettingInt64 reads a numeric settings value with 0 as the default.
func SettingInt64(value string) int64 {
	return int64(rollup.SettingInt(value, 0))
}
