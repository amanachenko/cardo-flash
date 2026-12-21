package httpd

// The test environment: a real SQLite store seeded with rollup rows (the screens read
// rollups only — the rollup package owns the raw->rollup rebuild and tests it), the real UI routes,
// and fakes only where a collaborator belongs to another package (the delivery view, pricing status).

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	adaptermcp "github.com/amanachenko/cardo-flash/internal/adapter/mcp"
	"github.com/amanachenko/cardo-flash/internal/adapter/pricing"
	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform"
)

// fixedClock stands still so week arithmetic is deterministic (2026-W45).
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

var testNow = time.Date(2026, time.November, 5, 12, 0, 0, 0, time.UTC) // 2026-W45

const (
	testWeek   = domain.Week("2026-W45")
	testToken  = "admin-token-for-tests"
	testPseudo = "aaaa1111code"
)

// fakeHasher maps an address to a stable code; the UI treats codes as opaque.
type fakeHasher struct{}

func (fakeHasher) Hash(actorID string) (string, error) { return "code-" + actorID, nil }

// fakePricing reports the price table's status (the pricing adapter tests it).
type fakePricing struct{ st pricing.Status }

func (f fakePricing) Status(context.Context) pricing.Status { return f.st }

// fakeDelivery serves the delivery view the test wants (the delivery package assembles and tests it).
type fakeDelivery struct{ v *delivery.View }

func (f fakeDelivery) View(context.Context, domain.Week) (delivery.View, error) { return *f.v, nil }

// env is one wired server against one seeded database.
type env struct {
	t     *testing.T
	store *sqlite.Store
	mux   *http.ServeMux
	del   fakeDelivery
	dir   string
	demo  DemoInfo // set before wire() to make this a demo stack
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	store, err := sqlite.Open(dir + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	e := &env{t: t, store: store, dir: dir}
	e.del = fakeDelivery{v: &delivery.View{Week: testWeek, RevertNote: delivery.RevertNote, Rows: []delivery.Row{}}}
	e.mux = http.NewServeMux()
	e.wire()
	return e
}

func (e *env) wire() {
	RegisterUI(e.mux, UIDeps{
		Fetch: e.store, Enroll: e.store, Settings: e.store, Rollouts: e.store,
		Links: e.store, Invites: e.store, Teams: e.store, Exporter: e.store, Hasher: fakeHasher{},
		Delivery: e.del, Pricing: fakePricing{st: pricing.Status{Source: "bundled", Rows: 20, LastSyncAt: testNow.Unix() - 7200}},
		Clock: fixedClock{t: testNow},
		Cfg: platform.Config{Bind: "127.0.0.1", Port: 8080, ServerID: "srv_test",
			AdminToken: testToken, EnrollToken: "old-enroll-token", DataDir: e.dir},
		Version: "test-version",
		Demo:    e.demo,
		MCP: adaptermcp.New(adaptermcp.Deps{
			Fetch: e.store, Enroll: e.store, Settings: e.store, Delivery: e.del, Rollouts: e.store,
			Clock: fixedClock{t: testNow}, Version: "test-version",
		}).Handler(),
	})
}

// get performs an admin GET with the admin cookie.
func (e *env) get(path string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: testToken})
	e.mux.ServeHTTP(rec, req)
	return rec
}

// postForm performs an admin form write (POST + token).
func (e *env) postForm(path string, form map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: adminCookieName, Value: testToken})
	first := true
	for k, v := range form {
		if first {
			req.URL.RawQuery = k + "=" + v
			first = false
			continue
		}
		req.URL.RawQuery += "&" + k + "=" + v
	}
	e.mux.ServeHTTP(rec, req)
	return rec
}

// raw runs a request without any auth, for the negative cases.
func (e *env) raw(req *http.Request) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func (e *env) mustExec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.store.DB().Exec(sql, args...); err != nil {
		e.t.Fatalf("seed %q: %v", sql, err)
	}
}

