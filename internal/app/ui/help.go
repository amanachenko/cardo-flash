package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Help is an artifact page's "Did it help?" panel. For most artifacts it compares the same
// people's sessions with the artifact against their other sessions in the same weeks (Mode
// "with"). An instructions file loads in every session, so it has no "without": it gets each
// person before and after their first load (Mode "before"), with that comparison's caveat and the
// two-changes warning.
//
// The panel holds several measures, and one is the main one: chosen by the artifact's kind or by
// the rollout's goal (Artifacts › Rollouts and changes), never by which one moved. The others are labelled other views.
// When the rollout says its purpose is something Cardo Flash cannot see (Unseen), no measure is main
// and the panel says so. It never says whether a difference is good enough: that is the adoption
// owner's call.
type Help struct {
	Mode     string        // "with" | "before" | "change" (a recorded change, changepage.go)
	Measures []HelpMeasure // the main measure first (when there is one), then the other views
	Unseen   bool          // the rollout's goal is something Cardo Flash does not see
	Method   string        // behind the ⓘ: how the two sides are made, and what they cannot say
	Warning  string        // before/after only: another change landed the same week
	Empty    string        // said instead of any numbers when there are too few people
	N        int
	Span     string // a change's weeks: "W11 to W14 before, W16 to W17 after"
	// The first measure's numbers, repeated for the API, MCP and the story checks.
	Headline HTML
	Sub      string
	Change   string
	Dots     BADots
	Volume   HTML
}

// HelpMeasure is one measure in the panel: its two numbers in a sentence, who they come from,
// the dots, the volume behind them and how they are made.
type HelpMeasure struct {
	Key      string // rollup.Measure*
	Label    string // the switch's label: "Retry loops"
	Main     bool
	Headline HTML
	Sub      string
	Change   string // the right side against the left: "−29%"
	Dots     BADots // Before is the left side (without, before), After the right (with, after)
	Volume   HTML
	How      string // how this measure's two numbers are made
	Empty    string // said instead of the numbers when too few people have this measure
	// Short is the two numbers in one line for a list ("retry loops per 100 sessions: 3.6
	// without it, 2.3 with it"); Better says the right side is lower by a tenth or more, Worse
	// higher by a tenth or more.
	Short         string
	Better, Worse bool
	// ShortUnit and Left, Right are Short's parts, for a list that sets the numbers in bold
	// ("failed calls per 100 tool calls", "7.4", "4.7"): Left is without it or before.
	ShortUnit, Left, Right string
	People                 int // the people this measure compares
	// Control is a change's check: the same people's other sessions in the same weeks, before
	// and after ("Their other sessions in the same weeks: 3.5 after, 3.6 before"), or, for a
	// change that touches every session, that there is nothing to check against. Empty
	// elsewhere. ControlShort is the same in a few words, for a list: "their other sessions: 3.6
	// before, 3.5 after", "nothing to check against".
	Control      HTML
	ControlShort string
}

// GoalUnseen is the rollout goal that says the artifact's purpose is something Cardo Flash does not
// measure (review quality, say): the panel then names no main measure.
const GoalUnseen = "unseen"

// GoalChoices are what a rollout or a change should improve (Artifacts › Rollouts and changes),
// in the order the forms list them. The empty goal is the usual for its kind: retry loops for a
// command, a skill or a rule file, failed calls for the rest (mainMeasure).
var GoalChoices = []GoalChoice{
	{"", "The usual for its kind"},
	{"loops", "Fewer retry loops"},
	{"failed", "Fewer failed calls"},
	{"compactions", "Fewer compactions"},
	{"cost", "Lower cost per prompt"},
	{"start", "Smaller starting context"},
	{GoalUnseen, "Something Cardo Flash can't see"},
}

// InfoGoal explains "What should improve" on the forms.
const InfoGoal = "Picks the measure its “Did it help?” opens on. The usual: retry loops for a skill, a command or a rule file, failed calls for the rest. Smaller starting context fits a rule file or a CLAUDE.md. Something Cardo Flash can't see, such as review quality: the panel says so and shows side effects only."

// GoalChoice is one choice on a form: its stored key and what the form says.
type GoalChoice struct{ Key, Label string }

// validGoal says whether g is one of GoalChoices.
func validGoal(g string) bool {
	for _, c := range GoalChoices {
		if c.Key == g {
			return true
		}
	}
	return false
}

// ValidGoal is validGoal for the Settings form.
func ValidGoal(g string) bool { return validGoal(g) }

