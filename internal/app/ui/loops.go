package ui

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// LoopReader is the optional loop_week read side.
type LoopReader interface {
	LoopWeeks(ctx context.Context, week domain.Week) ([]domain.LoopWeek, error)
}

// maxLoopSteps is how many tool-and-repository rows the Workflow loops panel lists.
const maxLoopSteps = 8

// loopSteps is the retry loops split by the tool that failed and the repository the session
// committed to (fix the step, not the team), with last week's loops beside each row. A
// repository is named only when floor or more people work in it (P0-3); a session that committed
// nothing reads "repository unknown".
func loopSteps(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week) (BreakdownTable, string) {
	t := BreakdownTable{NameHead: "Tool and repository", ValueHead: "Loops", VolumeHead: "Sessions"}
	lr, ok := f.(LoopReader)
	if !ok {
		return t, ""
	}
	fl := floor(ctx, s)
	read := func(w domain.Week) []domain.LoopWeek {
		raw, err := lr.LoopWeeks(ctx, w)
		if err != nil || len(raw) == 0 {
			return nil
		}
		named := map[string]bool{}
		if del, err := deliveryRows(ctx, f, s, w); err == nil {
			for _, d := range del {
				if d.Repo != "" && d.Repo != rollup.OtherRepos {
					named[d.Repo] = true
				}
			}
		}
		return rollup.Loops(raw, named, fl)
	}
	cur := read(week)
	if len(cur) == 0 {
		return t, ""
	}
	prev := map[[2]string]int{}
	if pw, err := rollup.AddWeeks(week, -1); err == nil {
		for _, r := range read(pw) {
			prev[[2]string{r.Tool, r.Repo}] = r.Loops
		}
	}
	// A session with no commit has no repository: its loops are real but point at no step to fix,
	// so they come last, drawn quietly.
	sort.SliceStable(cur, func(i, j int) bool {
		return cur[i].Repo != rollup.RepoUnknown && cur[j].Repo == rollup.RepoUnknown
	})
	top := 0
	for _, r := range cur {
		top = max(top, r.Loops)
	}
	for _, r := range cur {
		if len(t.Rows) == maxLoopSteps {
			break
		}
		last := prev[[2]string{r.Tool, r.Repo}]
		t.Rows = append(t.Rows, BreakdownRow{Name: r.Tool + " in " + r.Repo,
			Muted: r.Repo == rollup.RepoUnknown || r.Repo == rollup.OtherRepos,
			Bar:   float64(r.Loops) / float64(max(top, 1)),
			Value: strconv.Itoa(r.Loops), Delta: loopDelta(r.Loops, last), Volume: comma(int64(r.Sessions)),
			Tip: fmt.Sprintf("%s · last week %d loops", people(r.People), last)})
	}
	note := fmt.Sprintf("A session's repository is the one it committed to; a session with no commit reads “%s”. A repository fewer than %d people work in reads “%s”.",
		rollup.RepoUnknown, fl, rollup.OtherRepos)
	return t, note
}

// loopDelta is a loop count against last week's, as a signed difference ("+4", "−2"); empty when
// both are zero.
func loopDelta(cur, last int) string {
	switch d := cur - last; {
	case d > 0:
		return fmt.Sprintf("+%d", d)
	case d < 0:
		return fmt.Sprintf("−%d", -d)
	}
	return ""
}
