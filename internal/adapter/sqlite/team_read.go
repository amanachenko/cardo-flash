package sqlite

// Team-level reads for the operational screens: spend, model, cache and friction per team, and
// an artifact's take-up per team. Team comes from the enrollment, so a person moved between teams
// counts in the team they are in now. The floor is applied by the screens, not here.

import (
	"context"
	"fmt"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// groupSessions is the person sessions with their enrollment's label in col ("team" or "area").
// A person with no label is in the group named "": the screens never show it, but they need it
// to know what a total minus the groups they show would leave (rollup.Shown).
func groupSessions(col string) string {
	return `SELECT s.session_id, COALESCE(e.` + col + `, '') AS team FROM sessions s LEFT JOIN enrollments e ON e.pseudonym = s.pseudonym
WHERE s.actor_kind = 'person' AND s.pseudonym <> ''`
}

// TeamFacts returns every team's week, largest spend first.
func (s *Store) TeamFacts(ctx context.Context, week domain.Week) ([]domain.TeamFacts, error) {
	return s.groupFacts(ctx, week, "team")
}

// AreaFacts is TeamFacts one level up: the same figures per area, in TeamFacts.Team.
func (s *Store) AreaFacts(ctx context.Context, week domain.Week) ([]domain.TeamFacts, error) {
	return s.groupFacts(ctx, week, "area")
}

// groupFacts splits the week by the enrollment label in col ("team" or "area", fixed strings).
func (s *Store) groupFacts(ctx context.Context, week domain.Week, col string) ([]domain.TeamFacts, error) {
	teamSessions := groupSessions(col)
	from, to, err := rollup.WeekRange(week)
	if err != nil {
		return nil, err
	}
	by := map[string]*domain.TeamFacts{}
	var order []string
	get := func(team string) *domain.TeamFacts {
		if t, ok := by[team]; ok {
			return t
		}
		t := &domain.TeamFacts{Team: team}
		by[team] = t
		order = append(order, team)
		return t
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT ts.team, COUNT(DISTINCT s.pseudonym), COUNT(*), COALESCE(SUM(t.cost_usd), 0),
  COALESCE(SUM(t.cache_read_tokens), 0),
  COALESCE(SUM(t.input_tokens + t.cache_read_tokens + t.cache_write_tokens), 0)
FROM turns t JOIN (`+teamSessions+`) ts ON ts.session_id = t.session_id
JOIN sessions s ON s.session_id = t.session_id
WHERE t.ts >= ? AND t.ts < ?
GROUP BY ts.team ORDER BY 4 DESC`, from, to)
	if err != nil {
		return nil, fmt.Errorf("team spend: %w", err)
	}
	for rows.Next() {
		var team string
		var f domain.TeamFacts
		if err := rows.Scan(&team, &f.People, &f.Turns, &f.CostUSD, &f.CacheRead, &f.ContextTokens); err != nil {
			rows.Close()
			return nil, err
		}
		t := get(team)
		f.Team = team
		*t = f
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
SELECT ts.team, COALESCE(NULLIF(t.model, ''), 'unknown'), COALESCE(SUM(t.cost_usd), 0)
FROM turns t JOIN (`+teamSessions+`) ts ON ts.session_id = t.session_id
WHERE t.ts >= ? AND t.ts < ?
GROUP BY 1, 2 ORDER BY 1, 3 DESC`, from, to)
	if err != nil {
		return nil, fmt.Errorf("team models: %w", err)
	}
	for rows.Next() {
		var team, model string
		var cost float64
		if err := rows.Scan(&team, &model, &cost); err != nil {
			rows.Close()
			return nil, err
		}
		if t := get(team); t.TopModel == "" {
			t.TopModel = model
			if t.CostUSD > 0 {
				t.TopModelShare = cost / t.CostUSD
			}
		}
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `
SELECT ts.team, COUNT(*), COALESCE(SUM(1 - c.succeeded), 0),
  COALESCE(SUM(CASE WHEN COALESCE(c.permission_wait_ms, 0) > 0 THEN 1 ELSE 0 END), 0),
  COALESCE(SUM(COALESCE(c.permission_wait_ms, 0)), 0)
FROM tool_calls c JOIN (`+teamSessions+`) ts ON ts.session_id = c.session_id
WHERE c.ts >= ? AND c.ts < ?
GROUP BY 1`, from, to)
	if err != nil {
		return nil, fmt.Errorf("team tools: %w", err)
	}
	for rows.Next() {
		var team string
		var calls, failed, asks int
		var wait int64
		if err := rows.Scan(&team, &calls, &failed, &asks, &wait); err != nil {
			rows.Close()
			return nil, err
		}
		t := get(team)
		t.ToolCalls, t.FailedCalls, t.Asks, t.WaitMS = calls, failed, asks, wait
	}
	rows.Close()

	out := make([]domain.TeamFacts, 0, len(order))
	for _, team := range order {
		out = append(out, *by[team])
	}
	return out, rows.Err()
}

// TeamAdoption returns, per team, its people active in the week and how many of them used the
// artifact (any use: a load, a run, a turn under it).
func (s *Store) TeamAdoption(ctx context.Context, week domain.Week, artifact, kind string) ([]domain.TeamAdoption, error) {
	return s.groupAdoption(ctx, week, artifact, kind, "team")
}

// AreaAdoption is TeamAdoption per area: people in the area who used the artifact, of
// the area's active people. The area is in TeamAdoption.Team.
func (s *Store) AreaAdoption(ctx context.Context, week domain.Week, artifact, kind string) ([]domain.TeamAdoption, error) {
	return s.groupAdoption(ctx, week, artifact, kind, "area")
}

// groupAdoption splits an artifact's take-up by the enrollment label in col (a fixed string).
func (s *Store) groupAdoption(ctx context.Context, week domain.Week, artifact, kind, col string) ([]domain.TeamAdoption, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT COALESCE(e.`+col+`, ''), COUNT(*), COUNT(apw.pseudonym)
FROM person_week pw
LEFT JOIN enrollments e ON e.pseudonym = pw.pseudonym
LEFT JOIN artifact_person_week apw ON apw.pseudonym = pw.pseudonym AND apw.week = pw.week
  AND apw.artifact = ? AND apw.kind = ?
WHERE pw.week = ? AND pw.sessions > 0
GROUP BY 1 ORDER BY 2 DESC, 1`, artifact, kind, string(week))
	if err != nil {
		return nil, fmt.Errorf("team adoption: %w", err)
	}
	defer rows.Close()
	var out []domain.TeamAdoption
	for rows.Next() {
		var a domain.TeamAdoption
		if err := rows.Scan(&a.Team, &a.Active, &a.Using); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SessionSplits is one anonymous row per person who used the artifact in [from, to]: their tool
// calls and failed calls in the sessions that used it, and in their other sessions, over the weeks
// that had both. artifact_person_week holds the person's totals in the sessions that used the
// artifact and person_week their totals in every session, both from the same session sums, so
// the difference is the sessions without it. No pseudonym leaves this query.
func (s *Store) SessionSplits(ctx context.Context, artifact, kind string, from, to domain.Week) ([]domain.SessionSplit, error) {
	// The without side is the person's week less the sessions that used the artifact. Loops,
	// compactions and starting context are NULL in a week rolled up before they were kept per
	// artifact: such a person's sides are marked unrecorded rather than read as zero.
	rows, err := s.db.QueryContext(ctx, `
SELECT SUM(a.sessions), SUM(a.turns), SUM(a.tool_calls), SUM(a.failed_calls),
       SUM(COALESCE(a.loops, 0)), SUM(COALESCE(a.compactions, 0)), SUM(COALESCE(a.context_start_tokens, 0)),
       SUM(a.cost_usd),
       SUM(pw.sessions - a.sessions), SUM(pw.turns - a.turns), SUM(pw.tool_calls - a.tool_calls),
       SUM(pw.failed_calls - a.failed_calls),
       SUM(pw.loops - COALESCE(a.loops, 0)), SUM(pw.compactions - COALESCE(a.compactions, 0)),
       SUM(pw.context_start_tokens - COALESCE(a.context_start_tokens, 0)),
       SUM(pw.cost_usd - a.cost_usd),
       MAX(a.loops IS NULL), COUNT(*)
FROM artifact_person_week a INDEXED BY idx_artifact_person_week_name
JOIN person_week pw ON pw.pseudonym = a.pseudonym AND pw.week = a.week
WHERE a.artifact = ? AND a.kind = ? AND a.week >= ? AND a.week <= ?
  AND a.tool_calls > 0 AND pw.tool_calls > a.tool_calls
GROUP BY a.pseudonym`, artifact, kind, string(from), string(to))
	if err != nil {
		return nil, fmt.Errorf("session splits %s/%s: %w", kind, artifact, err)
	}
	defer rows.Close()
	var out []domain.SessionSplit
	for rows.Next() {
		var sp domain.SessionSplit
		var unrecorded int
		w, o := &sp.With, &sp.Without
		if err := rows.Scan(&w.Sessions, &w.Turns, &w.Calls, &w.Failed, &w.Loops, &w.Compactions, &w.StartTokens, &w.CostUSD,
			&o.Sessions, &o.Turns, &o.Calls, &o.Failed, &o.Loops, &o.Compactions, &o.StartTokens, &o.CostUSD,
			&unrecorded, &sp.Weeks); err != nil {
			return nil, err
		}
		w.Unrecorded, o.Unrecorded = unrecorded == 1, unrecorded == 1
		out = append(out, sp)
	}
	return out, rows.Err()
}