// SplitReader is implemented by stores that can split a person's sessions by one artifact.
type SplitReader interface {
	SessionSplits(ctx context.Context, artifact, kind string, from, to domain.Week) ([]domain.SessionSplit, error)
}

// helpWeeks is how many weeks, up to the week on screen, the with/without comparison pools.
const helpWeeks = 8

// mainMeasure is the measure an artifact's panel opens on: the rollout's goal when it names one
// this mode can show, otherwise by kind. A command, a skill or an instructions file is meant to
// make work go smoother, so retry loops (the agent stuck repeating a failing call); anything
// else, failed calls.
func mainMeasure(kind, mode, goal string) string {
	if goal != "" && goal != GoalUnseen && measureFits(goal, mode) {
		return goal
	}
	switch kind {
	case "command", "skill", "instructions":
		return rollup.MeasureLoops
	}
	return rollup.MeasureFailed
}

// measureFits says whether a mode can show a measure. Starting context only moves before and
// after an instructions file: with and without in the same weeks, a session that calls a tool or
// a server carries the same definitions at its start as one that does not.
func measureFits(measure, mode string) bool {
	return measure != rollup.MeasureStart || mode == "before" || mode == "change"
}

// rolloutGoal is the goal the rollout list gives the artifact, or "".
func rolloutGoal(ctx context.Context, f Fetcher, name, kind string) string {
	rl, ok := f.(RolloutLister)
	if !ok {
		return ""
	}
	rs, err := rl.Rollouts(ctx)
	if err != nil {
		return ""
	}
	for _, r := range rs {
		if r.Artifact == name && r.Kind == kind {
			return r.Goal
		}
	}
	return ""
}

// measureLabel is the switch's label for a measure.
func measureLabel(m string) string {
	switch m {
	case rollup.MeasureLoops:
		return "Retry loops"
	case rollup.MeasureFailed:
		return "Failed calls"
	case rollup.MeasureCompactions:
		return "Compactions"
	case rollup.MeasureCost:
		return "Cost per prompt"
	case rollup.MeasureStart:
		return "Starting context"
	}
	return m
}

// measureValue formats one of a measure's numbers.
func measureValue(m string, v float64) string {
	switch m {
	case rollup.MeasureCost:
		return money(v)
	case rollup.MeasureStart:
		return compactTokens(int64(v))
	}
	return oneDec(v)
}

// measureUnit is what a measure's number counts, as the sentence says it.
func measureUnit(m string) string {
	switch m {
	case rollup.MeasureLoops:
		return "retry loops per 100 sessions"
	case rollup.MeasureFailed:
		return "failed calls per 100 tool calls"
	case rollup.MeasureCompactions:
		return "compactions per 100 sessions"
	}
	return ""
}

// measureHow is how a measure's two numbers are made, said under its dots.
func measureHow(m string) string {
	switch m {
	case rollup.MeasureLoops:
		return "A retry loop is three or more failed calls of one tool in a row. Loops are rare, so most people have none on one side: the two numbers are all the loops over all the sessions of these people on each side, not the middle person."
	case rollup.MeasureCompactions:
		return "Most sessions never compact, so the two numbers are all the compactions over all the sessions of these people on each side, not the middle person."
	case rollup.MeasureCost:
		return "Cost per prompt moves with the model and the cache as much as with any artifact: read it as a side effect. The two numbers are the middle person on each side."
	case rollup.MeasureStart:
		return "The tokens a session's first request carries: the instructions, tools and servers loaded before any work. The two numbers are the middle person on each side."
	}
	return "The two numbers are the middle person on each side."
}

