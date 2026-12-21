package github

// The delivery acceptance on real SQLite: a seeded week shows commits, PRs, cost per commit, median
// merge time and revert rate with their volumes; a sync stores only allowlisted repos and leaks
// no token, email or title into the database; the token's audit row reads 'set'.

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// week 2026-W45: Monday 2026-11-02 .. 2026-11-09 UTC.
const (
	weekLabel = "2026-W45"
	weekFrom  = 1793654400 // 2026-11-02T00:00:00Z
)

type testClock struct{ t time.Time }

func (c testClock) Now() time.Time { return c.t }

type mapSettings struct{ kv map[string]string }

func (s mapSettings) Get(_ context.Context, key string) (string, error) { return s.kv[key], nil }
func (s mapSettings) Set(_ context.Context, k, v, _ string) error       { s.kv[k] = v; return nil }

// fakeSource is the GitSource the sync reads from: the rows a fake GitHub returned, carrying the
// hashes the real client would have produced.
type fakeSource struct {
	commits map[string][]domain.Commit
	prs     map[string][]domain.PullRequest
}

func (f *fakeSource) Commits(_ context.Context, repo string, _ int64) ([]domain.Commit, error) {
	return f.commits[repo], nil
}
func (f *fakeSource) PullRequests(_ context.Context, repo string, _ int64) ([]domain.PullRequest, error) {
	return f.prs[repo], nil
}

func openTestDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cardo-flash.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	schema, err := os.ReadFile(filepath.Join("..", "..", "adapter", "sqlite", "schema.sql"))
	if err != nil {
		t.Fatalf("read schema.sql: %v", err)
	}
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, path
}

// seedWeek puts two sessions and their priced turns into the week: the money and the sessions the
// delivery numbers are read against. The sessions carry the same hashed pseudonym the git rows
// do — the match is by pseudonym + time.
func seedWeek(t *testing.T, db *sql.DB, pseudo string) {
	t.Helper()
	insert := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	insert(`INSERT INTO sessions (session_id, pseudonym, started_at, ended_at, actor_kind, source, commits_count, prs_count)
VALUES ('sess-1', ?, ?, ?, 'person', 'otel', 3, 2)`, pseudo, weekFrom+36000, weekFrom+43200)
	insert(`INSERT INTO sessions (session_id, pseudonym, started_at, ended_at, actor_kind, source, commits_count, prs_count)
VALUES ('sess-2', ?, ?, ?, 'person', 'otel', 1, 2)`, pseudo, weekFrom+122400, weekFrom+126000)
	insert(`INSERT INTO turns (session_id, ts, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated, unpriced)
VALUES ('sess-1', ?, 'claude-sonnet-4-5', 1000, 100, 0, 0, 0.01, 1, 0)`, weekFrom+36000)
	insert(`INSERT INTO turns (session_id, ts, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated, unpriced)
VALUES ('sess-1', ?, 'claude-sonnet-4-5', 1000, 100, 0, 0, 0.02, 1, 0)`, weekFrom+39600)
	insert(`INSERT INTO turns (session_id, ts, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated, unpriced)
VALUES ('sess-2', ?, 'claude-sonnet-4-5', 1000, 100, 0, 0, 0.03, 1, 0)`, weekFrom+122400)
}

