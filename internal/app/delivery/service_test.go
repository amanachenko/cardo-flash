package delivery

// The delivery use cases on fakes (no sqlite, no network, no clock — ARCH.md fake strategy): the
// allowlist is enforced before storage, sessions are matched when possible, the rollup math is
// exact (medians in Go), and every rate comes back with its volume and its honest label.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

const (
	testWeek = "2026-W45"
	testFrom = 1793654400 // 2026-11-02T00:00:00Z
	testTo   = 1793740800 // 2026-11-09T00:00:00Z
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type mapSettings struct{ kv map[string]string }

func (s mapSettings) Get(_ context.Context, key string) (string, error) { return s.kv[key], nil }
func (s mapSettings) Set(_ context.Context, k, v, _ string) error       { s.kv[k] = v; return nil }

type fakeRows struct {
	commits       []domain.Commit
	prs           []domain.PullRequest
	saved         []domain.Commit
	savedPRs      []domain.PullRequest
	matchByPseudo map[string]string
	status        map[string]string
	matchCalls    int
}

func (f *fakeRows) SaveCommits(_ context.Context, commits []domain.Commit) error {
	f.saved = append(f.saved, commits...)
	return nil
}

func (f *fakeRows) SavePullRequests(_ context.Context, prs []domain.PullRequest) error {
	f.savedPRs = append(f.savedPRs, prs...)
	return nil
}

func (f *fakeRows) MatchSession(_ context.Context, pseudonym string, _ int64) (string, error) {
	f.matchCalls++
	return f.matchByPseudo[pseudonym], nil
}

func (f *fakeRows) PutStatus(_ context.Context, key, value string) error {
	if f.status == nil {
		f.status = map[string]string{}
	}
	f.status[key] = value
	return nil
}

type fakeSource struct {
	commits map[string][]domain.Commit
	prs     map[string][]domain.PullRequest
	calls   []string
}

func (f *fakeSource) Commits(_ context.Context, repo string, _ int64) ([]domain.Commit, error) {
	f.calls = append(f.calls, "commits:"+repo)
	return f.commits[repo], nil
}

func (f *fakeSource) PullRequests(_ context.Context, repo string, _ int64) ([]domain.PullRequest, error) {
	f.calls = append(f.calls, "prs:"+repo)
	return f.prs[repo], nil
}

type fakeStore struct {
	aggregates []RepoWeek
	money      map[string]Money // by session id join, or "week"
	weekMoney  Money
	counts     struct{ commits, prs, sessions int }
	wroteWeek  domain.Week
	wroteFleet RepoWeekRow
	wroteRows  []RepoWeekRow
	rows       []RepoWeekRow
	trend      []TrendPoint
}

func (f *fakeStore) WeekGitAggregates(context.Context, int64, int64) ([]RepoWeek, error) {
	return f.aggregates, nil
}

func (f *fakeStore) CostForSessions(_ context.Context, ids []string, _, _ int64) (Money, error) {
	var m Money
	for _, id := range ids {
		m.Cost += f.money[id].Cost
		m.Tokens += f.money[id].Tokens
		m.EstimatedUSD += f.money[id].EstimatedUSD
	}
	return m, nil
}

func (f *fakeStore) WeekMoney(context.Context, int64, int64) (Money, error) { return f.weekMoney, nil }

func (f *fakeStore) WeekSessionCounts(context.Context, int64, int64) (int, int, int, error) {
	return f.counts.commits, f.counts.prs, f.counts.sessions, nil
}

func (f *fakeStore) ReplaceDeliveryWeek(_ context.Context, week domain.Week, fleet RepoWeekRow, rows []RepoWeekRow) error {
	f.wroteWeek, f.wroteFleet, f.wroteRows = week, fleet, rows
	return nil
}

func (f *fakeStore) DeliveryRows(context.Context, domain.Week) (RepoWeekRow, []RepoWeekRow, error) {
	return f.wroteFleet, f.rows, nil
}

func (f *fakeStore) Trend(context.Context, domain.Week) ([]TrendPoint, error) {
	return f.trend, nil
}

type fakeGit struct {
	commits []domain.Commit
	prs     []domain.PullRequest
	err     error
	calls   []string
}

func (f *fakeGit) Commits(_ context.Context, repo string, _ int64) ([]domain.Commit, error) {
	f.calls = append(f.calls, "commits:"+repo)
	return f.commits, f.err
}
func (f *fakeGit) PullRequests(_ context.Context, repo string, _ int64) ([]domain.PullRequest, error) {
	f.calls = append(f.calls, "prs:"+repo)
	return f.prs, f.err
}

var errBoom = errors.New("boom")

func TestSyncGitStoresAllowlistedRowsAndMatchesSessions(t *testing.T) {
	rows := &fakeRows{matchByPseudo: map[string]string{"p1": "sess-1"}}
	src := &fakeGit{
		commits: []domain.Commit{
			{SHA: "c1", Repo: "github.com/acme/api", Pseudonym: "p1", AuthoredAt: 100, Source: "git"},
			{SHA: "c2", Repo: "github.com/acme/api", Pseudonym: "", AuthoredAt: 200, Source: "git"},
			{SHA: "c3", Repo: "evil.com/other/repo", Pseudonym: "p1", AuthoredAt: 300, Source: "git"},
		},
		prs: []domain.PullRequest{
			{Number: 1, Repo: "github.com/acme/api", State: "open", Source: "git"},
			{Number: 2, Repo: "evil.com/other/repo", State: "open", Source: "git"},
		},
	}
	settings := mapSettings{kv: map[string]string{
		KeyGitProvider: "github",
		KeyGitRepos:    "acme/api",
		KeyLastSuccess: "900",
	}}
	svc := New(rows, &fakeStore{}, src, settings, fixedClock{t: time.Unix(1000, 0)})

	rep, err := svc.SyncGit(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Commits != 2 || rep.PRs != 1 {
		t.Errorf("stored %d commits / %d PRs, want 2/1 (the rogue repo is dropped)", rep.Commits, rep.PRs)
	}
	if len(rows.saved) != 2 || rows.saved[0].SessionID != "sess-1" {
		t.Errorf("saved = %+v, want the matched session on the hashed author's commit", rows.saved)
	}
	if rows.saved[1].SessionID != "" {
		t.Error("an author with no pseudonym matches no session")
	}
	if rows.status[KeyLastSuccess] != "1000" || rows.status[KeyLastSyncOK] != "1" {
		t.Errorf("status = %v", rows.status)
	}
}

func TestSyncGitProviderOffDoesNothing(t *testing.T) {
	rows := &fakeRows{}
	src := &fakeGit{err: errBoom}
	svc := New(rows, &fakeStore{}, src, mapSettings{kv: map[string]string{KeyGitProvider: "none"}}, fixedClock{})
	rep, err := svc.SyncGit(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Active || len(rows.saved) != 0 || len(src.calls) != 0 {
		t.Errorf("rep=%+v saved=%d calls=%v: the adapter is off", rep, len(rows.saved), src.calls)
	}
}

func TestSyncGitSourceErrorIsReportedNotPanics(t *testing.T) {
	rows := &fakeRows{}
	svc := New(rows, &fakeStore{}, &fakeGit{err: errBoom},
		mapSettings{kv: map[string]string{KeyGitProvider: "github", KeyGitRepos: "acme/api"}},
		fixedClock{t: time.Unix(1000, 0)})

	rep, err := svc.SyncGit(context.Background())
	if err == nil {
		t.Fatal("a failing source must fail the pass")
	}
	if rows.status[KeyLastSyncOK] != "0" || rows.status[KeyLastError] == "" {
		t.Errorf("status = %v, want the failure recorded", rows.status)
	}
	if rep.Error == "" {
		t.Error("the report must carry the failure")
	}
}

func TestRebuildWeekFromGitRows(t *testing.T) {
	store := &fakeStore{
		aggregates: []RepoWeek{
			{Repo: "github.com/acme/api", Commits: 3, AssistedCommits: 1, PROpened: 2, PRMerged: 2, Reverted: 1,
				MergeHours: []float64{4, 8}, SessionIDs: []string{"s1"}},
			{Repo: "github.com/acme/web", Commits: 1, PROpened: 1, PRMerged: 1,
				MergeHours: []float64{6}, SessionIDs: []string{"s2"}},
		},
		money:     map[string]Money{"s1": {Cost: 10, Tokens: 100, EstimatedUSD: 10}, "s2": {Cost: 5, Tokens: 50}},
		weekMoney: Money{Cost: 20, Tokens: 200, EstimatedUSD: 10},
	}
	store.counts.commits, store.counts.prs, store.counts.sessions = 99, 98, 2
	svc := New(&fakeRows{}, store, nil, mapSettings{kv: map[string]string{KeyCommitSource: "git"}}, fixedClock{})

	if err := svc.RebuildWeek(context.Background(), testWeek); err != nil {
		t.Fatal(err)
	}
	if store.wroteWeek != testWeek {
		t.Errorf("wrote week %q", store.wroteWeek)
	}
	fleet := store.wroteFleet
	if fleet.Commits != 4 || fleet.PROpened != 3 || fleet.PRMerged != 3 || fleet.Reverted != 1 || fleet.ClaudeAssisted != 1 {
		t.Errorf("fleet sums = %+v", fleet)
	}
	if !fleet.HasMedian || fleet.MedianMergeHours != 6 {
		t.Errorf("fleet median = %v/%v, want 6 of [4,6,8]", fleet.MedianMergeHours, fleet.HasMedian)
	}
	if fleet.CostUSD != 20 || fleet.Sessions != 2 {
		t.Errorf("fleet money/sessions = %v/%d, want the week's spend and sessions", fleet.CostUSD, fleet.Sessions)
	}
	byRepo := map[string]RepoWeekRow{}
	for _, r := range store.wroteRows {
		byRepo[r.Repo] = r
	}
	api := byRepo["github.com/acme/api"]
	if api.CostUSD != 10 || api.Sessions != 1 || api.MedianMergeHours != 6 { // (4+8)/2
		t.Errorf("api row = %+v", api)
	}
	web := byRepo["github.com/acme/web"]
	if web.CostUSD != 5 || web.ClaudeAssisted != 0 {
		t.Errorf("web row = %+v", web)
	}
}

func TestRebuildWeekFromCountsWhenAdapterOff(t *testing.T) {
	store := &fakeStore{weekMoney: Money{Cost: 3, Tokens: 300}}
	store.counts.commits, store.counts.prs, store.counts.sessions = 7, 2, 4
	svc := New(&fakeRows{}, store, nil, mapSettings{}, fixedClock{})

	if err := svc.RebuildWeek(context.Background(), testWeek); err != nil {
		t.Fatal(err)
	}
	fleet := store.wroteFleet
	if fleet.Commits != 7 || fleet.PROpened != 2 || fleet.Sessions != 4 || fleet.CostUSD != 3 {
		t.Errorf("counts fleet = %+v", fleet)
	}
	if len(store.wroteRows) != 0 {
		t.Errorf("counts mode writes no per-repo rows, got %d", len(store.wroteRows))
	}
}

func TestViewNamesEveryRateWithItsVolume(t *testing.T) {
	store := &fakeStore{
		wroteFleet: RepoWeekRow{Week: testWeek, Commits: 4, PROpened: 4, PRMerged: 0, Sessions: 2, CostUSD: 0},
		rows: []RepoWeekRow{
			{Week: testWeek, Repo: "github.com/acme/api", Commits: 4, PROpened: 4, PRMerged: 0, Sessions: 2},
		},
		weekMoney: Money{Tokens: 500}, // tokens ran, money priced nothing
	}
	svc := New(&fakeRows{}, store, nil, mapSettings{}, fixedClock{})

	v, err := svc.View(context.Background(), testWeek)
	if err != nil {
		t.Fatal(err)
	}
	s := v.Summary
	if s.Commits.Volume != 2 || s.Commits.VolumeLabel != "sessions" {
		t.Errorf("commits = %+v, want volume 2 sessions", s.Commits)
	}
	if !s.MedianMergeHours.NotObserved || !s.RevertRate.NotObserved {
		t.Errorf("no merged PRs: median and revert rate must read not observed: %+v", s)
	}
	if s.CostPerCommit.Label != "unpriced models" || !s.CostPerCommit.NotObserved {
		t.Errorf("cost per commit = %+v, want 'unpriced models', never $0.00", s.CostPerCommit)
	}
	if v.RevertNote != RevertNote {
		t.Errorf("revert note = %q", v.RevertNote)
	}
	if s.CountsOnly {
		t.Error("a repo row is present: this is not the counts-only state")
	}
	for _, m := range []Measure{s.Commits, s.PROpened, s.PRMerged, s.MedianMergeHours, s.RevertRate, s.CostPerCommit, s.ClaudeAssisted} {
		if m.Name == "" {
			t.Error("every measure carries its name")
		}
		if m.VolumeLabel == "" && !m.NotObserved {
			t.Errorf("%s: a number without a volume label", m.Name)
		}
	}
}

// A repository shown this week draws twelve weeks of commits. A past week fewer than five
// people committed there reads 0, as a week with no commits does: drawn, it would be the commit
// count of the one person who committed that week.
func TestViewTrendWithholdsWeeksBelowTheFloor(t *testing.T) {
	prev, err := rollup.AddWeeks(testWeek, -1)
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{
		wroteFleet: RepoWeekRow{Week: testWeek, Commits: 12, Sessions: 3},
		rows:       []RepoWeekRow{{Week: testWeek, Repo: "github.com/acme/api", Commits: 12, People: 6}},
		trend: []TrendPoint{
			{Week: prev, Repo: "github.com/acme/api", Commits: 9, People: 1},
			{Week: testWeek, Repo: "github.com/acme/api", Commits: 12, People: 6},
		},
	}
	v, err := New(&fakeRows{}, store, nil, mapSettings{}, fixedClock{}).View(context.Background(), testWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Rows) != 1 || v.Rows[0].Repo != "github.com/acme/api" {
		t.Fatalf("rows = %+v, want the api repository named", v.Rows)
	}
	tr := v.Rows[0].Trend
	if len(tr) != 12 || tr[11] != 12 || tr[10] != 0 {
		t.Errorf("trend = %v, want this week's 12 and last week's one-person 9 withheld as 0", tr)
	}
}

func TestViewCountsOnlyMarksUnseenSignals(t *testing.T) {
	store := &fakeStore{
		wroteFleet: RepoWeekRow{Week: testWeek, Commits: 7, PROpened: 2, Sessions: 4, CostUSD: 3},
	}
	svc := New(&fakeRows{}, store, nil, mapSettings{}, fixedClock{})

	v, err := svc.View(context.Background(), testWeek)
	if err != nil {
		t.Fatal(err)
	}
	s := v.Summary
	if !s.CountsOnly || s.CountsOnlyNote == "" {
		t.Fatalf("no repo rows: this is the counts-only state, got %+v", s)
	}
	for name, m := range map[string]Measure{
		"prs_merged": s.PRMerged, "median": s.MedianMergeHours,
		"revert_rate": s.RevertRate, "assisted": s.ClaudeAssisted,
	} {
		if !m.NotObserved {
			t.Errorf("%s: the counts source cannot see it — 'not observed', never 0", name)
		}
	}
	if s.Commits.NotObserved || s.Commits.Value != 7 {
		t.Errorf("commits = %+v: the counts source does see commits", s.Commits)
	}
}

func TestRepoAllowed(t *testing.T) {
	for _, tc := range []struct {
		row, entry string
		want       bool
	}{
		{"github.com/acme/api", "acme/api", true},
		{"github.com/acme/api", "github.com/acme/api", true},
		{"acme/api", "acme/api", true},
		{"evil.com/acme/api", "github.com/acme/api", false},
		{"github.com/other/repo", "acme/api", false},
	} {
		if got := repoAllowed(tc.row, tc.entry); got != tc.want {
			t.Errorf("repoAllowed(%q, %q) = %v, want %v", tc.row, tc.entry, got, tc.want)
		}
	}
}
