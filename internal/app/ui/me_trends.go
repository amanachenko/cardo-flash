package ui

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// The person's own weekly lines on their page, in the order the switch lists them. Cost per
// session opens the page: every session has one, it moves with things the person can see
// explained on the chart (a Claude Code version that reads less from cache, a rollout), and it is in
// money. Retry loops are not among them: one person gets stuck about once a week, so their line
// is flat; the number stays as a tile.
const (
	TrendCost        = "cost"
	TrendStart       = "start"
	TrendCompactions = "compactions"
	TrendFailed      = "failed"
)

// MeTrend is one of the person's own weekly lines: the week's value against their own median over
// the eight weeks, never against anyone else. A week with nothing to divide by has no point.
type MeTrend struct {
	Key      string
	Label    string
	Main     bool
	Headline HTML   // "<b>$0.74</b> per session in W17 · your own median <b>$1.40</b>"
	Volume   string // "12 sessions this week"
	How      string
	Chart    MultiLine
	Empty    string
}

// PersonVersionReader reads the Claude Code version of each of one person's own sessions, for the
// marks on their own charts. Checked by type assertion, like VersionReader.
type PersonVersionReader interface {
	PersonSessionVersions(ctx context.Context, code string, from, to int64) ([]domain.SessionVersion, error)
}

// meTrends builds the person's four lines over weeks, with the organization's changes drawn on
// each, and the weeks this person moved onto or off a Claude Code version that reads less from
// cache across the organization.
func meTrends(ctx context.Context, f Fetcher, s SettingsReader, code string, weeks []domain.Week, history []domain.PersonWeek) []MeTrend {
	labels := make([]string, len(weeks))
	for i, w := range weeks {
		labels[i] = weekTag(w)
	}
	low := lowCacheVersions(ctx, f, s, weeksBack(weeks[len(weeks)-1], seriesWeeks))
	// The person's own move onto or off a version comes first: in a week the organization also
	// changed something, the label names what moved their own line ("2.1.89 +1").
	marks := append(personVersionMarks(ctx, f, code, weeks, low), marksOn(changes(ctx, f), labels)...)
	cur := history[len(history)-1]
	tag := weekTag(weeks[len(weeks)-1])

	estimated, unpriced := false, false
	for _, h := range history {
		estimated = estimated || h.CostEstimatedUSD > 0
	}
	unpriced = cur.CostUSD == 0 && cur.Turns > 0

	perSession := func(v float64, h domain.PersonWeek) float64 {
		if h.Sessions == 0 {
			return math.NaN()
		}
		return v / float64(h.Sessions)
	}
	series := func(f func(domain.PersonWeek) float64) []float64 {
		out := make([]float64, len(history))
		for i, h := range history {
			out[i] = f(h)
		}
		return out
	}
	sessions := fmt.Sprintf("%s sessions this week", comma(int64(cur.Sessions)))

	cost := trend(TrendCost, "Cost per session", "per session", "money", "var(--series-3)", tag, labels, marks,
		series(func(h domain.PersonWeek) float64 {
			if h.CostUSD == 0 && h.Turns > 0 {
				return math.NaN() // unpriced models: not a free week
			}
			return perSession(h.CostUSD, h)
		}),
		sessions,
		"What one of your sessions cost each week: model spend divided by your sessions. It moves with the size of the work, the model and Claude Code itself. A line marks a week most of your sessions moved onto or off a Claude Code version that reads less from cache across the organization, or a change the organization made. Higher is not worse on its own: a bigger task costs more.")
	cost.Main = true
	switch {
	case unpriced:
		cost.Volume += " · unpriced models"
	case estimated:
		cost.Volume += " · partly estimated from token prices"
	}

	startMarks := marks
	if j, ok := startTokenJump(ctx, f, s, weeksBack(weeks[len(weeks)-1], seriesWeeks)); ok {
		for i, l := range labels {
			if l == j.label {
				// First, so its label is the one shown when the week has other changes too.
				startMarks = append([]ChartMark{{Index: i, Kind: "finding",
					Label: fmt.Sprintf("%s · sessions across the organization started with %s more tokens", l, compactTokens(int64(j.delta))),
					Short: "+" + compactTokens(int64(j.delta)) + " for everyone"}}, marks...)
			}
		}
	}
	start := trend(TrendStart, "Tokens at session start", "tokens at the start of each session", "axis", "var(--series-6)", tag, labels, startMarks,
		series(func(h domain.PersonWeek) float64 { return perSession(float64(h.ContextStartTokens), h) }),
		sessions,
		"The tokens in a session's first request, on average over the week's sessions. Every later request in the session carries them again. MCP servers and long instructions files add to them: a server you never call costs you on every request.")

	comp := trend(TrendCompactions, "Compactions per session", "compactions per session", "one", "var(--series-8)", tag, labels, marks,
		series(func(h domain.PersonWeek) float64 { return perSession(float64(h.Compactions), h) }),
		sessions,
		"How often a session ran out of room and Claude Code summarized it to go on. Each time, detail is lost; a fresh session for a new task avoids it.")

	failed := trend(TrendFailed, "Failed calls per 100", "failed calls per 100 tool calls", "one", "var(--series-7)", tag, labels, marks,
		series(func(h domain.PersonWeek) float64 {
			if h.ToolCalls == 0 {
				return math.NaN()
			}
			return 100 * float64(h.FailedCalls) / float64(h.ToolCalls)
		}),
		fmt.Sprintf("%s tool calls this week", comma(int64(cur.ToolCalls))),
		"Tool calls that returned an error, per 100. Many are ordinary: a test that fails, a file that is not there, an edit Claude tries again.")

	return []MeTrend{cost, start, comp, failed}
}

