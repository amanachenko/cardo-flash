package delivery

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// Settings keys this use case reads (SPEC: Settings — Delivery) and the health keys it writes as
// machine counters (no audit row — settings_audit is for tunables).
const (
	KeyCommitSource = "commit_source" // 'otel' | 'git'
	KeyGitProvider  = "git_provider"  // 'none' | 'github'
	KeyGitRepos     = "git_repos"     // the org repo allowlist
	KeyGitToken     = "git_token"     // write-only; read here never, only where the GitHub client is built
	KeyLastSyncAt   = "git.last_sync_at"
	KeyLastSuccess  = "git.last_success_at"
	KeyLastSyncOK   = "git.last_sync_ok"
	KeyLastError    = "git.last_error"

	// firstWindowDays is how far back a first sync reads when there is no earlier one.
	firstWindowDays = 30
	// syncOverlapSeconds is re-read on every sync so a late merge or revert mark is not lost.
	syncOverlapSeconds = 300
)

// Service is the delivery use case: one git sync pass, one week rebuild, one Delivery view.
type Service struct {
	rows     GitRowStore
	store    DeliveryStore
	git      port.GitSource
	settings port.SettingsStore
	clock    port.Clock
}

// New wires the service. git may be nil when the binary runs without a git provider — the sync
// reports "adapter off" and the view falls back to Claude Code's counts.
func New(rows GitRowStore, store DeliveryStore, git port.GitSource, settings port.SettingsStore, clock port.Clock) Service {
	return Service{rows: rows, store: store, git: git, settings: settings, clock: clock}
}

// GitSyncReport is one sync pass's honest summary: what was stored, and whether the adapter ran.
type GitSyncReport struct {
	Provider string `json:"provider"`
	Active   bool   `json:"active"`
	Repos    int    `json:"repos"`
	Commits  int    `json:"commits"`
	PRs      int    `json:"prs"`
	At       int64  `json:"at"`
	Error    string `json:"error,omitempty"`
}

// SyncGit is one delivery sync pass over the allowlisted repositories (SPEC: Delivery). Only the
// allowlist is read and only its rows are stored — a source that returns anything else is
// filtered here, not trusted. The author emails were already hashed inside the GitSource; nothing
// in this path sees an address or a title.
func (s Service) SyncGit(ctx context.Context) (GitSyncReport, error) {
	now := s.clock.Now().Unix()
	provider := s.get(ctx, KeyGitProvider)
	rep := GitSyncReport{Provider: provider, At: now}
	if provider == "none" || provider == "" || s.git == nil {
		s.note(ctx, map[string]string{KeyLastSyncAt: strconv.FormatInt(now, 10), KeyLastSyncOK: "1", KeyLastError: ""})
		return rep, nil // the adapter is off: OTel counts carry the Delivery page
	}
	rep.Active = true

	entries := parseRepoList(s.get(ctx, KeyGitRepos))
	allowed := map[string]bool{}
	for _, e := range entries {
		allowed[e] = true
	}
	rep.Repos = len(entries)

	since := s.lastSuccess(ctx) - syncOverlapSeconds
	if since <= 0 {
		since = now - firstWindowDays*86400
	}

	var firstErr error
	for _, entry := range entries {
		commits, err := s.git.Commits(ctx, entry, since)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("commits %s: %w", entry, err)
			}
			continue
		}
		kept := commits[:0]
		for _, c := range commits {
			if !repoAllowed(c.Repo, entry) {
				continue
			}
			if c.Pseudonym != "" {
				c.SessionID, _ = s.rows.MatchSession(ctx, c.Pseudonym, c.AuthoredAt)
			}
			kept = append(kept, c)
		}
		if err := s.rows.SaveCommits(ctx, kept); err != nil && firstErr == nil {
			firstErr = err
		}
		rep.Commits += len(kept)

		prs, err := s.git.PullRequests(ctx, entry, since)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("pull requests %s: %w", entry, err)
			}
			continue
		}
		keptPRs := prs[:0]
		for _, p := range prs {
			if repoAllowed(p.Repo, entry) {
				keptPRs = append(keptPRs, p)
			}
		}
		if err := s.rows.SavePullRequests(ctx, keptPRs); err != nil && firstErr == nil {
			firstErr = err
		}
		rep.PRs += len(keptPRs)
	}

	status := map[string]string{
		KeyLastSyncAt: strconv.FormatInt(now, 10),
		KeyLastSyncOK: "1",
		KeyLastError:  "",
	}
	if firstErr != nil {
		status[KeyLastSyncOK] = "0"
		status[KeyLastError] = firstErr.Error()
	} else {
		status[KeyLastSuccess] = strconv.FormatInt(now, 10)
	}
	s.note(ctx, status)
	if firstErr != nil {
		rep.Error = firstErr.Error()
		return rep, firstErr
	}
	return rep, nil
}

