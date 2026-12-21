// The page-query contract: every query a screen uses carries the volumes its rates are
// computed from, is pinned to its page-shaped covering index, and cannot degrade into a table
// scan. A page query that drops its volume column, loses its INDEXED BY, or acquires a SCAN fails
// here before it reaches a screen.
package sqlite

import (
	"context"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// pageVolumeColumns is the volume manifest: the columns every page query must keep returning,
// named by their generated field names. The screen computes each rate from these counts, so a
// rate without its volume is a bug the query must make impossible.
var pageVolumeColumns = map[any][]string{
	FleetSeriesRow{}: {
		"People", "Sessions", "Turns", "ToolCalls", "FailedCalls", "Loops", "Compactions",
		"Commits", "Prs", "CostUsd", "CostEstimatedUsd",
	},
	ArtifactWeek{}: {
		"People", "Sessions", "Uses",
	},
	PersonWeek{}: {
		"Sessions", "ActiveDays", "Turns", "ToolCalls", "FailedCalls", "Loops", "Compactions",
		"Commits", "Prs", "CostUsd", "CostEstimatedUsd", "ContextStartTokens", "PermissionWaitMs",
	},
	TeamWeek{}: {
		"People", "Sessions", "ToolCalls", "FailedCalls", "Loops", "Compactions",
	},
	VersionWeek{}: {
		"People", "Sessions", "Requests", "ToolCalls", "Edits",
	},
	AreaWeek{}: {
		"People", "Sessions", "ToolCalls", "FailedCalls", "Loops", "Compactions",
	},
	DeliveryWeek{}: {
		"Commits", "PrsOpened", "PrsMerged", "Reverted", "ClaudeAssisted", "Sessions", "CostUsd",
	},
	EnrollmentsSummaryRow{}: {
		"Enrolled", "Active", "Removed", "EnrolledNoData", "Teams",
	},
	TeamRosterRow{}: {
		"Sessions",
	},
}

func TestPageQueriesCarryTheirVolumeColumns(t *testing.T) {
	for row, cols := range pageVolumeColumns {
		typ := reflect.TypeOf(row)
		have := map[string]bool{}
		for i := 0; i < typ.NumField(); i++ {
			have[typ.Field(i).Name] = true
		}
		for _, col := range cols {
			if !have[col] {
				t.Errorf("%s lost its volume column %q — a rate without its volume is not a metric",
					typ.Name(), col)
			}
		}
	}
}

func TestRosterNeverSelectsCostOrFailures(t *testing.T) {
	// The roster exists to assign teams, not to evaluate people (ENTITIES.md; UI.md /settings).
	typ := reflect.TypeOf(TeamRosterRow{})
	for i := 0; i < typ.NumField(); i++ {
		name := strings.ToLower(typ.Field(i).Name)
		for _, banned := range []string{"cost", "failed", "tool", "loop", "token", "spend", "efficien"} {
			if strings.Contains(name, banned) {
				t.Errorf("TeamRosterRow.%s selects %q — the roster shows code, team, last seen and sessions only",
					typ.Field(i).Name, banned)
			}
		}
	}
}

// TestGeneratedQueriesMatchTheirPlaceholders is the sqlc regression guard: sqlc v1.31.1 silently
// dropped parameters from BETWEEN sqlc.arg() AND sqlc.arg() (a 4-placeholder query generated a
// 2-argument call), which would bind NULLs at runtime. Every generated call must pass exactly as
// many arguments as its statement has placeholders.
func TestGeneratedQueriesMatchTheirPlaceholders(t *testing.T) {
	src, err := os.ReadFile("queries.sql.go")
	if err != nil {
		t.Fatal(err)
	}
	reConst := regexp.MustCompile("(?s)const (\\w+) = `(.*?)`\\n")
	reCall := regexp.MustCompile("(?:Query(?:Row)?Context|ExecContext)\\(ctx, (\\w+)((?:,[^)]*)?)\\)")
	argsOf := map[string]string{}
	for _, m := range reCall.FindAllStringSubmatch(string(src), -1) {
		argsOf[m[1]] = m[2]
	}
	found := 0
	for _, m := range reConst.FindAllStringSubmatch(string(src), -1) {
		name, sql := m[1], m[2]
		args, ok := argsOf[name]
		if !ok {
			t.Errorf("query %s has no call site", name)
			continue
		}
		found++
		want := strings.Count(sql, "?")
		got := len(regexp.MustCompile(`arg\.\w+`).FindAllString(args, -1))
		if got == 0 && strings.TrimSpace(args) != "" {
			// sqlc passes a single scalar parameter directly (for example tokenHash), not as
			// an arg struct. Count the call's commas in that case.
			got = strings.Count(args, ",")
		}
		if want != got {
			t.Errorf("query %s: %d placeholders but %d arguments — %q", name, want, got, args)
		}
	}
	// 10 page queries, the enrollment upsert, five invite queries, thirteen adoption and
	// Overview widget queries, and two Overview story queries.
	if found != 33 {
		t.Errorf("checked %d generated queries, want all 33", found)
	}
}

// pageQuerySQL is every query a screen reads through, with sample arguments of the right count.
var pageQuerySQL = []struct {
	name string
	sql  string
	args []any
}{
	{"fleetSeries", fleetSeries, []any{"2026-W40", "2026-W45"}},
	{"artifactReach", artifactReach, []any{"2026-W45", "2026-W45"}},
	{"artifactReachSeries", artifactReachSeries, []any{"review-bot", "command", "2026-W38", "2026-W45"}},
	{"artifactFirstSeen", artifactFirstSeen, []any{"review-bot", "command"}},
	{"artifactFirstUses", artifactFirstUses, []any{"review-bot", "command"}},
	{"personWeekSeries", personWeekSeries, []any{"2026-W38", "2026-W45", "p1"}},
	{"teamWeeks", teamWeeks, []any{"2026-W45", "2026-W45"}},
	{"areaWeeks", areaWeeks, []any{"2026-W45", "2026-W45"}},
	{"versionWeeks", versionWeeks, []any{"2026-W45", "2026-W45"}},
	{"delivery", delivery, []any{"2026-W45", "2026-W45"}},
	{"enrollmentsSummary", enrollmentsSummary, []any{"2026-W45", "2026-W45"}},
	{"teamRoster", teamRoster, nil},
}

// planLines returns the EXPLAIN QUERY PLAN detail lines for one statement.
func planLines(t *testing.T, s *Store, query string, args ...any) []string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, detail)
	}
	return out
}

