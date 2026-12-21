package ui

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// A recorded change's page (/artifacts/rollouts/{id}) asks whether the change helped: the same
// people's sessions the change touched, in the four weeks before it against the weeks after it,
// the change's own week left out. Their other sessions in the same weeks are the check: a Claude
// Code release or a busy month moves those too, the change does not. The organization's CLAUDE.md
// loads in every session and the managed settings apply to every session, so neither has other
// sessions or a check, and the page says so.

// ChangeReader is implemented by stores that can read the two sides of a recorded change.
type ChangeReader interface {
	ChangeSides(ctx context.Context, scope domain.ChangeScope, before, after [2]domain.Week) ([]domain.ChangeSides, error)
}

// ChangePage is one recorded change and whether it helped.
type ChangePage struct {
	ID        int64
	Title     string // the change in a few words, as recorded
	What      string // what it changed, in words
	WhatHref  string // the artifact's page, for a change to an artifact
	DayText   string
	WeekTag   string
	GoalText  string
	Note      string
	WeekLabel string
	Stats     []Stat
	Help      Help
	NotFound  bool
}

// ChangeHref is a recorded change's page, at the week on screen.
func ChangeHref(id int64, week domain.Week) string {
	return "/artifacts/rollouts/" + strconv.FormatInt(id, 10) + "?" + storyHrefWeekKey + "=" + string(week)
}

// ChangeView builds a recorded change's page.
func ChangeView(ctx context.Context, f Fetcher, s SettingsReader, src TimelineSource, week domain.Week, id int64) (ChangePage, error) {
	v := ChangePage{ID: id, WeekLabel: weekNumber(week)}
	entries, err := src.TimelineEntries(ctx)
	if err != nil {
		return v, err
	}
	var e TimelineEntry
	var t Target
	found := false
	for _, x := range entries {
		if x.ID == id {
			e = x
			t, found = ParseTarget(x.Target)
			break
		}
	}
	day, err := time.Parse("2006-01-02", e.Day)
	if !found || err != nil {
		v.NotFound = true
		return v, nil
	}
	at := rollup.WeekOf(day)
	v.Title, v.What, v.Note = e.Title, t.Text(), e.Note
	v.DayText, v.WeekTag = dayLabel(e.Day), weekTag(at)
	if t.What == "artifact" {
		v.WhatHref = artifactHref(t.Kind, t.Name, week)
	}
	kind, goal := changeKindGoal(ctx, f, t, e.Goal)
	v.GoalText = GoalText(e.Goal)
	fl := floor(ctx, s)
	v.Help = changeHelp(ctx, f, fl, week, at, t, kind, goal, changeWarning(ctx, src, id, at))
	v.Stats = []Stat{
		{Label: "Changed", Value: v.DayText, Sub: v.WeekTag},
		{Label: "Should improve", Value: measureLabel(mainMeasure(kind, "change", goal)), Sub: goalSub(e.Goal, goal)},
	}
	if v.Help.Empty == "" {
		v.Stats = append(v.Stats, Stat{Label: "People compared", Value: fmt.Sprint(v.Help.N), Sub: v.Help.Span})
	}
	if goal == GoalUnseen {
		v.Stats[1] = Stat{Label: "Should improve", Value: "Not seen", Sub: "something Cardo Flash can't see"}
	}
	return v, nil
}

// changeKindGoal is the kind a change is measured as and the goal its main measure follows: the
// goal recorded with the change, else its artifact's rollout goal, else the usual for its kind.
func changeKindGoal(ctx context.Context, f Fetcher, t Target, recorded string) (kind, goal string) {
	kind = t.Kind
	switch t.What {
	case "settings":
		kind = "settings" // no usual measure: failed calls, unless the change names one
	case "org", "repo":
		kind = "instructions" // a CLAUDE.md is an instructions file
	}
	goal = recorded
	if goal == "" && t.What == "artifact" {
		goal = rolloutGoal(ctx, f, t.Name, t.Kind) // the rollout's goal, if the change names none
	}
	return kind, goal
}

// changeSays is what the Timeline's list says about a change: its main measure before and after,
// and the check under it, or why there is nothing to say yet.
func changeSays(h Help) HTML {
	if h.Empty != "" || len(h.Measures) == 0 {
		return "not enough to compare yet"
	}
	m := h.Measures[0]
	if m.Empty != "" {
		return "not enough to compare yet"
	}
	line := fmt.Sprintf("%s: <b>%s</b> before, <b>%s</b> after", esc(m.ShortUnit), esc(m.Left), esc(m.Right))
	if m.Change != "" {
		line += " (" + esc(m.Change) + ")"
	}
	if h.Unseen {
		line = "what it should improve is something Cardo Flash can't see"
	}
	if m.ControlShort != "" {
		line += `<span class="tl-check">` + esc(m.ControlShort) + `</span>`
	}
	return HTML(line)
}