// RebuildWeek rebuilds one week's delivery rollup and matches the rollup builder's WeekRebuilder
// seam (internal/app/rollup): the core rebuild owns its five tables, this runs beside them per
// week. Two shapes, chosen by commit_source: git rows give per-repository detail, and when the
// adapter is off (or has no rows) one fleet row carries Claude Code's counts and the week's spend.
func (s Service) RebuildWeek(ctx context.Context, week domain.Week) error {
	from, to, err := rollup.WeekRange(week)
	if err != nil {
		return err
	}
	gitRows, err := s.store.WeekGitAggregates(ctx, from, to)
	if err != nil {
		return err
	}
	if s.useGit(ctx) && len(gitRows) > 0 {
		return s.rebuildFromGit(ctx, week, from, to, gitRows)
	}
	return s.rebuildFromCounts(ctx, week, from, to, gitRows)
}

func (s Service) rebuildFromGit(ctx context.Context, week domain.Week, from, to int64, gitRows []RepoWeek) error {
	rows := make([]RepoWeekRow, 0, len(gitRows))
	fleet := RepoWeekRow{Week: week}
	var allHours []float64
	for _, agg := range gitRows {
		money, err := s.store.CostForSessions(ctx, agg.SessionIDs, from, to)
		if err != nil {
			return err
		}
		row := RepoWeekRow{
			Week: week, Repo: agg.Repo,
			Commits: agg.Commits, PROpened: agg.PROpened, PRMerged: agg.PRMerged,
			Reverted: agg.Reverted, ClaudeAssisted: agg.AssistedCommits,
			CostUSD: money.Cost, Sessions: len(agg.SessionIDs), People: agg.People, SpendPeople: agg.SpendPeople,
		}
		row.MedianMergeHours, row.HasMedian = median(agg.MergeHours)
		rows = append(rows, row)
		allHours = append(allHours, agg.MergeHours...)

		fleet.Commits += row.Commits
		fleet.PROpened += row.PROpened
		fleet.PRMerged += row.PRMerged
		fleet.Reverted += row.Reverted
		fleet.ClaudeAssisted += row.ClaudeAssisted
	}
	// The fleet money is the week's spend (SPEC: cost per commit = spend / commits), and its
	// sessions are the volume the commits rate is read against.
	fleetMoney, err := s.store.WeekMoney(ctx, from, to)
	if err != nil {
		return err
	}
	fleet.CostUSD = fleetMoney.Cost
	_, _, fleet.Sessions, err = s.store.WeekSessionCounts(ctx, from, to)
	if err != nil {
		return err
	}
	fleet.MedianMergeHours, fleet.HasMedian = median(allHours)
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Commits != rows[j].Commits {
			return rows[i].Commits > rows[j].Commits
		}
		return rows[i].Repo < rows[j].Repo
	})
	return s.store.ReplaceDeliveryWeek(ctx, week, fleet, rows)
}

// rebuildFromCounts keeps the fleet row on Claude Code's own counts. Repository rows, when there
// are any without a git adapter, come from imported transcripts: commits and opened PRs only.
func (s Service) rebuildFromCounts(ctx context.Context, week domain.Week, from, to int64, repoRows []RepoWeek) error {
	commits, prs, sessions, err := s.store.WeekSessionCounts(ctx, from, to)
	if err != nil {
		return err
	}
	money, err := s.store.WeekMoney(ctx, from, to)
	if err != nil {
		return err
	}
	fleet := RepoWeekRow{
		Week: week,
		// pull_request.count is a count of PRs the session produced — read as opened; the
		// merged/median/revert side needs the git adapter and stays unobserved here.
		Commits: commits, PROpened: prs,
		CostUSD: money.Cost, Sessions: sessions,
	}
	rows := make([]RepoWeekRow, 0, len(repoRows))
	for _, agg := range repoRows {
		m, err := s.store.CostForSessions(ctx, agg.SessionIDs, from, to)
		if err != nil {
			return err
		}
		rows = append(rows, RepoWeekRow{Week: week, Repo: agg.Repo, Commits: agg.Commits,
			PROpened: agg.PROpened, ClaudeAssisted: agg.AssistedCommits, CostUSD: m.Cost, Sessions: len(agg.SessionIDs),
			People: agg.People, SpendPeople: agg.SpendPeople})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Commits != rows[j].Commits {
			return rows[i].Commits > rows[j].Commits
		}
		return rows[i].Repo < rows[j].Repo
	})
	return s.store.ReplaceDeliveryWeek(ctx, week, fleet, rows)
}

