package sqlite

// Read side of adoption (installed → loaded → used, new adopters, retention, rollout progress)
// and the raw-window series behind the Overview widgets. Every statement is a sqlc query in
// queries.sql; this file only maps rows onto the domain read models. The floor is applied by the
// caller (internal/app/rollup), never here.

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

func anyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	}
	return fmt.Sprint(v)
}

// AdoptionWeeks returns every artifact's funnel over the week range [from, to]: installed people
// (artifact_available), loaded and repeat people (artifact_person_week), the four-week retention
// cohort ending at to, and the first-seen week. Rows are ordered by loaded people, then installed.
func (s *Store) AdoptionWeeks(ctx context.Context, from, to domain.Week) ([]domain.AdoptionStage, error) {
	q := New(s.db)
	fromTS, _, err := rollup.WeekRange(from)
	if err != nil {
		return nil, err
	}
	_, toTS, err := rollup.WeekRange(to)
	if err != nil {
		return nil, err
	}
	byKey := map[string]*domain.AdoptionStage{}
	get := func(name, kind string) *domain.AdoptionStage {
		k := kind + "\x00" + name
		if r, ok := byKey[k]; ok {
			return r
		}
		r := &domain.AdoptionStage{Artifact: name, Kind: kind}
		byKey[k] = r
		return r
	}

	inst, err := q.AdoptionInstalled(ctx, AdoptionInstalledParams{FromTs: fromTS, ToTs: toTS})
	if err != nil {
		return nil, fmt.Errorf("adoption installed: %w", err)
	}
	for _, r := range inst {
		get(r.Name, r.Kind).Installed = int(r.People)
	}
	use, err := q.AdoptionUse(ctx, AdoptionUseParams{FromWeek: ns(string(from)), ToWeek: ns(string(to))})
	if err != nil {
		return nil, fmt.Errorf("adoption use: %w", err)
	}
	for _, r := range use {
		a := get(r.Artifact.String, r.Kind.String)
		a.Loaded, a.Repeat, a.Sessions, a.Uses = int(r.People), int(r.RepeatPeople), int(r.Sessions), int(r.Uses)
	}
	cohortTo, err := rollup.AddWeeks(to, -4)
	if err != nil {
		return nil, err
	}
	recentFrom, err := rollup.AddWeeks(to, -3)
	if err != nil {
		return nil, err
	}
	ret, err := q.AdoptionRetention(ctx, AdoptionRetentionParams{RecentFrom: ns(string(recentFrom)), ToWeek: ns(string(to)), CohortTo: string(cohortTo)})
	if err != nil {
		return nil, fmt.Errorf("adoption retention: %w", err)
	}
	for _, r := range ret {
		if a, ok := byKey[r.Kind.String+"\x00"+r.Artifact.String]; ok {
			a.Cohort, a.Retained = int(r.Cohort), int(r.Retained)
		}
	}
	firsts, err := q.ArtifactFirstSeenAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("first seen: %w", err)
	}
	for _, f := range firsts {
		if a, ok := byKey[f.Kind.String+"\x00"+f.Artifact.String]; ok {
			a.FirstWeek = domain.Week(f.FirstWeek.String)
			a.IsOrg = f.IsOrg.Int64 == 1
			a.IsBuiltin = f.IsBuiltin.Int64 == 1
		}
	}

	out := make([]domain.AdoptionStage, 0, len(byKey))
	for _, a := range byKey {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Loaded != out[j].Loaded {
			return out[i].Loaded > out[j].Loaded
		}
		if out[i].Installed != out[j].Installed {
			return out[i].Installed > out[j].Installed
		}
		if out[i].Artifact != out[j].Artifact {
			return out[i].Artifact < out[j].Artifact
		}
		return out[i].Kind < out[j].Kind
	})
	return out, nil
}

// NewAdopters returns first-load counts per artifact and week for weeks in [from, to].
func (s *Store) NewAdopters(ctx context.Context, from, to domain.Week) ([]domain.NewAdopters, error) {
	rows, err := New(s.db).AdoptionNewAdopters(ctx, AdoptionNewAdoptersParams{FromWeek: string(from), ToWeek: string(to)})
	if err != nil {
		return nil, fmt.Errorf("new adopters: %w", err)
	}
	out := make([]domain.NewAdopters, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.NewAdopters{Artifact: r.Artifact.String, Kind: r.Kind.String,
			Week: domain.Week(anyString(r.FirstWeek)), Adopters: int(r.Adopters)})
	}
	return out, nil
}

// RolloutReach returns each rollout row with the people who have loaded it up to the week.
func (s *Store) RolloutReach(ctx context.Context, to domain.Week) ([]domain.RolloutReach, error) {
	rows, err := New(s.db).RolloutReach(ctx, sql.NullString{String: string(to), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("rollout reach: %w", err)
	}
	out := make([]domain.RolloutReach, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.RolloutReach{Artifact: r.Artifact, Kind: r.Kind, ArrivedAt: r.ArrivedAt, Mode: r.Mode, People: int(r.People)})
	}
	return out, nil
}

