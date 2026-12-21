// The page reads that live beside the generated page queries (ui_read.go) get the same
// contract: a covering SEARCH, never a scan. Two statements — the enrollments summary the
// Settings screen counts with, and the /me bearer-token lookup — plus the tiny-table reads whose
// scan is bounded and documented.
package sqlite

import (
	"context"
	"strings"
	"testing"
)

// uiReadSQL is the hand-written SQL behind the screens. The enrollment summary is the same
// shape as the generated EnrollmentsSummary; the token lookup resolves one bearer token.
var uiReadSQL = []struct {
	name string
	sql  string
	args []any
}{
	{"enrollmentSummary", `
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
WHERE status > ''`, []any{"2026-W45"}},
	{"resolvePersonalToken", `
SELECT pseudonym, revoked_at FROM personal_tokens WHERE token_hash = ?`, []any{"deadbeef"}},
}

// TestUIReadPlansAreSearches proves the reads cannot fall into a scan of a raw or rollup
// table; the config-size tables (settings, rollouts, personal_tokens) are bounded by the
// enrolled population and are the only tables allowed a scan.
func TestUIReadPlansAreSearches(t *testing.T) {
	s := openTestStore(t)
	enroll(t, s, "p1", "alpha")
	seedWeek(t, s, fixWeek, "p1", 4, 1, 2,
		loadSpec{kind: "command", name: "review-bot", fileKind: "org", isOrg: true})
	rebuild(t, s, fixWeek)
	mustExec(t, s, `INSERT INTO personal_tokens (pseudonym, token_hash, created_at) VALUES ('p1', 'deadbeef', 1)`)

	for _, q := range uiReadSQL {
		lines := planLines(t, s, q.sql, q.args...)
		if len(lines) == 0 {
			t.Errorf("%s: no plan rows", q.name)
			continue
		}
		for _, line := range lines {
			for _, big := range []string{"person_week", "turns", "tool_calls", "sessions", "artifact_", "team_week", "delivery_week", "enrollments"} {
				if strings.Contains(line, "SCAN ") && strings.Contains(line, big) {
					t.Errorf("%s: scan of %s in the plan: %q\nfull plan: %v", q.name, big, line, lines)
				}
			}
		}
		if q.name == "resolvePersonalToken" {
			joined := strings.Join(lines, " | ")
			if !strings.Contains(joined, "idx_personal_tokens_hash") {
				t.Errorf("resolvePersonalToken does not use idx_personal_tokens_hash: %v", lines)
			}
		}
	}
}

// TestPersonalTokenLookupIsAPointRead is the behavioral half: one token resolves to one code and
// touches no other row (the /me page can return no other person's figures).
func TestPersonalTokenLookupIsAPointRead(t *testing.T) {
	s := openTestStore(t)
	enroll(t, s, "p1", "alpha")
	enroll(t, s, "p2", "beta")
	ctx := context.Background()
	raw1, err := s.MintPersonalToken(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MintPersonalToken(ctx, "p2"); err != nil {
		t.Fatal(err)
	}
	code, err := s.ResolvePersonalToken(ctx, raw1)
	if err != nil {
		t.Fatal(err)
	}
	if code != "p1" {
		t.Errorf("resolved %q, want p1", code)
	}
	if _, err := s.ResolvePersonalToken(ctx, "not-a-token"); err == nil {
		t.Error("an unknown token resolved")
	}
}
