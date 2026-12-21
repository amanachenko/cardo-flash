package ui

// The Overview's story feed: only what happened this week that an owner would act on, one line
// each, linked to the page behind it. A story fires on a rule, never on a level — a quiet week
// has an empty feed. Every rule reads through the floor: a home-grown name only at or above it,
// teams only at or above it, org and built-in names always.

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/adoption"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Story is one line of the feed.
type Story struct {
	Kind  string // "rollout-stalled" | "installed-unused" | "crossed-floor" | "instructions-drift" | "team-spend" | "retry-storm"
	Tone  string // "bad" | "warn" | "good" | "info"
	Icon  string
	Title string
	Text  string
	Href  string
}

// The thresholds the rules fire at.
const (
	stallWeeks       = 3    // a rollout with no new people for this many weeks has stalled
	unusedShare      = 0.15 // installed but loaded by fewer than this share of the people who have it
	teamSpendJump    = 0.5  // a team's spend up more than 50% week over week
	teamSpendMinUSD  = 5.0  // …from at least this much, so pennies do not make a story
	stormRatio       = 1.5  // failed calls per 100 up by half…
	stormPoints      = 2.0  // …and by at least two points…
	stormMinCalls    = 200  // …on enough tool calls to mean it
	maxStories       = 6
	storyHrefWeekKey = "week"
)

// StoryReader is the optional read side of the team-spend story.
type StoryReader interface {
	TeamModelSpend(ctx context.Context, fromTS, toTS int64) ([]domain.TeamModelSpend, error)
}

func artifactHref(kind, name string, week domain.Week) string {
	return "/artifacts/" + url.PathEscape(kind) + "/" + url.PathEscape(name) + "?" + storyHrefWeekKey + "=" + url.QueryEscape(string(week))
}

// buildStories evaluates every rule for the week.
func buildStories(e *widgetEnv) []Story {
	var out []Story
	rep, _ := e.adoption()
	unused := map[string]bool{}
	if rep != nil {
		for _, s := range unusedStories(rep, e.hookPeople(), e.floor, e.week) {
			unused[s.Href] = true
			out = append(out, s)
		}
		for _, s := range stalledStories(e, rep) {
			if !unused[s.Href] { // one artifact, one story: unused already says it
				out = append(out, s)
			}
		}
		out = append(out, driftStories(rep, e.week)...)
	}
	out = append(out, crossedStories(e.rows, e.floor, e.week)...)
	out = append(out, teamSpendStories(e)...)
	if s, ok := retryStorm(e); ok {
		out = append(out, s)
	}
	rank := map[string]int{"bad": 0, "warn": 1, "info": 2, "good": 3}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Tone] < rank[out[j].Tone] })
	if len(out) > maxStories {
		out = out[:maxStories]
	}
	return out
}

// stalledStories: an org rollout short of everyone enrolled that gained nobody in
// stallWeeks weeks.
func stalledStories(e *widgetEnv, rep *adoption.Report) []Story {
	r, ok := e.f.(adoption.Reader)
	if !ok || len(rep.Rollouts) == 0 {
		return nil
	}
	back, err := rollup.AddWeeks(e.week, -stallWeeks)
	if err != nil {
		return nil
	}
	before, err := r.RolloutReach(e.ctx, back)
	if err != nil {
		return nil
	}
	then := map[string]int{}
	for _, b := range before {
		then[b.Kind+"\x00"+b.Artifact] = b.People
	}
	backMonday, err := rollup.Monday(back)
	if err != nil {
		return nil
	}
	hooks := e.hookPeople()
	var out []Story
	for _, x := range rep.Rollouts {
		x.People = rolloutUse(x, hooks)
		arrived, err := parseDay(x.Arrived)
		// Only an org rollout ("for everyone") can stall; a chosen one was never meant for all.
		if x.Mode != "org" || err != nil || arrived.After(backMonday) || x.Enrolled <= 0 || x.People >= x.Enrolled {
			continue
		}
		if x.People > then[x.Kind+"\x00"+x.Name] {
			continue
		}
		out = append(out, Story{Kind: "rollout-stalled", Tone: "warn", Icon: "i-minus",
			Title: fmt.Sprintf("%s rollout stalled at %d of %d", x.Name, x.People, x.Enrolled),
			Text:  fmt.Sprintf("no one new in %d weeks · %d enrolled have not loaded it", stallWeeks, x.Enrolled-x.People),
			Href:  artifactHref(x.Kind, x.Name, e.week)})
	}
	return out
}

// A plugin's hooks run in every session that has it enabled, so a hook run is not use. Only a
// hooks-only plugin — one nobody has ever loaded, such as a policy guard — is measured by the
// people its hooks ran for; any other plugin is measured by loads.