// View assembles the Delivery page: every rate with its volume, "not observed" where the adapter
// is off, the revert-rate caption that keeps the detector honest, and "unpriced models" where
// money is zero while tokens ran. Per repository, never per person.
func (s Service) View(ctx context.Context, week domain.Week) (View, error) {
	fleet, rows, err := s.store.DeliveryRows(ctx, week)
	if err != nil {
		return View{}, err
	}
	from, to, err := rollup.WeekRange(week)
	if err != nil {
		return View{}, err
	}
	money, _ := s.store.WeekMoney(ctx, from, to) // raw may be trimmed: flags are best-effort then

	since, err := rollup.AddWeeks(week, -11)
	if err != nil {
		since = week
	}
	fl := s.floor(ctx)
	if fl < 1 {
		fl = rollup.DefaultMinGroupSize
	}
	trend, _ := s.store.Trend(ctx, since)
	trendByRepo := map[string][]int{}
	small := map[string][]int{} // the weeks a repository had fewer authors than the floor
	weeks := weekLabels(since, week)
	for _, tp := range trend {
		for i, w := range weeks {
			if tp.Week == w {
				if trendByRepo[tp.Repo] == nil {
					trendByRepo[tp.Repo] = make([]int, len(weeks))
				}
				trendByRepo[tp.Repo][i] = tp.Commits
				if tp.People < fl {
					small[tp.Repo] = append(small[tp.Repo], i)
				}
			}
		}
	}

	rows, trendByRepo = foldRepos(rows, trendByRepo, fl)
	// The floor holds for every week of a named repository's line, not only this one: a past
	// week one person committed there alone would draw their commit count. Such a week reads
	// 0, as a week with no commits does. The pooled "other repositories" line keeps them.
	for repo, t := range trendByRepo {
		if repo == rollup.OtherRepos {
			continue
		}
		for _, i := range small[repo] {
			t[i] = 0
		}
	}

	v := View{Week: week, RevertNote: RevertNote, Rows: []Row{}}
	v.Summary = summaryOf(fleet, money)
	v.Summary.CountsOnly = len(rows) == 0
	if v.Summary.CountsOnly {
		v.Summary.CountsOnlyNote = CountsOnlyNote
		// The counts source knows none of these: "not observed", never 0 (UI.md: Delivery).
		v.Summary.PRMerged.NotObserved = true
		v.Summary.MedianMergeHours.NotObserved = true
		v.Summary.RevertRate.NotObserved = true
		v.Summary.ClaudeAssisted.NotObserved = true
	}
	for _, r := range rows {
		row := Row{Repo: r.Repo, Trend: trendByRepo[r.Repo]}
		row.Commits = countMeasure("commits", r.Commits, float64(r.Sessions), "sessions")
		row.PROpened = countMeasure("prs_opened", r.PROpened, float64(r.PROpened), "PRs opened")
		row.PRMerged = countMeasure("prs_merged", r.PRMerged, float64(r.PROpened), "PRs opened")
		row.MedianMergeHours = medianMeasure(r)
		row.RevertRate = revertMeasure(r.Reverted, r.PRMerged)
		row.CostPerCommit = costPerCommit(r.CostUSD, r.Commits, Money{Cost: r.CostUSD})
		if r.SpendPeople < fl {
			// The spend comes only from authors who use Claude Code: under the floor of people
			// behind it, it is one or a few people's spend, so it is not shown.
			row.CostPerCommit = Measure{Name: "cost_per_commit", Unit: "usd", Volume: float64(r.Commits),
				VolumeLabel: "commits", NotObserved: true, Label: fmt.Sprintf("under %d people", fl)}
		}
		row.ClaudeAssisted = shareMeasure("claude_assisted_share", r.ClaudeAssisted, r.Commits)
		v.Rows = append(v.Rows, row)
	}
	// Without a git provider the per-repository rows come from Claude Code transcripts: they know
	// commits and opened PRs, never merges, time to merge, reverts or who else committed.
	if !s.gitConfigured(ctx) && len(v.Rows) > 0 {
		v.Summary.CountsOnlyNote = TranscriptNote
		for _, m := range []*Measure{&v.Summary.PRMerged, &v.Summary.MedianMergeHours, &v.Summary.RevertRate, &v.Summary.ClaudeAssisted} {
			m.NotObserved = true
		}
		for i := range v.Rows {
			for _, m := range []*Measure{&v.Rows[i].PRMerged, &v.Rows[i].MedianMergeHours, &v.Rows[i].RevertRate, &v.Rows[i].ClaudeAssisted} {
				m.NotObserved = true
			}
		}
	}
	return v, nil
}

