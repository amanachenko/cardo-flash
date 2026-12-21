package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// A home-grown name stays named when installed or loaded people reach the floor; org and
// built-in names always do. The folded 'other' row carries the LARGEST folded group's people,
// never the union, and the summed sessions and uses.
func TestAdoptionFloorFoldsSmallHomeGrownNames(t *testing.T) {
	rows := []domain.AdoptionStage{
		{Artifact: "release-notes", Kind: "skill", IsOrg: true, Installed: 2, Loaded: 1},
		{Artifact: "/init", Kind: "command", IsBuiltin: true, Loaded: 1},
		{Artifact: "sql-style", Kind: "skill", Installed: 9, Loaded: 1},
		{Artifact: "tiny-a", Kind: "skill", Installed: 3, Loaded: 2, Repeat: 1, Sessions: 4, Uses: 6},
		{Artifact: "tiny-b", Kind: "skill", Installed: 4, Loaded: 1, Sessions: 1, Uses: 2},
	}
	named, other, folded := Adoption(rows, 5)
	if len(named) != 3 || named[2].Artifact != "sql-style" {
		t.Fatalf("named = %+v", named)
	}
	if folded != 2 || other.Installed != 4 || other.Loaded != 2 || other.Repeat != 1 || other.Sessions != 5 || other.Uses != 8 {
		t.Fatalf("other = %+v folded %d", other, folded)
	}

	adopters := []domain.NewAdopters{
		{Artifact: "sql-style", Kind: "skill", Week: "2026-W40", Adopters: 3},
		{Artifact: "tiny-a", Kind: "skill", Week: "2026-W41", Adopters: 2},
		{Artifact: "tiny-b", Kind: "skill", Week: "2026-W41", Adopters: 1},
	}
	got := NewAdopters(adopters, named)
	if len(got) != 2 || got[1].Artifact != ScopeOther || got[1].Adopters != 2 {
		t.Fatalf("new adopters after the floor = %+v", got)
	}
}