// rolloutUse is a rollout's people: those who ever loaded it, or for a hooks-only plugin the
// people its hooks ran for this week.
func rolloutUse(x adoption.Rollout, hooks map[string]int) int {
	if x.Kind == "plugin" && x.People == 0 {
		return hooks[x.Name]
	}
	return x.People
}

// pluginUse is the people who used an artifact in the week: loads, or for a hooks-only plugin
// the people its hooks ran for.
func pluginUse(a adoption.Artifact, hooks map[string]int) int {
	if a.Kind == "plugin" && a.Loaded == 0 && a.FirstWeek == "" {
		return hooks[a.Name]
	}
	return a.Loaded
}

// hookPeople is the week's people per hook source (a plugin name, or "settings"). Several
// widgets ask; the store is read once per page.
func (e *widgetEnv) hookPeople() map[string]int {
	if e.hooks != nil {
		return e.hooks
	}
	out := map[string]int{}
	e.hooks = out
	sr, ok := e.f.(SignalReader)
	if !ok {
		return out
	}
	fr, err := sr.Friction(e.ctx, e.week)
	if err != nil {
		return out
	}
	for _, h := range fr.Sources {
		out[h.Source] = h.People
	}
	return out
}

// unusedStories: a skill, plugin or MCP server in many people's context that few of them use
// (an MCP server counts as installed when it was rolled out to everyone).
func unusedStories(rep *adoption.Report, hooks map[string]int, floor int, week domain.Week) []Story {
	var out []Story
	for _, a := range rep.Artifacts {
		if (a.Kind != "skill" && a.Kind != "plugin" && a.Kind != "mcp") || a.Installed < floor {
			continue
		}
		if float64(pluginUse(a, hooks)) >= unusedShare*float64(a.Installed) {
			continue
		}
		out = append(out, Story{Kind: "installed-unused", Tone: "warn", Icon: "i-eye",
			Title: fmt.Sprintf("%s is installed for %d, used by %d", a.Name, a.Installed, a.Loaded),
			Text:  fmt.Sprintf("%s · %s of the people who have it loaded it this week", a.Kind, pct(float64(a.Loaded)/float64(a.Installed))),
			Href:  artifactHref(a.Kind, a.Name, week)})
	}
	return out
}

// crossedStories: an artifact that reached the floor this week (it was below it last week). Last
// week's count is not said: under the floor it is a count of one to four people.
func crossedStories(rows []ArtifactRow, floor int, week domain.Week) []Story {
	var out []Story
	for _, r := range rows {
		if r.IsOther || r.Scope == rollup.ScopeBuiltin || len(r.Trend) < 2 {
			continue
		}
		prev := int(r.Trend[len(r.Trend)-2])
		if r.People < floor || prev >= floor {
			continue
		}
		out = append(out, Story{Kind: "crossed-floor", Tone: "good", Icon: "i-arrow-up",
			Title: fmt.Sprintf("%s reached %d people", r.Name, r.People),
			Text:  fmt.Sprintf("%s · crossed the floor of %d this week", r.Kind, floor),
			Href:  artifactHref(r.Kind, r.Name, week)})
	}
	return out
}