// summaryOf builds the KPI strip from the fleet rollup row. money (raw, best-effort) carries the
// unpriced/estimated story the rollup cannot: zero cost with tokens is "unpriced models", and
// table-priced money is named Estimated (SPEC: Metrics rules).
func summaryOf(fleet RepoWeekRow, money Money) Summary {
	var s Summary
	s.Commits = countMeasure("commits", fleet.Commits, float64(fleet.Sessions), "sessions")
	s.PROpened = countMeasure("prs_opened", fleet.PROpened, float64(fleet.PROpened), "PRs opened")
	s.PRMerged = countMeasure("prs_merged", fleet.PRMerged, float64(fleet.PROpened), "PRs opened")
	s.MedianMergeHours = medianMeasure(fleet)
	s.RevertRate = revertMeasure(fleet.Reverted, fleet.PRMerged)
	s.CostPerCommit = costPerCommit(fleet.CostUSD, fleet.Commits, money)
	s.ClaudeAssisted = shareMeasure("claude_assisted_share", fleet.ClaudeAssisted, fleet.Commits)
	return s
}

// countMeasure is a count with its volume beside it. A collected count is a real zero when it is
// zero — "not observed" is for signals the source cannot see, which the callers mark.
func countMeasure(name string, value int, volume float64, volumeLabel string) Measure {
	return Measure{Name: name, Value: float64(value), Volume: volume, VolumeLabel: volumeLabel, Unit: "count"}
}

func medianMeasure(r RepoWeekRow) Measure {
	m := Measure{Name: "median_merge_hours", Unit: "hours",
		Volume: float64(r.PRMerged), VolumeLabel: "merged PRs"}
	if !r.HasMedian || r.PRMerged == 0 {
		m.NotObserved = true
		return m
	}
	m.Value = r.MedianMergeHours
	return m
}

func revertMeasure(reverted, merged int) Measure {
	m := Measure{Name: "revert_rate", Unit: "share",
		Volume: float64(merged), VolumeLabel: "merged PRs"}
	if merged == 0 {
		m.NotObserved = true
		return m
	}
	m.Value = float64(reverted) / float64(merged)
	m.Label = fmt.Sprintf("%d of %d merged", reverted, merged)
	return m
}

// costPerCommit is spend / commits (SPEC: Delivery). A zero that is really unpriced models says
// "unpriced models", never $0.00; a zero with no tokens at all is "not observed".
func costPerCommit(cost float64, commits int, money Money) Measure {
	m := Measure{Name: "cost_per_commit", Unit: "usd",
		Volume: float64(commits), VolumeLabel: "commits",
		Estimated: money.EstimatedUSD > 0}
	switch {
	case commits == 0:
		m.NotObserved = true
	case cost == 0 && money.Tokens > 0:
		m.NotObserved = true
		m.Label = LabelUnpriced
	case cost == 0:
		m.NotObserved = true
	default:
		m.Value = cost / float64(commits)
	}
	return m
}

func shareMeasure(name string, part, whole int) Measure {
	m := Measure{Name: name, Unit: "share", Volume: float64(whole), VolumeLabel: "commits"}
	if whole == 0 {
		m.NotObserved = true
		return m
	}
	m.Value = float64(part) / float64(whole)
	return m
}

// median is the middle of the merge durations (Go — SQLite has no MEDIAN). An empty set has no
// median: false, never 0.
func median(hours []float64) (float64, bool) {
	if len(hours) == 0 {
		return 0, false
	}
	sorted := append([]float64(nil), hours...)
	sort.Float64s(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid], true
	}
	return (sorted[mid-1] + sorted[mid]) / 2, true
}

