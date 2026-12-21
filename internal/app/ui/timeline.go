package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// TimelineEntry is one change typed in by hand: a team event, a policy change. An entry
// with a Target records a change to something Cardo tracks (see registry.go): its title says what
// changed, and Goal what it should improve.
type TimelineEntry struct {
	ID     int64
	Day    string // YYYY-MM-DD
	Title  string
	Note   string
	Target string // "" for an event; else ArtifactTarget, TargetOrgClaudeMD, TargetOrgSettings or RepoTarget
	Goal   string // a GoalChoices key; "" is the usual for its kind
}

// TimelineSource is where the timeline's markers come from: the rollout list and the hand
// entries. The SQLite store satisfies it.
type TimelineSource interface {
	Rollouts(ctx context.Context) ([]RolloutRow, error)
	TimelineEntries(ctx context.Context) ([]TimelineEntry, error)
}

// TimelineMarker is one change on the timeline.
type TimelineMarker struct {
	ID        int64 // a hand entry's id, for deleting it; 0 for anything else
	Day       string
	WeekLabel string
	Title     string
	Kind      string // "rollout" | "change" | "hand entry" | "Claude Code"
	Note      string
	Href      string // the artifact's page for a rollout; the change's own page for a change
	// What is what a change touched, in words ("the organization's CLAUDE.md"); "" otherwise.
	What string
	// Judgement is what the data says: a rollout's reach this week and its main measure with and
	// without it; a change's main measure before and after it, with the check. A hand entry has
	// none: the screen makes no claim about it.
	Judgement HTML
	// Warning is set when another change landed the same week.
	Warning string
}

// TimelinePage is /timeline.
type TimelinePage struct {
	Week      domain.Week
	WeekLabel string
	Sub       HTML
	// Lanes is the picture: the window's weeks across, one lane per source of change. LanesNote
	// says under it why some Claude Code versions are drawn in red: they read clearly less from
	// cache than every other version, the Spend page's finding.
	Lanes     TimelineLanes
	LanesNote HTML
	// Markers is every rollout and hand entry up to the week on screen, oldest first: the table
	// under the picture. Versions is the weeks a different Claude Code version led, read from the
	// data: listed apart, since in a fleet that updates often there is one most weeks.
	Markers  []TimelineMarker
	Versions []TimelineMarker
}

// TimelineLanes is the Timeline's picture: the weeks of the window across, one lane per source of
// change (Claude Code, rollouts, recorded changes, hand entries), a dot per change at its day.
type TimelineLanes struct {
	Labels []string // week tags, oldest first
	Lanes  []TimelineLane
}

// TimelineLane is one row of the picture.
type TimelineLane struct {
	Name string
	Dots []TimelineDot
}

// TimelineDot is one change in a lane.
type TimelineDot struct {
	Pos   float64 // weeks from the window's first Monday: 0 is that Monday, 1.5 the next Thursday
	Label string  // the short text beside the dot ("2.1.94", "deploy-check")
	Tip   string  // the whole title, on hover
	Href  string  // the artifact's page, for a rollout
	Warn  bool    // another change landed the same week
	Alert bool    // a Claude Code version that read clearly less from cache than every other
}

// laneWeeks is how many weeks the Timeline's picture spans, ending at the week on screen.
const laneWeeks = 12

// marker is a change before it is laid out: its day, week and title.
type marker struct {
	day        time.Time
	week       domain.Week
	title      string
	kind, name string // the artifact, for a rollout or a change to one
	short      string // the label on a chart's event line
	target     Target // what a recorded change touched
	goal       string // what a recorded change should improve, as recorded
	m          TimelineMarker
}

// timelineMarkers reads every change: rollouts, then recorded changes and hand entries, by day. A
// day that does not parse is left out.
func timelineMarkers(ctx context.Context, src TimelineSource) ([]marker, error) {
	rolls, err := src.Rollouts(ctx)
	if err != nil {
		return nil, err
	}
	hand, err := src.TimelineEntries(ctx)
	if err != nil {
		return nil, err
	}
	var out []marker
	add := func(day, kind, name, short string, m TimelineMarker) bool {
		t, err := time.Parse("2006-01-02", day)
		if err != nil {
			return false
		}
		w := rollup.WeekOf(t)
		m.Day, m.WeekLabel = t.Format("2 Jan"), weekTag(w)
		out = append(out, marker{day: t, week: w, title: m.Title, kind: kind, name: name, short: short, m: m})
		return true
	}
	for _, r := range rolls {
		title := r.Artifact + " rolled out"
		if r.Mode == "chosen" {
			title = r.Artifact + " arrived (chosen by teams)"
		}
		add(r.Arrived, r.Kind, r.Artifact, strings.TrimSuffix(r.Artifact, ".md"), TimelineMarker{Title: title, Kind: "rollout", Note: r.Note})
	}
	for _, e := range hand {
		if t, ok := ParseTarget(e.Target); ok {
			if add(e.Day, t.Kind, t.Name, t.Short()+" changed", TimelineMarker{ID: e.ID, Title: e.Title, Kind: "change", Note: e.Note, What: t.Text()}) {
				out[len(out)-1].target, out[len(out)-1].goal = t, e.Goal
			}
			continue
		}
		add(e.Day, "", "", e.Title, TimelineMarker{ID: e.ID, Title: e.Title, Kind: "hand entry", Note: e.Note})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].day.Before(out[j].day) })
	return out, nil
}

