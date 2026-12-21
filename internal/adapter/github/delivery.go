package github

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// WeekGitAggregates is one week's delivery facts per repository, straight from the git rows: the
// counts the rollup stores and the per-PR merge durations the medians are computed from (Go —
// SQLite has no MEDIAN). Repos are unioned across commits and PRs, so a repo that only merged PRs
// still gets its row.
func (s *Store) WeekGitAggregates(ctx context.Context, from, to int64) ([]delivery.RepoWeek, error) {
	agg := map[string]*delivery.RepoWeek{}
	repo := func(r string) *delivery.RepoWeek {
		if a, ok := agg[r]; ok {
			return a
		}
		a := &delivery.RepoWeek{Repo: r}
		agg[r] = a
		return a
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT repo, COUNT(*), COALESCE(SUM(claude_assisted), 0)
FROM commits WHERE source IN ('git', 'transcript') AND authored_at >= ? AND authored_at < ?
GROUP BY repo`, from, to)
	if err != nil {
		return nil, fmt.Errorf("week commits: %w", err)
	}
	for rows.Next() {
		var r string
		var n, assisted int
		if err := rows.Scan(&r, &n, &assisted); err != nil {
			rows.Close()
			return nil, err
		}
		a := repo(r)
		a.Commits, a.AssistedCommits = n, assisted
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, `
SELECT repo, COUNT(*) FROM pull_requests
WHERE source IN ('git', 'transcript') AND opened_at >= ? AND opened_at < ?
GROUP BY repo`, from, to)
	if err != nil {
		return nil, fmt.Errorf("week PRs opened: %w", err)
	}
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			rows.Close()
			return nil, err
		}
		repo(r).PROpened = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, `
SELECT repo, COUNT(*), COALESCE(SUM(reverted), 0) FROM pull_requests
WHERE source = 'git' AND merged_at >= ? AND merged_at < ?
GROUP BY repo`, from, to)
	if err != nil {
		return nil, fmt.Errorf("week PRs merged: %w", err)
	}
	for rows.Next() {
		var r string
		var n, reverted int
		if err := rows.Scan(&r, &n, &reverted); err != nil {
			rows.Close()
			return nil, err
		}
		a := repo(r)
		a.PRMerged, a.Reverted = n, reverted
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, `
SELECT repo, (merged_at - opened_at) FROM pull_requests
WHERE source = 'git' AND merged_at >= ? AND merged_at < ? AND opened_at > 0 AND merged_at > opened_at`,
		from, to)
	if err != nil {
		return nil, fmt.Errorf("week merge durations: %w", err)
	}
	for rows.Next() {
		var r string
		var sec int64
		if err := rows.Scan(&r, &sec); err != nil {
			rows.Close()
			return nil, err
		}
		a := repo(r)
		a.MergeHours = append(a.MergeHours, float64(sec)/3600)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, `
SELECT DISTINCT repo, session_id FROM commits
WHERE source IN ('git', 'transcript') AND authored_at >= ? AND authored_at < ? AND session_id IS NOT NULL`, from, to)
	if err != nil {
		return nil, fmt.Errorf("week commit sessions: %w", err)
	}
	for rows.Next() {
		var r, sid string
		if err := rows.Scan(&r, &sid); err != nil {
			rows.Close()
			return nil, err
		}
		a := repo(r)
		a.SessionIDs = append(a.SessionIDs, sid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// The repo floor's count: distinct people who authored a commit or a PR (opened or merged)
	// in the week. Rows with no pseudonym (an unmatched author) are not counted as people.
	rows, err = s.db.QueryContext(ctx, `
SELECT repo, COUNT(DISTINCT pseudonym) FROM (
  SELECT repo, pseudonym FROM commits
  WHERE source IN ('git', 'transcript') AND authored_at >= ? AND authored_at < ?
  UNION ALL
  SELECT repo, pseudonym FROM pull_requests
  WHERE source IN ('git', 'transcript')
    AND ((opened_at >= ? AND opened_at < ?) OR (merged_at >= ? AND merged_at < ?))
) WHERE pseudonym IS NOT NULL AND pseudonym <> ''
GROUP BY repo`, from, to, from, to, from, to)
	if err != nil {
		return nil, fmt.Errorf("week repo people: %w", err)
	}
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			rows.Close()
			return nil, err
		}
		if a, ok := agg[r]; ok {
			a.People = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// The spend's floor: distinct people behind the sessions the week's commits matched. The
	// spend comes only from them, never from the other authors.
	rows, err = s.db.QueryContext(ctx, `
SELECT c.repo, COUNT(DISTINCT s.pseudonym) FROM commits c JOIN sessions s ON s.session_id = c.session_id
WHERE c.source IN ('git', 'transcript') AND c.authored_at >= ? AND c.authored_at < ?
  AND s.pseudonym IS NOT NULL AND s.pseudonym <> ''
GROUP BY c.repo`, from, to)
	if err != nil {
		return nil, fmt.Errorf("week repo spend people: %w", err)
	}
	for rows.Next() {
		var r string
		var n int
		if err := rows.Scan(&r, &n); err != nil {
			rows.Close()
			return nil, err
		}
		if a, ok := agg[r]; ok {
			a.SpendPeople = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]delivery.RepoWeek, 0, len(agg))
	for _, a := range agg {
		out = append(out, *a)
	}
	return out, nil
}

// CostForSessions is the money behind one repository's week: the cost, tokens and estimated part
// of the given sessions' turns inside the window. Empty ids cost nothing and say so as 0/0 — the
// read model turns that into "not observed", never $0.00.
func (s *Store) CostForSessions(ctx context.Context, sessionIDs []string, from, to int64) (delivery.Money, error) {
	var m delivery.Money
	if len(sessionIDs) == 0 {
		return m, nil
	}
	const chunk = 64
	for start := 0; start < len(sessionIDs); start += chunk {
		end := min(start+chunk, len(sessionIDs))
		ids := sessionIDs[start:end]
		placeholders := strings.Repeat("?,", len(ids)-1) + "?"
		args := make([]any, 0, len(ids)+2)
		for _, id := range ids {
			args = append(args, id)
		}
		args = append(args, from, to)
		q := fmt.Sprintf(`
SELECT COALESCE(SUM(cost_usd), 0),
       COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0),
       COALESCE(SUM(CASE WHEN cost_estimated = 1 THEN cost_usd ELSE 0 END), 0),
       COALESCE(SUM(unpriced), 0)
FROM turns WHERE session_id IN (%s) AND ts >= ? AND ts < ?`, placeholders)
		var part delivery.Money
		if err := s.db.QueryRowContext(ctx, q, args...).Scan(
			&part.Cost, &part.Tokens, &part.EstimatedUSD, &part.Unpriced); err != nil {
			return delivery.Money{}, fmt.Errorf("session cost: %w", err)
		}
		m.Cost += part.Cost
		m.Tokens += part.Tokens
		m.EstimatedUSD += part.EstimatedUSD
		m.Unpriced += part.Unpriced
	}
	return m, nil
}

// weekPersonSessions selects the week's sessions the way the Overview rollup does (person_week):
// a session belongs to the week it started in and counts only when it is a person's. Spend and
// commits attributed any other way make cost per commit differ between Overview and Delivery.
const weekPersonSessions = `SELECT session_id FROM sessions
WHERE started_at >= ? AND started_at < ? AND actor_kind = 'person' AND pseudonym <> ''`

// WeekMoney is the whole week's spend story — the numerator of cost per commit at the fleet level
// (SPEC: Cost per commit = spend / commits) and the unpriced/estimated facts beside it.
func (s *Store) WeekMoney(ctx context.Context, from, to int64) (delivery.Money, error) {
	var m delivery.Money
	err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(cost_usd), 0),
       COALESCE(SUM(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0),
       COALESCE(SUM(CASE WHEN cost_estimated = 1 THEN cost_usd ELSE 0 END), 0),
       COALESCE(SUM(unpriced), 0)
FROM turns WHERE session_id IN (`+weekPersonSessions+`)`, from, to).Scan(
		&m.Cost, &m.Tokens, &m.EstimatedUSD, &m.Unpriced)
	if err != nil {
		return delivery.Money{}, fmt.Errorf("week spend: %w", err)
	}
	return m, nil
}

