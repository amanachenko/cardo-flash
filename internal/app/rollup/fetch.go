package rollup

import (
	"context"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Fetcher is the read side of the rollups (week.go: "the SQLite adapter implements both; cmd
// wires them"). Every method reads a rollup table through its page-shaped covering index and
// returns named rows — a reader never hides data and never touches raw. Service runs are not in
// the rollups to begin with, so nothing here can count one.
//
// The week arguments are inclusive labels ("2026-W39".."2026-W46"); every window is closed, and
// the arithmetic that produced it is WeekOf/AddWeeks on the Monday, never on label digits.
type Fetcher interface {
	// FleetSeries is the fleet's week sums (person_week summed over each week), one row per
	// week in [from, to]. The Overview numbers and their sparklines are built from these.
	FleetSeries(ctx context.Context, from, to domain.Week) ([]domain.FleetWeek, error)
	// Reach is every named artifact group in one week (artifact_week rows for the week).
	Reach(ctx context.Context, week domain.Week) ([]domain.ArtifactWeek, error)
	// ReachSeries is one artifact's weekly reach (artifact_week rows for [from, to]).
	ReachSeries(ctx context.Context, artifact, kind string, from, to domain.Week) ([]domain.ArtifactWeek, error)
	// TeamWeeks is the week's team rows (team_week). The caller applies the team floor.
	TeamWeeks(ctx context.Context, week domain.Week) ([]domain.TeamWeek, error)
	// Delivery is the week's per-repository rows (delivery_week; rebuilt by the delivery
	// package's WeekRebuilder, read here).
	Delivery(ctx context.Context, week domain.Week) ([]domain.DeliveryWeek, error)
	// PersonWeeks is one person's own rows in [from, to] — /me and the before/after windows.
	// Scoped by pseudonym: it can return no other person's figures.
	PersonWeeks(ctx context.Context, pseudonym string, from, to domain.Week) ([]domain.PersonWeek, error)
	// FirstUses is each person's first-use week of one artifact (MIN(week) per person over
	// artifact_person_week). A person who used it only in a frozen week still appears — the
	// rollup is kept forever.
	FirstUses(ctx context.Context, artifact, kind string) (map[string]domain.Week, error)
}

// Compare is the before/after use case (SPEC: Before/after; UI.md: Artifact detail): for one
// artifact, each person's four weeks before their first use against the four weeks after it,
// with the first-use week excluded. The measures are the person's whole work in those weeks —
// before first use there are no artifact-scoped calls to measure. Primary = failed calls / 100
// tool calls; secondary = cost / 100 tool calls.
//
// People come out in pseudonym order, so the dots are in a stable order for tests and screens;
// the dots themselves are anonymous and carry no pseudonym.
func Compare(ctx context.Context, f Fetcher, artifact, kind string) (domain.BeforeAfter, error) {
	windows, err := FetchWindows(ctx, f, artifact, kind)
	if err != nil {
		return domain.BeforeAfter{}, err
	}
	return AssembleBeforeAfter(artifact, kind, windows), nil
}
