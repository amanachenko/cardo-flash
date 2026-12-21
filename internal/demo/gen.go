package demo

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/backfill"
)

// Draft is what one session will contain before it is rendered: the knobs a scenario's stories
// turn. The base generator fills the defaults from the person's style; each shaper then adds or
// changes what its story plants.
type Draft struct {
	Week  int
	Day   time.Time
	Model string
	// FailRate is the chance one tool call fails.
	FailRate float64
	// CacheBroken puts the session on a release that misses the prompt cache: it reads a share in
	// the CacheBroken range instead of CacheHealthy.
	CacheBroken bool
	// AskRate is the chance a tool call waits on a permission prompt; AskWait the wait's range (s).
	// The wait only moves the clock: enrollment registers no PermissionRequest hook, so a live
	// install sees the person's answer (a tool_decision) and not how long they took.
	AskRate float64
	AskWait [2]int
	// Artifacts used in the session, by kind. Skills and plugins attribute a model call; commands
	// are typed slash commands; subagents start a subagent; instructions are loaded at start.
	Skills, Plugins, Commands, Subagents, Instructions []string
	// FirstSkills are skills the session calls on its first prompt. Placing them takes no random
	// draw, so adding one moves nothing else in the person's sessions.
	FirstSkills []string
	// Installed lists the skills and plugins present in the session, used or not.
	SkillsAvailable, PluginsEnabled []string
	// HookRuns are hook executions per prompt: which plugin's hook, which event, how long.
	HookRuns []HookSpec
	// Flaky is a Bash command that fails Flaky times in a row before it passes (0: none).
	Flaky int
	// StuckRate is the chance the agent gets stuck once in the session: one tool fails three or
	// four times in a row before it moves on (a retry loop).
	StuckRate float64
	// SubagentModel is the model a subagent's calls run on.
	SubagentModel string
	// Skip drops the session altogether (a week off, a person not yet started).
	Skip bool

	// Version is the Claude Code version the session runs (set before the shapers run, so a story
	// can tie an effect to a release). Shapers read it; changing it changes nothing.
	Version string
	// MCPTools, when not nil, is the MCP tools this session can call (mcp__<server>__<tool>); an
	// empty, non-nil list means it calls none. nil: the default pool.
	MCPTools []string
	// StartTokens is extra context every request carries from the session's start (the tool
	// definitions of the MCP servers it loads).
	StartTokens float64
	// OutputScale scales the output per request (0: 1).
	OutputScale float64
	// FewerReads is the share of the session's Read calls that never happen: the model edits
	// without reading first.
	FewerReads float64
	// ContextScale scales the context each request sends from the second prompt on (0: 1): below
	// 1, the model finds its way with fewer searches and file reads, so each prompt costs less.
	// Compactions follow the unscaled context, so they do not move.
	ContextScale float64
	// NoEffort leaves the effort setting out of the session's telemetry (Claude Code sent none
	// before 2.1.117).
	NoEffort bool
}

// HookSpec is one hook that runs on every prompt of a session.
type HookSpec struct {
	Source, Event string
	MS            int64
}

// Shaper turns a session's draft into what a story needs.
type Shaper func(p *Person, d *Draft)

type useKey struct {
	Kind, Name string
	Week       int
}

type gen struct {
	ds      *Dataset
	rng     *rand.Rand
	shapers []Shaper
	use     map[useKey]map[int]bool // who used what, per week (for the answer key)
	stats   map[[2]int]*personWeek  // person, week -> volumes (for the answer key)
	hookMS  map[useKey]int64        // hook source, week -> total ms
	stories []StoryKey
	sid     int
	prNum   map[string]int64 // repository -> the last pull request number given out
}

type personWeek struct {
	Calls, Failed int64
	CostTokens    int64
}

// Shape adds a story's shaper; shapers run in the order they were added.
func (g *gen) Shape(s Shaper) { g.shapers = append(g.shapers, s) }