// goalSub says where the main measure came from.
func goalSub(changeGoal, goal string) string {
	switch {
	case changeGoal != "":
		return "as recorded with the change"
	case goal != "":
		return "the rollout's goal"
	}
	return "the usual for its kind"
}

// changeScope is the store's reading of a target, and the sessions it touches in words.
func changeScope(t Target) (domain.ChangeScope, string) {
	switch t.What {
	case "artifact":
		return domain.ChangeScope{Kind: t.Kind, Name: t.Name}, "sessions with " + t.Name
	case "repo":
		return domain.ChangeScope{Repo: t.Repo}, "sessions that committed to " + t.Repo
	}
	return domain.ChangeScope{}, "all sessions"
}

// changeHelp is the change's "Did it help?": each person's touched sessions in the four weeks
// before the change against the weeks after it, up to the week on screen (at most four), with
// their other sessions as the check.
func changeHelp(ctx context.Context, f Fetcher, fl int, week, at domain.Week, t Target, kind, goal, warning string) Help {
	h := Help{Mode: "change", Warning: warning}
	scope, noun := changeScope(t)
	before, after, err := rollup.Windows(at)
	if err != nil {
		h.Empty = "The change's week could not be read."
		return h
	}
	if WeekBefore(week, after[0]) {
		h.Empty = fmt.Sprintf("The change landed in %s. The weeks after it start with %s: there is nothing to compare yet.", weekTag(at), weekTag(after[0]))
		return h
	}
	if WeekBefore(week, after[1]) {
		after[1] = week
	}
	h.Span = fmt.Sprintf("%s to %s before, %s to %s after", weekTag(before[0]), weekTag(before[1]), weekTag(after[0]), weekTag(after[1]))
	if after[0] == after[1] {
		h.Span = fmt.Sprintf("%s to %s before, %s after", weekTag(before[0]), weekTag(before[1]), weekTag(after[0]))
	}
	h.Method = changeMethod(t, noun)
	cr, ok := f.(ChangeReader)
	if !ok {
		h.Empty = "This store does not read changes."
		return h
	}
	sides, err := cr.ChangeSides(ctx, scope, before, after)
	if err != nil {
		h.Empty = "The sessions could not be read."
		return h
	}
	in := make([][2]domain.SideSums, 0, len(sides))
	out := make([][2]domain.SideSums, 0, len(sides))
	for _, s := range sides {
		in = append(in, [2]domain.SideSums{s.InBefore, s.InAfter})
		out = append(out, [2]domain.SideSums{s.OutBefore, s.OutAfter})
	}
	comparisons := map[string]domain.Comparison{}
	checks := map[string]domain.Comparison{}
	for _, m := range rollup.MeasureOrder {
		comparisons[m] = rollup.ComparePairs(m, in, rollup.MinSplitCalls)
		checks[m] = rollup.ComparePairs(m, out, rollup.MinSplitCalls)
	}
	h.N = comparisons[rollup.MeasureFailed].People
	if h.N < fl {
		h.Empty = fmt.Sprintf("Fewer than %d people had %s on both sides of the change (%s), with %d tool calls or more each side. There is nothing to compare yet.", fl, noun, h.Span, rollup.MinSplitCalls)
		return h
	}
	h = assembleHelp(h, comparisons, fl, kind, goal, noun, h.Span)
	every := scope.Name == "" && scope.Repo == ""
	// A rule file in a repository's .claude/rules/ loads in every session there: its people may
	// have no other sessions at all, and then there is nothing to check against either.
	none := true
	for _, s := range sides {
		if s.OutBefore.Sessions > 0 || s.OutAfter.Sessions > 0 {
			none = false
			break
		}
	}
	for i, m := range h.Measures {
		switch {
		case m.Empty != "":
		case every: // every session is touched: nothing to check against, and the page says so
			h.Measures[i].Control = HTML("Nothing to check against: " + everyNoun(t) + ", so a release or another change in these weeks moves this number too.")
			h.Measures[i].ControlShort = "nothing to check against"
		case none:
			h.Measures[i].Control = HTML("Nothing to check against: these people have no sessions without " + esc(scope.Name) + ", so a release or another change in these weeks moves this number too.")
			h.Measures[i].ControlShort = "nothing to check against"
		default:
			h.Measures[i].Control = checkLine(checks[m.Key], fl)
			h.Measures[i].ControlShort = checkShort(checks[m.Key], fl)
		}
	}
	return h
}

