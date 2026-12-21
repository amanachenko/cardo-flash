package sqlite

import (
	"context"
	"fmt"
	"sort"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// ChangeSides reads each person's work around a recorded change: the sessions the change touched
// and their other sessions in the same weeks, summed over the weeks before it and the weeks after
// it (two closed ranges of week labels; the change's own week sits between them and is in
// neither). The rows come out in pseudonym order without the pseudonym.
//
// The touched sessions are one artifact's (artifact_person_week), one repository's
// (repo_person_week: the sessions that committed there) or every session (person_week, for the
// organization's CLAUDE.md, which has no other sessions to set against). "Other sessions" are the
// person's week less the touched ones, in the weeks the person had touched sessions.
func (s *Store) ChangeSides(ctx context.Context, scope domain.ChangeScope, before, after [2]domain.Week) ([]domain.ChangeSides, error) {
	var (
		q    string
		args []any
	)
	cols := func(t string, nullable bool) string {
		n := func(c string) string {
			if nullable {
				return "COALESCE(" + t + "." + c + ", 0)"
			}
			return t + "." + c
		}
		return fmt.Sprintf(`SUM(%[1]s.sessions), SUM(%[1]s.turns), SUM(%[1]s.tool_calls), SUM(%[1]s.failed_calls),
       SUM(%[2]s), SUM(%[3]s), SUM(%[4]s), SUM(%[1]s.cost_usd)`, t, n("loops"), n("compactions"), n("context_start_tokens"))
	}
	rest := func(t string, nullable bool) string {
		n := func(c string) string {
			if nullable {
				return "COALESCE(" + t + "." + c + ", 0)"
			}
			return t + "." + c
		}
		return fmt.Sprintf(`SUM(pw.sessions - %[1]s.sessions), SUM(pw.turns - %[1]s.turns), SUM(pw.tool_calls - %[1]s.tool_calls),
       SUM(pw.failed_calls - %[1]s.failed_calls), SUM(pw.loops - %[2]s), SUM(pw.compactions - %[3]s),
       SUM(pw.context_start_tokens - %[4]s), SUM(pw.cost_usd - %[1]s.cost_usd)`, t, n("loops"), n("compactions"), n("context_start_tokens"))
	}
	weeks := func(t string) string {
		return fmt.Sprintf(`((%[1]s.week >= ? AND %[1]s.week <= ?) OR (%[1]s.week >= ? AND %[1]s.week <= ?))`, t)
	}
	span := []any{string(before[0]), string(before[1]), string(after[0]), string(after[1])}
	switch {
	case scope.Name != "":
		q = `SELECT a.pseudonym, a.week >= ?, ` + cols("a", true) + `, ` + rest("a", true) + `, MAX(a.loops IS NULL)
FROM artifact_person_week a INDEXED BY idx_artifact_person_week_name
JOIN person_week pw ON pw.pseudonym = a.pseudonym AND pw.week = a.week
WHERE a.artifact = ? AND a.kind = ? AND ` + weeks("a") + ` AND a.tool_calls > 0
GROUP BY a.pseudonym, a.week >= ?`
		args = append([]any{string(after[0]), scope.Name, scope.Kind}, span...)
	case scope.Repo != "":
		q = `SELECT r.pseudonym, r.week >= ?, ` + cols("r", false) + `, ` + rest("r", false) + `, 0
FROM repo_person_week r
JOIN person_week pw ON pw.pseudonym = r.pseudonym AND pw.week = r.week
WHERE r.repo = ? AND ` + weeks("r") + ` AND r.tool_calls > 0
GROUP BY r.pseudonym, r.week >= ?`
		args = append([]any{string(after[0]), scope.Repo}, span...)
	default:
		q = `SELECT pw.pseudonym, pw.week >= ?, ` + cols("pw", false) + `, 0, 0, 0, 0, 0, 0, 0, 0, 0
FROM person_week pw INDEXED BY idx_person_week_week
WHERE ` + weeks("pw") + ` AND pw.tool_calls > 0
GROUP BY pw.pseudonym, pw.week >= ?`
		args = append([]any{string(after[0])}, span...)
	}
	args = append(args, string(after[0]))
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("change sides %+v: %w", scope, err)
	}
	defer rows.Close()
	by := map[string]*domain.ChangeSides{}
	for rows.Next() {
		var (
			who        string
			isAfter    int
			in, out    domain.SideSums
			unrecorded int
		)
		if err := rows.Scan(&who, &isAfter,
			&in.Sessions, &in.Turns, &in.Calls, &in.Failed, &in.Loops, &in.Compactions, &in.StartTokens, &in.CostUSD,
			&out.Sessions, &out.Turns, &out.Calls, &out.Failed, &out.Loops, &out.Compactions, &out.StartTokens, &out.CostUSD,
			&unrecorded); err != nil {
			return nil, err
		}
		in.Unrecorded, out.Unrecorded = unrecorded == 1, unrecorded == 1
		cs := by[who]
		if cs == nil {
			cs = &domain.ChangeSides{}
			by[who] = cs
		}
		if isAfter == 1 {
			cs.InAfter, cs.OutAfter = in, out
		} else {
			cs.InBefore, cs.OutBefore = in, out
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	people := make([]string, 0, len(by))
	for p := range by {
		people = append(people, p)
	}
	sort.Strings(people)
	out := make([]domain.ChangeSides, 0, len(people))
	for _, p := range people {
		out = append(out, *by[p])
	}
	return out, nil
}