// sameWeek is the warning for a change that shares its week with others.
func sameWeek(others []string) string {
	if len(others) == 0 {
		return ""
	}
	return fmt.Sprintf("Also that week: %s. A before/after across this week can't separate the changes.", strings.Join(others, "; "))
}

// TimelineView builds /timeline: every change by day, a rollout with its reach this week and its
// main measure with and without it, a recorded change with its main measure before and after, a
// hand entry with no judgement, and a warning where two changes share a week. Beside them, the weeks
// a new Claude Code version became the one most people ran, read from the data: those are drawn
// and listed but never raise the two-changes warning, which would otherwise fire most weeks.
func TimelineView(ctx context.Context, f Fetcher, s SettingsReader, src TimelineSource, week domain.Week) (TimelinePage, error) {
	v := TimelinePage{Week: week, WeekLabel: weekNumber(week)}
	ms, err := timelineMarkers(ctx, src)
	if err != nil {
		return v, err
	}
	byWeek := map[domain.Week][]string{}
	for _, m := range ms {
		byWeek[m.week] = append(byWeek[m.week], m.title)
	}
	reach := map[string]domain.ArtifactWeek{}
	if rs, err := f.Reach(ctx, week); err == nil {
		for _, r := range rs {
			reach[r.Kind+"/"+r.Artifact] = r
		}
	}
	fl := floor(ctx, s)
	weeks := weeksBack(week, laneWeeks)
	start, _ := rollup.Monday(weeks[0])
	pos := func(day time.Time) float64 { return day.Sub(start).Hours() / 24 / 7 }
	rollLane := TimelineLane{Name: "Rollouts"}
	changeLane := TimelineLane{Name: "Changes"}
	handLane := TimelineLane{Name: "Hand entries"}
	var shown []marker
	for _, m := range ms {
		if m.week > week {
			continue // a change after the week on screen is not shown yet
		}
		tm := m.m
		var others []string
		for _, t := range byWeek[m.week] {
			if t != m.title {
				others = append(others, t)
			}
		}
		tm.Warning = sameWeek(others)
		dot := TimelineDot{Pos: pos(m.day), Label: m.title, Tip: m.m.Day + " · " + m.title, Warn: tm.Warning != ""}
		if tm.Kind == "change" {
			// Its own lane says it is a change: the label is what changed ("deploy-check").
			dot.Label, dot.Tip = m.target.Short(), m.m.Day+" · "+tm.What+": "+m.title
			tm.Href = ChangeHref(tm.ID, week)
			dot.Href = tm.Href
			kind, goal := changeKindGoal(ctx, f, m.target, m.goal)
			tm.Judgement = changeSays(changeHelp(ctx, f, fl, week, m.week, m.target, kind, goal, ""))
		}
		if tm.Kind == "rollout" {
			tm.Href = artifactHref(m.kind, m.name, week)
			dot.Label, dot.Href = m.name, tm.Href
			r, ok := reach[m.kind+"/"+m.name]
			switch {
			case !ok || r.People == 0:
				tm.Judgement = HTML(fmt.Sprintf("not used in %s", esc(weekTag(week))))
			case !r.IsOrg && !r.IsBuiltin && r.People < fl:
				tm.Judgement = HTML(fmt.Sprintf("used by fewer than %d people in %s", fl, esc(weekTag(week))))
			default:
				tm.Judgement = HTML(fmt.Sprintf("used by <b>%d</b> people in %s", r.People, esc(weekTag(week))))
			}
			tm.Judgement += rolloutSays(ctx, f, fl, week, m)
		}
		m.m = tm
		shown = append(shown, m)
		if dot.Pos < 0 {
			continue // before the picture's window: listed below, not drawn
		}
		switch tm.Kind {
		case "rollout":
			rollLane.Dots = append(rollLane.Dots, dot)
		case "change":
			changeLane.Dots = append(changeLane.Dots, dot)
		default:
			handLane.Dots = append(handLane.Dots, dot)
		}
	}
	ccLane := TimelineLane{Name: "Claude Code"}
	finding, low := cacheFinding(ctx, f, s, weeks)
	for _, c := range versionChanges(ctx, f, fl, weeks) {
		dot := TimelineDot{Pos: pos(c.day), Label: c.name, Tip: c.m.WeekLabel + " · " + c.title}
		if low[c.name] {
			dot.Alert = true
			dot.Tip += " · it read clearly less from cache than every other version"
			c.m.Note += " · it read clearly less from cache than every other version"
			v.LanesNote = finding
		}
		v.Versions = append(v.Versions, c.m)
		ccLane.Dots = append(ccLane.Dots, dot)
	}
	for _, m := range shown {
		v.Markers = append(v.Markers, m.m)
	}
	v.Lanes = TimelineLanes{Labels: weekTags(weeks), Lanes: []TimelineLane{ccLane, rollLane, changeLane, handLane}}
	v.Sub = HTML(fmt.Sprintf("<b>%d</b> rollouts, changes and hand entries up to %s · <b>%d</b> weeks a new Claude Code version led", len(v.Markers), esc(weekTag(week)), len(v.Versions)))
	return v, nil
}