// trend is one line with its own median and the sentence above it.
func trend(key, label, unit, format, color, tag string, labels []string, marks []ChartMark, values []float64, volume, how string) MeTrend {
	t := MeTrend{Key: key, Label: label, Volume: volume, How: how}
	var seen []float64
	for _, v := range values {
		if !math.IsNaN(v) {
			seen = append(seen, v)
		}
	}
	if len(seen) == 0 {
		t.Empty = "Nothing to show in these eight weeks."
		return t
	}
	med := median(seen)
	val := func(v float64) string {
		switch format {
		case "money":
			return money(v)
		case "axis":
			if v < 10_000 {
				return fmt.Sprintf("%.1fk", v/1000) // 7.5k: whole thousands would round a small start away
			}
			return fmt.Sprintf("%sk", comma(int64(math.Round(v/1000))))
		}
		return oneDec(v)
	}
	last := values[len(values)-1]
	if math.IsNaN(last) {
		t.Headline = HTML(fmt.Sprintf("Nothing in %s · your own median <b>%s</b>", esc(tag), esc(val(med))))
	} else {
		t.Headline = HTML(fmt.Sprintf("<b>%s</b> %s in %s · your own median <b>%s</b>", esc(val(last)), esc(unit), esc(tag), esc(val(med))))
	}
	t.Chart = MultiLine{Labels: labels, Fmt: format, Label: "your " + label + " by week", Marks: marks, H: 220, Ref: &med, RefText: val(med),
		Series: []LineSeries{{Name: label, Color: color, Values: values}}}
	return t
}

// personVersionMarks marks the weeks most of this person's sessions moved onto a Claude Code
// version that reads less from cache (low), or off one onto a version that does not. Claude Code
// ships most weeks, so a line for every new version would sit on nearly every week and explain
// nothing; a move only gets a line when the organization's data shows the versions behave
// differently.
func personVersionMarks(ctx context.Context, f Fetcher, code string, weeks []domain.Week, low map[string]bool) []ChartMark {
	vr, ok := f.(PersonVersionReader)
	if !ok || len(weeks) == 0 || len(low) == 0 {
		return nil
	}
	from, _, err := rollup.WeekRange(weeks[0])
	if err != nil {
		return nil
	}
	_, to, err := rollup.WeekRange(weeks[len(weeks)-1])
	if err != nil {
		return nil
	}
	list, err := vr.PersonSessionVersions(ctx, code, from, to)
	if err != nil {
		return nil
	}
	byWeek := map[domain.Week]map[string]int{}
	for _, v := range list {
		w := rollup.WeekOf(time.Unix(v.StartedAt, 0).UTC())
		if byWeek[w] == nil {
			byWeek[w] = map[string]int{}
		}
		byWeek[w][v.Version]++
	}
	var out []ChartMark
	prev := ""
	for i, w := range weeks {
		top, n := "", 0
		for v, c := range byWeek[w] {
			if c > n || c == n && versionLess(top, v) {
				top, n = v, c
			}
		}
		if top == "" {
			continue
		}
		switch {
		case prev == "":
		case low[top] && !low[prev]:
			out = append(out, ChartMark{Index: i, Label: fmt.Sprintf("%s · most of your sessions moved to Claude Code %s, a version that reads less from cache across the organization", weekTag(w), top),
				Short: top, Kind: "Claude Code"})
		case !low[top] && low[prev]:
			out = append(out, ChartMark{Index: i, Label: fmt.Sprintf("%s · most of your sessions moved to Claude Code %s, off the versions that read less from cache", weekTag(w), top),
				Short: top, Kind: "Claude Code"})
		}
		prev = top
	}
	return out
}
