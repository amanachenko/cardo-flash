// The UI's storage side on real SQLite: the roster (code, team, last seen, sessions — and
// nothing else; the screens show only team totals of it), the enrollments summary, the rollout
// table, the personal-link tokens and the database export. Hand-written here rather than in queries.sql because these are the
// screen reads; sqlc's generated code is not edited. Everything the screens read goes through a
// covering index, and no query in this file can select a cost or a failed-call column for the
// roster — the roster exists for assignment, not evaluation.
package sqlite

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	appenroll "github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Roster lists everyone enrolled on this server as code, team, last seen and sessions — the
// four columns the roster is allowed to show (UI.md: no cost, no efficiency, no ranking).
func (s *Store) Roster(ctx context.Context) ([]ui.RosterRow, error) {
	rows, err := New(s.db).TeamRoster(ctx)
	if err != nil {
		return nil, fmt.Errorf("roster: %w", err)
	}
	out := make([]ui.RosterRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, ui.RosterRow{
			Code:       r.Code,
			Team:       r.Team.String,
			LastSeenAt: r.LastSeenAt.Int64,
			Sessions:   int(r.Sessions),
		})
	}
	return out, nil
}

// AssignTeam labels one enrollment with a team. The code is the enrollment's key — the value the
// roster showed; no other person data is written here.
func (s *Store) AssignTeam(ctx context.Context, code, team string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE enrollments SET team = ? WHERE pseudonym = ?`, nullTeam(team), code)
	if err != nil {
		return fmt.Errorf("assign team: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("assign team: no enrollment for this code")
	}
	return nil
}

// AssignArea labels one enrollment with an area, the group above its team. "" or "—"
// clears it.
func (s *Store) AssignArea(ctx context.Context, code, area string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE enrollments SET area = ? WHERE pseudonym = ?`, nullTeam(area), code)
	if err != nil {
		return fmt.Errorf("assign area: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("assign area: no enrollment for this code")
	}
	return nil
}

