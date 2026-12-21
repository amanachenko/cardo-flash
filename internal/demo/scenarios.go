package demo

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Scenario is one invented organization and the stories planted in it.
type Scenario struct {
	Name  string
	Title string
	About string
	Teams []TeamSpec
	Weeks int
	// Floor is the demo database's min_group_size. Scenarios keep the live default of five: the
	// floor is part of every story.
	Floor int
	// OrgPattern is the org_artifacts pattern set before the first session.
	OrgPattern string
	// MaxSessionsPerDay caps a person's sessions on one day (0: the style's own range), so a large
	// organization still loads in a couple of minutes.
	MaxSessionsPerDay int
	// Layout is the Overview this scenario opens on: the widgets its stories show on, first. It is
	// stored in the demo database's own settings, so live data keeps its layout. Empty: the
	// default Overview.
	Layout []Widget
	// End fixes the window: the history ends with the week before End's Monday, whatever
	// the date of the seed, and versions are real Claude Code releases (Releases). Zero: the
	// window ends at the last full week before now and versions are invented.
	End time.Time
	// UpdateEvery is each area's update cadence in days on a fixed-window scenario: its people
	// install the newest release every that many days (2: within two days; 14: every two weeks).
	// An area not listed updates weekly.
	UpdateEvery map[string]int
	// UpdateOn pins an area's update days: everyone in it updates on this date and every
	// UpdateEvery days before and after it (a team that upgrades together). Unlisted areas:
	// each person on their own day.
	UpdateOn map[string]time.Time
	// Slow marks a scenario that takes minutes to seed (the large organization): the story
	// checks that seed every scenario skip it under -short and in the default test run.
	Slow bool
	// Me is the person (Person.N) whose private page the demo shows at /demo/me: what one
	// engineer sees on their own link. 0: the demo shows none.
	Me    int
	Plant func(g *gen)
}

// Widget is one placed Overview widget: a registry ID (internal/app/ui/widgets.go) and a size
// (S, M, L). The seed validates it against the registry.
type Widget struct {
	ID, Size string
}

// TeamSpec is one team: its name, its size and the repositories its commits land in.
type TeamSpec struct {
	Name  string
	Size  int
	Repos []string
	Area  string // the group above the team; "" when the scenario has no areas
}

// demoScenarios are the datasets the demo picker lists; fixtures
// are the older scenarios the tests keep seeding.
var (
	demoScenarios = []*Scenario{acme}
	fixtures      = []*Scenario{rollout, spend, workflow, large}
	scenarios     = append(append([]*Scenario{}, demoScenarios...), fixtures...)
)

// Scenarios lists every scenario, the demo first, then the test fixtures.
func Scenarios() []*Scenario { return scenarios }

// DemoScenarios lists the scenarios the demo picker offers.
func DemoScenarios() []*Scenario { return demoScenarios }

// IsDemo reports whether name is a scenario the demo picker lists (not a test fixture).
func IsDemo(name string) bool {
	for _, s := range demoScenarios {
		if s.Name == name {
			return true
		}
	}
	return false
}

// Names lists the scenario names.
func Names() []string {
	out := make([]string, len(scenarios))
	for i, s := range scenarios {
		out[i] = s.Name
	}
	return out
}

