package rollup

import "github.com/amanachenko/cardo-flash/internal/domain"

// The measure names are the screens' measure keys, so the screen tiles map one to
// one: active, sessions, spend, commits, prs, cpc, failed, loops. /me uses the person's own
// subset (sessions, spend, commits, prs, failed, loops, compactions, context_start).
//
// Every rate carries its volume (SPEC: a rate without its volume is not a metric); a signal
// nobody collected is NotObserved — "not observed" is not zero.

// OverviewMetrics turns one week's fleet sums (person_week summed over the week) into the eight
// numbers the Overview renders, each with the volume it was computed from. Volume 0 on a count
// metric is the convention: the count is its own volume, and the volume of a rate is the count
// behind it.
func OverviewMetrics(week domain.FleetWeek) []domain.Metric {
	commits := float64(week.Commits)
	sessions := float64(week.Sessions)
	turns := float64(week.Turns)
	calls := float64(week.ToolCalls)

	cpc := domain.Metric{Name: "cpc", Unit: "usd", Volume: commits}
	if week.Commits > 0 {
		cpc.Value = week.CostUSD / commits
	} else {
		cpc.NotObserved = true // no commits: cost per commit says "not observed", never 0
	}

	failed := domain.Metric{Name: "failed", Unit: "per-100", Volume: calls}
	if week.ToolCalls > 0 {
		failed.Value = 100 * float64(week.FailedCalls) / calls
	} else {
		failed.NotObserved = true
	}

	loops := domain.Metric{Name: "loops", Unit: "per-100", Volume: sessions}
	if week.Sessions > 0 {
		loops.Value = 100 * float64(week.Loops+week.Compactions) / sessions
	} else {
		loops.NotObserved = true
	}

	return []domain.Metric{
		{Name: "active", Value: float64(week.People), Unit: "count"},
		{Name: "sessions", Value: sessions, Unit: "count"},
		{Name: "spend", Value: week.CostUSD, Volume: turns, Unit: "usd",
			Estimated: week.CostEstimatedUSD > 0},
		{Name: "commits", Value: commits, Volume: sessions, Unit: "count"},
		{Name: "prs", Value: float64(week.PRs), Volume: sessions, Unit: "count"},
		cpc,
		failed,
		loops,
	}
}

// PersonMetrics turns one person's own week into the numbers /me renders beside that person's
// 8-week median. The rows are the person's; no screen but /me ever sees them.
func PersonMetrics(week domain.PersonWeek) []domain.Metric {
	calls := float64(week.ToolCalls)
	failed := domain.Metric{Name: "failed", Unit: "per-100", Volume: calls}
	if week.ToolCalls > 0 {
		failed.Value = 100 * float64(week.FailedCalls) / calls
	} else {
		failed.NotObserved = true
	}
	return []domain.Metric{
		{Name: "sessions", Value: float64(week.Sessions), Unit: "count"},
		{Name: "spend", Value: week.CostUSD, Volume: float64(week.Turns), Unit: "usd",
			Estimated: week.CostEstimatedUSD > 0},
		{Name: "commits", Value: float64(week.Commits), Volume: float64(week.Sessions), Unit: "count"},
		{Name: "prs", Value: float64(week.PRs), Volume: float64(week.Sessions), Unit: "count"},
		failed,
		{Name: "loops", Value: float64(week.Loops), Volume: float64(week.Sessions), Unit: "count"},
		{Name: "compactions", Value: float64(week.Compactions), Volume: float64(week.Sessions), Unit: "count"},
		{Name: "context_start", Value: float64(week.ContextStartTokens), Volume: float64(week.Sessions), Unit: "count"},
	}
}
