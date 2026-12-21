package sqlite

// The ingest write side against real SQLite: how a session seen again is merged, how a tool call
// seen from both sides becomes one row, and what the health line records.

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "cardo-flash.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSaveSessionMergesAcrossRequests(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// The hook path first: receive clock, no pseudonym yet.
	if err := s.SaveSession(ctx, domain.Session{
		ID: "sess-1", Source: "hook", StartedAt: 200, EndedAt: 250,
		CommitsCount: 2,
	}); err != nil {
		t.Fatal(err)
	}
	// Then OTLP: the better source wins, the earliest start wins, the end moves forward only,
	// the pseudonym lands once, and delta counters add up.
	if err := s.SaveSession(ctx, domain.Session{
		ID: "sess-1", Pseudonym: "pseudo-1", Source: "otel", StartedAt: 100,
		AppVersion: "2.1.317", ActorKind: "person", CommitsCount: 3,
	}); err != nil {
		t.Fatal(err)
	}
	// A later hook touch must not undo any of it.
	if err := s.SaveSession(ctx, domain.Session{
		ID: "sess-1", Source: "hook", StartedAt: 900,
	}); err != nil {
		t.Fatal(err)
	}

	got := readSession(t, s, "sess-1")
	if got.Pseudonym != "pseudo-1" || got.Source != "otel" || got.StartedAt != 100 ||
		got.EndedAt != 250 || got.CommitsCount != 5 || got.AppVersion != "2.1.317" {
		t.Errorf("merged session = %+v", got)
	}
	if got.ActorKind != "person" {
		t.Errorf("actor_kind = %q, want person", got.ActorKind)
	}
}

