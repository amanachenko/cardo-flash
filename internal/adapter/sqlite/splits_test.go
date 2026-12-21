package sqlite

import (
	"fmt"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// plainSession writes a second session for a person in a week, with no artifact loads: the
// "without" side of a with/without split.
func plainSession(t *testing.T, s *Store, week domain.Week, person string, calls, failed int) {
	t.Helper()
	sid := fmt.Sprintf("plain-%s-%s", person, week)
	start := ts(t, week, 2)
	if err := s.SaveSession(fixCtx, domain.Session{ID: sid, Pseudonym: person, StartedAt: start, EndedAt: start + 600, ActorKind: "person", Source: "otel"}); err != nil {
		t.Fatal(err)
	}
	rows := make([]domain.ToolCall, 0, calls)
	for i := 0; i < calls; i++ {
		rows = append(rows, domain.ToolCall{SessionID: sid, TS: start + 10 + int64(i), ToolUseID: fmt.Sprintf("%s-%d", sid, i), ToolName: "Bash", Succeeded: i >= failed})
	}
	if err := s.SaveToolCalls(fixCtx, rows); err != nil {
		t.Fatal(err)
	}
}

// A with/without split compares one person's sessions that used the artifact with their other
// sessions in the same week. Someone who used it in every session has no "without" and no row,
// and no row carries a pseudonym.
func TestSessionSplitsCompareTheSamePersonInTheSameWeek(t *testing.T) {
	s := openTestStore(t)
	dc := loadSpec{kind: "command", name: "deploy-check", fileKind: "user"}
	enroll(t, s, "p1", "checkout")
	seedWeek(t, s, fixWeek, "p1", 40, 2, 1, dc)
	plainSession(t, s, fixWeek, "p1", 30, 6)
	enroll(t, s, "p2", "checkout")
	seedWeek(t, s, fixWeek, "p2", 25, 1, 1, dc) // always with it
	enroll(t, s, "p3", "checkout")
	plainSession(t, s, fixWeek, "p3", 50, 5) // never with it
	rebuild(t, s, fixWeek)

	got, err := s.SessionSplits(fixCtx, "deploy-check", "command", fixWeek, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("splits = %+v, want one row", got)
	}
	w, o := got[0].With, got[0].Without
	if w.Calls != 40 || w.Failed != 2 || w.Sessions != 1 || o.Calls != 30 || o.Failed != 6 || o.Sessions != 1 || got[0].Weeks != 1 {
		t.Errorf("split = %+v, want 40 calls (2 failed) in 1 session with it, 30 (6 failed) in 1 without, 1 week", got[0])
	}
	if w.Unrecorded || o.Unrecorded {
		t.Error("a week rebuilt now has its loops recorded per artifact")
	}
}

// A week rolled up before loops, compactions and starting context were kept per artifact has them
// NULL: the split says so instead of reading them as zero.
func TestSessionSplitsMarkWeeksWithoutLoopsUnrecorded(t *testing.T) {
	s := openTestStore(t)
	dc := loadSpec{kind: "command", name: "deploy-check", fileKind: "user"}
	enroll(t, s, "p1", "checkout")
	seedWeek(t, s, fixWeek, "p1", 40, 2, 1, dc)
	plainSession(t, s, fixWeek, "p1", 30, 6)
	rebuild(t, s, fixWeek)
	if _, err := s.db.Exec(`UPDATE artifact_person_week SET loops = NULL, compactions = NULL, context_start_tokens = NULL`); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionSplits(fixCtx, "deploy-check", "command", fixWeek, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].With.Unrecorded || !got[0].Without.Unrecorded || got[0].With.Calls != 40 {
		t.Fatalf("splits = %+v, want one row with both sides unrecorded and the calls kept", got)
	}
}