func TestSeededWeekShowsTheDeliveryNumbers(t *testing.T) {
	db, _ := openTestDB(t)
	h := testHasher(t)
	pseudo, _ := h.Hash("dev@marker-corp.example")
	seedWeek(t, db, pseudo)
	store := NewStore(db)

	src := &fakeSource{
		commits: map[string][]domain.Commit{
			"github.com/acme/api": {
				{SHA: "c1", Repo: "github.com/acme/api", Pseudonym: pseudo, AuthoredAt: weekFrom + 36000, ClaudeAssisted: true, Source: "git"},
				{SHA: "c2", Repo: "github.com/acme/api", Pseudonym: pseudo, AuthoredAt: weekFrom + 37000, ClaudeAssisted: true, Source: "git"},
				{SHA: "c3", Repo: "github.com/acme/api", Pseudonym: pseudo, AuthoredAt: weekFrom + 40000, Source: "git"},
				{SHA: "c4", Repo: "github.com/acme/api", Pseudonym: pseudo, AuthoredAt: weekFrom + 123000, Source: "git"}, // sess-2
			},
		},
		prs: map[string][]domain.PullRequest{
			"github.com/acme/api": {
				{Number: 10, Repo: "github.com/acme/api", OpenedAt: weekFrom + 10000, MergedAt: weekFrom + 24400, State: "merged", Source: "git"},                  // 4h
				{Number: 11, Repo: "github.com/acme/api", OpenedAt: weekFrom + 50000, MergedAt: weekFrom + 78800, State: "merged", Source: "git"},                  // 8h
				{Number: 12, Repo: "github.com/acme/api", OpenedAt: weekFrom + 90000, MergedAt: weekFrom + 111600, State: "merged", Reverted: true, Source: "git"}, // 6h
				{Number: 13, Repo: "github.com/acme/api", OpenedAt: weekFrom + 130000, State: "open", Source: "git"},
			},
		},
	}
	settings := mapSettings{kv: map[string]string{
		delivery.KeyGitProvider:  "github",
		delivery.KeyGitRepos:     "github.com/acme/api",
		delivery.KeyGitToken:     "ghp_markersecrettoken",
		delivery.KeyCommitSource: "git",
		// One author works in this repository, so at the five-person floor its row is folded
		// into "other repositories"; the fleet summary and the folded row carry the numbers.
	}}
	svc := delivery.New(store, store, src, settings, testClock{t: time.Unix(weekFrom+200000, 0)})

	rep, err := svc.SyncGit(context.Background())
	if err != nil {
		t.Fatalf("sync: %v (%+v)", err, rep)
	}
	if rep.Commits != 4 || rep.PRs != 4 {
		t.Errorf("sync stored %d commits / %d PRs, want 4/4", rep.Commits, rep.PRs)
	}
	// Commits by the enrolled pseudonym matched their sessions (by pseudonym + time).
	var matched int
	if err := db.QueryRow(`SELECT COUNT(*) FROM commits WHERE session_id IS NOT NULL`).Scan(&matched); err != nil {
		t.Fatal(err)
	}
	if matched != 4 {
		t.Errorf("commits with a matched session = %d, want 4", matched)
	}

	if err := svc.RebuildWeek(context.Background(), weekLabel); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	v, err := svc.View(context.Background(), weekLabel)
	if err != nil {
		t.Fatalf("view: %v", err)
	}

	s := v.Summary
	check := func(name string, m delivery.Measure, want, wantVolume float64) {
		t.Helper()
		if m.NotObserved {
			t.Errorf("%s: not observed, want a number", name)
		}
		if m.Value != want {
			t.Errorf("%s = %v, want %v", name, m.Value, want)
		}
		if m.Volume != wantVolume {
			t.Errorf("%s volume = %v, want %v", name, m.Volume, wantVolume)
		}
		if m.VolumeLabel == "" {
			t.Errorf("%s has no volume label", name)
		}
	}
	check("commits", s.Commits, 4, 2)                     // volume: sessions
	check("prs_opened", s.PROpened, 4, 4)                 // volume: PRs opened
	check("prs_merged", s.PRMerged, 3, 4)                 // volume: PRs opened (the screen pairs the two)
	check("median_merge_hours", s.MedianMergeHours, 6, 3) // 4h, 8h, 6h -> median 6h; volume: merged PRs
	check("revert_rate", s.RevertRate, 1.0/3.0, 3)        // 1 of 3 merged
	if s.RevertRate.Label != "1 of 3 merged" {
		t.Errorf("revert rate label = %q, want '1 of 3 merged'", s.RevertRate.Label)
	}
	check("cost_per_commit", s.CostPerCommit, 0.015, 4) // spend 0.06 / 4 commits
	if !s.CostPerCommit.Estimated {
		t.Error("table-priced money must be named estimated")
	}
	check("claude_assisted_share", s.ClaudeAssisted, 0.5, 4) // 2 of 4 commits

	if v.RevertNote != "Revert detection from the PR title is approximate." {
		t.Errorf("revert note = %q: the approximate detector must be labelled", v.RevertNote)
	}
	if s.CountsOnly {
		t.Error("git rows are present: this is not the counts-only state")
	}
	// P0-3: at the five-person floor a repository one person works in is not named.
	if len(v.Rows) != 1 {
		t.Fatalf("rows = %d, want one folded row", len(v.Rows))
	}
	r := v.Rows[0]
	if r.Repo != "other repositories" || r.Commits.Value != 4 || r.PRMerged.Value != 3 {
		t.Errorf("row = %+v, want one 'other repositories' row with the 4 commits and 3 merges", r)
	}
	// One person's sessions are behind the folded row's spend: its cost per commit would be
	// theirs, so it is withheld, while the fleet figure above still carries the spend.
	if !r.CostPerCommit.NotObserved || r.CostPerCommit.Value != 0 || r.CostPerCommit.Label != "under 5 people" {
		t.Errorf("folded row cost per commit = %+v, want withheld (under 5 people)", r.CostPerCommit)
	}
	if !r.MedianMergeHours.NotObserved {
		t.Error("a folded row has no single median: it must read not observed")
	}

	// A floor of 1 stored on a demo database reads as five too: the row stays folded.
	settings.kv["demo_db"] = "true"
	settings.kv["min_group_size"] = "1"
	again, err := svc.View(context.Background(), weekLabel)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Rows) != 1 || again.Rows[0].Repo != "other repositories" {
		t.Fatalf("rows with a stored floor of 1 = %+v, want the folded row", again.Rows)
	}
}

