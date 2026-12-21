package sqlite

import (
	"fmt"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// The rebuild splits the fleet by Claude Code version; a version fewer than five people ran
// folds into "other versions" on read.
func TestVersionWeeksSplitTheFleetByVersion(t *testing.T) {
	s := openTestStore(t)
	for i := range 7 {
		p := fmt.Sprintf("v%d", i)
		enroll(t, s, p, "")
		sid := seedWeek(t, s, fixWeek, p, 3, 0, 1)
		version := "2.1.90"
		if i >= 5 {
			version = "2.1.101"
		}
		mustExec(t, s, `UPDATE sessions SET app_version = ? WHERE session_id = ?`, version, sid)
		start := ts(t, fixWeek, 0)
		if err := s.SaveToolCalls(fixCtx, []domain.ToolCall{
			{SessionID: sid, TS: start + 900, ToolUseID: sid + "-r", ToolName: "Read", Succeeded: true},
			{SessionID: sid, TS: start + 901, ToolUseID: sid + "-e", ToolName: "Edit", Succeeded: true, IsEdit: true},
		}); err != nil {
			t.Fatal(err)
		}
	}
	rebuild(t, s, fixWeek)

	rows, err := s.VersionWeeks(fixCtx, fixWeek, fixWeek)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want both versions", rows)
	}
	v := rows[0]
	if v.Version != "2.1.90" || v.People != 5 || v.Sessions != 5 || v.Requests != 10 ||
		v.InputTokens != 9000 || v.OutputTokens != 900 || v.ToolCalls != 25 || v.FileReads != 5 || v.Edits != 5 {
		t.Errorf("2.1.90 = %+v", v)
	}
	floored := rollup.Versions(rows, rollup.DefaultMinGroupSize)
	if len(floored) != 2 || floored[1].Version != rollup.OtherVersions || floored[1].People != 2 {
		t.Errorf("floored = %+v; 2.1.101 (2 people) folds into other versions", floored)
	}
}
