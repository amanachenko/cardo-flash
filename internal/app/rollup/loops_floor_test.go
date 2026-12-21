package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestLoopsNamesOnlyReposTheFloorNames(t *testing.T) {
	got := Loops([]domain.LoopWeek{
		{Tool: "Bash", Repo: "example/mobile-app", Loops: 30, Sessions: 12, People: 4},
		{Tool: "Bash", Repo: "", Loops: 20, Sessions: 10, People: 6},
		{Tool: "Bash", Repo: "example/tiny", Loops: 3, Sessions: 1, People: 1},
		{Tool: "Bash", Repo: "example/side", Loops: 2, Sessions: 1, People: 2},
		{Tool: "mcp__secret__run", Repo: "example/mobile-app", Loops: 9, Sessions: 2, People: 1},
	}, map[string]bool{"example/mobile-app": true}, 5)
	want := []domain.LoopWeek{
		{Tool: "Bash", Repo: "example/mobile-app", Loops: 30, Sessions: 12, People: 4},
		{Tool: "Bash", Repo: RepoUnknown, Loops: 20, Sessions: 10, People: 6},
		{Tool: OtherTools, Repo: "example/mobile-app", Loops: 9, Sessions: 2, People: 1},
		{Tool: "Bash", Repo: OtherRepos, Loops: 5, Sessions: 2, People: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