func TestUnpricedModelsRenderTheStringNotZero(t *testing.T) {
	db, _ := openTestDB(t)
	// A week whose turns ran on a model no price source knows: cost 0 with tokens, and Claude
	// Code counted five commits — so the zero is money, not an absent signal.
	if _, err := db.Exec(`INSERT INTO sessions (session_id, pseudonym, started_at, actor_kind, source, commits_count)
VALUES ('sess-u', 'pseudo-dev', ?, 'person', 'otel', 5)`, weekFrom+3600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO turns (session_id, ts, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated, unpriced)
VALUES ('sess-u', ?, 'no-such-model', 1000, 100, 0, 0, 0, 0, 1)`, weekFrom+3600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(db)
	settings := mapSettings{kv: map[string]string{delivery.KeyCommitSource: "otel"}}
	svc := delivery.New(store, store, nil, settings, testClock{t: time.Unix(weekFrom+200000, 0)})

	if err := svc.RebuildWeek(context.Background(), weekLabel); err != nil {
		t.Fatal(err)
	}
	v, err := svc.View(context.Background(), weekLabel)
	if err != nil {
		t.Fatal(err)
	}
	m := v.Summary.CostPerCommit
	if m.Label != "unpriced models" {
		t.Errorf("cost per commit label = %q, want 'unpriced models', never $0.00", m.Label)
	}
	if !m.NotObserved {
		t.Error("unpriced money is not observed money")
	}
}

func TestGitSyncStoresAllowlistedReposOnlyAndLeaksNothing(t *testing.T) {
	db, path := openTestDB(t)
	h := testHasher(t)
	pseudo, _ := h.Hash("dev@marker-corp.example")
	seedWeek(t, db, pseudo)
	store := NewStore(db)

	src := &fakeSource{
		commits: map[string][]domain.Commit{
			"github.com/acme/api": {
				{SHA: "c1", Repo: "github.com/acme/api", Pseudonym: pseudo, AuthoredAt: weekFrom + 36000, Source: "git"},
			},
		},
		prs: map[string][]domain.PullRequest{
			"github.com/acme/api": {
				{Number: 10, Repo: "github.com/acme/api", OpenedAt: weekFrom + 10000, MergedAt: weekFrom + 24400, State: "merged", Source: "git"},
				// A source answering with a repo nobody allowlisted: dropped, not stored.
				{Number: 99, Repo: "evil.com/other/repo", OpenedAt: weekFrom + 10000, State: "open", Source: "git"},
			},
		},
	}
	settings := mapSettings{kv: map[string]string{
		delivery.KeyGitProvider: "github",
		delivery.KeyGitRepos:    "github.com/acme/api",
	}}
	svc := delivery.New(store, store, src, settings, testClock{t: time.Unix(weekFrom+200000, 0)})

	if _, err := svc.SyncGit(context.Background()); err != nil {
		t.Fatal(err)
	}
	var prs, commits, rogue int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pull_requests`).Scan(&prs); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM commits`).Scan(&commits); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pull_requests WHERE repo LIKE '%other/repo%'`).Scan(&rogue); err != nil {
		t.Fatal(err)
	}
	if prs != 1 || commits != 1 {
		t.Errorf("stored %d PRs / %d commits, want 1/1 — only the allowlisted repo", prs, commits)
	}
	if rogue != 0 {
		t.Error("a non-allowlisted repo row reached the database")
	}

	// Byte sweep: the token, the email and the row text never reach any database byte.
	db.Close()
	sweepDBBytes(t, path, "ghp_markersecrettoken", "dev@marker-corp.example", "ship the thing", "noreply@anthropic.com")
}

// TestGitTokenAuditRecordsSet proves the write-only contract's audit side: the settings writer
// records the token as 'set'/'unset' and the audit rows carry no value. (The settings row itself
// holds the secret — write-only means no API ever reads it back.)
func TestGitTokenAuditRecordsSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cardo-flash.db")
	sq, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer sq.Close()
	if err := sq.Set(context.Background(), "git_token", "ghp_markersecrettoken", "owner"); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var oldV, newV string
	if err := db.QueryRow(`SELECT COALESCE(old_value,''), COALESCE(new_value,'') FROM settings_audit WHERE key = 'git_token'`).
		Scan(&oldV, &newV); err != nil {
		t.Fatal(err)
	}
	if oldV != "unset" || newV != "set" {
		t.Errorf("audit = %q -> %q, want 'unset' -> 'set'", oldV, newV)
	}
	var auditBytes string
	rows, err := db.Query(`SELECT COALESCE(old_value,'') || COALESCE(new_value,'') FROM settings_audit`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		auditBytes += s
	}
	if strings.Contains(auditBytes, "ghp_markersecrettoken") {
		t.Error("the audit must never carry a secret value")
	}
}

// sweepDBBytes refuses any marker in the database file or its WAL/SHM siblings.
func sweepDBBytes(t *testing.T, path string, markers ...string) {
	t.Helper()
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		data, err := os.ReadFile(name)
		if err != nil {
			continue // -shm may not exist
		}
		for _, m := range markers {
			if strings.Contains(string(data), m) {
				t.Errorf("%s contains %q: nothing sensitive may reach storage", filepath.Base(name), m)
			}
		}
	}
}
