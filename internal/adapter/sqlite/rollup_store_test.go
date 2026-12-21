// The rollup rebuild against real SQLite: the rollup acceptance on seeded data — the floor (3
// people fold into 'other', 5 name the artifact; a team of 3 has no row, 5 has one), the
// before/after comparison (2 of 3 people improve, volumes exact), service runs out of every
// people count, retry loops, idempotent rebuilds, and retention that removes raw rows only.
package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// The fixture weeks: first use in 2026-W45, four weeks on each side of it.
const (
	fixFirst = domain.Week("2026-W45")
	fixWeek  = domain.Week("2026-W45")
)

var fixCtx = context.Background()

// ts is a timestamp inside a fixture week: day 0..6 from the week's Monday, at 10:00 UTC.
func ts(t *testing.T, week domain.Week, day int) int64 {
	t.Helper()
	monday, err := rollup.Monday(week)
	if err != nil {
		t.Fatal(err)
	}
	return monday.AddDate(0, 0, day).Add(10 * time.Hour).Unix()
}

// addWeek moves a fixture week label.
func addWeek(t *testing.T, week domain.Week, n int) domain.Week {
	t.Helper()
	w, err := rollup.AddWeeks(week, n)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func mustExec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.db.ExecContext(fixCtx, query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func enroll(t *testing.T, s *Store, pseudonym, team string) {
	t.Helper()
	mustExec(t, s, `INSERT INTO enrollments (pseudonym, server_id, team, enrolled_at, status)
	VALUES (?, 'srv-test', ?, ?, 'active')`, pseudonym, team, ts(t, fixWeek, 0))
}

type loadSpec struct {
	kind, name, fileKind string
	isOrg                bool
}

// seedWeek writes one person's week: one session at day 0 with `calls` tool calls (`failed` of
// them failing), two turns totaling `cost`, optional artifact loads and one compaction. It is the
// whole raw side a person_week row is rebuilt from.
func seedWeek(t *testing.T, s *Store, week domain.Week, person string, calls, failed int, cost float64, loads ...loadSpec) string {
	t.Helper()
	sid := fmt.Sprintf("s-%s-%s", person, week)
	start := ts(t, week, 0)
	if err := s.SaveSession(fixCtx, domain.Session{
		ID: sid, Pseudonym: person, StartedAt: start, EndedAt: start + 3600,
		ActorKind: "person", Source: "otel", CommitsCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	turns := []domain.Turn{
		{SessionID: sid, TS: start + 60, Model: "claude-x", InputTokens: 1000, OutputTokens: 100,
			CostUSD: cost / 2, CostEstimated: true},
		{SessionID: sid, TS: start + 120, Model: "claude-x", InputTokens: 800, OutputTokens: 80,
			CostUSD: cost / 2},
	}
	if err := s.SaveTurns(fixCtx, turns); err != nil {
		t.Fatal(err)
	}
	callsRows := make([]domain.ToolCall, 0, calls)
	for i := 0; i < calls; i++ {
		callsRows = append(callsRows, domain.ToolCall{
			SessionID: sid, TS: start + 200 + int64(i), ToolUseID: fmt.Sprintf("%s-%d", sid, i),
			ToolName: "Bash", Succeeded: i >= failed,
		})
	}
	if err := s.SaveToolCalls(fixCtx, callsRows); err != nil {
		t.Fatal(err)
	}
	loadRows := make([]domain.ArtifactLoad, 0, len(loads))
	for _, l := range loads {
		loadRows = append(loadRows, domain.ArtifactLoad{
			SessionID: sid, TS: start + 300, Kind: l.kind, Name: l.name,
			FileKind: l.fileKind, IsOrg: l.isOrg,
		})
	}
	if err := s.SaveArtifactLoads(fixCtx, loadRows); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContextEvents(fixCtx, []domain.ContextEvent{
		{SessionID: sid, TS: start + 400, Kind: "compaction", TokensBefore: 90000, TokensAfter: 30000},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SavePolicyEvents(fixCtx, []domain.PolicyEvent{
		{SessionID: sid, TS: start + 250, ToolName: "Bash", Decision: "allow", Source: "config"},
	}); err != nil {
		t.Fatal(err)
	}
	return sid
}

// seedService writes one service run (must never count as a person).
func seedService(t *testing.T, s *Store, week domain.Week, loads ...loadSpec) {
	t.Helper()
	sid := fmt.Sprintf("s-service-%s", week)
	start := ts(t, week, 1)
	if err := s.SaveSession(fixCtx, domain.Session{
		ID: sid, Pseudonym: "svc-bot", StartedAt: start, ActorKind: "service", Source: "otel",
		Workflow: "nightly",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveToolCalls(fixCtx, []domain.ToolCall{
		{SessionID: sid, TS: start + 10, ToolUseID: sid + "-0", ToolName: "Bash", Succeeded: false},
		{SessionID: sid, TS: start + 11, ToolUseID: sid + "-1", ToolName: "Bash", Succeeded: false},
		{SessionID: sid, TS: start + 12, ToolUseID: sid + "-2", ToolName: "Bash", Succeeded: false},
	}); err != nil {
		t.Fatal(err)
	}
	loadRows := make([]domain.ArtifactLoad, 0, len(loads))
	for _, l := range loads {
		loadRows = append(loadRows, domain.ArtifactLoad{
			SessionID: sid, TS: start + 20, Kind: l.kind, Name: l.name, FileKind: l.fileKind, IsOrg: l.isOrg,
		})
	}
	if err := s.SaveArtifactLoads(fixCtx, loadRows); err != nil {
		t.Fatal(err)
	}
}

func rebuild(t *testing.T, s *Store, weeks ...domain.Week) {
	t.Helper()
	if err := s.RebuildWeeks(fixCtx, weeks); err != nil {
		t.Fatal(err)
	}
}

// dumpRollups renders every rollup row deterministically so two rebuilds can be compared.
func dumpRollups(t *testing.T, s *Store) string {
	t.Helper()
	tables := []string{"person_week", "artifact_person_week", "artifact_week", "team_week", "area_week", "version_week", "mcp_set_week", "loop_week", "repo_person_week", "artifact_first_seen"}
	out := ""
	for _, table := range tables {
		rows, err := s.db.QueryContext(fixCtx, "SELECT * FROM "+table)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			out += table + "|"
			for _, v := range vals {
				out += fmt.Sprintf("%v|", v)
			}
			out += "\n"
		}
		rows.Close()
	}
	return out
}

func TestRebuildIsIdempotent(t *testing.T) {
	s := openTestStore(t)
	enroll(t, s, "p1", "alpha")
	seedWeek(t, s, fixWeek, "p1", 10, 3, 4,
		loadSpec{kind: "command", name: "deploy-check", fileKind: "user"})
	seedService(t, s, fixWeek, loadSpec{kind: "command", name: "deploy-check", fileKind: "user"})

	rebuild(t, s, fixWeek)
	first := dumpRollups(t, s)
	rebuild(t, s, fixWeek)
	rebuild(t, s, fixWeek, fixWeek) // the same week twice in one pass is still one week
	if second := dumpRollups(t, s); second != first {
		t.Fatalf("rebuild is not idempotent:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestFloorAcceptance(t *testing.T) {
	// Acceptance: seeded 3 people using a home-grown artifact -> 'other'; 5 -> the name.
	// A team of 3 -> no row; 5 -> a row. Org artifacts and built-ins are always named.
	s := openTestStore(t)
	home := loadSpec{kind: "command", name: "deploy-check", fileKind: "user"}
	builtin := loadSpec{kind: "command", name: "Compact", fileKind: "builtin"}
	org := loadSpec{kind: "skill", name: "review-bot", fileKind: "org", isOrg: true}

	people := []string{"p1", "p2", "p3", "p4", "p5"}
	for i, p := range people {
		team := "alpha" // alpha keeps three active people in the first phase
		if i >= 3 {
			team = "beta"
		}
		enroll(t, s, p, team)
		// All five use the org and builtin names; only the first three load the home one.
		loads := []loadSpec{builtin, org}
		if i < 3 {
			loads = append(loads, home)
		}
		seedWeek(t, s, fixWeek, p, 5, 1, 2, loads...)
	}
	rebuild(t, s, fixWeek)

	reach, err := s.Reach(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	rows := rollup.Artifacts(reach, rollup.DefaultMinGroupSize)
	got := map[string]domain.ArtifactRow{}
	for _, r := range rows {
		got[r.Artifact] = r
	}
	if r, ok := got["deploy-check"]; ok {
		t.Errorf("3 people home-grown artifact must fold to 'other', got named: %+v", r)
	}
	other, ok := got[rollup.ScopeOther]
	if !ok {
		t.Fatalf("no 'other' row: %+v", rows)
	}
	if other.Folded != 1 || other.People != 3 {
		t.Errorf("other = %+v, want 1 folded name with its largest group of 3", other)
	}
	if _, ok := got["review-bot"]; !ok {
		t.Errorf("org artifact must stay named below the floor: %+v", rows)
	}
	if r, ok := got["Compact"]; !ok || r.Scope != rollup.ScopeBuiltin {
		t.Errorf("builtin must stay named below the floor: %+v", rows)
	}

	// The team of 3 has no row at all.
	teamRows, err := s.TeamWeeks(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if got := rollup.Teams(teamRows, rollup.DefaultMinGroupSize); len(got) != 0 {
		t.Errorf("team of 3 must have no row, got %+v", got)
	}

	// Two more people join the home artifact and the team: 5 names it, 5 shows the team. Teams
	// are a label on enrollments, so the assignment is an update — never a new directory.
	for _, p := range []string{"p4", "p5"} {
		mustExec(t, s, `UPDATE enrollments SET team = 'alpha' WHERE pseudonym = ?`, p)
		sid := fmt.Sprintf("s-%s-%s-extra", p, fixWeek)
		start := ts(t, fixWeek, 2)
		if err := s.SaveSession(fixCtx, domain.Session{
			ID: sid, Pseudonym: p, StartedAt: start, ActorKind: "person", Source: "otel",
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveArtifactLoads(fixCtx, []domain.ArtifactLoad{
			{SessionID: sid, TS: start + 10, Kind: home.kind, Name: home.name, FileKind: home.fileKind},
		}); err != nil {
			t.Fatal(err)
		}
	}
	rebuild(t, s, fixWeek)

	reach, err = s.Reach(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	rows = rollup.Artifacts(reach, rollup.DefaultMinGroupSize)
	named := false
	for _, r := range rows {
		if r.Artifact == "deploy-check" {
			named = true
			if r.People != 5 {
				t.Errorf("named artifact people = %d, want 5", r.People)
			}
		}
	}
	if !named {
		t.Errorf("5 people must name the home-grown artifact: %+v", rows)
	}

	teamRows, err = s.TeamWeeks(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	teams := rollup.Teams(teamRows, rollup.DefaultMinGroupSize)
	if len(teams) != 1 || teams[0].Team != "alpha" || teams[0].People != 5 {
		t.Errorf("team of 5 must have a row: %+v", teams)
	}
}

func TestServiceRunsAreNeverPeople(t *testing.T) {
	s := openTestStore(t)
	enroll(t, s, "p1", "alpha")
	home := loadSpec{kind: "command", name: "deploy-check", fileKind: "user"}
	seedWeek(t, s, fixWeek, "p1", 6, 2, 3, home)
	seedService(t, s, fixWeek, home)
	rebuild(t, s, fixWeek)

	reach, err := s.Reach(fixCtx, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range reach {
		if r.Artifact != "deploy-check" {
			continue
		}
		if r.People != 1 {
			t.Errorf("artifact people = %d, want 1 (the service run is not a person)", r.People)
		}
		if r.Sessions != 1 {
			t.Errorf("artifact sessions = %d, want 1", r.Sessions)
		}
		if r.Uses != 1 {
			t.Errorf("artifact uses = %d, want 1", r.Uses)
		}
	}

	fleet, err := s.FleetSeries(fixCtx, fixWeek, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet) != 1 || fleet[0].People != 1 {
		t.Fatalf("fleet = %+v, want 1 person", fleet)
	}
	if fleet[0].ToolCalls != 6 || fleet[0].FailedCalls != 2 {
		t.Errorf("fleet calls = %d/%d, want 6/2 (service calls excluded)",
			fleet[0].ToolCalls, fleet[0].FailedCalls)
	}

	// And no person_week row exists for the service pseudonym.
	rows, err := s.PersonWeeks(fixCtx, "svc-bot", fixWeek, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Errorf("service run produced a person row: %+v", rows)
	}
}

func TestLoopsAndCompactionsAreCounted(t *testing.T) {
	s := openTestStore(t)
	enroll(t, s, "p1", "")
	sid := fmt.Sprintf("s-p1-%s-loops", fixWeek)
	start := ts(t, fixWeek, 0)
	if err := s.SaveSession(fixCtx, domain.Session{
		ID: sid, Pseudonym: "p1", StartedAt: start, ActorKind: "person", Source: "otel",
	}); err != nil {
		t.Fatal(err)
	}
	// In call order: 3x Bash fail (one loop), 2x Read fail (not a loop), 4x Bash fail (one loop),
	// 1x Bash ok (breaks nothing), then fail/fail interleaved with Read (no loop).
	seq := []struct {
		tool string
		ok   bool
	}{
		{"Bash", false}, {"Bash", false}, {"Bash", false}, // loop 1
		{"Read", false}, {"Read", false}, // no loop
		{"Bash", false}, {"Bash", false}, {"Bash", false}, {"Bash", false}, // loop 2
		{"Bash", true},
		{"Bash", false}, {"Read", false}, {"Bash", false}, // interleaved: no loop
	}
	calls := make([]domain.ToolCall, 0, len(seq))
	for i, c := range seq {
		calls = append(calls, domain.ToolCall{
			SessionID: sid, TS: start + int64(i), ToolUseID: fmt.Sprintf("%s-%d", sid, i),
			ToolName: c.tool, Succeeded: c.ok,
		})
	}
	if err := s.SaveToolCalls(fixCtx, calls); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveContextEvents(fixCtx, []domain.ContextEvent{
		{SessionID: sid, TS: start + 100, Kind: "compaction"},
		{SessionID: sid, TS: start + 101, Kind: "compaction"},
		{SessionID: sid, TS: start + 102, Kind: "model_switch"},
	}); err != nil {
		t.Fatal(err)
	}
	rebuild(t, s, fixWeek)

	rows, err := s.PersonWeeks(fixCtx, "p1", fixWeek, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("person rows = %+v", rows)
	}
	got := rows[0]
	if got.Loops != 2 {
		t.Errorf("loops = %d, want 2 (runs of >=3 consecutive same-tool failures)", got.Loops)
	}
	if got.Compactions != 2 {
		t.Errorf("compactions = %d, want 2", got.Compactions)
	}
	if got.ToolCalls != len(seq) {
		t.Errorf("tool calls = %d, want %d", got.ToolCalls, len(seq))
	}
}

func TestBeforeAfterAcceptance(t *testing.T) {
	// Acceptance: before/after on a seeded artifact returns the expected direction for 2 of 3
	// people and the correct volumes. The artifact is org-owned (always named); every person
	// first uses it in 2026-W45, which is excluded from both windows.
	s := openTestStore(t)
	artifactLoad := loadSpec{kind: "command", name: "review-bot", fileKind: "org", isOrg: true}

	type person struct {
		name             string
		beforeFailedEach int // failed calls per week in W41..W44
		afterFailedEach  int // failed calls per week in W46..W49
	}
	people := []person{
		{"pa", 10, 2}, // 50 -> 10 per 100: improves
		{"pb", 8, 4},  // 40 -> 20: improves
		{"pc", 2, 8},  // 10 -> 40: worsens
	}
	const callsEach = 20
	const costEach = 4.0

	for _, p := range people {
		enroll(t, s, p.name, "")
		for _, offset := range []int{-4, -3, -2, -1, 1, 2, 3, 4} {
			week := addWeek(t, fixFirst, offset)
			failed := p.beforeFailedEach
			if offset > 0 {
				failed = p.afterFailedEach
			}
			seedWeek(t, s, week, p.name, callsEach, failed, costEach)
		}
		// The first-use week itself: distinctive numbers that must appear nowhere in the windows.
		seedWeek(t, s, fixFirst, p.name, callsEach, 0, 99, artifactLoad)
	}
	rebuild(t, s,
		addWeek(t, fixFirst, -4), addWeek(t, fixFirst, -3), addWeek(t, fixFirst, -2),
		addWeek(t, fixFirst, -1), fixFirst,
		addWeek(t, fixFirst, 1), addWeek(t, fixFirst, 2), addWeek(t, fixFirst, 3),
		addWeek(t, fixFirst, 4))

	got, err := s.BeforeAfter(fixCtx, "review-bot", "command")
	if err != nil {
		t.Fatal(err)
	}
	if got.People != 3 || len(got.Points) != 3 {
		t.Fatalf("n = %d, points = %d, want 3: %+v", got.People, len(got.Points), got)
	}
	improved := 0
	for _, p := range got.Points {
		if p.FailedPer100After < p.FailedPer100Before {
			improved++
		}
	}
	if improved != 2 {
		t.Errorf("improved = %d people, want 2 of 3", improved)
	}
	// Volumes: 3 people x 4 weeks x 20 calls on each side, and exactly the seeded failures.
	if got.Volumes.ToolCallsBefore != 240 || got.Volumes.ToolCallsAfter != 240 {
		t.Errorf("tool call volumes = %d / %d, want 240 / 240",
			got.Volumes.ToolCallsBefore, got.Volumes.ToolCallsAfter)
	}
	if got.Volumes.FailedBefore != 4*(10+8+2) || got.Volumes.FailedAfter != 4*(2+4+8) {
		t.Errorf("failed volumes = %d / %d, want 80 / 56",
			got.Volumes.FailedBefore, got.Volumes.FailedAfter)
	}
	if got.Volumes.CostUSDBefore != 12*costEach || got.Volumes.CostUSDAfter != 12*costEach {
		t.Errorf("cost volumes = %.0f / %.0f, want 48 / 48",
			got.Volumes.CostUSDBefore, got.Volumes.CostUSDAfter)
	}
	// The first-use week (0 failed, $99) is excluded from both windows.
	if got.Volumes.CostUSDBefore == 0 || got.Volumes.FailedAfter == 0 {
		t.Error("windows are empty")
	}

	// The comparison reads the rollups, never raw: raw can be trimmed and it still answers.
	if _, err := s.TrimRaw(fixCtx, ts(t, addWeek(t, fixFirst, 4), 6)); err != nil {
		t.Fatal(err)
	}
	again, err := s.BeforeAfter(fixCtx, "review-bot", "command")
	if err != nil {
		t.Fatal(err)
	}
	if again.People != 3 || again.Volumes.ToolCallsBefore != 240 {
		t.Errorf("before/after after the trim = %+v, want the same answer", again.Volumes)
	}
}

func TestEmptyPseudonymDoesNotCountAsPerson(t *testing.T) {
	s := openTestStore(t)
	enroll(t, s, "p-person", "alpha")
	start := ts(t, fixWeek, 0)
	// A hook can arrive before the OTLP batch that carries the pseudonym. That session has no
	// person yet and must not become a nameless person in the fleet rollup.
	if err := s.SaveSession(fixCtx, domain.Session{
		ID: "hook-only", Source: "hook", StartedAt: start,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSession(fixCtx, domain.Session{
		ID: "person-session", Pseudonym: "p-person", Source: "otel", StartedAt: start,
	}); err != nil {
		t.Fatal(err)
	}
	rebuild(t, s, fixWeek)

	fleet, err := s.FleetSeries(fixCtx, fixWeek, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet) != 1 || fleet[0].People != 1 {
		t.Fatalf("fleet = %+v, want one week with one person", fleet)
	}
}

func TestRetentionRemovesOnlyRawRows(t *testing.T) {
	// Acceptance: retention removes only raw rows; a rollup from day 91 still answers the page.
	now := time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC)
	old := rollup.WeekOf(now.AddDate(0, 0, -100)) // 100 days back: past the 90-day cut-off
	recent := rollup.WeekOf(now.AddDate(0, 0, -10))

	s := openTestStore(t)
	enroll(t, s, "p1", "alpha")
	seedWeek(t, s, old, "p1", 8, 3, 5, loadSpec{kind: "command", name: "deploy-check", fileKind: "user"})
	seedWeek(t, s, recent, "p1", 8, 3, 5, loadSpec{kind: "command", name: "deploy-check", fileKind: "user"})
	rebuild(t, s, old, recent)

	oldRollups := dumpRollups(t, s)

	// The builder's retention pass with the clock standing at `now`.
	b := rollup.NewBuilder(s, fixedClock{now}, s)
	if _, err := b.Tick(fixCtx); err != nil {
		t.Fatal(err)
	}

	// Raw rows past the cut-off are gone; the recent ones stay.
	for table, col := range map[string]string{
		"sessions": "started_at", "turns": "ts", "tool_calls": "ts",
		"artifact_loads": "ts", "context_events": "ts", "policy_events": "ts",
	} {
		var n int
		cut := now.AddDate(0, 0, -rollup.DefaultRetentionDays).Unix()
		if err := s.db.QueryRowContext(fixCtx,
			"SELECT COUNT(*) FROM "+table+" WHERE "+col+" < ?", cut).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s: %d rows older than the cut-off survived retention", table, n)
		}
		if err := s.db.QueryRowContext(fixCtx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Errorf("%s: retention removed rows it should have kept", table)
		}
	}

	// Every rollup is exactly what it was before the trim...
	if after := dumpRollups(t, s); after != oldRollups {
		t.Errorf("retention touched rollups:\nbefore:\n%s\nafter:\n%s", oldRollups, after)
	}
	// ...and the page for the day-91 week still answers from them.
	fleet, err := s.FleetSeries(fixCtx, old, old)
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet) != 1 || fleet[0].ToolCalls != 8 || fleet[0].FailedCalls != 3 || fleet[0].People != 1 {
		t.Errorf("rollup from day 91 = %+v, want the seeded week", fleet)
	}
	reach, err := s.Reach(fixCtx, old)
	if err != nil {
		t.Fatal(err)
	}
	if len(reach) != 1 || reach[0].Artifact != "deploy-check" || reach[0].People != 1 {
		t.Errorf("artifact reach from day 91 = %+v", reach)
	}
}

// fixedClock stands in for port.Clock in the retention test.
type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }
