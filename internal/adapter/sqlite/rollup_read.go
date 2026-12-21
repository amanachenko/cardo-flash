// The rollup read side on real SQLite: the page queries (queries.sql, one covering index each)
// assembled into the domain read models the screens render. SQL stays here and week arithmetic,
// the floor and the windows stay in internal/app/rollup — this file only maps rows.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Compile-time proof: the ports the screens call are served from the rollups.
var _ interface {
	Overview(ctx context.Context, week domain.Week) ([]domain.Metric, error)
	Delivery(ctx context.Context, week domain.Week) ([]domain.DeliveryWeek, error)
	PersonWeek(ctx context.Context, pseudonym string, week domain.Week) ([]domain.Metric, error)
	Reach(ctx context.Context, week domain.Week) ([]domain.ArtifactWeek, error)
	BeforeAfter(ctx context.Context, artifact, kind string) (domain.BeforeAfter, error)
} = (*Store)(nil)

// ns wraps a parameter value for the generated queries (rollup columns are nullable).
func ns(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// FleetSeries is the fleet's week sums (person_week summed per week). The weeks are inclusive
// labels; the caller computes them with rollup.WeekOf.
func (s *Store) FleetSeries(ctx context.Context, from, to domain.Week) ([]domain.FleetWeek, error) {
	rows, err := New(s.db).FleetSeries(ctx, FleetSeriesParams{FromWeek: ns(string(from)), ToWeek: ns(string(to))})
	if err != nil {
		return nil, fmt.Errorf("fleet series %s..%s: %w", from, to, err)
	}
	out := make([]domain.FleetWeek, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.FleetWeek{
			Week:             domain.Week(r.Week.String),
			People:           int(r.People),
			Sessions:         int(r.Sessions),
			Turns:            int(r.Turns),
			InputTokens:      r.InputTokens,
			OutputTokens:     r.OutputTokens,
			CacheReadTokens:  r.CacheReadTokens,
			CacheWriteTokens: r.CacheWriteTokens,
			CostUSD:          r.CostUsd,
			CostEstimatedUSD: r.CostEstimatedUsd,
			ToolCalls:        int(r.ToolCalls),
			FailedCalls:      int(r.FailedCalls),
			Loops:            int(r.Loops),
			Compactions:      int(r.Compactions),
			Commits:          int(r.Commits),
			PRs:              int(r.Prs),
			PermissionWaitMS: r.PermissionWaitMs,
		})
	}
	return out, nil
}

// Reach is every named artifact group in one week, people descending — the order the floor folds
// the tail in (rollup.Artifacts).
func (s *Store) Reach(ctx context.Context, week domain.Week) ([]domain.ArtifactWeek, error) {
	rows, err := New(s.db).ArtifactReach(ctx, ArtifactReachParams{FromWeek: ns(string(week)), ToWeek: ns(string(week))})
	if err != nil {
		return nil, fmt.Errorf("reach %s: %w", week, err)
	}
	return mapArtifactWeeks(rows), nil
}

// ReachSeries is one artifact's weekly reach.
func (s *Store) ReachSeries(ctx context.Context, artifact, kind string, from, to domain.Week) ([]domain.ArtifactWeek, error) {
	rows, err := New(s.db).ArtifactReachSeries(ctx, ArtifactReachSeriesParams{
		ArtName: ns(artifact), ArtKind: ns(kind), FromWeek: ns(string(from)), ToWeek: ns(string(to)),
	})
	if err != nil {
		return nil, fmt.Errorf("reach series %s/%s: %w", kind, artifact, err)
	}
	return mapArtifactWeeks(rows), nil
}

func mapArtifactWeeks(rows []ArtifactWeek) []domain.ArtifactWeek {
	out := make([]domain.ArtifactWeek, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.ArtifactWeek{
			Week:      domain.Week(r.Week.String),
			Artifact:  r.Artifact.String,
			Kind:      r.Kind.String,
			IsOrg:     r.IsOrg.Int64 != 0,
			IsBuiltin: r.IsBuiltin.Int64 != 0,
			People:    int(r.People.Int64),
			Sessions:  int(r.Sessions.Int64),
			Uses:      int(r.Uses.Int64),
			Teams:     int(r.Teams.Int64),
			FirstWeek: domain.Week(r.FirstWeek.String),
		})
	}
	return out
}

// TeamWeeks is the week's team rows. The caller applies the team floor (rollup.Teams): a team
// below it has no row at all.
func (s *Store) TeamWeeks(ctx context.Context, week domain.Week) ([]domain.TeamWeek, error) {
	rows, err := New(s.db).TeamWeeks(ctx, TeamWeeksParams{FromWeek: ns(string(week)), ToWeek: ns(string(week))})
	if err != nil {
		return nil, fmt.Errorf("team weeks %s: %w", week, err)
	}
	out := make([]domain.TeamWeek, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.TeamWeek{
			Week:        domain.Week(r.Week.String),
			Team:        r.Team.String,
			Area:        r.Area.String,
			People:      int(r.People.Int64),
			Sessions:    int(r.Sessions.Int64),
			CostUSD:     r.CostUsd.Float64,
			ToolCalls:   int(r.ToolCalls.Int64),
			FailedCalls: int(r.FailedCalls.Int64),
			Loops:       int(r.Loops.Int64),
			Compactions: int(r.Compactions.Int64),
		})
	}
	return out, nil
}

// AreaWeeks is the week's area rows. The caller applies the floor (rollup.Areas).
func (s *Store) AreaWeeks(ctx context.Context, week domain.Week) ([]domain.AreaWeek, error) {
	rows, err := New(s.db).AreaWeeks(ctx, AreaWeeksParams{FromWeek: ns(string(week)), ToWeek: ns(string(week))})
	if err != nil {
		return nil, fmt.Errorf("area weeks %s: %w", week, err)
	}
	out := make([]domain.AreaWeek, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.AreaWeek{
			Week:        domain.Week(r.Week.String),
			Area:        r.Area.String,
			Teams:       int(r.Teams.Int64),
			People:      int(r.People.Int64),
			Sessions:    int(r.Sessions.Int64),
			CostUSD:     r.CostUsd.Float64,
			ToolCalls:   int(r.ToolCalls.Int64),
			FailedCalls: int(r.FailedCalls.Int64),
			Loops:       int(r.Loops.Int64),
			Compactions: int(r.Compactions.Int64),
		})
	}
	return out, nil
}

// VersionWeeks is the fleet by Claude Code version over [from, to]. The caller applies the
// floor (rollup.Versions).
func (s *Store) VersionWeeks(ctx context.Context, from, to domain.Week) ([]domain.VersionWeek, error) {
	rows, err := New(s.db).VersionWeeks(ctx, VersionWeeksParams{FromWeek: ns(string(from)), ToWeek: ns(string(to))})
	if err != nil {
		return nil, fmt.Errorf("version weeks %s..%s: %w", from, to, err)
	}
	out := make([]domain.VersionWeek, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.VersionWeek{
			Week:             domain.Week(r.Week.String),
			Version:          r.Version.String,
			People:           int(r.People.Int64),
			Sessions:         int(r.Sessions.Int64),
			Requests:         int(r.Requests.Int64),
			InputTokens:      r.InputTokens.Int64,
			CacheReadTokens:  r.CacheReadTokens.Int64,
			CacheWriteTokens: r.CacheWriteTokens.Int64,
			OutputTokens:     r.OutputTokens.Int64,
			ToolCalls:        int(r.ToolCalls.Int64),
			FileReads:        int(r.FileReads.Int64),
			Edits:            int(r.Edits.Int64),
		})
	}
	return out, nil
}

// Delivery is the week's per-repository rows. Serves both rollup.Fetcher and port.RollupReader —
// one method, one meaning.
func (s *Store) Delivery(ctx context.Context, week domain.Week) ([]domain.DeliveryWeek, error) {
	rows, err := New(s.db).Delivery(ctx, DeliveryParams{FromWeek: ns(string(week)), ToWeek: ns(string(week))})
	if err != nil {
		return nil, fmt.Errorf("delivery %s: %w", week, err)
	}
	out := make([]domain.DeliveryWeek, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.DeliveryWeek{
			Week:             domain.Week(r.Week.String),
			Repo:             r.Repo.String,
			Commits:          int(r.Commits.Int64),
			PROpened:         int(r.PrsOpened.Int64),
			PRMerged:         int(r.PrsMerged.Int64),
			MedianMergeHours: r.MedianMergeHours.Float64,
			Reverted:         int(r.Reverted.Int64),
			ClaudeAssisted:   int(r.ClaudeAssisted.Int64),
			CostUSD:          r.CostUsd.Float64,
			Sessions:         int(r.Sessions.Int64),
			People:           int(r.People.Int64),
			SpendPeople:      int(r.SpendPeople.Int64),
		})
	}
	return out, nil
}