// TestPageQueryPlansAreCoveringSearches proves no page query can fall into a full scan: every
// table access is a SEARCH through a covering index (no table lookup, no SCAN of a raw or rollup
// table), which is what keeps every page query cheap at 1M rows and at 10M.
func TestPageQueryPlansAreCoveringSearches(t *testing.T) {
	s := openTestStore(t)
	// A little real data so the planner sees non-empty tables (an empty table can flip plans).
	enroll(t, s, "p1", "alpha")
	seedWeek(t, s, fixWeek, "p1", 4, 1, 2,
		loadSpec{kind: "command", name: "review-bot", fileKind: "org", isOrg: true})
	rebuild(t, s, fixWeek)
	mustExec(t, s, `INSERT INTO delivery_week (week, repo, commits, prs_opened, prs_merged,
		median_merge_hours, reverted, claude_assisted, cost_usd, sessions)
		VALUES (?, 'host/org/repo', 3, 1, 1, 4.5, 0, 2, 6.0, 2)`, string(fixWeek))

	for _, q := range pageQuerySQL {
		lines := planLines(t, s, q.sql, q.args...)
		if len(lines) == 0 {
			t.Errorf("%s: no plan rows", q.name)
			continue
		}
		searches := 0
		covering := 0
		for _, line := range lines {
			if strings.Contains(line, "SCAN ") {
				t.Errorf("%s: full scan in the page plan: %q\nfull plan: %v", q.name, line, lines)
			}
			if strings.Contains(line, "SEARCH ") {
				searches++
				// "USING COVERING INDEX" (the pinned index) or "USING AUTOMATIC COVERING
				// INDEX" (an ephemeral one the join builds): both are index-only seeks with no
				// table lookup. Anything else means the row is fetched from the table.
				if !strings.Contains(line, "COVERING INDEX") {
					t.Errorf("%s: seek without a covering index: %q", q.name, line)
				}
				if strings.Contains(line, "USING COVERING INDEX") {
					covering++
				}
			}
		}
		if searches == 0 {
			t.Errorf("%s: no index search in the plan: %v", q.name, lines)
		}
		if covering == 0 {
			t.Errorf("%s: no pinned covering index in the plan: %v", q.name, lines)
		}
	}
}