// enroll seeds one enrollment row (code, team).
func (e *env) enroll(code, team string) {
	e.mustExec(`INSERT INTO enrollments (pseudonym, server_id, team, enrolled_at, last_seen_at, status)
		VALUES (?, 'srv_test', ?, ?, ?, 'active')`, code, nullIfEmpty(team), testNow.Add(-30*24*time.Hour).Unix(), testNow.Add(-3600).Unix())
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// personWeek seeds one person's week in the person rollup.
func (e *env) personWeek(week domain.Week, code string, sessions, turns, calls, failed, loops, comp int, cost, costEst float64, commits, prs int) {
	e.mustExec(`INSERT INTO person_week (pseudonym, week, sessions, active_days, turns,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
		cost_usd, cost_estimated_usd, tool_calls, failed_calls, loops, compactions,
		permission_wait_ms, context_start_tokens, commits, prs)
		VALUES (?, ?, ?, 3, ?, 1000, 200, 500, 100, ?, ?, ?, ?, ?, ?, 0, 18000, ?, ?)`,
		code, string(week), sessions, turns, cost, costEst, calls, failed, loops, comp, commits, prs)
}

// artifactWeek seeds one artifact's week in the reach rollup.
func (e *env) artifactWeek(week domain.Week, name, kind string, isOrg, isBuiltin bool, people, sessions, uses, teams int, firstWeek domain.Week) {
	e.mustExec(`INSERT INTO artifact_week (week, artifact, kind, is_org, is_builtin, people, sessions, uses, teams, first_week)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		string(week), name, kind, boolInt(isOrg), boolInt(isBuiltin), people, sessions, uses, teams, string(firstWeek))
}

func (e *env) firstSeen(name, kind string, firstWeek domain.Week, isOrg, isBuiltin bool) {
	e.mustExec(`INSERT INTO artifact_first_seen (artifact, kind, first_week, is_org, is_builtin)
		VALUES (?, ?, ?, ?, ?)`, name, kind, string(firstWeek), boolInt(isOrg), boolInt(isBuiltin))
}

// artifactPersonWeek seeds one person's artifact week — the before/after source.
func (e *env) artifactPersonWeek(week domain.Week, name, kind, code string, uses, sessions, calls, failed int, cost float64) {
	e.mustExec(`INSERT INTO artifact_person_week (week, artifact, kind, pseudonym, uses, sessions, turns, tool_calls, failed_calls, cost_usd)
		VALUES (?, ?, ?, ?, ?, ?, 10, ?, ?, ?)`,
		string(week), name, kind, code, uses, sessions, calls, failed, cost)
}

func (e *env) teamWeek(week domain.Week, team string, people, sessions int) {
	e.mustExec(`INSERT INTO team_week (week, team, people, sessions, cost_usd, tool_calls, failed_calls, loops, compactions)
		VALUES (?, ?, ?, ?, 10.0, 100, 2, 1, 1)`, string(week), team, people, sessions)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// seedSmall is the three-person week: everyone below the floor of five, every home-grown name
// folds into 'other', and no team has a row.
func (e *env) seedSmall() {
	for _, code := range []string{"aaaa1111code", "bbbb2222code", "cccc3333code"} {
		e.enroll(code, "Platform")
	}
	for w := domain.Week("2026-W38"); ; {
		for _, code := range []string{"aaaa1111code", "bbbb2222code", "cccc3333code"} {
			if w == testWeek {
				e.personWeek(w, code, 4, 40, 30, 2, 1, 1, 12.5, 3.0, 2, 1)
			} else {
				e.personWeek(w, code, 3, 20, 20, 3, 1, 1, 9.0, 2.0, 1, 0)
			}
		}
		if w == testWeek {
			break
		}
		w = shiftWeek(w, 1)
	}
	// One home-grown artifact used by all three: below the floor, it folds into 'other'.
	e.firstSeen("deploy-check", "skill", "2026-W38", false, false)
	for w := domain.Week("2026-W38"); ; {
		e.artifactWeek(w, "deploy-check", "skill", false, false, 3, 5, 12, 2, "2026-W38")
		for _, code := range []string{"aaaa1111code", "bbbb2222code", "cccc3333code"} {
			e.artifactPersonWeek(w, "deploy-check", "skill", code, 4, 2, 10, 2, 1.5)
		}
		if w == testWeek {
			break
		}
		w = shiftWeek(w, 1)
	}
	e.teamWeek(testWeek, "Platform", 3, 12)
}

// seedFull is the designed full week: eight people, a named org artifact at the floor, a
// home-grown name above it, one below it, and delivery rows with real rates.
func (e *env) seedFull() {
	codes := []string{"aaaa1111code", "bbbb2222code", "cccc3333code", "dddd4444code",
		"eeee5555code", "ffff6666code", "gggg7777code", "hhhh8888code"}
	for i, code := range codes {
		team := "Platform"
		if i >= 5 {
			team = "Data"
		}
		e.enroll(code, team)
	}
	weeks := allWeeks("2026-W34", testWeek)
	for _, w := range weeks {
		for i, code := range codes {
			failed := 5 - i%3
			e.personWeek(w, code, 6, 60, 50, failed, 2, 1, 21.0, 6.0, 3, 1)
		}
		e.artifactWeek(w, "/review", "command", true, false, 8, 16, 40, 2, "2026-W34")
		e.artifactWeek(w, "Explore", "subagent", false, true, 8, 16, 30, 2, "2026-W34")
		e.artifactWeek(w, "test-writer", "subagent", false, false, 6, 10, 20, 2, "2026-W36")
		e.artifactWeek(w, "deploy-check", "skill", false, false, 3, 5, 9, 2, "2026-W38")
		e.teamWeek(w, "Platform", 5, 30)
		e.teamWeek(w, "Data", 3, 18)
	}
	e.firstSeen("/review", "command", "2026-W34", true, false)
	e.firstSeen("Explore", "subagent", "2026-W34", false, true)
	e.firstSeen("test-writer", "subagent", "2026-W36", false, false)
	e.firstSeen("deploy-check", "skill", "2026-W38", false, false)
	// Before/after points: three people first used test-writer in W38 with windows on both sides.
	for _, code := range codes[:3] {
		for _, w := range allWeeks("2026-W34", testWeek) {
			e.artifactPersonWeek(w, "test-writer", "subagent", code, 2, 3, 25, 2, 2.5)
		}
	}
	*e.del.v = fullDeliveryView()
}

// fullDeliveryView is the delivery view a fully synced week produces (shapes pinned by the delivery package's
// acceptance; assembled here as a fixture).
func fullDeliveryView() delivery.View {
	return delivery.View{
		Week: testWeek, RevertNote: delivery.RevertNote,
		Summary: delivery.Summary{
			Commits:          delivery.Measure{Name: "commits", Value: 146, Volume: 312, VolumeLabel: "sessions", Unit: "count"},
			PROpened:         delivery.Measure{Name: "prs_opened", Value: 27, Volume: 27, VolumeLabel: "PRs opened", Unit: "count"},
			PRMerged:         delivery.Measure{Name: "prs_merged", Value: 21, Volume: 27, VolumeLabel: "PRs opened", Unit: "count"},
			MedianMergeHours: delivery.Measure{Name: "median_merge_hours", Value: 6.4, Volume: 21, VolumeLabel: "merged PRs", Unit: "hours"},
			RevertRate:       delivery.Measure{Name: "revert_rate", Value: 0.095, Volume: 21, VolumeLabel: "merged PRs", Unit: "share", Label: "2 of 21 merged"},
			CostPerCommit:    delivery.Measure{Name: "cost_per_commit", Value: 2.83, Volume: 146, VolumeLabel: "commits", Unit: "usd", Estimated: true},
			ClaudeAssisted:   delivery.Measure{Name: "claude_assisted_share", Value: 0.57, Volume: 146, VolumeLabel: "commits", Unit: "share"},
		},
		Rows: []delivery.Row{{
			Repo:             "acme/api",
			Commits:          delivery.Measure{Name: "commits", Value: 72, Volume: 2, VolumeLabel: "sessions", Unit: "count"},
			PROpened:         delivery.Measure{Name: "prs_opened", Value: 12, Volume: 12, VolumeLabel: "PRs opened", Unit: "count"},
			PRMerged:         delivery.Measure{Name: "prs_merged", Value: 10, Volume: 12, VolumeLabel: "PRs opened", Unit: "count"},
			MedianMergeHours: delivery.Measure{Name: "median_merge_hours", Value: 5.8, Volume: 10, VolumeLabel: "merged PRs", Unit: "hours"},
			RevertRate:       delivery.Measure{Name: "revert_rate", Value: 0.1, Volume: 10, VolumeLabel: "merged PRs", Unit: "share", Label: "1 of 10 merged"},
			CostPerCommit:    delivery.Measure{Name: "cost_per_commit", Value: 2.41, Volume: 72, VolumeLabel: "commits", Unit: "usd", Estimated: true},
			ClaudeAssisted:   delivery.Measure{Name: "claude_assisted_share", Value: 0.62, Volume: 72, VolumeLabel: "commits", Unit: "share"},
		}, {
			Repo: "acme/docs",
			// A repository with no merged PRs: "not observed", never 0%.
			Commits:          delivery.Measure{Name: "commits", Value: 6, Volume: 1, VolumeLabel: "sessions", Unit: "count"},
			PROpened:         delivery.Measure{Name: "prs_opened", Value: 0, Volume: 0, VolumeLabel: "PRs opened", Unit: "count"},
			PRMerged:         delivery.Measure{Name: "prs_merged", Value: 0, Volume: 0, VolumeLabel: "PRs opened", Unit: "count"},
			MedianMergeHours: delivery.Measure{Name: "median_merge_hours", Volume: 0, VolumeLabel: "merged PRs", Unit: "hours", NotObserved: true},
			RevertRate:       delivery.Measure{Name: "revert_rate", Volume: 0, VolumeLabel: "merged PRs", Unit: "share", NotObserved: true},
			CostPerCommit:    delivery.Measure{Name: "cost_per_commit", Value: 1.90, Volume: 6, VolumeLabel: "commits", Unit: "usd"},
			ClaudeAssisted:   delivery.Measure{Name: "claude_assisted_share", Value: 0.28, Volume: 6, VolumeLabel: "commits", Unit: "share"},
		}},
	}
}

// countsOnlyDeliveryView is the adapter-off state: Claude Code's counts, no per-commit detail.
func countsOnlyDeliveryView() delivery.View {
	return delivery.View{
		Week: testWeek, RevertNote: delivery.RevertNote,
		Summary: delivery.Summary{
			CountsOnly:       true,
			CountsOnlyNote:   delivery.CountsOnlyNote,
			Commits:          delivery.Measure{Name: "commits", Value: 12, Volume: 8, VolumeLabel: "sessions", Unit: "count"},
			PROpened:         delivery.Measure{Name: "prs_opened", Value: 3, Volume: 3, VolumeLabel: "PRs opened", Unit: "count"},
			PRMerged:         delivery.Measure{Name: "prs_merged", Volume: 3, VolumeLabel: "PRs opened", Unit: "count", NotObserved: true},
			MedianMergeHours: delivery.Measure{Name: "median_merge_hours", Volume: 0, VolumeLabel: "merged PRs", Unit: "hours", NotObserved: true},
			RevertRate:       delivery.Measure{Name: "revert_rate", Volume: 0, VolumeLabel: "merged PRs", Unit: "share", NotObserved: true},
			CostPerCommit:    delivery.Measure{Name: "cost_per_commit", Value: 1.1, Volume: 12, VolumeLabel: "commits", Unit: "usd"},
			ClaudeAssisted:   delivery.Measure{Name: "claude_assisted_share", Volume: 12, VolumeLabel: "commits", Unit: "share", NotObserved: true},
		},
	}
}

// unpricedDeliveryView is zero money while tokens ran: "unpriced models", never $0.00.
func unpricedDeliveryView() delivery.View {
	v := delivery.View{
		Week: testWeek, RevertNote: delivery.RevertNote,
		Summary: delivery.Summary{
			Commits:          delivery.Measure{Name: "commits", Value: 4, Volume: 2, VolumeLabel: "sessions", Unit: "count"},
			PROpened:         delivery.Measure{Name: "prs_opened", Volume: 0, VolumeLabel: "PRs opened", Unit: "count"},
			PRMerged:         delivery.Measure{Name: "prs_merged", Volume: 0, VolumeLabel: "PRs opened", Unit: "count", NotObserved: true},
			MedianMergeHours: delivery.Measure{Name: "median_merge_hours", Volume: 0, VolumeLabel: "merged PRs", Unit: "hours", NotObserved: true},
			RevertRate:       delivery.Measure{Name: "revert_rate", Volume: 0, VolumeLabel: "merged PRs", Unit: "share", NotObserved: true},
			CostPerCommit: delivery.Measure{Name: "cost_per_commit", Volume: 4, VolumeLabel: "commits", Unit: "usd",
				NotObserved: true, Label: delivery.LabelUnpriced},
			ClaudeAssisted: delivery.Measure{Name: "claude_assisted_share", Volume: 4, VolumeLabel: "commits", Unit: "share"},
		},
	}
	return v
}

// shiftWeek and allWeeks do week arithmetic on labels via the same rule the screens use.
func shiftWeek(w domain.Week, n int) domain.Week {
	nw, err := ui.WeekShift(w, n)
	if err != nil {
		panic(err)
	}
	return nw
}

func allWeeks(from, to domain.Week) []domain.Week {
	out := []domain.Week{from}
	for w := from; w != to; {
		w = shiftWeek(w, 1)
		out = append(out, w)
	}
	return out
}

// loginRequest is the login form's POST with token in its body.
func loginRequest(token string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"token": {token}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}