// WeekSessionCounts reads the OTel counts side: the commits and PRs Claude Code counted per
// session, and the session count that is their volume (SPEC: every week shows commits and PRs,
// each with sessions as volume).
func (s *Store) WeekSessionCounts(ctx context.Context, from, to int64) (commits, prs, sessions int, err error) {
	err = s.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(commits_count), 0), COALESCE(SUM(prs_count), 0), COUNT(*)
FROM sessions WHERE session_id IN (`+weekPersonSessions+`)`, from, to).Scan(&commits, &prs, &sessions)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("week session counts: %w", err)
	}
	return commits, prs, sessions, nil
}

// ReplaceDeliveryWeek writes one week's rollup: the fleet row (repo ”) and the per-repository
// rows, in one transaction — the screen never sees half a week.
func (s *Store) ReplaceDeliveryWeek(ctx context.Context, week domain.Week, fleet delivery.RepoWeekRow, rows []delivery.RepoWeekRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("delivery week %s: %w", week, err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM delivery_week WHERE week = ?`, string(week)); err != nil {
		return fmt.Errorf("delivery week %s: clear: %w", week, err)
	}
	const stmt = `
INSERT INTO delivery_week (week, repo, commits, prs_opened, prs_merged, median_merge_hours, reverted, claude_assisted, cost_usd, sessions, people, spend_people)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	write := func(r delivery.RepoWeekRow) error {
		median := orNull(0)
		if r.HasMedian {
			median = r.MedianMergeHours
		}
		_, err := tx.ExecContext(ctx, stmt, string(week), r.Repo,
			r.Commits, r.PROpened, r.PRMerged, median,
			r.Reverted, r.ClaudeAssisted, r.CostUSD, r.Sessions, r.People, r.SpendPeople)
		return err
	}
	if err := write(fleet); err != nil {
		return fmt.Errorf("delivery week %s: fleet row: %w", week, err)
	}
	for _, r := range rows {
		if err := write(r); err != nil {
			return fmt.Errorf("delivery week %s: repo %s: %w", week, r.Repo, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delivery week %s: commit: %w", week, err)
	}
	return nil
}

// DeliveryRows reads one week's rollup back: the fleet row and the per-repository rows.
func (s *Store) DeliveryRows(ctx context.Context, week domain.Week) (delivery.RepoWeekRow, []delivery.RepoWeekRow, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT repo, commits, prs_opened, prs_merged, median_merge_hours, reverted, claude_assisted, cost_usd, sessions,
       COALESCE(people, 0), COALESCE(spend_people, 0)
FROM delivery_week WHERE week = ? ORDER BY commits DESC, repo ASC`, string(week))
	if err != nil {
		return delivery.RepoWeekRow{}, nil, fmt.Errorf("read delivery week %s: %w", week, err)
	}
	defer rows.Close()
	var fleet delivery.RepoWeekRow
	var out []delivery.RepoWeekRow
	for rows.Next() {
		var repoName string
		var r delivery.RepoWeekRow
		var median sql.NullFloat64
		if err := rows.Scan(&repoName, &r.Commits, &r.PROpened, &r.PRMerged, &median,
			&r.Reverted, &r.ClaudeAssisted, &r.CostUSD, &r.Sessions, &r.People, &r.SpendPeople); err != nil {
			return delivery.RepoWeekRow{}, nil, err
		}
		r.Week = week
		r.Repo = repoName
		r.MedianMergeHours = median.Float64
		r.HasMedian = median.Valid
		if repoName == "" {
			fleet = r
			continue
		}
		out = append(out, r)
	}
	return fleet, out, rows.Err()
}

// Trend is the commit sparkline source: per-repo commit counts for every week at or after
// sinceWeek (the Delivery rows draw 12-week trends).
func (s *Store) Trend(ctx context.Context, sinceWeek domain.Week) ([]delivery.TrendPoint, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT week, repo, commits, people FROM delivery_week
WHERE week >= ? AND repo <> '' ORDER BY week ASC, repo ASC`, string(sinceWeek))
	if err != nil {
		return nil, fmt.Errorf("delivery trend: %w", err)
	}
	defer rows.Close()
	var out []delivery.TrendPoint
	for rows.Next() {
		var w, r string
		var n, people int
		if err := rows.Scan(&w, &r, &n, &people); err != nil {
			return nil, err
		}
		out = append(out, delivery.TrendPoint{Week: domain.Week(w), Repo: r, Commits: n, People: people})
	}
	return out, rows.Err()
}

var _ delivery.GitRowStore = (*Store)(nil)
var _ delivery.DeliveryStore = (*Store)(nil)