// driftStories: an org instructions file still loaded after a newer version of it appeared.
func driftStories(rep *adoption.Report, week domain.Week) []Story {
	type ver struct {
		v int
		a adoption.Artifact
	}
	groups := map[string][]ver{}
	for _, a := range rep.Artifacts {
		if a.Kind != "instructions" || a.Scope != rollup.ScopeOrg {
			continue
		}
		fam, n, ok := instructionVersion(a.Name)
		if !ok {
			continue
		}
		groups[fam] = append(groups[fam], ver{n, a})
	}
	var out []Story
	for _, vs := range groups {
		sort.Slice(vs, func(i, j int) bool { return vs[i].v > vs[j].v })
		latest := vs[0]
		for _, old := range vs[1:] {
			if old.a.Loaded == 0 {
				continue
			}
			since := ""
			if latest.a.FirstWeek != "" {
				since = " since " + weekTag(latest.a.FirstWeek)
			}
			out = append(out, Story{Kind: "instructions-drift", Tone: "warn", Icon: "i-file",
				Title: fmt.Sprintf("%s is still loaded by %s", old.a.Name, people(old.a.Loaded)),
				Text:  fmt.Sprintf("%s is current%s · %s load it", latest.a.Name, since, people(latest.a.Loaded)),
				Href:  artifactHref(old.a.Kind, old.a.Name, week)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}

// teamSpendStories: a team the Teams page shows both weeks (the floor and complementary
// suppression) whose spend rose more than half week over week, with the model whose spend grew
// most. A team hidden to protect a smaller one stays out of the stories too.
func teamSpendStories(e *widgetEnv) []Story {
	prevWeek, err := rollup.AddWeeks(e.week, -1)
	if err != nil {
		return nil
	}
	cur, err1 := e.f.TeamWeeks(e.ctx, e.week)
	prev, err2 := e.f.TeamWeeks(e.ctx, prevWeek)
	if err1 != nil || err2 != nil {
		return nil
	}
	prevOn, _, _ := teamWeekShown(e.ctx, e.f, prevWeek, prev, e.floor)
	curOn, _, _ := teamWeekShown(e.ctx, e.f, e.week, cur, e.floor)
	before := map[string]domain.TeamWeek{}
	for _, t := range prev {
		if prevOn[t.Team] {
			before[t.Team] = t
		}
	}
	var jumped []domain.TeamWeek
	for _, t := range cur {
		if !curOn[t.Team] {
			continue
		}
		b, ok := before[t.Team]
		if !ok || b.CostUSD < teamSpendMinUSD || t.CostUSD <= b.CostUSD*(1+teamSpendJump) {
			continue
		}
		jumped = append(jumped, t)
	}
	if len(jumped) == 0 {
		return nil
	}
	models := teamModelDelta(e, prevWeek)
	var out []Story
	for _, t := range jumped {
		b := before[t.Team]
		text := fmt.Sprintf("%s → %s · %d people", money(b.CostUSD), money(t.CostUSD), t.People)
		if m, ok := models[t.Team]; ok && m.delta > 0 {
			text += fmt.Sprintf(" · mostly %s (+%s)", m.model, money(m.delta))
		}
		out = append(out, Story{Kind: "team-spend", Tone: "bad", Icon: "i-dollar",
			Title: fmt.Sprintf("%s team spend up %s", t.Team, pct(t.CostUSD/b.CostUSD-1)),
			Text:  text,
			Href:  "/spend?week=" + url.QueryEscape(string(e.week))})
	}
	return out
}

type modelDelta struct {
	model string
	delta float64
}

// teamModelDelta is, per team, the model whose spend grew most from prevWeek to the week.
func teamModelDelta(e *widgetEnv, prevWeek domain.Week) map[string]modelDelta {
	sr, ok := e.f.(StoryReader)
	if !ok {
		return nil
	}
	from, _, err1 := rollup.WeekRange(prevWeek)
	mid, to, err2 := rollup.WeekRange(e.week)
	if err1 != nil || err2 != nil {
		return nil
	}
	read := func(a, b int64) map[string]float64 {
		rows, err := sr.TeamModelSpend(e.ctx, a, b)
		if err != nil {
			return nil
		}
		m := map[string]float64{}
		for _, r := range rows {
			m[r.Team+"\x00"+r.Model] += r.CostUSD
		}
		return m
	}
	before, now := read(from, mid), read(mid, to)
	out := map[string]modelDelta{}
	for k, v := range now {
		team, model, _ := strings.Cut(k, "\x00")
		if d := v - before[k]; d > out[team].delta {
			out[team] = modelDelta{model: model, delta: d}
		}
	}
	return out
}

// parseDay reads a rollout's arrival date (YYYY-MM-DD, UTC).
func parseDay(s string) (time.Time, error) { return time.Parse("2006-01-02", strings.TrimSpace(s)) }

// retryStorm: failed calls per 100 up sharply on a real volume of calls.
func retryStorm(e *widgetEnv) (Story, bool) {
	n := len(e.fleet)
	if n < 2 {
		return Story{}, false
	}
	cur, prev := e.fleet[n-1], e.fleet[n-2]
	if cur.ToolCalls < stormMinCalls || prev.ToolCalls == 0 {
		return Story{}, false
	}
	c := 100 * float64(cur.FailedCalls) / float64(cur.ToolCalls)
	p := 100 * float64(prev.FailedCalls) / float64(prev.ToolCalls)
	if c < p*stormRatio || c-p < stormPoints {
		return Story{}, false
	}
	return Story{Kind: "retry-storm", Tone: "bad", Icon: "i-alert",
		Title: fmt.Sprintf("Failed calls jumped to %s per 100", oneDec(c)),
		Text:  fmt.Sprintf("from %s last week · %s failed of %s tool calls", oneDec(p), comma(int64(cur.FailedCalls)), comma(int64(cur.ToolCalls))),
		Href:  "/measure/" + KeyFailed + "?week=" + url.QueryEscape(string(e.week))}, true
}
