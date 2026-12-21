package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// The adoption and widget queries run against a realistic seed: the funnel narrows, the rollout
// counts its people, the new adopters add up to the people who ever loaded it, and the raw-window
// series return rows for the window.
func TestAdoptionAndWidgetQueries(t *testing.T) {
	s, err := Open(t.TempDir() + "/a.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	seedWidgets(t, s, now)
	ctx := context.Background()
	if err := s.RebuildWeeks(ctx, spanWeeks(t, s)); err != nil {
		t.Fatal(err)
	}
	week := rollup.WeekOf(now)

	rows, err := s.AdoptionWeeks(ctx, week, week)
	if err != nil {
		t.Fatal(err)
	}
	find := func(name string) domain.AdoptionStage {
		for _, r := range rows {
			if r.Artifact == name {
				return r
			}
		}
		t.Fatalf("no adoption row for %s", name)
		return domain.AdoptionStage{}
	}
	sql := find("sql-style")
	if sql.Installed <= sql.Loaded || sql.Loaded == 0 || sql.Repeat > sql.Loaded {
		t.Fatalf("sql-style funnel does not narrow: %+v", sql)
	}
	if rn := find("release-notes"); !rn.IsOrg || rn.FirstWeek == "" || rn.Retained > rn.Cohort {
		t.Fatalf("release-notes = %+v", rn)
	}

	from, _ := rollup.AddWeeks(week, -20)
	adopters, err := s.NewAdopters(ctx, from, week)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, a := range adopters {
		if a.Artifact == "tdd" {
			total += a.Adopters
		}
	}
	var ever int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT pseudonym) FROM artifact_person_week WHERE artifact = 'tdd'`).Scan(&ever); err != nil {
		t.Fatal(err)
	}
	if total != ever || total == 0 {
		t.Fatalf("tdd new adopters %d, people who ever loaded it %d", total, ever)
	}

	f, err := s.KindFunnel(ctx, "skill", week)
	if err != nil {
		t.Fatal(err)
	}
	if f.Installed == 0 || f.Loaded == 0 || f.Repeat > f.Loaded || f.Returning > f.Loaded {
		t.Fatalf("skill funnel = %+v", f)
	}
	rolls, err := s.RolloutReach(ctx, week)
	if err != nil || len(rolls) != 2 || rolls[0].People == 0 {
		t.Fatalf("rollouts = %+v, %v", rolls, err)
	}

	lo, _, _ := rollup.WeekRange(from)
	_, hi, _ := rollup.WeekRange(week)
	if m, err := s.ModelSpend(ctx, lo, hi); err != nil || len(m) == 0 {
		t.Fatalf("model spend = %d rows, %v", len(m), err)
	}
	if a, err := s.AttributedSpend(ctx, "subagent", lo, hi); err != nil || len(a) == 0 {
		t.Fatalf("sub-agent spend = %d rows, %v", len(a), err)
	}
	if ts, err := s.ToolStats(ctx, lo, hi); err != nil || len(ts) == 0 || ts[0].Calls < ts[len(ts)-1].Calls {
		t.Fatalf("tool stats = %+v, %v", ts, err)
	}
	if h, err := s.ActivityHeat(ctx, lo, hi); err != nil || len(h) == 0 {
		t.Fatalf("heatmap = %d cells, %v", len(h), err)
	}
	if h, err := s.HookTime(ctx, lo, hi); err != nil || len(h) == 0 {
		t.Fatalf("hook time = %d rows, %v", len(h), err)
	}
}
