package adoption

import (
	"context"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

type fakeReader struct{}

func (fakeReader) AdoptionWeeks(_ context.Context, from, to domain.Week) ([]domain.AdoptionStage, error) {
	rows := []domain.AdoptionStage{
		{Artifact: "tdd", Kind: "skill", Installed: 20, Loaded: 8, Repeat: 6, Cohort: 5, Retained: 4, FirstWeek: "2026-W40"},
		{Artifact: "secret-skill", Kind: "skill", Installed: 2, Loaded: 1},
		{Artifact: "/review", Kind: "command", IsOrg: true, Loaded: 12, Repeat: 9},
	}
	if from != to { // the spread window: tdd was named, secret-skill never reached the floor
		rows[0].Loaded = 10
	}
	return rows, nil
}

func (fakeReader) NewAdopters(context.Context, domain.Week, domain.Week) ([]domain.NewAdopters, error) {
	return []domain.NewAdopters{
		{Artifact: "tdd", Kind: "skill", Week: "2026-W46", Adopters: 3},
		{Artifact: "tdd", Kind: "skill", Week: "2026-W47", Adopters: 2},
		{Artifact: "secret-skill", Kind: "skill", Week: "2026-W47", Adopters: 1},
	}, nil
}

func (fakeReader) RolloutReach(context.Context, domain.Week) ([]domain.RolloutReach, error) {
	return []domain.RolloutReach{{Artifact: "/review", Kind: "command", ArrivedAt: "2026-09-14", Mode: "org", People: 28}}, nil
}

func (fakeReader) KindFunnel(_ context.Context, kind string, _ domain.Week) (domain.KindFunnel, error) {
	return domain.KindFunnel{Kind: kind, Installed: 30, Loaded: 20, Repeat: 15, Returning: 12}, nil
}

func TestAdoptionAppliesTheFloorEverywhere(t *testing.T) {
	rep, err := Adoption(context.Background(), fakeReader{}, 5, "2026-W47", Options{Weeks: 4, Enrolled: 40})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Weeks) != 4 || rep.Weeks[0] != "2026-W44" || rep.Weeks[3] != "2026-W47" {
		t.Fatalf("weeks = %v", rep.Weeks)
	}
	for _, a := range rep.Artifacts {
		if a.Name == "secret-skill" {
			t.Fatal("a below-floor home-grown name reached the report")
		}
	}
	if rep.Other == nil || rep.Other.Folded != 1 || rep.Other.Installed != 2 {
		t.Fatalf("other = %+v", rep.Other)
	}
	var tdd Artifact
	for _, a := range rep.Artifacts {
		if a.Name == "tdd" {
			tdd = a
		}
	}
	if tdd.New != 2 || tdd.Unused() != 12 || tdd.Retained != 4 || tdd.Cohort != 5 {
		t.Fatalf("tdd = %+v", tdd)
	}
	last := rep.Spread[len(rep.Spread)-1]
	if last.ByName["secret-skill"] != 0 || last.ByName["other"] != 1 || last.Total != 3 {
		t.Fatalf("spread this week = %+v", last)
	}
	if rep.Funnel.Kind != "skill" || rep.Funnel.Loaded != 20 {
		t.Fatalf("funnel = %+v", rep.Funnel)
	}
	if len(rep.Rollouts) != 1 || rep.Rollouts[0].People != 28 || rep.Rollouts[0].Enrolled != 40 {
		t.Fatalf("rollouts = %+v", rep.Rollouts)
	}
	if got := rep.TopSpreading(3); len(got) != 1 || got[0] != "tdd" {
		t.Fatalf("top spreading = %v", got)
	}
	cmd, err := Adoption(context.Background(), fakeReader{}, 5, "2026-W47", Options{Kind: "command"})
	if err != nil || len(cmd.Artifacts) != 1 || cmd.Artifacts[0].Name != "/review" || cmd.Funnel.Kind != "command" {
		t.Fatalf("command-only report = %+v, %v", cmd.Artifacts, err)
	}
}