// everyNoun says why a change touches every session.
func everyNoun(t Target) string {
	if t.What == "settings" {
		return "the managed settings apply to every session"
	}
	return "it loads in every session"
}

// changeMethod is what sits behind the panel's ⓘ: how the two sides are made and what they
// cannot say.
func changeMethod(t Target, noun string) string {
	main := " The main measure is what the change should improve, as recorded, or the usual for its kind, never whichever one moved."
	switch t.What {
	case "settings":
		return "Each dot is one person: all their sessions in the four weeks before the change (left) and in the weeks after it (right); the week of the change is left out. The managed settings apply to every session, so there are no sessions without the change to check against: a Claude Code release, another change or a busy month in the same weeks moves these numbers too. Only people with at least 20 tool calls on each side. Direction, not proof." + main
	case "org":
		return "Each dot is one person: all their sessions in the four weeks before the change (left) and in the weeks after it (right); the week of the change is left out. The organization's CLAUDE.md loads in every session, so there are no sessions without it to check against: a Claude Code release, another change or a busy month in the same weeks moves these numbers too. Only people with at least 20 tool calls on each side. Direction, not proof." + main
	case "repo":
		return fmt.Sprintf("Each dot is one person: their %s in the four weeks before the change (left) and in the weeks after it (right); the week of the change is left out. A session is known to be in a repository only when it committed there, so sessions that read or planned without committing count on neither side. Their other sessions in the same weeks are the check: a release or a busy month moves those too, a change to this file does not. Only people with at least 20 tool calls on each side. Direction, not proof.", noun) + main
	}
	return fmt.Sprintf("Each dot is one person: their %s in the four weeks before the change (left) and in the weeks after it (right); the week of the change is left out. Their other sessions in the same weeks are the check: a release or a busy month moves those too, the change does not. Only people with at least 20 tool calls on each side. Direction, not proof.", noun) + main
}

// checkLine is the line under a measure's numbers: the same people's other sessions, before and
// after, so a move that is not the change shows as a move on both.
func checkLine(c domain.Comparison, fl int) HTML {
	if c.People < fl {
		return HTML(fmt.Sprintf("Their other sessions: fewer than %d people had enough on both sides to check against.", fl))
	}
	l, r := measureValue(c.Measure, c.LeftValue), measureValue(c.Measure, c.RightValue)
	line := fmt.Sprintf("Their other sessions in the same weeks: <b>%s</b> after, <b>%s</b> before", r, l)
	if ch := pctChange(c.RightValue, c.LeftValue); ch != "" {
		line += " (" + ch + ")"
	}
	return HTML(line + fmt.Sprintf(" · %d people", c.People))
}

// checkShort is checkLine in a few words, for the Timeline's list.
func checkShort(c domain.Comparison, fl int) string {
	if c.People < fl {
		return "too few other sessions to check against"
	}
	return fmt.Sprintf("their other sessions: %s before, %s after", measureValue(c.Measure, c.LeftValue), measureValue(c.Measure, c.RightValue))
}

// changeWarning is the two-changes warning for a recorded change: another rollout, change or hand
// entry in its week.
func changeWarning(ctx context.Context, src TimelineSource, id int64, at domain.Week) string {
	ms, err := timelineMarkers(ctx, src)
	if err != nil {
		return ""
	}
	var others []string
	for _, m := range ms {
		if m.week == at && !(m.m.Kind != "rollout" && m.m.ID == id) {
			others = append(others, m.title)
		}
	}
	return sameWeek(others)
}

// Link is one link on a page: its text and where it goes.
type Link struct{ Text, Href string }

// changeLinks are an artifact page's links to its recorded changes up to the week on screen,
// newest first: "Did the change of 7 Apr help?".
func changeLinks(changes []TimelineEntry, week domain.Week) []Link {
	var out []Link
	for i := len(changes) - 1; i >= 0; i-- {
		c := changes[i]
		t, err := time.Parse("2006-01-02", c.Day)
		if err != nil || WeekBefore(week, rollup.WeekOf(t)) {
			continue
		}
		out = append(out, Link{Text: "Did the change of " + t.Format("2 Jan") + " help?", Href: ChangeHref(c.ID, week)})
	}
	return out
}
