// Package delivery is the delivery use cases: the git sync that fills commits and pull_requests,
// the weekly delivery rollup (delivery_week) that plugs into the rollup builder's WeekRebuilder
// seam, and the Delivery read models — every rate with its volume, "not observed" where nothing
// was collected, per repository and never per person (SPEC: Delivery; UI.md: Delivery).
//
// The storage side is declared here by its consumers (the pattern internal/app/rollup set): two
// small interfaces, one for the git rows and one for the delivery rollup. The GitHub adapter
// implements both; cmd wires them.
package delivery

import (
	"context"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// RepoWeek is one repository's raw delivery facts for one week — the rebuild's input. MergeHours
// are the merged PRs' open-to-merge durations (the medians are computed in Go; SQLite has none),
// and SessionIDs are the sessions the week's commits matched (the money and volume behind them).
type RepoWeek struct {
	Repo            string
	Commits         int
	AssistedCommits int
	PROpened        int
	PRMerged        int
	Reverted        int
	MergeHours      []float64
	SessionIDs      []string
	People          int // distinct authors of the week's commits and PRs (the repo floor's count)
	SpendPeople     int // distinct people behind SessionIDs: the floor of the repository's spend
}

// RepoWeekRow is one delivery_week row (ENTITIES.md). HasMedian says whether a median exists at
// all — zero merged PRs is "not observed", never a 0-hour merge time.
type RepoWeekRow struct {
	Week             domain.Week
	Repo             string // "" is the fleet row
	Commits          int
	PROpened         int
	PRMerged         int
	MedianMergeHours float64
	HasMedian        bool
	Reverted         int
	ClaudeAssisted   int
	CostUSD          float64
	Sessions         int
	People           int // distinct authors; a repository below the floor folds on read
	SpendPeople      int // distinct people whose sessions are behind CostUSD; below the floor it is withheld
}

// Money is one window's spend as the screens need to name it: the counted cost, the tokens behind
// it (so a zero can say "unpriced models" instead of $0.00), and how much of the cost was
// table-priced (cost_estimated) so mixed money is named (SPEC: Metrics rules).
type Money struct {
	Cost         float64
	Tokens       int64
	EstimatedUSD float64
	Unpriced     int
}

// TrendPoint is one week's commits for one repository — the 12-week sparkline source.
type TrendPoint struct {
	Week    domain.Week
	Repo    string
	Commits int
	People  int // distinct authors that week: below the floor the point is withheld
}

// GitRowStore is the git rows' storage side. Consumer: the git sync use case.
type GitRowStore interface {
	SaveCommits(ctx context.Context, commits []domain.Commit) error
	SavePullRequests(ctx context.Context, prs []domain.PullRequest) error
	MatchSession(ctx context.Context, pseudonym string, at int64) (string, error)
	PutStatus(ctx context.Context, key, value string) error
}

// DeliveryStore is the delivery rollup's storage side. Consumers: the week rebuild and the
// Delivery view. Everything reads rollups or the raw window the rebuild is standing on; the view
// prefers the rollup so old weeks keep answering after raw retention has passed.
type DeliveryStore interface {
	WeekGitAggregates(ctx context.Context, from, to int64) ([]RepoWeek, error)
	CostForSessions(ctx context.Context, sessionIDs []string, from, to int64) (Money, error)
	WeekMoney(ctx context.Context, from, to int64) (Money, error)
	WeekSessionCounts(ctx context.Context, from, to int64) (commits, prs, sessions int, err error)
	ReplaceDeliveryWeek(ctx context.Context, week domain.Week, fleet RepoWeekRow, rows []RepoWeekRow) error
	DeliveryRows(ctx context.Context, week domain.Week) (fleet RepoWeekRow, rows []RepoWeekRow, err error)
	Trend(ctx context.Context, sinceWeek domain.Week) ([]TrendPoint, error)
}
