package rollup

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestMCPSetsFoldsSmallSetsWithoutAMedian(t *testing.T) {
	got := MCPSets([]domain.MCPSetWeek{
		{Week: "2026-W10", Servers: "", Sessions: 200, People: 40, StartP50: 20000},
		{Week: "2026-W10", Servers: "jira", Sessions: 4, People: 3, StartP50: 21000},
		{Week: "2026-W10", Servers: "jira,sentry", Sessions: 2, People: 2, StartP50: 25000},
		{Week: "2026-W11", Servers: "", Sessions: 210, People: 41, StartP50: 60000},
	}, 5)
	if len(got) != 3 {
		t.Fatalf("rows = %+v", got)
	}
	o := got[1]
	if o.Servers != OtherSets || o.Sessions != 6 || o.People != 3 || !o.NoMedian || o.StartP50 != 0 {
		t.Fatalf("other = %+v, want 6 sessions, 3 people, no median", o)
	}
	if got[2].Week != "2026-W11" || got[2].NoMedian {
		t.Fatalf("next week = %+v", got[2])
	}
}