// Rollout adds a rollout-list row.
func (g *gen) Rollout(r Rollout) { g.ds.Rollouts = append(g.ds.Rollouts, r) }

// Note adds a hand entry to the timeline, or a recorded change when it has a Target.
func (g *gen) Note(n TimelineNote) { g.ds.Timeline = append(g.ds.Timeline, n) }

// Set applies a setting at the start of week w (w < 0: before the first session).
func (g *gen) Set(w int, key, value string) {
	at := time.Time{}
	if w >= 0 {
		at = g.ds.WeekStart(w)
	}
	g.ds.Settings = append(g.ds.Settings, Setting{At: at, Key: key, Value: value})
}

// Story records one planted story for the answer key. Figures are filled after generation.
func (g *gen) Story(s StoryKey) { g.stories = append(g.stories, s) }

// People returns the organization's people (for stories that pick some of them).
func (g *gen) People() []*Person { return g.ds.People }

// Team returns the people of one team.
func (g *gen) Team(name string) []*Person {
	var out []*Person
	for _, p := range g.ds.People {
		if p.Team == name {
			out = append(out, p)
		}
	}
	return out
}

// Rng is the dataset's random source, for stories that draw.
func (g *gen) Rng() *rand.Rand { return g.rng }

// people builds the organization from the scenario's teams. Styles are dealt in proportion to
// their share; a few people start late, take a week off, or trail the Claude Code release.
func (g *gen) people() {
	sc := g.ds.Scenario
	var deck []*Style
	for _, s := range Styles {
		for i := 0; i < s.Share; i++ {
			deck = append(deck, s)
		}
	}
	n := 0
	for _, t := range sc.Teams {
		for i := 0; i < t.Size; i++ {
			n++
			p := &Person{
				N: n, Email: fmt.Sprintf("engineer-%03d@example.com", n), Team: t.Name, Area: t.Area,
				Style: deck[g.rng.Intn(len(deck))], From: 0, To: sc.Weeks - 1, Off: -1,
				Model: pick(g.rng, mainModels), Effort: pick(g.rng, effortLevels),
				Repo: t.Repos[g.rng.Intn(len(t.Repos))],
			}
			p.rng = rand.New(rand.NewSource(g.ds.Seed*7919 + int64(n)))
			p.Surface = p.Style.Surfaces[g.rng.Intn(len(p.Style.Surfaces))]
			switch r := g.rng.Float64(); {
			case r < 0.08 && sc.Weeks > 4:
				p.From = 1 + g.rng.Intn(3) // joined a few weeks in
			case r < 0.2 && sc.Weeks > 4:
				p.Off = 2 + g.rng.Intn(sc.Weeks-3) // a week off
			}
			if g.rng.Float64() < 0.1 {
				p.AppLag = 2 + g.rng.Intn(2) // upgrades when they think of it
			}
			if !sc.End.IsZero() {
				p.UpdateEvery = 7
				if d, ok := sc.UpdateEvery[t.Area]; ok && d > 0 {
					p.UpdateEvery = d
				}
				p.UpdatePhase = g.rng.Intn(p.UpdateEvery)
				if on, ok := sc.UpdateOn[t.Area]; ok {
					d := int(on.UTC().Unix() / 86400)
					p.UpdatePhase = (p.UpdateEvery - d%p.UpdateEvery) % p.UpdateEvery
				}
			}
			g.ds.People = append(g.ds.People, p)
		}
	}
}

// sessions walks every person's days and renders the sessions a day holds.
func (g *gen) sessions() {
	g.stats = map[[2]int]*personWeek{}
	g.hookMS = map[useKey]int64{}
	for _, p := range g.ds.People {
		for day := 0; day < 7*g.ds.Weeks; day++ {
			week := day / 7
			if week < p.From || week > p.To || week == p.Off {
				continue
			}
			date := g.ds.Start.AddDate(0, 0, day)
			chance := p.Style.ActiveDay
			if wd := date.Weekday(); wd == time.Saturday || wd == time.Sunday {
				chance = p.Style.Weekend
			}
			if p.rng.Float64() >= chance {
				continue
			}
			n := between(p.rng, p.Style.Sessions)
			if m := g.ds.Scenario.MaxSessionsPerDay; m > 0 && n > m {
				n = m
			}
			for i := 0; i < n; i++ {
				g.session(p, week, date)
			}
		}
	}
}