// PersonWeeks is one person's own rows in [from, to] — scoped by pseudonym, so it can return no
// other person's figures (/me and the before/after windows).
func (s *Store) PersonWeeks(ctx context.Context, pseudonym string, from, to domain.Week) ([]domain.PersonWeek, error) {
	rows, err := New(s.db).PersonWeekSeries(ctx, PersonWeekSeriesParams{
		Pseudonym: ns(pseudonym), FromWeek: ns(string(from)), ToWeek: ns(string(to)),
	})
	if err != nil {
		return nil, fmt.Errorf("person weeks %s..%s: %w", from, to, err)
	}
	out := make([]domain.PersonWeek, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.PersonWeek{
			Pseudonym:          r.Pseudonym.String,
			Week:               domain.Week(r.Week.String),
			Sessions:           int(r.Sessions.Int64),
			ActiveDays:         int(r.ActiveDays.Int64),
			Turns:              int(r.Turns.Int64),
			InputTokens:        r.InputTokens.Int64,
			OutputTokens:       r.OutputTokens.Int64,
			CacheReadTokens:    r.CacheReadTokens.Int64,
			CacheWriteTokens:   r.CacheWriteTokens.Int64,
			CostUSD:            r.CostUsd.Float64,
			CostEstimatedUSD:   r.CostEstimatedUsd.Float64,
			ToolCalls:          int(r.ToolCalls.Int64),
			FailedCalls:        int(r.FailedCalls.Int64),
			Loops:              int(r.Loops.Int64),
			Compactions:        int(r.Compactions.Int64),
			PermissionWaitMS:   r.PermissionWaitMs.Int64,
			ContextStartTokens: r.ContextStartTokens.Int64,
			Commits:            int(r.Commits.Int64),
			PRs:                int(r.Prs.Int64),
		})
	}
	return out, nil
}

// FirstUses is each person's first-use week of one artifact, from the rollup kept forever.
func (s *Store) FirstUses(ctx context.Context, artifact, kind string) (map[string]domain.Week, error) {
	rows, err := New(s.db).ArtifactFirstUses(ctx, ArtifactFirstUsesParams{ArtName: ns(artifact), ArtKind: ns(kind)})
	if err != nil {
		return nil, fmt.Errorf("first uses %s/%s: %w", kind, artifact, err)
	}
	out := make(map[string]domain.Week, len(rows))
	for _, r := range rows {
		week, ok := r.FirstWeek.(string)
		if !ok {
			continue // never invent a week: a person without one is not in the comparison
		}
		out[r.Pseudonym.String] = domain.Week(week)
	}
	return out, nil
}

// Overview is the week's headline measures (port.RollupReader): the fleet sums assembled into the
// eight named metrics with their volumes. An empty week returns the metrics marked NotObserved —
// "not observed" is not zero.
func (s *Store) Overview(ctx context.Context, week domain.Week) ([]domain.Metric, error) {
	fleet, err := s.FleetSeries(ctx, week, week)
	if err != nil {
		return nil, err
	}
	if len(fleet) == 0 {
		return rollup.OverviewMetrics(domain.FleetWeek{Week: week}), nil
	}
	return rollup.OverviewMetrics(fleet[0]), nil
}

// PersonWeek returns one person's own measures for the week (page: /me).
func (s *Store) PersonWeek(ctx context.Context, pseudonym string, week domain.Week) ([]domain.Metric, error) {
	rows, err := s.PersonWeeks(ctx, pseudonym, week, week)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return rollup.PersonMetrics(domain.PersonWeek{Pseudonym: pseudonym, Week: week}), nil
	}
	return rollup.PersonMetrics(rows[0]), nil
}

// BeforeAfter is the four weeks before first use against the four after (port.ArtifactReader):
// windows and rates are the rollup package's semantics; this side only fetches the rollup rows.
func (s *Store) BeforeAfter(ctx context.Context, artifact, kind string) (domain.BeforeAfter, error) {
	return rollup.Compare(ctx, s, artifact, kind)
}
