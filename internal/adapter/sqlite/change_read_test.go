package sqlite

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// A recorded change compares the sessions it touched in the weeks before it with the weeks after,
// beside the same people's other sessions; the change's own week counts on neither side. One
// artifact's sessions come from artifact_person_week, one repository's from the sessions that
// committed there (repo_person_week), and the organization's CLAUDE.md touches every session.
func TestChangeSidesReadEachScope(t *testing.T) {
	s := openTestStore(t)
	dc := loadSpec{kind: "command", name: "deploy-check", fileKind: "user"}
	before, at, after := addWeek(t, fixWeek, -2), fixWeek, addWeek(t, fixWeek, 2)
	enroll(t, s, "p1", "checkout")
	enroll(t, s, "p2", "checkout")
	seedWeek(t, s, before, "p1", 40, 8, 1, dc)
	plainSession(t, s, before, "p1", 30, 6)
	seedWeek(t, s, at, "p1", 100, 50, 1, dc) // the change's own week: on neither side
	seedWeek(t, s, after, "p1", 40, 2, 1, dc)
	plainSession(t, s, after, "p1", 30, 6)
	plainSession(t, s, before, "p2", 25, 5)
	plainSession(t, s, after, "p2", 25, 1)
	for _, w := range []domain.Week{before, at, after} {
		mustExec(t, s, `INSERT INTO commits (sha, repo, pseudonym, authored_at, session_id, claude_assisted, source) VALUES (?, 'example/api', 'p1', ?, ?, 1, 'git')`,
			"sha-"+string(w), ts(t, w, 0)+100, "s-p1-"+string(w))
	}
	rebuild(t, s, before, at, after)

	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM repo_person_week WHERE repo = 'example/api'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("repo_person_week rows = %d (%v), want one per week p1 committed", n, err)
	}
	b := [2]domain.Week{addWeek(t, at, -4), addWeek(t, at, -1)}
	a := [2]domain.Week{addWeek(t, at, 1), addWeek(t, at, 4)}
	for _, c := range []struct {
		name  string
		scope domain.ChangeScope
	}{
		{"artifact", domain.ChangeScope{Kind: "command", Name: "deploy-check"}},
		{"repository", domain.ChangeScope{Repo: "example/api"}},
	} {
		got, err := s.ChangeSides(fixCtx, c.scope, b, a)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 {
			t.Fatalf("%s: rows = %+v, want p1 only", c.name, got)
		}
		g := got[0]
		if g.InBefore.Calls != 40 || g.InBefore.Failed != 8 || g.InAfter.Calls != 40 || g.InAfter.Failed != 2 ||
			g.OutBefore.Calls != 30 || g.OutBefore.Failed != 6 || g.OutAfter.Calls != 30 || g.OutAfter.Failed != 6 {
			t.Errorf("%s: sides = %+v", c.name, g)
		}
	}
	got, err := s.ChangeSides(fixCtx, domain.ChangeScope{}, b, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].InBefore.Calls != 70 || got[0].InAfter.Failed != 8 || got[0].OutBefore.Calls != 0 || got[1].InBefore.Calls != 25 {
		t.Errorf("every session: %+v, want p1 (70 calls before) and p2, with nothing outside", got)
	}
}