func (g *gen) draft(p *Person, week int, date time.Time) *Draft {
	d := &Draft{
		Week: week, Day: date, Model: p.Model, FailRate: BaseFailRate, StuckRate: BaseStuckRate,
		AskRate: 0.15, AskWait: [2]int{2, 25}, SubagentModel: ModelHaiku,
	}
	if p.Style.Scripted {
		d.AskRate = 0
	}
	if p.rng.Float64() < 0.12 {
		d.Commands = append(d.Commands, pick(p.rng, builtinCommands))
	}
	d.Version = g.version(p, week, date)
	for _, sh := range g.shapers {
		sh(p, d)
	}
	return d
}

// session renders one session of person p on date.
func (g *gen) session(p *Person, week int, date time.Time) {
	d := g.draft(p, week, date)
	if d.Skip {
		return
	}
	rng, st := p.rng, p.Style
	g.sid++
	// The session's cache share, from its own source: drawing it from rng would move every later
	// draw for this person.
	crng := rand.New(rand.NewSource(cacheSeed + int64(g.sid)))
	band := CacheHealthy
	if d.CacheBroken {
		band = CacheBroken
	}
	cacheShare := band[0] + (band[1]-band[0])*crng.Float64() + cacheDrift(p.N, week)
	cacheShare = math.Min(math.Max(cacheShare, 0.05), 0.95)
	id := fmt.Sprintf("%08x-%04x-4%03x-a%03x-%012x", rng.Uint32(), g.sid&0xffff, rng.Intn(0xfff), rng.Intn(0xfff), rng.Int63n(1<<48))
	start := date.Add(time.Duration(8*3600+rng.Intn(10*3600)) * time.Second)
	ver := d.Version
	effort := p.Effort
	if d.NoEffort {
		effort = ""
	}
	s := backfill.Session{ID: id, AppVersion: ver, Start: start, Surface: p.Surface, Effort: effort,
		Available: nil, EnabledPlugins: d.PluginsEnabled}
	var hooks []backfill.Hook
	var prs []PR
	hook := func(at time.Time, prompt int, fields map[string]any) {
		fields["session_id"] = id
		fields["prompt_id"] = fmt.Sprintf("%s-p%d", id, prompt)
		b, _ := json.Marshal(fields)
		hooks = append(hooks, backfill.Hook{At: at, Body: b})
	}
	pw := g.stats[[2]int{p.N, week}]
	if pw == nil {
		pw = &personWeek{}
		g.stats[[2]int{p.N, week}] = pw
	}
	for _, name := range d.SkillsAvailable {
		s.Available = append(s.Available, backfill.Named{At: start, Name: name})
	}
	for _, name := range d.PluginsEnabled {
		g.mark("plugin-installed", name, week, p)
	}
	for _, name := range d.Instructions {
		hook(start, 0, map[string]any{"hook_event_name": "InstructionsLoaded", "file_path": name,
			"memory_type": "Project", "load_reason": "session_start"})
		g.mark("instructions", name, week, p)
	}

	prompts := between(rng, st.Prompts)
	// Artifacts land on a random prompt each, so they spread through the session.
	at := func(list []string) map[int][]string {
		m := map[int][]string{}
		for _, n := range list {
			i := rng.Intn(prompts)
			m[i] = append(m[i], n)
		}
		return m
	}
	skillAt, pluginAt, cmdAt, subAt := at(d.Skills), at(d.Plugins), at(d.Commands), at(d.Subagents)
	skillAt[0] = append(skillAt[0], d.FirstSkills...)
	flakyAt := -1
	if d.Flaky > 0 {
		flakyAt = rng.Intn(prompts)
	}
	t := start
	ctxTokens := float64(st.Context)*0.4 + d.StartTokens
	out := st.Output
	if d.OutputScale > 0 {
		out = int64(float64(out) * d.OutputScale)
	}
	tool := 0
	for pi := 0; pi < prompts; pi++ {
		s.Prompts = append(s.Prompts, t)
		src := "typed"
		if st.Scripted {
			src = "automation"
		}
		s.Sources = append(s.Sources, backfill.Named{At: t, Name: src})
		for _, c := range cmdAt[pi] {
			source := "projectSettings"
			for _, b := range builtinCommands {
				if b.Value == c {
					source = "builtin"
				}
			}
			hook(t, pi+1, map[string]any{"hook_event_name": "UserPromptExpansion", "command_name": c,
				"command_source": source, "expansion_type": "slash_command"})
			g.mark("command", c, week, p)
		}
		for _, h := range d.HookRuns {
			s.Hooks = append(s.Hooks, backfill.HookRun{At: t, Event: h.Event, Source: h.Source,
				DurationMS: int64(around(rng, float64(h.MS)))})
			g.hookMS[useKey{"hook", h.Source, week}] += h.MS
		}
		t = t.Add(2 * time.Second)
		reqs := between(rng, st.Requests)
		for ri := 0; ri < reqs; ri++ {
			ctxTokens += around(rng, float64(st.Context)*0.15)
			if ctxTokens > 160000 {
				s.Compacts = append(s.Compacts, backfill.Compact{At: t, Pre: int64(ctxTokens), Post: int64(ctxTokens * 0.2), Automatic: true})
				hook(t, pi+1, map[string]any{"hook_event_name": "PreCompact", "trigger": "auto", "current_context_tokens": int64(ctxTokens)})
				ctxTokens = ctxTokens*0.2 + d.StartTokens
			}
			sent := ctxTokens
			if d.ContextScale > 0 && pi > 0 {
				sent *= d.ContextScale
			}
			r := g.request(t, d.Model, sent, out, cacheShare, rng)
			if ri == 0 {
				for _, sk := range skillAt[pi] {
					r.Skill, r.AttrSkill = sk, sk
					g.mark("skill", sk, week, p)
				}
				for _, pl := range pluginAt[pi] {
					r.AttrPlugin = pl
					g.mark("plugin", pl, week, p)
				}
			}
			s.Requests = append(s.Requests, r)
			pw.CostTokens += r.Input + r.Output + r.CacheWrite
			t = t.Add(time.Duration(4+rng.Intn(25)) * time.Second)

			n := between(rng, st.Tools)
			for k := 0; k < n; k++ {
				tool++
				name := pick(rng, toolMix)
				if name == "Read" && d.FewerReads > 0 && rng.Float64() < d.FewerReads {
					name = "Edit" // edits without reading first
				}
				if name == "mcp" {
					pool := mcpTools
					if d.MCPTools != nil {
						pool = d.MCPTools
					}
					if len(pool) == 0 {
						name = "Grep"
					} else {
						name = pool[rng.Intn(len(pool))]
						g.mark("mcp", mcpServer(name), week, p)
					}
				}
				tc := backfill.Tool{At: t, Name: name, ID: fmt.Sprintf("toolu_%s_%d", id[:8], tool), Done: true,
					Succeeded: rng.Float64() >= d.FailRate, DurationMS: int64(200 + rng.Intn(4000))}
				if rng.Float64() < d.AskRate {
					wait := between(rng, d.AskWait)
					t = t.Add(time.Duration(wait) * time.Second)
					tc.At, tc.Prompted = t, true
					if rng.Float64() < 0.08 {
						// The person said no. PermissionDenied is the auto-mode classifier's
						// refusal, not this, so no hook: the decision record carries it.
						tc.DenialKind, tc.Done = "user-rejected", false
					}
				}
				s.Tools = append(s.Tools, tc)
				// Flash counts every tool call it saw, and one that never ran (denied) as failed.
				pw.Calls++
				if !tc.Done || !tc.Succeeded {
					pw.Failed++
				}
				t = t.Add(time.Duration(tc.DurationMS)*time.Millisecond + time.Second)
			}
		}
		if pi == flakyAt {
			// The same test command, failing until it passes: Flaky failures, then one pass.
			for k := 0; k <= d.Flaky; k++ {
				tool++
				ok := k == d.Flaky
				s.Tools = append(s.Tools, backfill.Tool{At: t, Name: "Bash", ID: fmt.Sprintf("toolu_%s_%d", id[:8], tool),
					Done: true, Succeeded: ok, DurationMS: int64(20000 + rng.Intn(40000))})
				pw.Calls++
				if !ok {
					pw.Failed++
				}
				t = t.Add(time.Duration(30+rng.Intn(40)) * time.Second)
			}
			g.mark("flaky", "test", week, p)
		}
		for _, sa := range subAt[pi] {
			s.Subagents = append(s.Subagents, backfill.Named{At: t, Name: sa})
			s.Requests = append(s.Requests, g.request(t.Add(time.Second), d.SubagentModel, float64(st.Context)*0.5, st.Output, cacheShare, rng))
			s.Requests[len(s.Requests)-1].Subagent = sa
			g.mark("subagent", sa, week, p)
		}
		if rng.Float64() < st.Subagents {
			sa := builtinSubagents[rng.Intn(len(builtinSubagents))]
			s.Subagents = append(s.Subagents, backfill.Named{At: t, Name: sa})
			r := g.request(t.Add(time.Second), d.SubagentModel, float64(st.Context)*0.5, st.Output, cacheShare, rng)
			r.Subagent = sa
			s.Requests = append(s.Requests, r)
		}
		if pi < prompts-1 {
			t = t.Add(time.Duration(around(rng, float64(st.Think))))
		}
	}
	// Now and then the agent gets stuck: one tool fails three or four times in a row. The draw
	// has a random source of its own, so nothing else in the session shifts.
	if srng := rand.New(rand.NewSource(stuckSeed + int64(g.sid))); !st.Scripted && srng.Float64() < d.StuckRate {
		name := stuckTools[srng.Intn(len(stuckTools))]
		for k, n := 0, 3+srng.Intn(2); k < n; k++ {
			tool++
			s.Tools = append(s.Tools, backfill.Tool{At: t, Name: name, ID: fmt.Sprintf("toolu_%s_%d", id[:8], tool),
				Done: true, Succeeded: false, DurationMS: int64(800 + srng.Intn(4000))})
			pw.Calls++
			pw.Failed++
			t = t.Add(time.Duration(10+srng.Intn(30)) * time.Second)
		}
	}
	if rng.Float64() < 0.03 {
		s.APIErrors = append(s.APIErrors, backfill.Named{At: t, Name: pick(rng, apiErrors)})
	}
	if !st.Scripted && rng.Float64() < 0.35 {
		for c, n := 0, 1+rng.Intn(2); c < n; c++ {
			at := t.Add(time.Duration(c) * time.Minute)
			s.Commits = append(s.Commits, at)
			s.CommitRecs = append(s.CommitRecs, backfill.CommitRec{At: at, SHA: fmt.Sprintf("%016x%016x%08x", rng.Uint64(), rng.Uint64(), rng.Uint32()),
				Repo: p.Repo, ID: fmt.Sprintf("%s-c%d", id, c)})
		}
		if rng.Float64() < 0.2 {
			s.PRs = append(s.PRs, t)
			pr := g.pullRequest(p.Repo, t)
			prs = append(prs, pr)
			s.PRRecs = append(s.PRRecs, backfill.PRRec{At: t, Repo: p.Repo, Number: pr.Number})
		}
	}
	s.End = t.Add(30 * time.Second)
	g.ds.Sessions = append(g.ds.Sessions, Session{Person: p, S: s, Hooks: hooks, PRs: prs})
}

