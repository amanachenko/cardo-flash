// The benchmark: seed 1M and 10M raw rows, then prove the page contract at scale — every
// page query is a covering SEARCH, page queries stay under their budgets (200 ms at 1M, 300 ms at
// 10M), and one full rollup rebuild stays under 5 s at 1M. Run it with:
//
//	CARDO_FLASH_BENCH_ROWS=1000000  CARDO_FLASH_BENCH_OUT=bench-1m.md  go test ./internal/adapter/sqlite -run TestBenchmarkReport -v -timeout 30m
//	CARDO_FLASH_BENCH_ROWS=10000000 CARDO_FLASH_BENCH_OUT=bench-10m.md go test ./internal/adapter/sqlite -run TestBenchmarkReport -v -timeout 60m
//
// The markdown it writes is committed in BENCH.md at the repository root.
package sqlite

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// benchSeeds are pure-SQL row generators: one recursive CTE per table, deterministic values from
// the row number. Generating inside SQLite keeps the seed out of the benchmark's way (no
// parameter marshaling) and makes the shapes reproducible run to run.
func benchSeed(t *testing.T, s *Store, rows int) (map[string]int, time.Duration) {
	t.Helper()
	// 240 people, 26 weeks, 25 artifacts, 8 teams, one service run in 40.
	const (
		people    = 240
		artifacts = 25
		weeks     = 26
	)
	// One session carries 4 turns, 5 tool calls, 2 artifact loads and half a context and policy
	// event: ~12.5 rows per session overall.
	sessions := rows / 125 * 10

	counts := map[string]int{}
	start := time.Now()
	stmts := []struct {
		table string
		sql   string
	}{
		{"enrollments", fmt.Sprintf(`
INSERT INTO enrollments (pseudonym, server_id, team, enrolled_at, status)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT 'bench-p' || i, 'srv-bench', CASE WHEN i %% %d = 0 THEN '' ELSE 'bench-t' || (i %% 8) END,
       bench_now - 86400, 'active' FROM seq`, people, people/8)},
		{"sessions", fmt.Sprintf(`
INSERT INTO sessions (session_id, pseudonym, team, started_at, ended_at, app_version, actor_kind, workflow, source, commits_count, prs_count)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT 'bench-s' || i, 'bench-p' || ((i %% %d) + 1), NULL,
       bench_now - ((i %% %d) * 86400) + ((i %% 20) * 3600),
       bench_now - ((i %% %d) * 86400) + ((i %% 20) * 3600) + 3600,
       '2.1.317', CASE WHEN i %% 40 = 0 THEN 'service' ELSE 'person' END,
       CASE WHEN i %% 40 = 0 THEN 'nightly' ELSE NULL END,
       'otel', i %% 3, i %% 2 FROM seq`, sessions, people, weeks*7, weeks*7)},
		{"turns", fmt.Sprintf(`
INSERT INTO turns (session_id, ts, prompt_id, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated, unpriced, duration_ms)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT 'bench-s' || ((i %% %d) + 1), bench_now - ((i %% %d) * 86400) + (i %% 86400),
       'bench-t' || i, 'claude-x', 1000 + (i %% 900), 100 + (i %% 200),
       4000 + (i %% 3000), 500 + (i %% 400), 0.01 * (i %% 7), i %% 3, 0, 1000 + (i %% 5000)
FROM seq`, sessions*4, sessions, weeks*7)},
		{"tool_calls", fmt.Sprintf(`
INSERT INTO tool_calls (session_id, ts, tool_use_id, tool_name, succeeded, duration_ms, is_edit, denied, permission_wait_ms)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT 'bench-s' || ((i %% %d) + 1), bench_now - ((i %% %d) * 86400) + (i %% 86400),
       'bench-u' || i, 'tool-' || (i %% 12), CASE WHEN i %% 4 = 0 THEN 0 ELSE 1 END,
       200 + (i %% 3000),
       CASE WHEN i %% 5 = 0 THEN 1 ELSE 0 END, 0, CASE WHEN i %% 9 = 0 THEN 1500 ELSE 0 END
FROM seq`, sessions*5, sessions, weeks*7)},
		{"artifact_loads", fmt.Sprintf(`
INSERT INTO artifact_loads (session_id, ts, kind, name, file_kind, load_reason, is_org)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT 'bench-s' || ((i %% %d) + 1), bench_now - ((i %% %d) * 86400) + (i %% 86400),
       CASE i %% 3 WHEN 0 THEN 'skill' WHEN 1 THEN 'command' ELSE 'instructions' END,
       'bench-art-' || (i %% %d),
       CASE WHEN i %% 25 < 3 THEN 'builtin' WHEN i %% 25 < 6 THEN 'org' ELSE 'user' END,
       'start', CASE WHEN i %% 25 >= 3 AND i %% 25 < 6 THEN 1 ELSE 0 END
FROM seq`, sessions*2, sessions, weeks*7, artifacts)},
		{"context_events", fmt.Sprintf(`
INSERT INTO context_events (session_id, ts, kind, tokens_before, tokens_after, cache_read_tokens, cache_write_tokens, cost_usd)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT 'bench-s' || ((i %% %d) + 1), bench_now - ((i %% %d) * 86400) + (i %% 86400),
       CASE WHEN i %% 2 = 0 THEN 'compaction' ELSE 'model_switch' END,
       90000, 30000, 4000, 500, 0.02
FROM seq`, sessions/2, sessions, weeks*7)},
		{"policy_events", fmt.Sprintf(`
INSERT INTO policy_events (session_id, ts, tool_name, decision, source, wait_ms)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT 'bench-s' || ((i %% %d) + 1), bench_now - ((i %% %d) * 86400) + (i %% 86400),
       'tool-' || (i %% 12), 'allow', 'config', i %% 900
FROM seq`, sessions/2, sessions, weeks*7)},
		// delivery_week is the delivery rollup; seeding it directly lets the Delivery page
		// query be benchmarked before that rebuild exists.
		{"delivery_week", fmt.Sprintf(`
INSERT INTO delivery_week (week, repo, commits, prs_opened, prs_merged, median_merge_hours, reverted, claude_assisted, cost_usd, sessions)
WITH RECURSIVE seq(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < %d)
SELECT '2026-W' || printf('%%02d', 20 + (i %% %d)), 'bench-host/org/repo-' || (i %% 5),
       i %% 40, i %% 7, i %% 6, 2 + (i %% 48), i %% 3, i %% 20, 0.5 * (i %% 10), i %% 30
FROM seq`, 5*weeks, weeks)},
	}
	now := int(time.Now().UTC().Truncate(24 * time.Hour).Unix())
	for _, st := range stmts {
		sql := "WITH bench_now AS (SELECT " + fmt.Sprint(now) + " AS ts) " +
			strings.ReplaceAll(st.sql, "bench_now", "(SELECT ts FROM bench_now)")
		if _, err := s.db.ExecContext(context.Background(), sql); err != nil {
			t.Fatalf("seed %s: %v", st.table, err)
		}
		var n int
		if err := s.db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+st.table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		counts[st.table] = n
	}
	if _, err := s.db.ExecContext(context.Background(), `ANALYZE`); err != nil {
		t.Fatal(err)
	}
	return counts, time.Since(start)
}

