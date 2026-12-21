package httpd

// People by area and team decides what to show as the Teams page does: a team of five or more
// is still hidden when its area minus the teams shown would be one to four people.

import (
	"fmt"
	"strings"
	"testing"
)

func TestPeopleByAreaHidesATeamItsAreaWouldGiveAway(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 16; i++ {
		code := fmt.Sprintf("code%04d", i)
		e.enroll(code, "")
		e.personWeek(testWeek, code, 3, 20, 20, 1, 0, 0, 5.0, 1.0, 0, 0)
	}
	team := func(name, area string, people int) {
		e.mustExec(`INSERT INTO team_week (week, team, area, people, sessions, cost_usd, tool_calls, failed_calls, loops, compactions)
			VALUES (?, ?, ?, ?, 10, 10.0, 100, 2, 1, 1)`, string(testWeek), name, area, people)
	}
	area := func(name string, teams, people int) {
		e.mustExec(`INSERT INTO area_week (week, area, teams, people, sessions, cost_usd, tool_calls, failed_calls, loops, compactions)
			VALUES (?, ?, ?, ?, 10, 10.0, 100, 2, 1, 1)`, string(testWeek), name, teams, people)
	}
	// Platform is 9: Infra 6 and Tools 3. Showing Infra beside Platform would give Tools away.
	team("Infra", "Platform", 6)
	team("Tools", "Platform", 3)
	team("Web", "Product", 7)
	area("Platform", 2, 9)
	area("Product", 1, 7)

	body := mustPage(t, e, "/measure/active?week="+string(testWeek))
	for _, want := range []string{"Platform", "Product › Web"} {
		if !strings.Contains(body, want) {
			t.Errorf("people by area and team is missing %q", want)
		}
	}
	for _, hidden := range []string{"Platform › Infra", "Platform › Tools"} {
		if strings.Contains(body, hidden) {
			t.Errorf("people by area and team names %q: Platform minus the teams shown would be under five people", hidden)
		}
	}
}