// pullRequest numbers a pull request in its repository and decides, from a random source of its
// own, what a git provider would later report for it: merged some hours on (and now and then
// reverted), closed unmerged, or still open.
func (g *gen) pullRequest(repo string, opened time.Time) PR {
	if g.prNum == nil {
		g.prNum = map[string]int64{}
	}
	if g.prNum[repo] == 0 {
		g.prNum[repo] = 100
	}
	g.prNum[repo]++
	pr := PR{Number: g.prNum[repo], Repo: repo, Opened: opened}
	mrng := rand.New(rand.NewSource(mergeSeed + int64(g.sid)))
	end := g.ds.Start.AddDate(0, 0, 7*g.ds.Weeks)
	switch r := mrng.Float64(); {
	case r < MergeShare:
		hours := math.Min(math.Max(MergeHours*math.Exp(0.9*mrng.NormFloat64()), 0.5), 120)
		at := opened.Add(time.Duration(hours * float64(time.Hour)))
		if at.Before(end) {
			pr.Merged, pr.Closed = at, at
			pr.Reverted = mrng.Float64() < RevertShare
		}
	case r < MergeShare+ClosedShare:
		at := opened.Add(time.Duration(1+mrng.Intn(72)) * time.Hour)
		if at.Before(end) {
			pr.Closed = at
		}
	}
	return pr
}