func dbSize(t *testing.T, path string) int64 {
	t.Helper()
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Stat(path + suffix)
		if err != nil {
			continue
		}
		total += info.Size()
	}
	return total
}

// addWeeks moves a bench week label.
func addWeeks(t *testing.T, w domain.Week, n int) domain.Week {
	t.Helper()
	out, err := rollup.AddWeeks(w, n)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

type queryTiming struct {
	name    string
	samples []time.Duration
	plan    []string
	rows    int
}

func (q queryTiming) p50() time.Duration { return q.samples[len(q.samples)/2] }
func (q queryTiming) max() time.Duration {
	m := q.samples[0]
	for _, s := range q.samples {
		if s > m {
			m = s
		}
	}
	return m
}

// benchRunQuery times one page query shape end to end (prepare + execute + drain) and captures
// its plan with representative arguments. The measurement includes result decoding, which is
// what the page waits for.
func benchRunQuery(t *testing.T, s *Store, name, sql string, planArgs []any, run func() (int, error)) queryTiming {
	t.Helper()
	q := queryTiming{name: name, plan: planLines(t, s, sql, planArgs...)}
	if _, err := run(); err != nil { // warm up + prove the query executes
		t.Fatalf("%s: %v", name, err)
	}
	for i := 0; i < 15; i++ {
		start := time.Now()
		n, err := run()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		q.samples = append(q.samples, time.Since(start))
		q.rows = n
	}
	sort.Slice(q.samples, func(i, j int) bool { return q.samples[i] < q.samples[j] })
	return q
}

func TestBenchmarkReport(t *testing.T) {
	rows := 0
	if v := os.Getenv("CARDO_FLASH_BENCH_ROWS"); v != "" {
		fmt.Sscanf(v, "%d", &rows)
	}
	if rows == 0 {
		t.Skip("set CARDO_FLASH_BENCH_ROWS=1000000 (or 10000000) to run the benchmark")
	}

	dbPath := filepath.Join(t.TempDir(), "bench.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()

	var report strings.Builder
	machine := runtime.GOOS + "/" + runtime.GOARCH
	if out, err := os.ReadFile("/proc/loadavg"); err == nil {
		machine += ", load " + strings.TrimSpace(strings.Fields(string(out))[0])
	} else if out, err := exec.Command("sysctl", "-n", "vm.loadavg").Output(); err == nil {
		// macOS: "{ 4.90 5.30 6.10 }" — the 1-minute average is the budget's context.
		fields := strings.Fields(strings.TrimSpace(string(out)))
		if len(fields) >= 2 {
			machine += ", load " + fields[1]
		} else {
			machine += fmt.Sprintf(", %d cores", runtime.NumCPU())
		}
	} else {
		machine += fmt.Sprintf(", %d cores", runtime.NumCPU())
	}
	report.WriteString(fmt.Sprintf("### %s raw rows — %s\n\n", human(rows), time.Now().UTC().Format("2006-01-02 15:04 UTC")))
	report.WriteString(fmt.Sprintf("- machine: %s\n", machine))

	counts, seedTime := benchSeed(t, s, rows)
	total := 0
	for _, n := range counts {
		total += n
	}
	report.WriteString(fmt.Sprintf("- seed: %d rows in %s (", total, seedTime.Round(time.Millisecond)))
	parts := []string{}
	for table, n := range counts {
		parts = append(parts, fmt.Sprintf("%s %s", human(n), table))
	}
	sort.Strings(parts)
	report.WriteString(strings.Join(parts, ", "))
	report.WriteString(fmt.Sprintf("); db %s after ANALYZE\n", human64(dbSize(t, dbPath))))

	// The rollup rebuild over every open week (retention 0: no week is frozen).
	if err := s.Set(ctx, "retention_days", "0", "bench"); err != nil {
		t.Fatal(err)
	}
	b := rollup.NewBuilder(s, fixedClock{time.Now()}, s)
	start := time.Now()
	weeks, err := b.RebuildAll(ctx)
	rebuildTime := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	rebuildBudget := ""
	if rows >= 1_000_000 && rows < 10_000_000 {
		if rebuildTime > 5*time.Second {
			rebuildBudget = " — FAIL (budget 5 s at 1M)"
		} else {
			rebuildBudget = " — PASS (budget 5 s at 1M)"
		}
	}
	report.WriteString(fmt.Sprintf("- rollup rebuild: %s for %d weeks%s\n",
		rebuildTime.Round(time.Millisecond), weeks, rebuildBudget))
	report.WriteString(fmt.Sprintf("- rollup sizes: person_week %s, artifact_person_week %s, artifact_week %s, team_week %s\n\n",
		count(t, s, "person_week"), count(t, s, "artifact_person_week"),
		count(t, s, "artifact_week"), count(t, s, "team_week")))

	// Every page query UI.md reads, measured and planned.
	lastWeek := rollup.WeekOf(time.Now())
	firstWeek, err := rollup.AddWeeks(lastWeek, -11)
	if err != nil {
		t.Fatal(err)
	}
	_ = firstWeek
	timings := []queryTiming{
		benchRunQuery(t, s, "overview week (FleetSeries)", fleetSeries,
			[]any{string(lastWeek), string(lastWeek)}, func() (int, error) {
				out, err := s.FleetSeries(ctx, lastWeek, lastWeek)
				return len(out), err
			}),
		benchRunQuery(t, s, "overview sparkline 12 weeks (FleetSeries)", fleetSeries,
			[]any{string(firstWeek), string(lastWeek)}, func() (int, error) {
				out, err := s.FleetSeries(ctx, firstWeek, lastWeek)
				return len(out), err
			}),
		benchRunQuery(t, s, "artifacts week (ArtifactReach)", artifactReach,
			[]any{string(lastWeek), string(lastWeek)}, func() (int, error) {
				out, err := s.Reach(ctx, lastWeek)
				return len(out), err
			}),
		benchRunQuery(t, s, "artifact detail reach 8 weeks (ArtifactReachSeries)", artifactReachSeries,
			[]any{"bench-art-3", "skill", string(addWeeks(t, lastWeek, -7)), string(lastWeek)}, func() (int, error) {
				from, _ := rollup.AddWeeks(lastWeek, -7)
				out, err := s.ReachSeries(ctx, "bench-art-3", "skill", from, lastWeek)
				return len(out), err
			}),
		benchRunQuery(t, s, "artifact first seen (ArtifactFirstSeen)", artifactFirstSeen,
			[]any{"bench-art-3", "skill"}, func() (int, error) {
				q := New(s.db)
				_, err := q.ArtifactFirstSeen(ctx, ArtifactFirstSeenParams{ArtName: ns("bench-art-3"), ArtKind: ns("skill")})
				return 1, err
			}),
		benchRunQuery(t, s, "before/after first uses (ArtifactFirstUses)", artifactFirstUses,
			[]any{"bench-art-3", "skill"}, func() (int, error) {
				out, err := s.FirstUses(ctx, "bench-art-3", "skill")
				return len(out), err
			}),
		benchRunQuery(t, s, "/me + before/after windows (PersonWeekSeries)", personWeekSeries,
			[]any{string(firstWeek), string(lastWeek), "bench-p1"}, func() (int, error) {
				out, err := s.PersonWeeks(ctx, "bench-p1", firstWeek, lastWeek)
				return len(out), err
			}),
		benchRunQuery(t, s, "before/after full comparison (Compare)", artifactFirstUses,
			[]any{"bench-art-3", "skill"}, func() (int, error) {
				ba, err := s.BeforeAfter(ctx, "bench-art-3", "skill")
				return ba.People, err
			}),
		benchRunQuery(t, s, "teams week (TeamWeeks)", teamWeeks,
			[]any{string(lastWeek), string(lastWeek)}, func() (int, error) {
				out, err := s.TeamWeeks(ctx, lastWeek)
				return len(out), err
			}),
		benchRunQuery(t, s, "delivery week (Delivery)", delivery,
			[]any{string(lastWeek), string(lastWeek)}, func() (int, error) {
				out, err := s.Delivery(ctx, lastWeek)
				return len(out), err
			}),
		benchRunQuery(t, s, "enrollments summary (EnrollmentsSummary)", enrollmentsSummary,
			[]any{string(lastWeek), string(lastWeek)}, func() (int, error) {
				_, err := New(s.db).EnrollmentsSummary(ctx, EnrollmentsSummaryParams{
					FromWeek: ns(string(lastWeek)), ToWeek: ns(string(lastWeek)),
				})
				return 1, err
			}),
		benchRunQuery(t, s, "team roster (TeamRoster)", teamRoster, nil, func() (int, error) {
			out, err := New(s.db).TeamRoster(ctx)
			return len(out), err
		}),
	}

	budget := 200 * time.Millisecond
	if rows >= 10_000_000 {
		budget = 300 * time.Millisecond
	}
	report.WriteString(fmt.Sprintf("#### Page queries (budget %s; each figure is the median of 15 runs, warm cache)\n\n", budget))
	report.WriteString("| query | p50 | max | rows | verdict |\n|---|---|---|---|---|\n")
	verdicts := []string{}
	for _, q := range timings {
		verdict := "PASS"
		if q.max() > budget {
			verdict = "FAIL"
		}
		verdicts = append(verdicts, q.name+": "+verdict)
		report.WriteString(fmt.Sprintf("| %s | %s | %s | %d | %s |\n",
			q.name, q.p50().Round(time.Microsecond), q.max().Round(time.Microsecond), q.rows, verdict))
	}

	report.WriteString("\n#### EXPLAIN QUERY PLAN (every page query)\n")
	for _, q := range timings {
		report.WriteString(fmt.Sprintf("\n`%s`\n\n```\n", q.name))
		for _, line := range q.plan {
			report.WriteString(line + "\n")
		}
		report.WriteString("```\n")
	}

	// Retention trim cost (informational; retention runs in the 10-minute tick).
	trimBefore := time.Now().AddDate(0, 0, -90).Unix()
	start = time.Now()
	trimmed, err := s.TrimRaw(ctx, trimBefore)
	if err != nil {
		t.Fatal(err)
	}
	trimTime := time.Since(start)
	report.WriteString(fmt.Sprintf("\n#### Retention trim (informational)\n\n- delete raw rows older than 90 days: %s (%d rows removed); rollups untouched\n",
		trimTime.Round(time.Millisecond), trimmed.Rows["turns"]+trimmed.Rows["tool_calls"]+
			trimmed.Rows["artifact_loads"]+trimmed.Rows["context_events"]+
			trimmed.Rows["policy_events"]+trimmed.Rows["sessions"]))

	report.WriteString("\n#### Budget verdicts\n\n")
	for _, v := range verdicts {
		report.WriteString("- " + v + "\n")
	}

	out := report.String()
	t.Log("\n" + out)
	if path := os.Getenv("CARDO_FLASH_BENCH_OUT"); path != "" {
		if !filepath.IsAbs(path) {
			// The test runs in internal/adapter/sqlite; the report belongs at the repo root.
			path = filepath.Join("..", "..", "..", path)
		}
		if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
	}
}

func human(n int) string { return human64(int64(n)) }
func human64(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprintf("%d", n)
}

func count(t *testing.T, s *Store, table string) string {
	t.Helper()
	var n int64
	if err := s.db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return human64(n)
}