// weekLabels lists the week labels from since..to inclusive, in order.
func weekLabels(since, to domain.Week) []domain.Week {
	out := []domain.Week{since}
	for w := since; w != to; {
		next, err := rollup.AddWeeks(w, 1)
		if err != nil || len(out) > 52 {
			break
		}
		out = append(out, next)
		w = next
	}
	return out
}

// gitConfigured says whether a git provider is set up at all.
func (s Service) gitConfigured(ctx context.Context) bool {
	p := s.get(ctx, KeyGitProvider)
	return p != "" && p != "none"
}

// useGit says whether the git rows are the commit source: the setting wins when set, and without
// it the presence of a configured provider decides (SPEC Settings: commit_source otel|git).
func (s Service) useGit(ctx context.Context) bool {
	switch s.get(ctx, KeyCommitSource) {
	case "git":
		return true
	case "otel":
		return false
	}
	return s.get(ctx, KeyGitProvider) != "" && s.get(ctx, KeyGitProvider) != "none"
}

func (s Service) lastSuccess(ctx context.Context) int64 {
	v := s.get(ctx, KeyLastSuccess)
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func (s Service) get(ctx context.Context, key string) string {
	if s.settings == nil {
		return ""
	}
	v, err := s.settings.Get(ctx, key)
	if err != nil {
		return ""
	}
	return v
}

func (s Service) note(ctx context.Context, kv map[string]string) {
	for k, v := range kv {
		_ = s.rows.PutStatus(ctx, k, v)
	}
}

// parseRepoList splits the allowlist setting on commas, newlines and spaces.
func parseRepoList(v string) []string {
	fields := strings.FieldsFunc(v, func(r rune) bool {
		return r == ',' || r == '\n' || r == ' ' || r == '\t'
	})
	out := fields[:0]
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.Trim(f, "/")
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// repoAllowed is the allowlist check: a stored row must belong to the repository entry being
// synced. The identity is "host/owner/name" (ENTITIES.md); an entry typed "owner/name" matches
// its hosted form, and anything else is dropped — a source returning other repos stores nothing.
func repoAllowed(rowRepo, entry string) bool {
	if rowRepo == entry {
		return true
	}
	rt, et := tail2(rowRepo), tail2(entry)
	if rt == "" || et == "" || !strings.EqualFold(rt, et) {
		return false
	}
	rh, eh := hostOf(rowRepo), hostOf(entry)
	return rh == "" || eh == "" || strings.EqualFold(rh, eh)
}

func tail2(repo string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(repo), "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}

func hostOf(repo string) string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(repo), "/"), "/")
	if len(parts) == 3 {
		return parts[0]
	}
	return ""
}

// floor is the repository floor in force: the same min_group_size the screens read.
func (s Service) floor(ctx context.Context) int {
	return rollup.FloorOf(s.get(ctx, "min_group_size"))
}

// foldRepos applies the floor to the Delivery page's rows (P0-3): a repository fewer than floor
// people worked in that week is not named; its counts, spend and trend join one
// rollup.OtherRepos row, whose merge median is not observed (medians do not add up).
func foldRepos(rows []RepoWeekRow, trend map[string][]int, floor int) ([]RepoWeekRow, map[string][]int) {
	if floor < 1 {
		floor = rollup.DefaultMinGroupSize
	}
	out := make([]RepoWeekRow, 0, len(rows))
	var other *RepoWeekRow
	var otherTrend []int
	for _, r := range rows {
		if r.People >= floor {
			out = append(out, r)
			continue
		}
		if other == nil {
			other = &RepoWeekRow{Week: r.Week, Repo: rollup.OtherRepos}
		}
		other.Commits += r.Commits
		other.PROpened += r.PROpened
		other.PRMerged += r.PRMerged
		other.Reverted += r.Reverted
		other.ClaudeAssisted += r.ClaudeAssisted
		other.CostUSD += r.CostUSD
		other.Sessions += r.Sessions
		other.People = max(other.People, r.People)
		other.SpendPeople = max(other.SpendPeople, r.SpendPeople)
		if t := trend[r.Repo]; t != nil {
			if otherTrend == nil {
				otherTrend = make([]int, len(t))
			}
			for i := range t {
				otherTrend[i] += t[i]
			}
		}
		delete(trend, r.Repo)
	}
	if other != nil {
		out = append(out, *other)
		if otherTrend != nil {
			trend[rollup.OtherRepos] = otherTrend
		}
	}
	return out, trend
}