// rolloutSays is the line under a rollout's reach on the Timeline: its main measure with and
// without it (before and after, for an instructions file), as its page's "Did it help?" opens.
// Nothing when too few people are on both sides.
func rolloutSays(ctx context.Context, f Fetcher, fl int, week domain.Week, m marker) HTML {
	h, err := artifactHelp(ctx, f, fl, week, m.week, m.name, m.kind, "")
	if err != nil || h.Empty != "" || len(h.Measures) == 0 || h.Measures[0].Empty != "" {
		return ""
	}
	if h.Unseen {
		return `<span class="tl-line">what it should improve is something Cardo Flash can't see</span>`
	}
	hm := h.Measures[0]
	left, right := "without it", "with it"
	if h.Mode == "before" {
		left, right = "before", "after"
	}
	line := fmt.Sprintf("%s: <b>%s</b> %s, <b>%s</b> %s", esc(hm.ShortUnit), esc(hm.Left), left, esc(hm.Right), right)
	if hm.Change != "" {
		line += " (" + esc(hm.Change) + ")"
	}
	return HTML(`<span class="tl-line">` + line + `</span>`)
}

// versionChanges is the weeks a different Claude Code version became the one most people ran,
// from version_week: one marker on the week's Monday. The window's first week sets the start and
// has no marker. A version fewer than floor people ran is folded and never leads.
func versionChanges(ctx context.Context, f Fetcher, fl int, weeks []domain.Week) []marker {
	vr, ok := f.(VersionReader)
	if !ok || len(weeks) < 2 {
		return nil
	}
	raw, err := vr.VersionWeeks(ctx, weeks[0], weeks[len(weeks)-1])
	if err != nil {
		return nil
	}
	top := map[domain.Week]domain.VersionWeek{}
	for _, r := range rollup.Versions(raw, fl) {
		if r.Version == rollup.OtherVersions || r.Version == "" {
			continue
		}
		t, ok := top[r.Week]
		if !ok || r.People > t.People || r.People == t.People && versionLess(t.Version, r.Version) {
			top[r.Week] = r
		}
	}
	var out []marker
	prev := ""
	for _, w := range weeks {
		t, ok := top[w]
		if !ok {
			continue
		}
		if prev != "" && t.Version != prev {
			day, err := rollup.Monday(w)
			if err == nil {
				title := fmt.Sprintf("Claude Code %s became the version most people ran", t.Version)
				out = append(out, marker{day: day, week: w, title: title, name: t.Version, m: TimelineMarker{
					Day: "week of " + day.Format("2 Jan"), WeekLabel: weekTag(w), Title: title, Kind: "Claude Code",
					Note: fmt.Sprintf("%s ran it that week, before: %s", people(t.People), prev)}})
			}
		}
		prev = t.Version
	}
	return out
}

// rolloutWarning is the artifact page's two-changes warning: when the artifact's rollout
// shares its week with another change, its before/after cannot separate them.
func rolloutWarning(ctx context.Context, f Fetcher, kind, name string) string {
	src, ok := f.(TimelineSource)
	if !ok {
		return ""
	}
	ms, err := timelineMarkers(ctx, src)
	if err != nil {
		return ""
	}
	var mine *marker
	for i := range ms {
		if ms[i].m.Kind == "rollout" && ms[i].kind == kind && ms[i].name == name {
			mine = &ms[i]
			break
		}
	}
	if mine == nil {
		return ""
	}
	var others []string
	for _, m := range ms {
		if m.week == mine.week && m.title != mine.title {
			others = append(others, m.title)
		}
	}
	return sameWeek(others)
}