// Lookup returns the named scenario, or nil.
func Lookup(name string) *Scenario {
	for _, s := range scenarios {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// steady returns people who work from the first week to the last, outside the occasional style
// and any scripted run: the people a story can rely on to show up (one week off allowed).
func steady(ps []*Person, weeks int) []*Person {
	var out []*Person
	for _, p := range ps {
		if p.From == 0 && p.To == weeks-1 && p.Style.Name != "occasional" && !p.Style.Scripted {
			out = append(out, p)
		}
	}
	return out
}

// take returns n people from ps (all of them when ps is shorter), drawn without replacement, and
// the rest.
func (g *gen) take(ps []*Person, n int) (chosen, rest []*Person) {
	if n > len(ps) {
		n = len(ps)
	}
	idx := g.rng.Perm(len(ps))
	for i, j := range idx {
		if i < n {
			chosen = append(chosen, ps[j])
		} else {
			rest = append(rest, ps[j])
		}
	}
	sort.Slice(chosen, func(i, j int) bool { return chosen[i].N < chosen[j].N })
	return chosen, rest
}

func set(ps []*Person) map[int]bool {
	m := map[int]bool{}
	for _, p := range ps {
		m[p.N] = true
	}
	return m
}

func ns(ps []*Person) []int {
	out := make([]int, len(ps))
	for i, p := range ps {
		out[i] = p.N
	}
	return out
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// ---------------------------------------------------------------------------------------------
// rollout: the six stories of docs/DEMO-DATA.md. 18 engineers in teams of 8, 6 and 4, ten weeks.
// Weeks below are 0-based; the docs count from 1.

var rollout = &Scenario{
	Name:  "rollout",
	Title: "Rollout and adoption",
	About: "18 engineers, three teams, ten weeks: a review plugin rolled out to everyone, a docs plugin nobody uses, a slash command that spreads on its own, a skill with a before and after, and shared instructions some machines never updated.",
	Teams: []TeamSpec{
		{"payments", 8, []string{"example/payments-api", "example/ledger"}, ""},
		{"platform", 6, []string{"example/platform", "example/deploy-tools"}, ""},
		{"mobile", 4, []string{"example/mobile-app"}, ""},
	},
	Weeks: 10, Floor: 5,
	OrgPattern: `^acme-`,
	Layout:     []Widget{{"stories", "L"}, {"rollout-progress", "M"}, {"installed-unused", "M"}, {"skill-spread", "M"}, {"adoption-funnel", "M"}, {"artifact-before-after", "L"}, {"top-skills", "M"}, {"m.active", "S"}, {"m.failed", "S"}, {"changed", "L"}},
	Plant:      plantRollout,
}

func plantRollout(g *gen) {
	all := g.People()
	reliable := steady(all, 10)

	// Everyone works under the org's shared instructions; v2 replaces v1 in week 6, and three
	// machines keep loading v1 to the end.
	stale, _ := g.take(reliable, 3)
	staleSet := set(stale)
	g.Shape(func(p *Person, d *Draft) {
		if d.Week < 5 || staleSet[p.N] {
			d.Instructions = append(d.Instructions, "acme-standards-v1.md")
		} else {
			d.Instructions = append(d.Instructions, "acme-standards-v2.md")
		}
		d.SkillsAvailable = append(d.SkillsAvailable, "test-writer", "perf-probe", "notes-to-self")
	})

	// 1. Week 4: the org rolls out acme-review to everyone. By week 6, 14 of 18 load it.
	adopters, holdouts := g.take(reliable, min(14, len(reliable)))
	if len(adopters) < 14 { // a small draw: fill up from the rest of the organization
		extra, _ := g.take(otherThan(all, adopters), 14-len(adopters))
		adopters = append(adopters, extra...)
	}
	_ = holdouts
	adoptWeek := map[int]int{}
	for i, p := range adopters {
		adoptWeek[p.N] = 3 + i%3 // weeks 4, 5 and 6
	}
	g.Shape(func(p *Person, d *Draft) {
		if d.Week >= 3 {
			d.PluginsEnabled = append(d.PluginsEnabled, "acme-review")
		}
		if w, ok := adoptWeek[p.N]; ok && d.Week >= w && (d.Week == w || p.rng.Float64() < 0.6) {
			d.Plugins = append(d.Plugins, "acme-review")
		}
	})
	g.Rollout(Rollout{Artifact: "acme-review", Kind: "plugin", Week: 3, Mode: "org", Note: "Rolled out to everyone"})
	g.Story(StoryKey{ID: "review-rollout", Week: 4, Title: "A review plugin rolled out to everyone",
		Screen:  "/artifacts and /artifacts/rollouts",
		Expect:  "acme-review in the rollout list with its date, and 14 of 18 people beside it by week 6",
		Decides: "The operator: chase the four, or find out what stops them",
		Shows:   []ScreenFact{{ScreenFeed, 10, "acme-review rollout stalled at 14 of 18", false, ""}},
		Tracks:  []string{"plugin/acme-review", "plugin-installed/acme-review"},
		figures: func(k *keyer) map[string]float64 {
			return map[string]float64{"people_by_week6": float64(k.PeopleIn("plugin", "acme-review", 3, 5)),
				"installed_week6": float64(k.People("plugin-installed", "acme-review", 5)), "organization": float64(len(all))}
		}})

	// 2. Week 1: acme-docs installed for all 18. Two people use it in the last month, and its
	// hooks add about 40 minutes of waiting a week across everyone.
	docsUsers, _ := g.take(reliable, 2)
	docsSet := set(docsUsers)
	g.Shape(func(p *Person, d *Draft) {
		d.PluginsEnabled = append(d.PluginsEnabled, "acme-docs")
		d.HookRuns = append(d.HookRuns, HookSpec{Source: "acme-docs", Event: "UserPromptSubmit", MS: 2200})
		if docsSet[p.N] && d.Week >= 6 && p.rng.Float64() < 0.3 {
			d.Plugins = append(d.Plugins, "acme-docs")
		}
	})
	g.Rollout(Rollout{Artifact: "acme-docs", Kind: "plugin", Week: 0, Mode: "org", Note: "Installed for everyone"})
	g.Story(StoryKey{ID: "docs-unused", Week: 1, Title: "A docs plugin installed for everyone, used by two",
		Screen:  "/artifacts (plugin acme-docs) and /workflow (hook time)",
		Expect:  "Installed by 18, used by 2 in the last month, with its hook time beside it",
		Decides: "The operator: retire it, or fix its hooks",
		Shows:   []ScreenFact{{ScreenFeed, 10, "acme-docs is installed for 18, used by 2", false, ""}, {ScreenWorkflowHooks, 10, "acme-docs", false, ""}},
		Tracks:  []string{"plugin/acme-docs"},
		figures: func(k *keyer) map[string]float64 {
			mins := 0.0
			for w := 0; w < 10; w++ {
				mins += k.HookMinutes("acme-docs", w)
			}
			return map[string]float64{"users_last_month": float64(k.PeopleIn("plugin", "acme-docs", 6, 9)),
				"hook_minutes_per_week": round1(mins / 10)}
		}})

	// 3. Weeks 3 to 7: one engineer writes /standup. It spreads from one person to four, crosses
	// five in week 6, and its author registers it in week 7. In week 9 it dips to four.
	spread := []int{0, 0, 1, 2, 4, 5, 6, 6, 4, 5} // people per week
	pool, _ := g.take(otherThan(reliable, docsUsers), min(7, len(reliable)))
	standup := map[int][]int{} // week -> person numbers
	for w, n := range spread {
		standup[w] = ns(pool[:min(n, len(pool))])
	}
	standup[8] = ns(append([]*Person{pool[0]}, pool[2:5]...)) // a different four in week 9
	g.Shape(func(p *Person, d *Draft) {
		for _, n := range standup[d.Week] {
			if n == p.N && p.rng.Float64() < 0.7 {
				d.Commands = append(d.Commands, "standup")
			}
		}
	})
	g.Set(6, "org_artifacts", `^(acme-|standup$)`)
	g.Rollout(Rollout{Artifact: "standup", Kind: "command", Week: 6, Mode: "chosen", Note: "Registered by its author"})
	g.Story(StoryKey{ID: "standup-spread", Week: 3, Title: "/standup spreads on its own and gets registered",
		Screen:  "/artifacts (commands), week by week",
		Expect:  "Folded into other until week 6, then named. Once registered in week 7 it stays named, in week 9 too",
		Decides: "The champion and the adoption owner: make it official",
		Shows:   []ScreenFact{{ScreenFeed, 6, "standup reached 5 people", false, ""}},
		Tracks:  []string{"command/standup"}})

	// 4. All weeks: a personal skill three people use, and the four-person team: never named.
	personal, _ := g.take(reliable, 3)
	personalSet := set(personal)
	g.Shape(func(p *Person, d *Draft) {
		if personalSet[p.N] && p.rng.Float64() < 0.5 {
			d.Skills = append(d.Skills, "notes-to-self")
		}
	})
	g.Story(StoryKey{ID: "floor-holds", Week: 1, Title: "A personal skill and the four-person team stay unnamed",
		Screen:  "every screen",
		Expect:  "notes-to-self folded into other every week; the mobile team never named",
		Decides: "Engineers: trust that the minimum holds",
		Shows:   []ScreenFact{{ScreenFeed, 0, "notes-to-self", true, ""}, {ScreenSpendTeams, 0, "mobile", true, ""}},
		Tracks:  []string{"skill/notes-to-self"}})

	// 5. Week 5: eight people take up test-writer; their failed calls fall from 9 to 6 per 100.
	// Three others take up perf-probe: too few to compare.
	eight, rest := g.take(otherThan(reliable, personal), min(8, len(reliable)))
	three, _ := g.take(rest, 3)
	eightSet, threeSet := set(eight), set(three)
	g.Shape(func(p *Person, d *Draft) {
		switch {
		case eightSet[p.N]:
			// With denied calls counted as failed (about one in a hundred), 9 and 6 per 100.
			d.FailRate = 0.078
			if d.Week >= 4 {
				if d.Week > 4 {
					d.FailRate = 0.048
				}
				if d.Week == 4 || p.rng.Float64() < 0.5 {
					d.Skills = append(d.Skills, "test-writer")
				}
			}
		case threeSet[p.N] && d.Week >= 4:
			if d.Week == 4 || p.rng.Float64() < 0.5 {
				d.Skills = append(d.Skills, "perf-probe")
			}
		}
	})
	g.Story(StoryKey{ID: "skill-before-after", Week: 5, Title: "A skill with a before and after, and one with too few people",
		Screen:  "/artifacts/skill/test-writer and /artifacts/skill/perf-probe",
		Expect:  "Failed calls per 100 fall for the eight, with the number of calls beside the rate; for perf-probe no chart and a line saying too few people to compare",
		Decides: "The adoption owner: keep it or drop it, knowing it shows a direction, not proof",
		Tracks:  []string{"skill/test-writer", "skill/perf-probe"},
		figures: func(k *keyer) map[string]float64 {
			b, bc := k.FailPer100(ns(eight), 0, 3)
			a, ac := k.FailPer100(ns(eight), 5, 8)
			return map[string]float64{"people": float64(len(eight)), "failed_per100_before": round1(b),
				"failed_per100_after": round1(a), "calls_before": float64(bc), "calls_after": float64(ac),
				"perf_probe_people": float64(len(three))}
		}})

	g.Story(StoryKey{ID: "stale-instructions", Week: 6, Title: "Shared instructions updated; three machines keep the old ones",
		Screen:  "/artifacts (instructions)",
		Expect:  "acme-standards-v2.md from week 6, and acme-standards-v1.md still loaded by three people in week 10",
		Decides: "The operator: ask them to update",
		Shows:   []ScreenFact{{ScreenFeed, 10, "acme-standards-v1.md is still loaded by 3", false, ""}},
		Tracks:  []string{"instructions/acme-standards-v1.md", "instructions/acme-standards-v2.md"}})
}

func otherThan(ps, not []*Person) []*Person {
	skip := set(not)
	var out []*Person
	for _, p := range ps {
		if !skip[p.N] {
			out = append(out, p)
		}
	}
	return out
}

// ---------------------------------------------------------------------------------------------
// spend: where the money goes. 25 engineers in five teams, ten weeks.

var spend = &Scenario{
	Name:  "spend",
	Title: "Spend and models",
	About: "25 engineers, five teams, ten weeks: one team makes the most expensive model its default, a broken prompt cache doubles another team's bill for two weeks, a custom reviewer subagent runs on a large model, and an org plugin carries its own spend.",
	Teams: []TeamSpec{
		{"checkout", 6, []string{"example/checkout", "example/cart"}, ""},
		{"search", 6, []string{"example/search", "example/indexer"}, ""},
		{"data", 6, []string{"example/pipelines"}, ""},
		{"infra", 4, []string{"example/infra"}, ""},
		// Two small teams: alone, the four would be the fleet minus the three teams shown, and a
		// fourth team would have to go with them (rollup.Shown). Together they make seven.
		{"tooling", 3, []string{"example/tooling"}, ""},
	},
	Weeks: 10, Floor: 5,
	OrgPattern: `^acme-`,
	Layout:     []Widget{{"stories", "L"}, {"spend-by-model", "L"}, {"m.spend", "M"}, {"cache-hit", "M"}, {"context-cost", "M"}, {"subagent-spend", "M"}, {"m.cpc", "S"}, {"m.active", "S"}, {"measure-multiples", "L"}},
	Plant:      plantSpend,
}

func plantSpend(g *gen) {
	// 1. Week 4: search makes the top model its default. Its spend for the same work rises.
	g.Shape(func(p *Person, d *Draft) {
		if p.Team == "search" && d.Week >= 3 {
			d.Model = ModelTop
		}
	})
	g.Story(StoryKey{ID: "top-model-default", Week: 4, Title: "A team makes the most expensive model its default",
		Screen:  "/spend (by model, by team) and the Spend measure",
		Expect:  "search's spend rises about three times from week 4, with " + ModelTop + " behind it in the same week",
		Decides: "The operator and the team lead: keep the default, or set it per task",
		Shows:   []ScreenFact{{ScreenSpendTeams, 4, "search 6 people · mostly " + ModelTop, false, ""}, {ScreenSpendTeams, 3, "search 6 people · mostly " + ModelTop, true, ""}}})

	// 2. Weeks 6 and 7: data's prompt cache stops working (every call writes its context again).
	g.Shape(func(p *Person, d *Draft) {
		if p.Team == "data" && (d.Week == 5 || d.Week == 6) {
			d.CacheBroken = true
		}
	})
	g.Story(StoryKey{ID: "cache-broken", Week: 6, Title: "A broken prompt cache for two weeks",
		Screen:  "/spend (context cost, cache reads) and the cache measure",
		Expect:  "data's cache reads fall to under a third in weeks 6 and 7 while its cache writes and spend jump, then recover in week 8",
		Decides: "The operator: find what broke the cache",
		Shows:   []ScreenFact{{ScreenSpendTeams, 6, "| Cache read 2", false, ""}, {ScreenSpendTeams, 8, "| Cache read 2", true, ""}}})

	// 3. Week 5: checkout's subagent-heavy people start a custom reviewer subagent on Opus.
	g.Shape(func(p *Person, d *Draft) {
		if p.Team == "checkout" && d.Week >= 4 && p.rng.Float64() < 0.5 {
			d.Subagents = append(d.Subagents, "acme-reviewer")
			d.SubagentModel = ModelOpus
		}
	})
	g.Story(StoryKey{ID: "subagent-spend", Week: 5, Title: "A custom reviewer subagent on a large model",
		Screen:  "/spend (sub-agent spend) and /artifacts/subagent/acme-reviewer",
		Expect:  "Sub-agent spend steps up from week 5, most of it under acme-reviewer",
		Decides: "The adoption owner: move it to a smaller model, or keep it",
		Tracks:  []string{"subagent/acme-reviewer"}})

	// 4. All weeks: an org architecture plugin whose calls carry their own spend.
	g.Shape(func(p *Person, d *Draft) {
		d.PluginsEnabled = append(d.PluginsEnabled, "acme-architect")
		if p.rng.Float64() < 0.25 {
			d.Plugins = append(d.Plugins, "acme-architect")
		}
	})
	g.Rollout(Rollout{Artifact: "acme-architect", Kind: "plugin", Week: 0, Mode: "org", Note: "Architecture guidance"})
	g.Story(StoryKey{ID: "plugin-spend", Week: 1, Title: "An org plugin with its own spend",
		Screen:  "/artifacts/plugin/acme-architect (spend beside reach)",
		Expect:  "acme-architect named with its people, sessions and the spend of the calls it ran",
		Decides: "The operator: is it worth what it costs",
		Tracks:  []string{"plugin/acme-architect"}})

	g.Story(StoryKey{ID: "small-team", Week: 1, Title: "The two small teams stay unnamed",
		Screen: "/spend (by team)", Expect: "infra (four people) and tooling (three) never appear as a team row",
		Decides: "Engineers: trust that the minimum holds",
		Shows:   []ScreenFact{{ScreenSpendTeams, 0, "infra", true, ""}, {ScreenSpendTeams, 0, "tooling", true, ""}}})
}

// ---------------------------------------------------------------------------------------------
// workflow: friction in the way people work. 20 engineers in three teams, eight weeks.

var workflow = &Scenario{
	Name:  "workflow",
	Title: "Workflow friction",
	About: "20 engineers, three teams, eight weeks: a flaky test command retried until it passes, one person running a command from a script dozens of times a day, a team stuck on permission prompts, and a slow plugin hook.",
	Teams: []TeamSpec{
		{"web", 7, []string{"example/web", "example/design-system"}, ""},
		{"api", 7, []string{"example/api"}, ""},
		{"qa", 6, []string{"example/e2e"}, ""},
	},
	Weeks: 8, Floor: 5,
	OrgPattern: `^acme-`,
	Layout:     []Widget{{"stories", "L"}, {"tool-failures", "M"}, {"denials-trend", "M"}, {"hook-time", "M"}, {"activity-heatmap", "M"}, {"m.failed", "S"}, {"m.loops", "S"}, {"m.sessions", "S"}, {"changed", "L"}},
	Plant:      plantWorkflow,
}

func plantWorkflow(g *gen) {
	// 1. Weeks 3 to 6: api's test command fails now and then; sessions run it 3 to 7 times in a row.
	g.Shape(func(p *Person, d *Draft) {
		if p.Team == "api" && d.Week >= 2 && d.Week <= 5 && p.rng.Float64() < 0.35 {
			d.Flaky = 3 + p.rng.Intn(5)
		}
	})
	g.Story(StoryKey{ID: "flaky-test", Week: 3, Title: "A flaky test command retried until it passes",
		Screen:  "/workflow (repeated failures, by tool and repository)",
		Expect:  "Failed Bash calls rise in weeks 3 to 6, in runs of 3 to 7, and fall back in week 7",
		Decides: "The team: fix the test", Tracks: []string{"flaky/test"},
		Shows: []ScreenFact{{ScreenWorkflowSteps, 4, "Bash in example/api", false, ""}, {ScreenWorkflowSteps, 8, "Bash in example/api", true, ""}}})

	// 2. All weeks: one person runs /acme-lint-fix from a script dozens of times a day. Reach counts
	// people, so the command's reach does not jump.
	web := g.Team("web")
	scripter := web[len(web)-1]
	scripter.Style = Scripted
	scripter.Surface = "automation"
	others, _ := g.take(otherThan(steady(g.People(), 8), []*Person{scripter}), 6)
	lintSet := set(others)
	g.Shape(func(p *Person, d *Draft) {
		if p == scripter || (lintSet[p.N] && p.rng.Float64() < 0.3) {
			d.Commands = append(d.Commands, "acme-lint-fix")
		}
	})
	g.Story(StoryKey{ID: "scripted-command", Week: 1, Title: "A command run from a script dozens of times a day",
		Screen:  "/artifacts/command/acme-lint-fix and /workflow (automation surface)",
		Expect:  "acme-lint-fix used hundreds of times a week by about seven people: reach stays flat while uses are high",
		Decides: "The operator: nothing to chase; reach counts people, not runs",
		Tracks:  []string{"command/acme-lint-fix"}})

	// 3. Weeks 1 to 4: qa answers a permission prompt on every other call; in week 5 it adds allow
	// rules. The screen counts the prompts people answered; how long they waited is not measured.
	g.Shape(func(p *Person, d *Draft) {
		if p.Team == "qa" {
			if d.Week < 4 {
				d.AskRate, d.AskWait = 0.55, [2]int{15, 120}
			} else {
				d.AskRate, d.AskWait = 0.08, [2]int{2, 15}
			}
		}
	})
	g.Story(StoryKey{ID: "permission-prompts", Week: 1, Title: "A team stuck on permission prompts",
		Screen:  "/workflow (permission friction: prompts people answered, calls stopped by tool)",
		Expect:  "Permission prompts people answered fall from about 1,500 a week to about 850 from week 5, when qa adds allow rules",
		Decides: "The team lead: which allow rules to add",
		Shows: []ScreenFact{{ScreenWorkflowFriction, 3, "<b>1,544</b> permission prompts a person answered", false, ""},
			{ScreenWorkflowFriction, 6, "<b>859</b> permission prompts a person answered", false, ""}}})

	// 4. Weeks 3 to 5: an org plugin's PreToolUse hook is slow; week 6 fixes it.
	g.Shape(func(p *Person, d *Draft) {
		d.PluginsEnabled = append(d.PluginsEnabled, "acme-guard")
		ms := int64(250)
		if d.Week >= 2 && d.Week <= 4 {
			ms = 6000
		}
		d.HookRuns = append(d.HookRuns, HookSpec{Source: "acme-guard", Event: "PreToolUse", MS: ms})
	})
	g.Rollout(Rollout{Artifact: "acme-guard", Kind: "plugin", Week: 0, Mode: "org", Note: "Policy checks"})
	g.Story(StoryKey{ID: "slow-hook", Week: 3, Title: "A slow plugin hook for three weeks",
		Screen:  "/workflow (hook time by plugin)",
		Expect:  "acme-guard's hook time jumps in weeks 3 to 5 and drops back in week 6",
		Decides: "The plugin's owner: fix the hook",
		Shows:   []ScreenFact{{ScreenWorkflowHooks, 4, "acme-guard", false, ""}},
		figures: func(k *keyer) map[string]float64 {
			return map[string]float64{"minutes_week2": round1(k.HookMinutes("acme-guard", 1)),
				"minutes_week4": round1(k.HookMinutes("acme-guard", 3)), "minutes_week7": round1(k.HookMinutes("acme-guard", 6))}
		}})
}

// ---------------------------------------------------------------------------------------------
// large: a big organization, where the floor does most of the work. ~450 engineers, eight weeks.

var large = &Scenario{
	Name:  "large",
	Title: "Large organization",
	About: "About 450 engineers in 40 teams over eight weeks: dozens of home-grown skills, most used by a handful of people and folded into other; a few org rollouts at scale; small teams never named.",
	Weeks: 8, Floor: 5,
	OrgPattern:        `^acme-`,
	MaxSessionsPerDay: 2,
	Layout:            []Widget{{"stories", "L"}, {"top-skills", "M"}, {"adoption-funnel", "M"}, {"skill-spread", "M"}, {"rollout-progress", "M"}, {"m.active", "S"}, {"m.spend", "S"}, {"top-artifacts", "L"}},
	Slow:              true,
	Plant:             plantLarge,
}

func init() {
	sizes := []int{24, 22, 20, 18, 18, 16, 16, 15, 15, 14, 14, 14, 13, 13, 12, 12, 12, 12, 11, 11,
		11, 10, 10, 10, 10, 9, 9, 9, 8, 8, 8, 7, 7, 6, 6, 5, 4, 4, 3, 3}
	areas := []string{"core", "billing", "identity", "growth", "search", "mobile", "web", "data", "ml", "infra"}
	for i, n := range sizes {
		name := fmt.Sprintf("%s-%d", areas[i%len(areas)], i/len(areas)+1)
		large.Teams = append(large.Teams, TeamSpec{Name: name, Size: n, Repos: []string{"example/" + name}})
	}
}

func plantLarge(g *gen) {
	people := g.People()
	// Sixty home-grown skills: a long tail where most have one to four users.
	type skill struct {
		name  string
		users map[int]bool
	}
	var skills []skill
	for i := 0; i < 60; i++ {
		n := 1 + int(math.Floor(math.Pow(g.rng.Float64(), 3)*30)) // mostly small, a few large
		chosen, _ := g.take(people, n)
		skills = append(skills, skill{fmt.Sprintf("skill-%02d", i+1), set(chosen)})
	}
	g.Shape(func(p *Person, d *Draft) {
		for _, s := range skills {
			if s.users[p.N] {
				d.SkillsAvailable = append(d.SkillsAvailable, s.name)
				if p.rng.Float64() < 0.25 {
					d.Skills = append(d.Skills, s.name)
				}
			}
		}
	})
	named := 0
	for _, s := range skills {
		if len(s.users) >= 5 {
			named++
		}
	}
	g.Story(StoryKey{ID: "long-tail", Week: 1, Title: "A long tail of home-grown skills",
		Screen:  "/artifacts (skills)",
		Expect:  fmt.Sprintf("about %d of 60 home-grown skills named in a busy week; the rest folded into other, whose people figure is the largest folded group", named),
		Decides: "The adoption owner: which skills to promote"})

	// Two org rollouts at scale: acme-review in week 2 (most adopt), acme-onboarding in week 5.
	g.Shape(func(p *Person, d *Draft) {
		if d.Week >= 1 {
			d.PluginsEnabled = append(d.PluginsEnabled, "acme-review")
			if p.N%10 < 7 && d.Week >= 1+p.N%3 && p.rng.Float64() < 0.4 {
				d.Plugins = append(d.Plugins, "acme-review")
			}
		}
		if d.Week >= 4 {
			d.SkillsAvailable = append(d.SkillsAvailable, "acme-onboarding")
			if p.N%5 == 0 && p.rng.Float64() < 0.4 {
				d.Skills = append(d.Skills, "acme-onboarding")
			}
		}
	})
	g.Rollout(Rollout{Artifact: "acme-review", Kind: "plugin", Week: 1, Mode: "org", Note: "Rolled out to everyone"})
	g.Rollout(Rollout{Artifact: "acme-onboarding", Kind: "skill", Week: 4, Mode: "org", Note: "For new joiners first"})
	g.Story(StoryKey{ID: "rollouts-at-scale", Week: 2, Title: "Two org rollouts at scale",
		Screen:  "/artifacts and /artifacts/rollouts",
		Expect:  "acme-review reaching about 70% of people within three weeks; acme-onboarding at about 20% from week 5",
		Decides: "The operator: who still has not picked them up",
		Tracks:  []string{"plugin/acme-review", "skill/acme-onboarding"}})

	small := 0
	for _, t := range g.ds.Scenario.Teams {
		if t.Size < 5 {
			small++
		}
	}
	g.Story(StoryKey{ID: "small-teams", Week: 1, Title: "Small teams never named",
		Screen:  "/delivery, /spend and every team breakdown",
		Expect:  fmt.Sprintf("%d teams under five people never appear as a row", small),
		Decides: "Engineers: trust that the minimum holds"})
}