func TestSaveSessionServiceLabelIsSticky(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.SaveSession(ctx, domain.Session{ID: "s", ActorKind: "service", Workflow: "nightly", Source: "otel", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(ctx, domain.Session{ID: "s", ActorKind: "person", Source: "otel", StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	got := readSession(t, s, "s")
	if got.ActorKind != "service" || got.Workflow != "nightly" {
		t.Errorf("session = %+v, want the service label to stick", got)
	}
}

func TestSaveToolCallsMergesBothSides(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	// The decision side first: a denial with a wait.
	if err := s.SaveToolCalls(ctx, []domain.ToolCall{{
		SessionID: "s", ToolUseID: "toolu_1", ToolName: "Bash", TS: 100,
		Denied: true, PermissionWaitMS: 5000,
	}}); err != nil {
		t.Fatal(err)
	}
	// The result side: the same call ran and failed slowly.
	if err := s.SaveToolCalls(ctx, []domain.ToolCall{{
		SessionID: "s", ToolUseID: "toolu_1", ToolName: "Bash", TS: 90,
		DurationMS: 1200,
	}}); err != nil {
		t.Fatal(err)
	}
	// A different call with no tool_use_id stays its own row.
	if err := s.SaveToolCalls(ctx, []domain.ToolCall{{
		SessionID: "s", ToolName: "Read", TS: 300, Succeeded: true, IsEdit: false,
	}}); err != nil {
		t.Fatal(err)
	}

	rows := readToolCalls(t, s, "s")
	if len(rows) != 2 {
		t.Fatalf("tool_calls = %d rows, want 2 (one merged, one bare)", len(rows))
	}
	merged := rows[0]
	if merged.ToolUseID != "toolu_1" || merged.TS != 90 || !merged.Denied ||
		merged.PermissionWaitMS != 5000 || merged.DurationMS != 1200 {
		t.Errorf("merged call = %+v, want the earliest ts and every fact kept", merged)
	}
}

func TestNoteBatchRecordsTheHealthLine(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.NoteBatch(ctx, "hook", 1000, 7, false); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteBatch(ctx, "hook", 1001, 0, true); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"ingest.last_hook_at":     "1001",
		"ingest.last_reject_at":   "1001",
		"ingest.rejected_batches": "1",
		"ingest.hook_events":      "7",
	} {
		got, err := s.Get(ctx, key)
		if err != nil || got != want {
			t.Errorf("setting %s = %q (%v), want %q", key, got, err, want)
		}
	}
}

// A team upload or an export changes no setting, and still leaves a row in the audit.
func TestNoteAuditsActionsThatChangeNoSetting(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.Note(ctx, "teams_csv", "uploaded", "admin"); err != nil {
		t.Fatal(err)
	}
	rows := queryRows(t, s, `SELECT key || ' ' || new_value, actor FROM settings_audit`)
	if len(rows) != 1 || rows[0][0] != "teams_csv uploaded" || rows[0][1] != "admin" {
		t.Errorf("settings_audit = %v, want one teams_csv row by admin", rows)
	}
}

func TestSettingsSetAuditsAndRedactsSecrets(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.Set(ctx, "git_token", "super-secret", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, "git_token", "", "owner"); err != nil {
		t.Fatal(err)
	}
	rows := queryRows(t, s, `SELECT old_value, new_value FROM settings_audit ORDER BY id`)
	if len(rows) != 2 || rows[0][0] != "unset" || rows[0][1] != "set" || rows[1][0] != "set" || rows[1][1] != "unset" {
		t.Errorf("settings_audit = %v, want the secret shown only as set/unset", rows)
	}
	for _, r := range queryRows(t, s, `SELECT old_value, new_value FROM settings_audit`) {
		for _, v := range r {
			if v == "super-secret" {
				t.Error("the secret value reached the audit")
			}
		}
	}
}

func TestSettingsAuditRedactsAdminToken(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const raw = "admin-token-that-must-not-reach-audit"
	if err := s.Set(ctx, "admin_token", raw, "owner"); err != nil {
		t.Fatal(err)
	}
	for _, r := range queryRows(t, s, `SELECT old_value, new_value FROM settings_audit WHERE key = 'admin_token'`) {
		for _, v := range r {
			if strings.Contains(v, raw) {
				t.Fatal("the admin token reached settings_audit")
			}
		}
	}
}

// ---- row readers ----------------------------------------------------------------------------

func readSession(t *testing.T, s *Store, id string) domain.Session {
	t.Helper()
	var got domain.Session
	var ended any
	err := s.db.QueryRowContext(context.Background(), `
SELECT session_id, pseudonym, COALESCE(team, ''), started_at, ended_at, COALESCE(app_version, ''),
       actor_kind, COALESCE(workflow, ''), source, commits_count, prs_count
FROM sessions WHERE session_id = ?`, id).
		Scan(&got.ID, &got.Pseudonym, &got.Team, &got.StartedAt, &ended, &got.AppVersion,
			&got.ActorKind, &got.Workflow, &got.Source, &got.CommitsCount, &got.PRsCount)
	if err != nil {
		t.Fatalf("read session %s: %v", id, err)
	}
	if ended != nil {
		got.EndedAt = ended.(int64)
	}
	return got
}

func readToolCalls(t *testing.T, s *Store, session string) []domain.ToolCall {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), `
SELECT ts, tool_use_id, tool_name, succeeded, duration_ms, is_edit, denied, permission_wait_ms
FROM tool_calls WHERE session_id = ? ORDER BY id`, session)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []domain.ToolCall
	for rows.Next() {
		var c domain.ToolCall
		var useID, toolName any
		var duration, wait any
		if err := rows.Scan(&c.TS, &useID, &toolName, &c.Succeeded, &duration, &c.IsEdit, &c.Denied, &wait); err != nil {
			t.Fatal(err)
		}
		c.ToolUseID, _ = useID.(string)
		c.ToolName, _ = toolName.(string)
		c.DurationMS, _ = duration.(int64)
		c.PermissionWaitMS, _ = wait.(int64)
		out = append(out, c)
	}
	return out
}

func queryRows(t *testing.T, s *Store, query string) [][]string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out [][]string
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			t.Fatal(err)
		}
		out = append(out, []string{a, b})
	}
	return out
}