// request is one model call with a context of ctx tokens: share of it is read from the prompt
// cache, 3% is sent fresh, and the rest is written to the cache again. Input, cache read and cache
// write add up to the context.
func (g *gen) request(at time.Time, model string, ctx float64, out int64, share float64, rng *rand.Rand) backfill.Request {
	r := backfill.Request{At: at, Model: model, Output: int64(around(rng, float64(out)))}
	r.Input = int64(ctx * 0.03)
	r.CacheRead = int64(ctx * share)
	r.CacheWrite = int64(ctx) - r.Input - r.CacheRead
	return r
}

func (g *gen) mark(kind, name string, week int, p *Person) {
	k := useKey{kind, name, week}
	if g.use[k] == nil {
		g.use[k] = map[int]bool{}
	}
	g.use[k][p.N] = true
}

func mcpServer(tool string) string {
	// mcp__<server>__<tool>
	const pre = "mcp__"
	rest := tool[len(pre):]
	for i := 0; i+1 < len(rest); i++ {
		if rest[i] == '_' && rest[i+1] == '_' {
			return rest[:i]
		}
	}
	return rest
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// version is the Claude Code version p runs on date. A fixed-window scenario uses real releases:
// the person last updated on the most recent day of their cadence, and runs the newest release
// published by then. Other scenarios pick an invented version by week.
func (g *gen) version(p *Person, week int, date time.Time) string {
	if g.ds.Scenario.End.IsZero() || p.UpdateEvery < 1 {
		return appVersions[clamp(week/2-p.AppLag, 0, len(appVersions)-1)]
	}
	days := int(date.UTC().Unix() / 86400)
	since := (days + p.UpdatePhase) % p.UpdateEvery
	return ReleaseOn(date.UTC().AddDate(0, 0, -since)).Version
}

// cacheDrift is what moves a cache share beyond one session's luck: a person's habit (long
// sessions read less from the cache; up to 7 points either way) and the week (up to 5 points),
// each from a source of its own. Without them the fleet's share averages out to one flat line.
func cacheDrift(person, week int) float64 {
	habit := rand.New(rand.NewSource(cacheSeed+1_000_000+int64(person))).Float64()*2 - 1
	weekly := rand.New(rand.NewSource(cacheSeed+2_000_000+int64(week))).Float64()*2 - 1
	return habit*0.07 + weekly*0.05
}
