package sqlite

// Read side of the signals tables: attributed spend and skill availability per artifact, and the
// week's friction (hook runs, permission denials). Week windows are by event time.

import (
	"context"
	"fmt"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// personSessions limits a read to people's sessions, as every screen does.
const personSessions = `SELECT session_id FROM sessions WHERE actor_kind = 'person' AND pseudonym <> ''`

// ArtifactSignals returns the week's attributed spend and skill availability, keyed kind+"\x00"+name.
func (s *Store) ArtifactSignals(ctx context.Context, week domain.Week) (map[string]domain.ArtifactSignal, error) {
	from, to, err := rollup.WeekRange(week)
	if err != nil {
		return nil, err
	}
	out := map[string]domain.ArtifactSignal{}
	rows, err := s.db.QueryContext(ctx, `
SELECT kind, name, SUM(cost_usd) FROM artifact_costs
WHERE ts >= ? AND ts < ? AND session_id IN (`+personSessions+`)
GROUP BY kind, name`, from, to)
	if err != nil {
		return nil, fmt.Errorf("artifact costs: %w", err)
	}
	for rows.Next() {
		var kind, name string
		var cost float64
		if err := rows.Scan(&kind, &name, &cost); err != nil {
			rows.Close()
			return nil, err
		}
		sig := out[kind+"\x00"+name]
		sig.CostUSD = cost
		out[kind+"\x00"+name] = sig
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, `
SELECT a.kind, a.name, COUNT(DISTINCT s.pseudonym) FROM artifact_available a
JOIN sessions s ON s.session_id = a.session_id
WHERE a.ts >= ? AND a.ts < ? AND s.actor_kind = 'person' AND s.pseudonym <> ''
GROUP BY a.kind, a.name`, from, to)
	if err != nil {
		return nil, fmt.Errorf("artifact availability: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name string
		var people int
		if err := rows.Scan(&kind, &name, &people); err != nil {
			return nil, err
		}
		sig := out[kind+"\x00"+name]
		sig.AvailablePeople = people
		out[kind+"\x00"+name] = sig
	}
	return out, rows.Err()
}

// Friction reads the week's hook runs and permission denials.
func (s *Store) Friction(ctx context.Context, week domain.Week) (domain.Friction, error) {
	var f domain.Friction
	from, to, err := rollup.WeekRange(week)
	if err != nil {
		return f, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT h.source, COUNT(DISTINCT s.pseudonym), COUNT(*), SUM(h.timed_out), SUM(h.duration_ms), SUM(h.context_chars)
FROM hook_runs h JOIN sessions s ON s.session_id = h.session_id
WHERE h.ts >= ? AND h.ts < ? AND s.actor_kind = 'person' AND s.pseudonym <> ''
GROUP BY h.source ORDER BY SUM(h.duration_ms) DESC`, from, to)
	if err != nil {
		return f, fmt.Errorf("hook runs: %w", err)
	}
	for rows.Next() {
		var h domain.HookSource
		if err := rows.Scan(&h.Source, &h.People, &h.Runs, &h.Timeouts, &h.MS, &h.Chars); err != nil {
			rows.Close()
			return f, err
		}
		f.Sources = append(f.Sources, h)
		f.HookRuns += h.Runs
		f.HookTimeouts += h.Timeouts
		f.HookMS += h.MS
		f.ContextChars += h.Chars
	}
	rows.Close()

	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM policy_events WHERE ts >= ? AND ts < ? AND decision <> 'ask'
AND session_id IN (`+personSessions+`)`, from, to).Scan(&f.Decisions); err != nil {
		return f, fmt.Errorf("decisions: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM policy_events WHERE ts >= ? AND ts < ? AND decision <> 'ask' AND source = 'user'
AND session_id IN (`+personSessions+`)`, from, to).Scan(&f.Prompted); err != nil {
		return f, fmt.Errorf("prompted: %w", err)
	}
	// Each row carries its people, so a page can fold a tool that few people had denied: an
	// MCP tool names its server, and a home-grown server's name can identify the one person
	// who runs it.
	for _, q := range []struct {
		col, limit string
		dst        *[]domain.NamedCount
	}{{"COALESCE(p.source, '')", " LIMIT 6", &f.Denials}, {"COALESCE(p.tool_name, '')", "", &f.DeniedTools}} {
		rows, err := s.db.QueryContext(ctx, `
SELECT `+q.col+`, COUNT(*), COUNT(DISTINCT s.pseudonym) FROM policy_events p
JOIN sessions s ON s.session_id = p.session_id
WHERE p.ts >= ? AND p.ts < ? AND p.decision = 'deny' AND s.actor_kind = 'person' AND s.pseudonym <> ''
GROUP BY 1 ORDER BY 2 DESC, 1`+q.limit, from, to)
		if err != nil {
			return f, fmt.Errorf("denials: %w", err)
		}
		for rows.Next() {
			var n domain.NamedCount
			if err := rows.Scan(&n.Name, &n.Count, &n.People); err != nil {
				rows.Close()
				return f, err
			}
			*q.dst = append(*q.dst, n)
		}
		rows.Close()
	}
	return f, nil
}

// WorkFacts reads how the team worked in the week: models by spend, sessions per surface and
// effort, prompts per source, API errors, and the agent's wait per prompt (median and p90).
func (s *Store) WorkFacts(ctx context.Context, week domain.Week) (domain.WorkFacts, error) {
	var w domain.WorkFacts
	from, to, err := rollup.WeekRange(week)
	if err != nil {
		return w, err
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT COALESCE(NULLIF(model, ''), 'unknown'), COUNT(*), COALESCE(SUM(cost_usd), 0) FROM turns
WHERE ts >= ? AND ts < ? AND session_id IN (`+personSessions+`)
GROUP BY 1 ORDER BY 3 DESC, 2 DESC`, from, to)
	if err != nil {
		return w, fmt.Errorf("models: %w", err)
	}
	for rows.Next() {
		var m domain.ModelRow
		if err := rows.Scan(&m.Model, &m.Turns, &m.Cost); err != nil {
			rows.Close()
			return w, err
		}
		w.Models = append(w.Models, m)
	}
	rows.Close()

	counts := func(q string, args []any, dst *[]domain.NamedCount) error {
		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n domain.NamedCount
			if err := rows.Scan(&n.Name, &n.Count); err != nil {
				return err
			}
			*dst = append(*dst, n)
		}
		return rows.Err()
	}
	traits := `SELECT e.label, COUNT(DISTINCT e.session_id) FROM session_events e
JOIN sessions s ON s.session_id = e.session_id
WHERE e.kind = ? AND s.started_at >= ? AND s.started_at < ? AND s.actor_kind = 'person' AND s.pseudonym <> ''
GROUP BY 1 ORDER BY 2 DESC`
	if err := counts(traits, []any{"surface", from, to}, &w.Surfaces); err != nil {
		return w, fmt.Errorf("surfaces: %w", err)
	}
	if err := counts(traits, []any{"effort", from, to}, &w.Effort); err != nil {
		return w, fmt.Errorf("effort: %w", err)
	}
	events := `SELECT label, COUNT(*) FROM session_events
WHERE kind = ? AND ts >= ? AND ts < ? AND session_id IN (` + personSessions + `)
GROUP BY 1 ORDER BY 2 DESC`
	if err := counts(events, []any{"prompt", from, to}, &w.Prompts); err != nil {
		return w, fmt.Errorf("prompt sources: %w", err)
	}
	if err := counts(events, []any{"api_error", from, to}, &w.APIErrors); err != nil {
		return w, fmt.Errorf("api errors: %w", err)
	}

	cr, err := s.db.QueryContext(ctx, `
WITH p AS (
  SELECT t.prompt_id, SUM(t.cost_usd) AS cost,
    (SELECT t2.cache_read_tokens + t2.cache_write_tokens + t2.input_tokens FROM turns t2
     WHERE t2.session_id = t.session_id AND t2.prompt_id = t.prompt_id ORDER BY t2.ts LIMIT 1) AS ctx
  FROM turns t
  WHERE t.ts >= ? AND t.ts < ? AND COALESCE(t.prompt_id, '') <> '' AND t.session_id IN (`+personSessions+`)
  GROUP BY t.session_id, t.prompt_id)
SELECT CASE WHEN ctx < 50000 THEN 0 WHEN ctx < 150000 THEN 1 WHEN ctx < 400000 THEN 2 ELSE 3 END, COUNT(*), SUM(cost)
FROM p GROUP BY 1 ORDER BY 1`, from, to)
	if err != nil {
		return w, fmt.Errorf("context cost: %w", err)
	}
	labels := []string{"under 50K tokens", "50K–150K", "150K–400K", "over 400K"}
	for cr.Next() {
		var band, n int
		var cost float64
		if err := cr.Scan(&band, &n, &cost); err != nil {
			cr.Close()
			return w, err
		}
		w.Context = append(w.Context, domain.ContextBucket{Label: labels[band], Prompts: n, Cost: cost})
	}
	cr.Close()

	// The agent's time per prompt, from its own calls: first call start to last call end. It is the
	// same on live telemetry and imports, and includes the tools run between calls.
	wr, err := s.db.QueryContext(ctx, `
SELECT MAX(ts * 1000 + COALESCE(duration_ms, 0)) - MIN(ts * 1000) AS ms
FROM turns WHERE ts >= ? AND ts < ? AND COALESCE(prompt_id, '') <> '' AND prompt_id NOT LIKE '%-p0'
  AND session_id IN (`+personSessions+`)
GROUP BY session_id, prompt_id HAVING ms > 0 ORDER BY ms`, from, to)
	if err != nil {
		return w, fmt.Errorf("waits: %w", err)
	}
	defer wr.Close()
	var waits []int64
	for wr.Next() {
		var v int64
		if err := wr.Scan(&v); err != nil {
			return w, err
		}
		waits = append(waits, v)
	}
	if n := len(waits); n > 0 {
		w.WaitN = n
		w.WaitP50MS = waits[n/2]
		w.WaitP90MS = waits[(n*9)/10]
	}
	return w, wr.Err()
}