// helpMeasure builds one measure of the panel from its comparison. span is the with/without
// comparison's weeks ("W10 to W17"); before/after has none.
func helpMeasure(c domain.Comparison, fl int, mode, name, span string) HelpMeasure {
	m := c.Measure
	hm := HelpMeasure{Key: m, Label: measureLabel(m), How: measureHow(m), People: c.People}
	if c.People < fl {
		hm.Empty = fmt.Sprintf("Fewer than %d people have %s on both sides yet: nothing is drawn.", fl, strings.ToLower(measureLabel(m)))
		return hm
	}
	if m == rollup.MeasureCost && c.LeftSums.CostUSD == 0 && c.RightSums.CostUSD == 0 {
		hm.Empty = "Cost is not observed: the models these sessions ran are unpriced."
		return hm
	}
	l, r := measureValue(m, c.LeftValue), measureValue(m, c.RightValue)
	who := "the middle person on each side"
	if rollup.Pooled(m) {
		who = "all their sessions on each side"
	}
	switch {
	case mode == "change":
		// name is the sessions the change touched: "sessions with deploy-check", "all sessions".
		unit := measureUnit(m)
		switch m {
		case rollup.MeasureCost:
			unit = "per prompt"
		case rollup.MeasureStart:
			unit = "tokens at the start of a session"
		}
		hm.Headline = HTML(fmt.Sprintf("In %s: <b>%s</b> %s after the change, <b>%s</b> in the four weeks before.", esc(name), r, unit, l))
		hm.Sub = fmt.Sprintf("Same %d people: %s · %s", c.People, span, who)
		hm.Dots = BADots{Left: "before", Right: "after", Label: strings.ToLower(measureLabel(m)) + " in " + name + ", before and after the change"}
		hm.Volume = measureVolume(m, c.LeftSums, c.RightSums, "before", "after")
	case mode == "before":
		switch m {
		case rollup.MeasureCost:
			hm.Headline = HTML(fmt.Sprintf("After their first load, <b>%s</b> per prompt. In the four weeks before, <b>%s</b>.", r, l))
		case rollup.MeasureStart:
			hm.Headline = HTML(fmt.Sprintf("After their first load, sessions start with <b>%s</b> tokens. In the four weeks before, <b>%s</b>.", r, l))
		default:
			hm.Headline = HTML(fmt.Sprintf("After their first load, <b>%s</b> %s. In the four weeks before, <b>%s</b>.", r, measureUnit(m), l))
		}
		hm.Sub = fmt.Sprintf("Same %d people, each against their own four weeks before · %s", c.People, who)
		hm.Dots = BADots{Left: "before", Right: "after", Label: strings.ToLower(measureLabel(m)) + ", before and after the first load of " + name}
		hm.Volume = measureVolume(m, c.LeftSums, c.RightSums, "before", "after")
	default:
		switch m {
		case rollup.MeasureCost:
			hm.Headline = HTML(fmt.Sprintf("In sessions with %s, <b>%s</b> per prompt. In the same people's other sessions, <b>%s</b>.", esc(name), r, l))
		default:
			hm.Headline = HTML(fmt.Sprintf("In sessions with %s, <b>%s</b> %s. In the same people's other sessions, <b>%s</b>.", esc(name), r, measureUnit(m), l))
		}
		hm.Sub = fmt.Sprintf("Same %d people, same weeks: %s · %s", c.People, span, who)
		hm.Dots = BADots{Left: "without it", Right: "with it", Label: strings.ToLower(measureLabel(m)) + ", without and with " + name}
		hm.Volume = measureVolume(m, c.RightSums, c.LeftSums, "with it", "without")
	}
	hm.Change = pctChange(c.RightValue, c.LeftValue)
	short := measureUnit(m)
	switch m {
	case rollup.MeasureCost:
		short = "cost per prompt"
	case rollup.MeasureStart:
		short = "tokens every session starts with"
	}
	if mode == "before" || mode == "change" {
		hm.Short = fmt.Sprintf("%s: %s before, %s after", short, l, r)
	} else {
		hm.Short = fmt.Sprintf("%s: %s without it, %s with it", short, l, r)
	}
	hm.ShortUnit, hm.Left, hm.Right = short, l, r
	hm.Better = c.RightValue < c.LeftValue*0.9
	hm.Worse = c.RightValue > c.LeftValue*1.1
	hm.Dots.Before, hm.Dots.After = pairOrder(c.Left, c.Right)
	hm.Dots.MedB, hm.Dots.MedA = c.LeftValue, c.RightValue
	if rollup.Pooled(m) {
		hm.Dots.RefWord = "overall"
	}
	switch m {
	case rollup.MeasureCost:
		hm.Dots.Fmt, hm.Dots.Prefix = "money", "$"
	case rollup.MeasureStart:
		hm.Dots.Fmt = "axis"
	}
	return hm
}

