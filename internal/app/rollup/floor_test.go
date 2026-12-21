package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func artifact(name string, scopeHome bool, people int) domain.ArtifactWeek {
	row := domain.ArtifactWeek{Week: "2026-W45", Artifact: name, Kind: "skill", People: people,
		Sessions: people * 2, Uses: people * 4}
	return row
}

func TestFloorFoldsThreePeopleAndNamesFive(t *testing.T) {
	// Acceptance: 3 people using a home-grown artifact -> 'other'; 5 -> the name.
	three := []domain.ArtifactWeek{artifact("deploy-check", true, 3)}
	rows := Artifacts(three, DefaultMinGroupSize)
	if len(rows) != 1 || rows[0].Artifact != ScopeOther {
		t.Fatalf("3 home-grown people: rows = %+v, want one 'other'", rows)
	}
	if rows[0].Folded != 1 || rows[0].People != 3 || rows[0].Sessions != 6 || rows[0].Uses != 12 {
		t.Errorf("other aggregate = %+v", rows[0])
	}
	if rows[0].Kind != "" || rows[0].FirstWeek != "" {
		t.Errorf("other must carry no kind or first week: %+v", rows[0])
	}

	five := []domain.ArtifactWeek{artifact("deploy-check", true, 5)}
	rows = Artifacts(five, DefaultMinGroupSize)
	if len(rows) != 1 || rows[0].Artifact != "deploy-check" {
		t.Fatalf("5 home-grown people: rows = %+v, want the name", rows)
	}
	if rows[0].Scope != ScopeHome {
		t.Errorf("scope = %s, want home", rows[0].Scope)
	}
}

func TestFloorAlwaysNamesOrgAndBuiltins(t *testing.T) {
	org := artifact("review-bot", false, 2)
	org.IsOrg = true
	builtin := artifact("Compact", false, 1)
	builtin.IsBuiltin = true
	rows := Artifacts([]domain.ArtifactWeek{org, builtin, artifact("tiny-home", true, 2)}, 5)

	names := map[string]string{}
	for _, r := range rows {
		names[r.Artifact] = r.Scope
	}
	if names["review-bot"] != ScopeOrg {
		t.Errorf("org artifact folded or mis-scoped: %+v", names)
	}
	if names["Compact"] != ScopeBuiltin {
		t.Errorf("builtin folded or mis-scoped: %+v", names)
	}
	if _, ok := names["tiny-home"]; ok {
		t.Errorf("home-grown below the floor must fold, got %v", names)
	}
	if names[ScopeOther] != ScopeOther {
		t.Errorf("missing the 'other' aggregate: %v", names)
	}
}

func TestOtherAggregateNeverLeaksTheHiddenSet(t *testing.T) {
	// 'other' people is the LARGEST folded group, never the union; sessions and uses sum.
	rows := Artifacts([]domain.ArtifactWeek{
		artifact("a", true, 3),
		artifact("b", true, 2),
		artifact("c", true, 1),
	}, 5)
	last := rows[len(rows)-1]
	if last.Artifact != ScopeOther {
		t.Fatalf("want 'other' last, got %+v", rows)
	}
	if last.People != 3 {
		t.Errorf("other.people = %d, want the largest folded group (3)", last.People)
	}
	if last.Sessions != 12 || last.Uses != 24 {
		t.Errorf("other sums = sessions %d uses %d, want 12 and 24", last.Sessions, last.Uses)
	}
	if last.Folded != 3 {
		t.Errorf("other.Folded = %d, want 3", last.Folded)
	}
	if last.Teams != 0 {
		t.Errorf("other.Teams = %d, want 0 (the union is not published)", last.Teams)
	}
}

func TestFloorKeepsNamedOrderAndAppendsOther(t *testing.T) {
	rows := Artifacts([]domain.ArtifactWeek{
		{Week: "2026-W45", Artifact: "big", Kind: "skill", People: 9},
		{Week: "2026-W45", Artifact: "small", Kind: "skill", People: 2},
		{Week: "2026-W45", Artifact: "mid", Kind: "command", People: 5},
	}, 5)
	if len(rows) != 3 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].Artifact != "big" || rows[1].Artifact != "mid" || rows[2].Artifact != ScopeOther {
		t.Errorf("order = %s, %s, %s", rows[0].Artifact, rows[1].Artifact, rows[2].Artifact)
	}
}

func TestFloorDefaultsWhenSettingIsGone(t *testing.T) {
	rows := Artifacts([]domain.ArtifactWeek{artifact("x", true, 4)}, 0)
	if rows[0].Artifact != ScopeOther {
		t.Errorf("floor 0 must fall back to %d: %+v", DefaultMinGroupSize, rows)
	}
}

func TestTeamFloorDropsSmallTeamsEntirely(t *testing.T) {
	// Acceptance: a team of 3 -> no row; 5 -> a row. Below the floor a team is not folded
	// into an aggregate — it is simply not named.
	rows := Teams([]domain.TeamWeek{
		{Week: "2026-W45", Team: "alpha", People: 3, Sessions: 10},
		{Week: "2026-W45", Team: "beta", People: 5, Sessions: 20},
	}, DefaultMinGroupSize)
	if len(rows) != 1 || rows[0].Team != "beta" {
		t.Fatalf("Teams = %+v, want only beta", rows)
	}

	rows = Teams([]domain.TeamWeek{{Week: "2026-W45", Team: "alpha", People: 3}}, DefaultMinGroupSize)
	if len(rows) != 0 {
		t.Errorf("a team of 3 must have no row, got %+v", rows)
	}
	rows = Teams([]domain.TeamWeek{{Week: "2026-W45", Team: "alpha", People: 5}}, DefaultMinGroupSize)
	if len(rows) != 1 {
		t.Errorf("a team of 5 must have a row, got %+v", rows)
	}
}

// A repository's spend comes only from its authors who use Claude Code. Six authors of whom one
// does: the repository is named, its commits shown, its spend withheld.
func TestRepoSpendHasItsOwnFloor(t *testing.T) {
	rows := []domain.DeliveryWeek{
		{Repo: "", Commits: 40, CostUSD: 90, SpendPeople: 0},
		{Repo: "api", Commits: 20, CostUSD: 60, People: 6, SpendPeople: 5},
		{Repo: "web", Commits: 15, CostUSD: 25, People: 6, SpendPeople: 1},
		{Repo: "docs", Commits: 5, CostUSD: 5, People: 2, SpendPeople: 2},
	}
	got := map[string]domain.DeliveryWeek{}
	for _, r := range Repos(rows, 5) {
		got[r.Repo] = r
	}
	if r := got[""]; r.CostUSD != 90 || r.CostHidden {
		t.Errorf("the fleet row must pass through: %+v", r)
	}
	if r := got["api"]; r.CostUSD != 60 || r.CostHidden {
		t.Errorf("api has five people behind its spend: %+v", r)
	}
	if r := got["web"]; r.Commits != 15 || r.CostUSD != 0 || !r.CostHidden {
		t.Errorf("web's spend is one person's and must be withheld: %+v", r)
	}
	if r := got[OtherRepos]; r.CostUSD != 0 || !r.CostHidden {
		t.Errorf("the folded row's spend is two people's and must be withheld: %+v", r)
	}
}