// PersonArea is the area one enrollment is labeled with ("" when none). Read by the person's own
// page only, for "in your area".
func (s *Store) PersonArea(ctx context.Context, code string) (string, error) {
	var area sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT area FROM enrollments WHERE pseudonym = ?`, code).Scan(&area)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("person area: %w", err)
	}
	return area.String, nil
}

// PersonSessionVersions lists the Claude Code version of each of one person's sessions started in
// [from, to), scoped by pseudonym like PersonWeeks: their own page reads it to mark the weeks
// they moved to another version. Sessions with no version are left out.
func (s *Store) PersonSessionVersions(ctx context.Context, code string, from, to int64) ([]domain.SessionVersion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT started_at, app_version FROM sessions INDEXED BY idx_sessions_pseudonym_started
WHERE pseudonym = ? AND started_at >= ? AND started_at < ? AND app_version IS NOT NULL AND app_version != ''
ORDER BY started_at`, code, from, to)
	if err != nil {
		return nil, fmt.Errorf("person versions: %w", err)
	}
	defer rows.Close()
	var out []domain.SessionVersion
	for rows.Next() {
		var v domain.SessionVersion
		if err := rows.Scan(&v.StartedAt, &v.Version); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// nullTeam stores "—" (the unassigned label) as NULL, so a team count never counts it.
func nullTeam(team string) any {
	if team == "" || team == "—" {
		return nil
	}
	return team
}

// EnrollmentSummary counts who enrolled, who is active, who sent nothing and how many team
// labels exist. Counts only — no per-person figure leaves this method (UI.md: Overview).
func (s *Store) EnrollmentSummary(ctx context.Context, week domain.Week) (domain.EnrollmentSummary, error) {
	row := domain.EnrollmentSummary{}
	err := s.db.QueryRowContext(ctx, `
SELECT
  COUNT(*),
  CAST(COALESCE(SUM(CASE WHEN status = 'active'  THEN 1 ELSE 0 END), 0) AS INTEGER),
  CAST(COALESCE(SUM(CASE WHEN status = 'removed' THEN 1 ELSE 0 END), 0) AS INTEGER),
  CAST(COALESCE(SUM(CASE WHEN status = 'active' AND NOT EXISTS (
        SELECT 1 FROM person_week pw INDEXED BY idx_person_week_week
        WHERE pw.week = ? AND pw.pseudonym = enrollments.pseudonym
      ) THEN 1 ELSE 0 END), 0) AS INTEGER),
  (SELECT COUNT(DISTINCT team) FROM enrollments INDEXED BY idx_enrollments_team
    WHERE team IS NOT NULL)
FROM enrollments INDEXED BY idx_enrollments_summary
WHERE status > ''`, string(week)).
		Scan(&row.Enrolled, &row.Active, &row.Removed, &row.NoData, &row.Teams)
	if err != nil {
		return domain.EnrollmentSummary{}, fmt.Errorf("enrollment summary: %w", err)
	}
	row.EnrolledWeek = int(row.Enrolled)
	if from, to, err := rollup.WeekRange(week); err == nil {
		joined, err := New(s.db).EnrollmentsJoined(ctx, EnrollmentsJoinedParams{FromTs: from, ToTs: to})
		if err != nil {
			return domain.EnrollmentSummary{}, fmt.Errorf("enrollments joined: %w", err)
		}
		row.JoinedWeek = int(joined)
	}
	return row, nil
}

// Rollouts lists the rollout table: what the org shipped and how it arrived.
func (s *Store) Rollouts(ctx context.Context) ([]ui.RolloutRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT artifact, kind, arrived_at, mode, COALESCE(note, ''), COALESCE(goal, '') FROM rollouts INDEXED BY idx_rollouts_kind_arrived ORDER BY arrived_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("rollouts: %w", err)
	}
	defer rows.Close()
	out := []ui.RolloutRow{}
	for rows.Next() {
		var r ui.RolloutRow
		if err := rows.Scan(&r.Artifact, &r.Kind, &r.Arrived, &r.Mode, &r.Note, &r.Goal); err != nil {
			return nil, fmt.Errorf("rollout row: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PutRollout adds or edits one rollout row (the row's identity is artifact + kind).
func (s *Store) PutRollout(ctx context.Context, r ui.RolloutRow) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO rollouts (artifact, kind, arrived_at, mode, note, goal) VALUES (?, ?, ?, ?, ?, NULLIF(?, ''))
ON CONFLICT (artifact, kind) DO UPDATE SET arrived_at = excluded.arrived_at,
  mode = excluded.mode, note = excluded.note, goal = excluded.goal`,
		r.Artifact, r.Kind, r.Arrived, r.Mode, r.Note, r.Goal)
	if err != nil {
		return fmt.Errorf("put rollout: %w", err)
	}
	return s.audit(ctx, "rollout:"+r.Artifact, r.Kind)
}

// DeleteRollout removes one rollout row.
func (s *Store) DeleteRollout(ctx context.Context, artifact, kind string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM rollouts WHERE artifact = ? AND kind = ?`, artifact, kind)
	if err != nil {
		return fmt.Errorf("delete rollout: %w", err)
	}
	return s.audit(ctx, "rollout:"+artifact, "deleted "+kind)
}

// audit records a UI change in settings_audit (SPEC: every change is audited). The actor is the
// admin session; the rows never carry a secret value.
func (s *Store) audit(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO settings_audit (ts, key, old_value, new_value, actor)
VALUES (CAST(strftime('%s','now') AS INTEGER), ?, '', ?, 'admin')`, key, value)
	return err
}

// MintPersonalToken mints one /me link for a code: the raw token is returned once and only its
// hash is stored (ENTITIES.md: personal_tokens). A remint replaces the hash and unrevokes.
func (s *Store) MintPersonalToken(ctx context.Context, code string) (string, error) {
	var exists string
	err := s.db.QueryRowContext(ctx, `SELECT pseudonym FROM enrollments WHERE pseudonym = ?`, code).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("no enrollment for this code")
	}
	if err != nil {
		return "", fmt.Errorf("mint: %w", err)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("mint: %w", err)
	}
	token := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	_, err = s.db.ExecContext(ctx, `
INSERT INTO personal_tokens (pseudonym, token_hash, created_at, last_used_at, revoked_at)
VALUES (?, ?, ?, NULL, NULL)
ON CONFLICT (pseudonym) DO UPDATE SET token_hash = excluded.token_hash,
  created_at = excluded.created_at, last_used_at = NULL, revoked_at = NULL`,
		code, hex.EncodeToString(sum[:]), time.Now().Unix())
	if err != nil {
		return "", fmt.Errorf("mint: %w", err)
	}
	// The row names no code, not even its first characters: an enrollment's row lands in the same
	// second as its invite's "used" row, and whoever sent that invite knows whose it was.
	return token, s.audit(ctx, "personal_link", "minted")
}

// IssuePersonalLink gives a person who just enrolled the link to their own page and the key
// their machine keeps to ask for a new one. Both are returned once, to the enrolling machine;
// only their hashes are stored, and no admin screen can mint or list either. Enrolling again
// replaces both, so the old link and the old key stop working.
func (s *Store) IssuePersonalLink(ctx context.Context, code string) (token, key string, err error) {
	token, err = s.MintPersonalToken(ctx, code)
	if err != nil {
		return "", "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("issue: %w", err)
	}
	key = hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(key))
	if _, err := s.db.ExecContext(ctx, `UPDATE personal_tokens SET key_hash = ? WHERE pseudonym = ?`,
		hex.EncodeToString(sum[:]), code); err != nil {
		return "", "", fmt.Errorf("issue: %w", err)
	}
	return token, key, nil
}

// RenewPersonalLink mints a new link for whoever holds key: the person's own machine, asking
// because the old link was lost or shared. The old link stops working; the key stays.
func (s *Store) RenewPersonalLink(ctx context.Context, key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", appenroll.ErrUnknownKey
	}
	sum := sha256.Sum256([]byte(key))
	var code string
	err := s.db.QueryRowContext(ctx, `SELECT pseudonym FROM personal_tokens WHERE key_hash = ?`,
		hex.EncodeToString(sum[:])).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return "", appenroll.ErrUnknownKey
	}
	if err != nil {
		return "", fmt.Errorf("renew: %w", err)
	}
	return s.MintPersonalToken(ctx, code)
}

// LogPersonalOpen records one open of a person's page: when, and by whom ("you" or
// "admin").
func (s *Store) LogPersonalOpen(ctx context.Context, code, role string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO personal_token_opens (pseudonym, at, role) VALUES (?, ?, ?)`,
		code, time.Now().Unix(), role)
	return err
}

// PersonalOpens is the latest opens of a person's page, newest first.
func (s *Store) PersonalOpens(ctx context.Context, code string, limit int) ([]ui.PageOpen, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT at, role FROM personal_token_opens INDEXED BY idx_personal_token_opens
WHERE pseudonym = ? ORDER BY at DESC LIMIT ?`, code, limit)
	if err != nil {
		return nil, fmt.Errorf("page opens: %w", err)
	}
	defer rows.Close()
	var out []ui.PageOpen
	for rows.Next() {
		var o ui.PageOpen
		var at int64
		if err := rows.Scan(&at, &o.Role); err != nil {
			return nil, err
		}
		o.At = time.Unix(at, 0).UTC()
		out = append(out, o)
	}
	return out, rows.Err()
}

// ResolvePersonalToken maps one bearer token to its code and stamps last-used. The lookup is by
// hash: the raw token never touches a row.
func (s *Store) ResolvePersonalToken(ctx context.Context, token string) (string, error) {
	sum := sha256.Sum256([]byte(token))
	var code string
	var revoked sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
SELECT pseudonym, revoked_at FROM personal_tokens WHERE token_hash = ?`,
		hex.EncodeToString(sum[:])).Scan(&code, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("link not valid")
	}
	if err != nil {
		return "", fmt.Errorf("resolve link: %w", err)
	}
	if revoked.Valid {
		return "", fmt.Errorf("link revoked")
	}
	_, _ = s.db.ExecContext(ctx,
		`UPDATE personal_tokens SET last_used_at = ? WHERE pseudonym = ?`, time.Now().Unix(), code)
	return code, nil
}

// ExportDB writes a consistent copy of the whole database to path (VACUUM INTO).
func (s *Store) ExportDB(ctx context.Context, path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("export path is empty")
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	// The copy contains the whole store, including identities and settings. Keep it owner-only
	// like the live database and config, regardless of the process umask.
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("export permissions: %w", err)
	}
	return nil
}