// measureVolume is the line under a measure's dots: the counts its two numbers came from, the
// first side first ("<b>1,204</b> sessions with it, <b>3,310</b> without · 18 and 61 retry loops").
func measureVolume(m string, a, b domain.SideSums, an, bn string) HTML {
	switch m {
	case rollup.MeasureFailed:
		return HTML(fmt.Sprintf("<b>%s</b> tool calls %s, <b>%s</b> %s · %s and %s failed",
			comma(int64(a.Calls)), an, comma(int64(b.Calls)), bn, comma(int64(a.Failed)), comma(int64(b.Failed))))
	case rollup.MeasureLoops:
		return HTML(fmt.Sprintf("<b>%s</b> sessions %s, <b>%s</b> %s · %s and %s retry loops",
			comma(int64(a.Sessions)), an, comma(int64(b.Sessions)), bn, comma(int64(a.Loops)), comma(int64(b.Loops))))
	case rollup.MeasureCompactions:
		return HTML(fmt.Sprintf("<b>%s</b> sessions %s, <b>%s</b> %s · %s and %s compactions",
			comma(int64(a.Sessions)), an, comma(int64(b.Sessions)), bn, comma(int64(a.Compactions)), comma(int64(b.Compactions))))
	case rollup.MeasureCost:
		return HTML(fmt.Sprintf("<b>%s</b> prompts %s, <b>%s</b> %s · %s and %s spent",
			comma(int64(a.Turns)), an, comma(int64(b.Turns)), bn, money(a.CostUSD), money(b.CostUSD)))
	}
	return HTML(fmt.Sprintf("<b>%s</b> sessions %s, <b>%s</b> %s",
		comma(int64(a.Sessions)), an, comma(int64(b.Sessions)), bn))
}

// assembleHelp orders the measures (the main one first unless the goal is unseen) and copies the
// first one's numbers to the panel's own fields.
func assembleHelp(h Help, comparisons map[string]domain.Comparison, fl int, kind, goal, name, span string) Help {
	main := mainMeasure(kind, h.Mode, goal)
	h.Unseen = goal == GoalUnseen
	order := []string{main}
	for _, m := range rollup.MeasureOrder {
		if m != main && measureFits(m, h.Mode) {
			order = append(order, m)
		}
	}
	for _, m := range order {
		hm := helpMeasure(comparisons[m], fl, h.Mode, name, span)
		hm.Main = m == main && !h.Unseen
		h.Measures = append(h.Measures, hm)
	}
	first := h.Measures[0]
	h.Headline, h.Sub, h.Change, h.Dots, h.Volume = first.Headline, first.Sub, first.Change, first.Dots, first.Volume
	return h
}

// artifactHelp builds an artifact's "Did it help?" panel the way its page does: before/after for
// an instructions file, with/without for anything else, reading the rollout's goal. first is the
// artifact's first week; warning is the two-changes warning, if any.
func artifactHelp(ctx context.Context, f Fetcher, fl int, week, first domain.Week, name, kind, warning string) (Help, error) {
	goal := rolloutGoal(ctx, f, name, kind)
	if kind != "instructions" {
		return helpWith(ctx, f, fl, week, first, name, kind, goal), nil
	}
	windows, err := rollup.FetchWindows(ctx, f, name, kind)
	if err != nil {
		return Help{}, err
	}
	return helpBefore(windows, fl, name, kind, goal, warning), nil
}

// helpWith builds the with/without panel over the weeks from the artifact's first use (at most
// helpWeeks back) to the week on screen.
func helpWith(ctx context.Context, f Fetcher, fl int, week, first domain.Week, name, kind, goal string) Help {
	h := Help{Mode: "with"}
	from := weeksBack(week, helpWeeks)[0]
	if first != "" && WeekBefore(from, first) {
		from = first
	}
	span := weekTag(from) + " to " + weekTag(week)
	h.Method = fmt.Sprintf("Each dot is one person: their sessions that used %s (right), and their other sessions in the same weeks (left). Only weeks with both kinds of session count, %s, and only people with at least %d tool calls each way. A release or another rollout lands on both sides, so it cannot explain the gap; what people choose to use it for can. Direction, not proof. The main measure follows the kind (retry loops for commands and skills, failed calls for the rest) or the goal its rollout was registered with, never which one moved.", name, span, rollup.MinSplitCalls)
	sr, ok := f.(SplitReader)
	if !ok {
		h.Empty = "This store does not split sessions by artifact."
		return h
	}
	splits, err := sr.SessionSplits(ctx, name, kind, from, week)
	if err != nil {
		h.Empty = "The sessions could not be read."
		return h
	}
	comparisons := map[string]domain.Comparison{}
	for _, m := range rollup.MeasureOrder {
		if measureFits(m, h.Mode) {
			comparisons[m] = rollup.CompareSplits(m, splits)
		}
	}
	h.N = comparisons[rollup.MeasureFailed].People
	if h.N < fl {
		h.Empty = fmt.Sprintf("Fewer than %d people had sessions both with and without %s in %s, with %d tool calls or more each way. There is nothing to compare yet.", fl, name, span, rollup.MinSplitCalls)
		return h
	}
	return assembleHelp(h, comparisons, fl, kind, goal, name, span)
}

