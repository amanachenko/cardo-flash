package sqlite

// The denied tools come back with the people behind each, so a page can fold a tool that few
// people had denied: an MCP tool names its server, and a home-grown server can name the one
// person who runs it.

import (
	"context"
	"fmt"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestFrictionCountsThePeopleBehindEachDeniedTool(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	week := domain.Week("2026-W45")
	from, _, err := rollup.WeekRange(week)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	deny := func(session, tool string, at int64) {
		exec(`INSERT INTO policy_events (session_id, ts, tool_name, decision, source, wait_ms) VALUES (?, ?, ?, 'deny', 'user', 0)`, session, at, tool)
	}
	for i := 1; i <= 6; i++ {
		exec(`INSERT INTO sessions (session_id, pseudonym, started_at, ended_at, app_version, actor_kind, source, commits_count, prs_count) VALUES (?, ?, ?, ?, '2.1.320', 'person', 'otel', 0, 0)`,
			fmt.Sprintf("s%d", i), fmt.Sprintf("p%d", i), from+60, from+7200)
	}
	for i := 1; i <= 5; i++ {
		deny(fmt.Sprintf("s%d", i), "Bash", from+int64(100*i))
	}
	for i := 0; i < 3; i++ {
		deny("s6", "mcp__plugin_sam_notes__write", from+int64(1000+i))
	}

	f, err := s.Friction(ctx, week)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]domain.NamedCount{}
	for _, d := range f.DeniedTools {
		got[d.Name] = d
	}
	if b := got["Bash"]; b.Count != 5 || b.People != 5 {
		t.Errorf("Bash = %+v, want 5 denials by 5 people", b)
	}
	if m := got["mcp__plugin_sam_notes__write"]; m.Count != 3 || m.People != 1 {
		t.Errorf("one person's MCP tool = %+v, want 3 denials by 1 person", m)
	}
	shown := rollup.DeniedTools(f.DeniedTools, 5, 6)
	if len(shown) != 2 || shown[0].Name != "Bash" || shown[1].Name != "other (below 5 people)" || shown[1].Count != 3 {
		t.Errorf("shown = %+v, want Bash, then the one person's tool folded into other", shown)
	}
}

// Prompted counts the decisions a person made at a permission prompt (tool_decision source
// user_*, stored as "user"), with no PermissionRequest hook: a rule's or auto mode's decision is
// not a prompt, and neither is an "ask" row an older enrollment's hook left.
func TestFrictionCountsThePromptsAPersonAnswered(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	week := domain.Week("2026-W45")
	from, _, err := rollup.WeekRange(week)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO sessions (session_id, pseudonym, started_at, ended_at, app_version, actor_kind, source, commits_count, prs_count) VALUES ('s1', 'p1', ?, ?, '2.1.320', 'person', 'otel', 0, 0)`, from+60, from+7200)
	exec(`INSERT INTO sessions (session_id, pseudonym, started_at, ended_at, app_version, actor_kind, source, commits_count, prs_count) VALUES ('svc', '', ?, ?, '2.1.320', 'service', 'otel', 0, 0)`, from+60, from+7200)
	policy := func(session, decision, source string, at int64) {
		exec(`INSERT INTO policy_events (session_id, ts, tool_name, decision, source, wait_ms) VALUES (?, ?, 'Bash', ?, ?, 0)`, session, at, decision, source)
	}
	policy("s1", "allow", "user", from+100) // yes
	policy("s1", "deny", "user", from+110)  // no
	policy("s1", "allow", "user", from+120) // yes, and don't ask again
	policy("s1", "allow", "config", from+130)
	policy("s1", "allow", "auto", from+140)
	policy("s1", "ask", "", from+150)        // an older enrollment's PermissionRequest hook
	policy("svc", "allow", "user", from+160) // not a person's session

	f, err := s.Friction(ctx, week)
	if err != nil {
		t.Fatal(err)
	}
	if f.Prompted != 3 {
		t.Errorf("Prompted = %d, want the 3 decisions a person made at a prompt", f.Prompted)
	}
	if f.Decisions != 5 {
		t.Errorf("Decisions = %d, want 5 (the ask row and the service session are not decisions of a person)", f.Decisions)
	}
}
