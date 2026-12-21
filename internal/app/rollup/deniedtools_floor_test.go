package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// A denied tool fewer than floor people had denied folds into one row at the end, and at most
// top tools are named.
func TestDeniedToolsFoldBelowTheFloor(t *testing.T) {
	rows := []domain.NamedCount{
		{Name: "Bash", Count: 40, People: 9},
		{Name: "mcp__sam_notes__write", Count: 12, People: 1},
		{Name: "Edit", Count: 7, People: 5},
		{Name: "WebFetch", Count: 3, People: 4},
		{Name: "Write", Count: 2, People: 6},
	}
	got := DeniedTools(rows, 5, 2)
	want := []domain.NamedCount{
		{Name: "Bash", Count: 40, People: 9},
		{Name: "Edit", Count: 7, People: 5},
		{Name: "other (below 5 people)", Count: 15},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := DeniedTools(nil, 0, 6); len(got) != 0 {
		t.Errorf("no denials: got %+v, want none", got)
	}
}