// helpBefore builds the before/after panel for an instructions file: each person's four weeks
// before their first load against the four after.
func helpBefore(windows []rollup.PersonWindows, fl int, name, kind, goal, warning string) Help {
	h := Help{Mode: "before", Warning: warning}
	h.Method = fmt.Sprintf("Each dot is one person against themselves: all their work in the four weeks before they first loaded %s (left) and the four weeks after (right); the first week is left out. An instructions file loads in every session, so there are no sessions without it to compare. A Claude Code release, another rollout or a busy month in the same eight weeks moves these numbers too. Direction, not proof. The main measure is retry loops, or the goal its rollout was registered with, never whichever one moved.", name)
	pairs := rollup.BeforeAfterPairs(windows)
	comparisons := map[string]domain.Comparison{}
	for _, m := range rollup.MeasureOrder {
		comparisons[m] = rollup.ComparePairs(m, pairs, 1)
	}
	h.N = comparisons[rollup.MeasureFailed].People
	switch {
	case h.N == 0:
		h.Empty = "Nobody has four weeks before their first load and four after: it has loaded since the data began, or arrived too recently. A recorded change to it gets a before/after of its own."
		return h
	case h.N < fl:
		h.Empty = fmt.Sprintf(CopyBATooFew, h.N, fl)
		return h
	}
	return assembleHelp(h, comparisons, fl, kind, goal, name, "")
}

// pctChange is b against a as a signed percentage ("−29%"), or "" when a is zero.
func pctChange(b, a float64) string {
	if a == 0 {
		return ""
	}
	c := (b/a - 1) * 100
	if c < 0 {
		return fmt.Sprintf("−%.0f%%", -c)
	}
	return fmt.Sprintf("+%.0f%%", c)
}

// artifactStats is the row of numbers at the top of an artifact's page: when it arrived (or
// first appeared), who uses it this week and of whom, and, where the store has them, how many
// have it installed and what its calls cost. A fact the store does not have is left out.
func artifactStats(ctx context.Context, f Fetcher, week domain.Week, cur domain.ArtifactWeek, name, kind string, active int) []Stat {
	var out []Stat
	orgMCP := false
	if rl, ok := f.(RolloutLister); ok {
		if rs, err := rl.Rollouts(ctx); err == nil {
			for _, r := range rs {
				if r.Artifact != name || r.Kind != kind {
					continue
				}
				orgMCP = kind == "mcp" && r.Mode == "org"
				st := Stat{Label: "Rolled out", Value: dayLabel(r.Arrived), Sub: "to everyone"}
				if r.Mode == "chosen" {
					st = Stat{Label: "Arrived", Value: dayLabel(r.Arrived), Sub: "teams choose to use it"}
				}
				out = append(out, st)
			}
		}
	}
	if len(out) == 0 && cur.FirstWeek != "" {
		out = append(out, Stat{Label: "First used", Value: weekDates(cur.FirstWeek, false), Sub: firstTag(cur.FirstWeek)})
	}
	using := Stat{Label: "Using it this week", Value: fmt.Sprint(cur.People),
		Sub: fmt.Sprintf("of %d active (%s)", active, shareOf(cur.People, active))}
	var installed *Stat
	if ec, ok := f.(enrollmentCounter); ok && orgMCP {
		if sum, err := ec.EnrollmentSummary(ctx, week); err == nil && sum.Enrolled > 0 {
			installed = &Stat{Label: "Installed", Value: fmt.Sprint(sum.Enrolled), Sub: "everyone enrolled has it"}
			using.Sub = fmt.Sprintf("of the %d who have it (%s)", sum.Enrolled, shareOf(cur.People, sum.Enrolled))
		}
	}
	var spend float64
	if sr, ok := f.(SignalReader); ok {
		if sig, err := sr.ArtifactSignals(ctx, week); err == nil {
			a := sig[kind+"\x00"+name]
			if installed == nil && a.AvailablePeople > 0 {
				installed = &Stat{Label: "Installed", Value: fmt.Sprint(a.AvailablePeople), Sub: "had it in their sessions this week"}
				using.Sub = fmt.Sprintf("of the %d who had it (%s)", a.AvailablePeople, shareOf(cur.People, a.AvailablePeople))
			}
			spend = a.CostUSD
		}
	}
	if installed != nil {
		out = append(out, *installed)
	}
	out = append(out, using)
	if spend > 0 {
		out = append(out, Stat{Label: "Spend this week", Value: money(spend), Sub: "on the calls it ran"})
	}
	return out
}

// dayLabel renders "2026-04-06" as "6 Apr 2026"; anything else is returned as it is.
func dayLabel(day string) string {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return day
	}
	return t.Format("2 Jan 2006")
}