// ModelSpend returns spend and turns per model and UTC day in [fromTS, toTS).
func (s *Store) ModelSpend(ctx context.Context, fromTS, toTS int64) ([]domain.DailyAmount, error) {
	rows, err := New(s.db).ModelSpendDaily(ctx, ModelSpendDailyParams{FromTs: fromTS, ToTs: toTS})
	if err != nil {
		return nil, fmt.Errorf("model spend: %w", err)
	}
	out := make([]domain.DailyAmount, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.DailyAmount{Day: r.Day, Name: anyString(r.Model), Turns: int(r.Turns), CostUSD: r.CostUsd})
	}
	return out, nil
}

// AttributedSpend returns spend attributed to one artifact kind per name and UTC day.
func (s *Store) AttributedSpend(ctx context.Context, kind string, fromTS, toTS int64) ([]domain.DailyAmount, error) {
	rows, err := New(s.db).AttributedSpendDaily(ctx, AttributedSpendDailyParams{Kind: kind, FromTs: fromTS, ToTs: toTS})
	if err != nil {
		return nil, fmt.Errorf("attributed spend: %w", err)
	}
	out := make([]domain.DailyAmount, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.DailyAmount{Day: r.Day, Name: r.Name, Turns: int(r.Turns), CostUSD: r.CostUsd})
	}
	return out, nil
}

// ToolStats returns calls, failures and permission waits per tool in [fromTS, toTS).
func (s *Store) ToolStats(ctx context.Context, fromTS, toTS int64) ([]domain.ToolStat, error) {
	rows, err := New(s.db).ToolFailures(ctx, ToolFailuresParams{FromTs: fromTS, ToTs: toTS})
	if err != nil {
		return nil, fmt.Errorf("tool stats: %w", err)
	}
	out := make([]domain.ToolStat, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.ToolStat{Tool: r.ToolName, Calls: int(r.Calls), Failed: int(r.Failed), Waited: int(r.Waited), WaitMS: r.WaitMs})
	}
	return out, nil
}

// ActivityHeat returns turns and people per UTC weekday and hour in [fromTS, toTS).
func (s *Store) ActivityHeat(ctx context.Context, fromTS, toTS int64) ([]domain.HeatCell, error) {
	rows, err := New(s.db).ActivityHeatmap(ctx, ActivityHeatmapParams{FromTs: fromTS, ToTs: toTS})
	if err != nil {
		return nil, fmt.Errorf("activity heatmap: %w", err)
	}
	out := make([]domain.HeatCell, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.HeatCell{Weekday: int(r.Weekday), Hour: int(r.Hour), Turns: int(r.Turns), People: int(r.People)})
	}
	return out, nil
}

// HookTime returns hook runs and time per source and UTC day in [fromTS, toTS).
func (s *Store) HookTime(ctx context.Context, fromTS, toTS int64) ([]domain.HookDay, error) {
	rows, err := New(s.db).HookTimeDaily(ctx, HookTimeDailyParams{FromTs: fromTS, ToTs: toTS})
	if err != nil {
		return nil, fmt.Errorf("hook time: %w", err)
	}
	out := make([]domain.HookDay, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.HookDay{Day: r.Day, Source: r.Source, Runs: int(r.Runs), MS: r.DurationMs, People: int(r.People)})
	}
	return out, nil
}

// KindFunnel returns one kind's week funnel in distinct people.
func (s *Store) KindFunnel(ctx context.Context, kind string, week domain.Week) (domain.KindFunnel, error) {
	f := domain.KindFunnel{Kind: kind}
	from, to, err := rollup.WeekRange(week)
	if err != nil {
		return f, err
	}
	q := New(s.db)
	inst, err := q.AdoptionKindInstalled(ctx, AdoptionKindInstalledParams{Kind: kind, FromTs: from, ToTs: to})
	if err != nil {
		return f, fmt.Errorf("kind installed: %w", err)
	}
	prior, err := rollup.AddWeeks(week, -4)
	if err != nil {
		return f, err
	}
	use, err := q.AdoptionKindUse(ctx, AdoptionKindUseParams{PriorFrom: ns(string(prior)), Week: ns(string(week)), Kind: ns(kind)})
	if err != nil {
		return f, fmt.Errorf("kind use: %w", err)
	}
	f.Installed, f.Loaded, f.Repeat, f.Returning = int(inst), int(use.People), int(use.RepeatPeople), int(use.ReturningPeople)
	return f, nil
}

// TeamModelSpend returns spend and turns per team label and model in [fromTS, toTS).
func (s *Store) TeamModelSpend(ctx context.Context, fromTS, toTS int64) ([]domain.TeamModelSpend, error) {
	rows, err := New(s.db).TeamModelSpend(ctx, TeamModelSpendParams{FromTs: fromTS, ToTs: toTS})
	if err != nil {
		return nil, fmt.Errorf("team model spend: %w", err)
	}
	out := make([]domain.TeamModelSpend, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.TeamModelSpend{Team: r.Team.String, Model: anyString(r.Model), Turns: int(r.Turns), CostUSD: r.CostUsd})
	}
	return out, nil
}