// TestPageMetricsCarryVolumesFromSeededData is the behavioral side of the manifest: the numbers a
// screen renders come with the counts they were computed from.
func TestPageMetricsCarryVolumesFromSeededData(t *testing.T) {
	s := openTestStore(t)
	enroll(t, s, "p1", "alpha")
	for _, offset := range []int{-4, -2, -1, 1, 2, 4} {
		week := addWeek(t, fixFirst, offset)
		seedWeek(t, s, week, "p1", 20, 5, 8)
	}
	seedWeek(t, s, fixWeek, "p1", 20, 5, 8,
		loadSpec{kind: "command", name: "review-bot", fileKind: "org", isOrg: true})
	rebuild(t, s, addWeek(t, fixFirst, -4), addWeek(t, fixFirst, -2), addWeek(t, fixFirst, -1),
		fixWeek, addWeek(t, fixFirst, 1), addWeek(t, fixFirst, 2), addWeek(t, fixFirst, 4))

	metrics, err := s.Overview(context.Background(), fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]domain.Metric{}
	for _, m := range metrics {
		byName[m.Name] = m
	}
	if byName["failed"].Volume != 20 || byName["failed"].Value != 25 {
		t.Errorf("failed = %+v, want 25 per 100 of 20 calls", byName["failed"])
	}
	if byName["spend"].Volume == 0 || byName["cpc"].Volume == 0 {
		t.Errorf("spend/cpc without volumes: %+v", metrics)
	}

	person, err := s.PersonWeek(context.Background(), "p1", fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range person {
		if m.Name == "failed" && m.Volume != 20 {
			t.Errorf("/me failed volume = %.0f, want 20", m.Volume)
		}
		if m.Name == "context_start" && m.Value != 1000 {
			// seedWeek's first turn: 1000 input tokens, no cache columns — the starting context.
			t.Errorf("/me context_start = %.0f, want 1000", m.Value)
		}
	}

	ba, err := s.BeforeAfter(context.Background(), "review-bot", "command")
	if err != nil {
		t.Fatal(err)
	}
	if ba.People != 1 {
		t.Fatalf("before/after people = %d, want 1", ba.People)
	}
	for _, m := range append(append([]domain.Metric{}, ba.Before...), ba.After...) {
		if m.Volume == 0 {
			t.Errorf("before/after rate without its volume: %+v", m)
		}
	}
}

// TestQueriesArePinnedToTheirIndexes: the INDEXED BY contract itself — a page query that loses
// its pin can silently start using a different index when the schema grows.
func TestQueriesArePinnedToTheirIndexes(t *testing.T) {
	src, err := os.ReadFile("queries.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	re := regexp.MustCompile(`-- name: (\w+) :(?:one|many)\n(.*?)(?:\n\n|\z)`)
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		name, body := m[1], m[2]
		if name == "TeamRoster" || name == "EnrollmentsSummary" {
			continue // composed of subqueries; their tables are pinned inside
		}
		if !strings.Contains(body, "INDEXED BY") {
			t.Errorf("page query %s lost its INDEXED BY pin", name)
		}
	}
}

var _ = rollup.DefaultMinGroupSize // keep the import honest for the shared fixture helpers
