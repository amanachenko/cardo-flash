package demo

import (
	"math/rand"
	"time"
)

// ---------------------------------------------------------------------------------------------
// acme: the Acme demo. 60 engineers in four areas and thirteen teams,
// Monday 2 February to Sunday 26 April 2026, on real Claude Code releases. Every story the
// demo tells is planted here; weeks below are 0-based (week 0 starts 2 February).

var acme = &Scenario{
	Name:  "acme",
	Title: "Acme: one quarter",
	About: "60 engineers in four areas, twelve weeks on real Claude Code releases: a review skill that stalled, a deploy check that spread on its own, a standards rule only two areas have, a connector installed for everyone and used by three, a caching bug that followed a release, a repository map that made prompts cheaper, a team event that sped things up, and three changes recorded by hand.",
	Teams: []TeamSpec{
		{"pay-checkout", 6, []string{"example/payments-api"}, "Payments"},
		{"pay-ledger", 5, []string{"example/ledger"}, "Payments"},
		{"pay-fraud", 4, []string{"example/payments-api"}, "Payments"},
		{"pay-billing", 3, []string{"example/ledger"}, "Payments"},
		{"plat-infra", 6, []string{"example/platform-infra"}, "Platform"},
		{"plat-deploy", 6, []string{"example/deploy-tools"}, "Platform"},
		{"plat-observability", 3, []string{"example/platform-infra"}, "Platform"},
		{"data-pipelines", 5, []string{"example/data-pipelines"}, "Data"},
		{"data-warehouse", 5, []string{"example/warehouse"}, "Data"},
		{"data-ml", 5, []string{"example/data-pipelines"}, "Data"},
		{"mobile-ios", 5, []string{"example/mobile-app"}, "Mobile"},
		{"mobile-android", 4, []string{"example/mobile-app"}, "Mobile"},
		{"mobile-web", 3, []string{"example/mobile-app"}, "Mobile"},
	},
	Weeks: 12, Floor: 5,
	End:        time.Date(2026, 4, 27, 0, 0, 0, 0, time.UTC),
	OrgPattern: `^(acme-|jira$)`,
	// Platform and Payments update within two days, Data within a week, Mobile every two weeks,
	// all together on a Friday (so Mobile reaches the cache fix on 17 April).
	UpdateEvery:       map[string]int{"Platform": 2, "Payments": 2, "Data": 7, "Mobile": 14},
	UpdateOn:          map[string]time.Time{"Mobile": time.Date(2026, 4, 17, 0, 0, 0, 0, time.UTC)},
	MaxSessionsPerDay: 3,
	// Person 17 (Payments, pay-billing, long autonomous runs) is the engineer whose page the demo
	// shows: busy every week, peers in Payments use deploy-check and they have not, and the caching
	// bug shows plainly in their cost per session (about $11, then about $25 and $27 in W14 and W15).
	Me: 17,
	// The Overview opens on the week's stories, the two charts the adoption and release stories start from, and
	// the eight numbers as one row of small charts. Everything else stays in Customize.
	Layout: []Widget{{"stories", "L"}, {"rollout-progress", "M"}, {"cache-hit", "M"},
		{"measure-multiples", "L"}},
	Plant: plantAcme,
}

// The days the stories turn on.
var (
	acmeCacheFrom     = time.Date(2026, 3, 26, 0, 0, 0, 0, time.UTC) // releases from here miss the cache
	acmeEvent         = time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC) // the team event (a hand entry)
	acmeReviewOut     = time.Date(2026, 2, 16, 0, 0, 0, 0, time.UTC) // the review skill's rollout
	acmeOrgEdit       = time.Date(2026, 3, 17, 0, 0, 0, 0, time.UTC) // a line added to the organization's CLAUDE.md
	acmeDeployEdit    = time.Date(2026, 3, 24, 0, 0, 0, 0, time.UTC) // /deploy-check checks the migration lock first
	acmeStandardsEdit = time.Date(2026, 4, 7, 0, 0, 0, 0, time.UTC)  // the standards rule rewritten, the day 2.1.94 lands
	acmeToolSearch    = time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC) // tool search turned on in the managed settings
)

// The titles of the three recorded changes, as the screens show them.
const (
	acmeOrgChange       = "Stop and say so after two failed tries"
	acmeDeployChange    = "Checks the migration lock first"
	acmeStandardsChange = "Build and test through make"
	acmeSettingsChange  = "Tool search on behind the gateway"
)

// The hand entries the seed types into the timeline, and the changes a person records on
// Artifacts › Rollouts and changes. An edit keeps the file's or the command's name, so nothing in
// the telemetry marks the day: without the entry, no chart shows when it happened and no page can
// ask whether it helped.
var acmeNotes = []TimelineNote{
	{Day: acmeEvent, Title: "Team event: deploy checks", Note: "Platform walked every area through /deploy-check."},
	{Day: acmeOrgEdit, Title: acmeOrgChange, Target: "claude-md:org", Goal: "loops",
		Note: "A line added to the managed CLAUDE.md: when the same command fails twice, stop and say what was tried."},
	{Day: acmeDeployEdit, Title: acmeDeployChange, Target: "artifact:command/deploy-check", Goal: "failed",
		Note: "Its author made it check the migration lock before the deploy step."},
	{Day: acmeToolSearch, Title: acmeSettingsChange, Target: "settings:org", Goal: "start",
		Note: "ENABLE_TOOL_SEARCH=true in the managed settings, once the gateway passed tool search through: a connector's tools load when a session needs them, not at its start."},
	{Day: acmeStandardsEdit, Title: acmeStandardsChange, Target: "artifact:instructions/acme-standards.md", Goal: "failed",
		Note: "Platform rewrote the build section; Payments' repositories took the same copy."},
	{Day: acmeStandardsEdit, Title: "Claude Code 2.1.94 reaches Platform and Payments", Note: "Both areas update every two days."},
}

// releasedOn is the publish day of a version in Releases (zero when unknown).
func releasedOn(v string) time.Time {
	for _, r := range Releases {
		if r.Version == v {
			return r.Released
		}
	}
	return time.Time{}
}

// The MCP servers each area has, beside the Jira connector everyone has installed.
var acmeAreaMCP = map[string][]string{
	"Payments": {"mcp__stripe-docs__search", "mcp__sentry__get_issue"},
	"Platform": {"mcp__grafana__query", "mcp__pagerduty__list_incidents", "mcp__github__get_pr"},
	"Data":     {"mcp__snowflake__query", "mcp__dbt__run"},
	"Mobile":   {"mcp__figma__get_frame", "mcp__sentry__get_issue"},
}

func plantAcme(g *gen) {
	all := g.People()
	weeks := g.ds.Scenario.Weeks
	reliable := steady(all, weeks)
	byArea := map[string][]*Person{}
	for _, p := range all {
		byArea[p.Area] = append(byArea[p.Area], p)
	}

	// Releases: what each Claude Code release does to a session in this demo. The versions and
	// their dates are real; the effects are planted here, not measured from Claude Code. They
	// follow the version a session runs, never the team, so they arrive area by area with each
	// area's update pace.
	g.Shape(func(p *Person, d *Draft) {
		v := d.Version
		rel := releasedOn(v)
		// The caching bug: releases from 26 March write the whole context every turn; 2.1.101
		// (10 April) fixes it.
		d.CacheBroken = !rel.Before(acmeCacheFrom) && !ReleaseAtLeast(v, "2.1.101")
		// "It got lazier": from 2.1.68 to 2.1.94, less output per request and fewer reads per edit.
		if ReleaseAtLeast(v, "2.1.68") && !ReleaseAtLeast(v, "2.1.94") {
			d.OutputScale, d.FewerReads = 0.7, 0.45
		}
		// From 2.1.70, behind Acme's gateway, every session starts with its MCP servers' tool
		// definitions in context, until the organization turns tool search on in the managed
		// settings (a recorded change): then only the search tool and the servers' names.
		if ReleaseAtLeast(v, "2.1.70") {
			d.StartTokens = 40000
			if !d.Day.Before(acmeToolSearch) {
				d.StartTokens = 4000
			}
		}
		// Effort was not in the telemetry before 2.1.117.
		d.NoEffort = !ReleaseAtLeast(v, "2.1.117")
	})

	// Adoption, the Jira connector: rolled out to everyone on day one, called by about three people
	// a week. Everyone else calls only their area's servers.
	jiraUsers, _ := g.take(reliable, 3)
	jiraSet := set(jiraUsers)
	g.Shape(func(p *Person, d *Draft) {
		pool := append([]string{}, acmeAreaMCP[p.Area]...)
		if jiraSet[p.N] {
			pool = append(pool, "mcp__jira__search_issues", "mcp__jira__get_issue")
		}
		d.MCPTools = pool
	})
	g.Rollout(Rollout{Artifact: "jira", Kind: "mcp", Week: 0, Mode: "org", Note: "Installed for everyone"})
	g.Story(StoryKey{ID: "jira-unused", Week: 1, Title: "The Jira connector is installed for everyone and used by three",
		Screen:  "/artifacts/mcp/jira and the Overview feed",
		Expect:  "installed 60, used by about 3 a week",
		Decides: "The operator: drop it from the default set, or find out why",
		Shows: []ScreenFact{{ScreenFeed, 12, "jira is installed for 60, used by", false, ""},
			{ScreenOverview, 12, "have it and did not load it", false, ""},
			{ScreenOverview, 12, "[installed-unused] Installed, not used", false, ""},
			{ScreenArtifact, 12, "Installed 60 everyone enrolled has it", false, "mcp/jira"},
			{ScreenArtifact, 12, "Fewer than 5 people had sessions both with and without jira", false, "mcp/jira"}},
		Tracks: []string{"mcp/jira"},
		figures: func(k *keyer) map[string]float64 {
			return map[string]float64{"organization": float64(len(all)), "users_last_week": float64(k.People("mcp", "jira", weeks-1))}
		}})

	// Adoption, the standards rule: acme-standards.md sits in .claude/rules/ in every Platform and
	// Payments repository from before the quarter, so it loads in every session there; Mobile's and
	// Data's repositories have no copy. Claude Code reports a rule file by its path alone, with no
	// version or content, so the file keeps one name all quarter. On 7 April Platform rewrites its
	// build section and Payments takes the same copy (a recorded change), the day 2.1.94
	// reaches both areas.
	g.Shape(func(p *Person, d *Draft) {
		if p.Area != "Platform" && p.Area != "Payments" {
			return
		}
		d.Instructions = append(d.Instructions, "acme-standards.md")
		if !d.Day.Before(acmeStandardsEdit) {
			d.FailRate *= 0.85
		}
	})
	g.Story(StoryKey{ID: "standards-two-areas", Week: 1, Title: "Only two areas have the standards rule",
		Screen:  "/artifacts/instructions/acme-standards.md (reach by area)",
		Expect:  "Platform and Payments load it in every session; Mobile's and Data's repositories have no copy",
		Decides: "The adoption owner: offer it to Mobile and Data",
		Shows: []ScreenFact{
			{ScreenArtifact, 12, "Payments 18 of 18", false, "instructions/acme-standards.md"},
			{ScreenArtifact, 12, "Platform 15 of 15", false, "instructions/acme-standards.md"},
			{ScreenArtifact, 12, "Data 0 of 15", false, "instructions/acme-standards.md"},
			{ScreenArtifact, 12, "Mobile 0 of 12", false, "instructions/acme-standards.md"},
			{ScreenArtifact, 12, "it has loaded since the data began", false, "instructions/acme-standards.md"},
			{ScreenArtifact, 12, "[change] Did the change of 7 Apr help?", false, "instructions/acme-standards.md"},
			{ScreenArtifacts, 12, "acme-standards.md instructions Org ", false, ""},
			{ScreenArtifacts, 12, "acme-standards-v", true, ""}},
		Tracks: []string{"instructions/acme-standards.md"}})

	// Adoption, the review skill: rolled out to everyone on 16 February; reach stops in mid-March
	// at 40 of 60, the missing twenty mostly in Mobile and Data. Its effect: none measurable.
	quota := map[string]int{"Payments": 16, "Platform": 14, "Data": 7, "Mobile": 3}
	var reviewers []*Person
	for _, area := range []string{"Payments", "Platform", "Data", "Mobile"} {
		chosen, _ := g.take(steady(byArea[area], weeks), quota[area])
		if len(chosen) < quota[area] {
			extra, _ := g.take(otherThan(byArea[area], chosen), quota[area]-len(chosen))
			chosen = append(chosen, extra...)
		}
		reviewers = append(reviewers, chosen...)
	}
	reviewWeek := map[int]int{}
	for i, p := range reviewers {
		reviewWeek[p.N] = max(2+i%4, p.From) // weeks 2 to 5: 16 February to mid-March
	}
	g.Shape(func(p *Person, d *Draft) {
		d.SkillsAvailable = append(d.SkillsAvailable, "acme-review")
		if w, ok := reviewWeek[p.N]; ok && d.Week >= w && (d.Week == w || p.rng.Float64() < 0.5) {
			d.Skills = append(d.Skills, "acme-review")
		}
	})
	// A review skill is for better reviews, which Cardo Flash does not see: its panel says so.
	g.Rollout(Rollout{Artifact: "acme-review", Kind: "skill", Week: 2, Mode: "org", Note: "Rolled out to everyone", Goal: "unseen"})
	g.Story(StoryKey{ID: "review-stalled", Week: 2, Title: "The review skill stalled at 40 of 60",
		Screen:  "/artifacts/skill/acme-review (reach by area) and the Overview feed",
		Expect:  "Reach stops in mid-March at about 40 of 60; most of the missing twenty in Mobile and Data",
		Decides: "The adoption owner: go to Mobile and Data, and note it changed nothing measurable",
		Shows: []ScreenFact{{ScreenFeed, 10, "acme-review rollout stalled at", false, ""},
			// A review skill is for better reviews, which Cardo Flash does not see: no measure is main.
			{ScreenArtifact, 12, "[unseen]", false, "skill/acme-review"},
			{ScreenArtifact, 12, " main]", true, "skill/acme-review"}},
		Tracks: []string{"skill/acme-review"},
		figures: func(k *keyer) map[string]float64 {
			return map[string]float64{"reached": float64(k.PeopleIn("skill", "acme-review", 0, weeks-1)), "organization": float64(len(all))}
		}})
	_ = acmeReviewOut

	// Adoption and effect, /deploy-check: starts in plat-deploy on 9 February, passes five people in the
	// week of 23 February, spreads faster after the team event on 12 March, 22 people in three
	// areas by the end. Sessions that run it fail about 30% fewer calls and get stuck in a retry
	// loop less than half as often: same people, same weeks.
	var spreadPool []*Person
	for _, team := range []string{"plat-deploy", "plat-infra", "pay-checkout", "pay-ledger", "data-pipelines", "plat-observability", "data-warehouse", "pay-fraud"} {
		spreadPool = append(spreadPool, steady(g.Team(team), weeks)...)
	}
	spread := []int{0, 2, 3, 6, 7, 9, 13, 16, 18, 20, 21, 22} // people per week
	g.Shape(func(p *Person, d *Draft) {
		n := min(spread[d.Week], len(spreadPool))
		for _, q := range spreadPool[:n] {
			if q.N == p.N && p.rng.Float64() < 0.8 {
				d.Commands = append(d.Commands, "deploy-check")
				d.FailRate *= 0.7
				d.StuckRate *= 0.4
				if !d.Day.Before(acmeDeployEdit) { // the lock check, a recorded change
					d.FailRate *= 0.75
				}
			}
		}
	})
	g.Story(StoryKey{ID: "deploy-check-spreads", Week: 1, Title: "/deploy-check spreads on its own",
		Screen:  "/artifacts/command/deploy-check (reach by week and by area)",
		Expect:  "One Platform team from 9 February, five people in the week of 23 February, about 22 in three areas by the end",
		Decides: "The champion: make it official; the sponsor: this is what worked",
		Shows: []ScreenFact{{ScreenFeed, 4, "deploy-check reached", false, ""},
			{ScreenArtifact, 12, "In sessions with deploy-check, <b>", false, "command/deploy-check"},
			{ScreenArtifact, 12, "same weeks: W10 to W17", false, "command/deploy-check"},
			// The main measure for a command is retry loops, and deploy-check sessions have fewer.
			{ScreenArtifact, 12, "[loops main] In sessions with deploy-check, <b>", false, "command/deploy-check"},
			{ScreenSponsor, 12, "deploy-check · spread on its own", false, ""},
			{ScreenSponsor, 12, "retry loops per 100 sessions: ", false, ""},
			// The engineer /demo/me shows has not tried it, and their page says peers in Payments use it.
			{ScreenMe, 12, "use deploy-check.</b> You have not tried it yet.", false, "engineer-017@example.com"},
			// Their page opens on cost per session, and the move onto a version that reads less from
			// cache is drawn on it: the rise in W14 and W15 is Claude Code's, not theirs.
			{ScreenMe, 12, "[cost main] <b>$", false, "engineer-017@example.com"},
			{ScreenMe, 12, "most of your sessions moved to Claude Code 2.1.89, a version that reads less from cache", false, "engineer-017@example.com"}},
		Tracks: []string{"command/deploy-check"},
		figures: func(k *keyer) map[string]float64 {
			return map[string]float64{"people_last_week": float64(k.People("command", "deploy-check", weeks-1))}
		}})

	// Adoption, the floor: a personal skill installed for five and loaded by three is named nowhere.
	five, _ := g.take(reliable, 5)
	personal := five[:3]
	fiveSet, personalSet := set(five), set(personal)
	g.Shape(func(p *Person, d *Draft) {
		if fiveSet[p.N] {
			d.SkillsAvailable = append(d.SkillsAvailable, "notes-to-self")
		}
		if personalSet[p.N] && p.rng.Float64() < 0.5 {
			d.Skills = append(d.Skills, "notes-to-self")
		}
	})
	g.Story(StoryKey{ID: "floor-holds", Week: 1, Title: "A personal tool stays unnamed",
		Screen:  "every screen",
		Expect:  "notes-to-self is named nowhere; the five small teams have no line",
		Decides: "Engineers: trust that the minimum holds",
		Shows: []ScreenFact{{ScreenFeed, 0, "notes-to-self", true, ""}, {ScreenArtifacts, 0, "notes-to-self", true, ""},
			{ScreenOverview, 0, "notes-to-self", true, ""},
			{ScreenSpendTeams, 0, "pay-billing", true, ""}},
		Tracks: []string{"skill/notes-to-self"}})

	// Friction, a step retried three to seven times: failing shell calls cluster in mobile-app.
	g.Shape(func(p *Person, d *Draft) {
		if p.Area == "Mobile" && p.rng.Float64() < 0.2 {
			d.Flaky = 3 + p.rng.Intn(5)
		}
	})
	g.Story(StoryKey{ID: "retried-step", Week: 1, Title: "A step retried three to seven times",
		Screen:  "/workflow (repeated failures by tool and repository)",
		Expect:  "Bash retry loops in mobile-app sessions, every week",
		Decides: "Fix the step, not the team",
		Shows: []ScreenFact{{ScreenWorkflowSteps, 1, "Bash in example/mobile-app", false, ""},
			{ScreenWorkflowSteps, 12, "Bash in example/mobile-app", false, ""},
			{ScreenWorkflowSteps, 12, "example/warehouse", true, ""}}})

	// Releases, the version stories, shown on Spend by Claude Code version.
	g.Story(StoryKey{ID: "caching-bug", Week: 7, Title: "Cache reads fell on releases from 26 March",
		Screen:  "/spend (by Claude Code version)",
		Expect:  "Cache share collapses on versions released from 26 March; 2.1.101 (10 April) fixes it; Mobile stays broken until 17 April",
		Decides: "Pin the version next time; the bill was not the team's doing",
		Shows: []ScreenFact{
			{ScreenSpendVersions, 12, "Read less from cache: <b>2.1.85</b>, <b>2.1.89</b>, <b>2.1.92</b>, <b>2.1.94</b> · <b>2", false, ""},
			{ScreenSpendVersions, 10, "2.1.94 ", false, ""},
			{ScreenSpendVersions, 10, "2.1.94 [reads less]", false, ""},
			{ScreenSpendVersions, 12, "[reads less]", true, ""},
			{ScreenSpendVersions, 6, "Read less from cache", true, ""},
			// The Timeline draws the releases the cache finding names in red, and says why under it.
			{ScreenTimeline, 12, "[lane Claude Code] 2.1.89 red", false, ""},
			{ScreenTimeline, 12, "[lane Claude Code] 2.1.94 red", false, ""},
			{ScreenTimeline, 12, "[lane Claude Code] 2.1.105 red", true, ""},
			{ScreenTimeline, 12, "[lanes note] Read less from cache: <b>2.1.85</b>", false, ""},
			{ScreenTimeline, 6, "[lanes note]", true, ""},
			{ScreenSponsor, 12, "Claude Code 2.1.85 to 2.1.94 read less from cache · W13 to W16", false, ""}}})
	g.Story(StoryKey{ID: "mcp-start-tokens", Week: 4, Title: "MCP servers in every session's context, until tool search",
		Screen:  "/spend (tokens every session starts with) and the settings change's page",
		Expect:  "About 40K more tokens at session start from 2.1.70, behind the gateway; tool search, turned on in the managed settings on 31 March, takes most of them back out. Its page opens on starting context, halved; cost per prompt rises over the same weeks, which is the caching bug, and nothing is there to check against",
		Decides: "Keep tool search on; a release can turn it off again, so watch the line",
		Shows: []ScreenFact{
			{ScreenSpendStart, 8, "Sessions that called no MCP server started with <b>60,", false, ""},
			{ScreenSpendStart, 8, "against <b>21,", false, ""},
			{ScreenSpendStart, 12, "Sessions that called no MCP server started with <b>24,", false, ""},
			{ScreenSpendStart, 12, "no MCP server called ", false, ""},
			{ScreenSpendStart, 12, "jira", true, ""},
			{ScreenChange, 12, "[start main]", false, acmeSettingsChange},
			{ScreenChange, 12, "Nothing to check against: the managed settings apply to every session", false, acmeSettingsChange},
			{ScreenTimeline, 12, acmeSettingsChange, false, ""},
			{ScreenTimeline, 12, "[lane Changes] settings", false, ""},
			{ScreenTimeline, 12, "tokens every session starts with: <b>58K</b> before, <b>29K</b> after", false, ""},
			{ScreenTimeline, 8, acmeSettingsChange, true, ""},
			{ScreenSponsor, 12, "Sessions start with", false, ""},
			// The public servers are labelled third-party, not home-grown; jira, rolled out, stays Org.
			{ScreenArtifacts, 12, "github mcp Third-party ", false, ""},
			{ScreenArtifacts, 12, "sentry mcp Third-party ", false, ""},
			{ScreenArtifacts, 12, "jira mcp Org ", false, ""}}})
	// Did it help, the cost story: Data's own skill, repo-map, hands Claude a map of the repository, so it
	// searches and reads less to find its way and each prompt costs less. Data registered it on 2
	// March with the goal "lower cost per prompt", so its page opens on cost. Who uses it in a
	// session is drawn from a source of its own, so nothing else in Data's sessions shifts.
	mapFrom := map[int]int{}
	for i, p := range byArea["Data"] {
		mapFrom[p.N] = max(4+i%3, p.From) // weeks 4 to 6: from 2 March
	}
	mapRng := rand.New(rand.NewSource(g.ds.Seed + 7_000_001))
	g.Shape(func(p *Person, d *Draft) {
		if w, ok := mapFrom[p.N]; !ok || d.Week < w {
			return
		}
		d.SkillsAvailable = append(d.SkillsAvailable, "repo-map")
		if mapRng.Float64() < 0.6 {
			d.FirstSkills = append(d.FirstSkills, "repo-map") // the map first, then the work
			d.ContextScale = 0.6
		}
	})
	g.Rollout(Rollout{Artifact: "repo-map", Kind: "skill", Week: 4, Mode: "chosen", Note: "Data's map of each repository", Goal: "cost"})
	g.Story(StoryKey{ID: "repo-map-cost", Week: 5, Title: "repo-map makes Data's prompts cheaper",
		Screen:  "/artifacts/skill/repo-map (Did it help? opens on cost per prompt)",
		Expect:  "In sessions with repo-map a prompt costs about a fifth less than in the same people's sessions without it, in the same weeks",
		Decides: "The adoption owner: offer it to the other areas; the sponsor: this is what lowered the bill",
		Shows: []ScreenFact{
			{ScreenArtifact, 12, "[cost main] In sessions with repo-map, <b>$", false, "skill/repo-map"},
			{ScreenArtifact, 12, "Data 14 of 15", false, "skill/repo-map"},
			{ScreenSponsor, 12, "repo-map · chosen · 2026-03-02", false, ""},
			{ScreenSponsor, 12, "cost per prompt: $", false, ""}},
		Tracks: []string{"skill/repo-map"}})

	// Did it help, recorded changes: edits the telemetry cannot see, typed in by a person. The
	// organization's CLAUDE.md line cuts retry loops everywhere from 17 March; the lock check makes
	// /deploy-check's sessions fail less from 24 March. Each change has its own page.
	g.Shape(func(p *Person, d *Draft) {
		if !d.Day.Before(acmeOrgEdit) {
			d.StuckRate *= 0.65
		}
	})
	for _, n := range acmeNotes {
		g.Note(n)
	}
	g.Story(StoryKey{ID: "recorded-changes", Week: 7, Title: "Changes the telemetry cannot see, recorded by hand",
		Screen:  "/artifacts/rollouts and each change's page",
		Expect:  "17 March, the organization's CLAUDE.md: fewer retry loops in every session, and nothing to check against. 24 March, /deploy-check: fewer failed calls in its sessions, more than in the same people's other sessions",
		Decides: "Whoever made the change: keep it, or wait for more weeks",
		Shows: []ScreenFact{
			{ScreenChange, 12, "[loops main]", false, acmeOrgChange},
			{ScreenChange, 12, "Nothing to check against: it loads in every session", false, acmeOrgChange},
			{ScreenChange, 12, "[failed main]", false, acmeDeployChange},
			{ScreenChange, 12, "Their other sessions in the same weeks: <b>", false, acmeDeployChange},
			{ScreenArtifact, 12, "[change] Did the change of 24 Mar help?", false, "command/deploy-check"},
			{ScreenTimeline, 12, acmeOrgChange, false, ""},
			{ScreenTimeline, 6, acmeOrgChange, true, ""},
			// The Timeline's list says what each change did, as its page opens, with the check.
			{ScreenTimeline, 12, "retry loops per 100 sessions: <b>10.8</b> before, <b>7.9</b> after (−27%)<span class=\"tl-check\">nothing to check against", false, ""},
			{ScreenTimeline, 12, "failed calls per 100 tool calls: <b>7.4</b> before, <b>4.7</b> after (−37%)<span class=\"tl-check\">their other sessions: 8.8 before, 9.4 after", false, ""},
			{ScreenTimeline, 12, "[lane Changes] deploy-check", false, ""},
			{ScreenTimeline, 12, "what it should improve is something Cardo Flash can't see", false, ""},
			{ScreenTimeline, 12, "cost per prompt: <b>$0.07</b> without it, <b>$0.06</b> with it", false, ""},
			{ScreenSponsor, 12, "The organization's CLAUDE.md changed: " + acmeOrgChange, false, ""},
			{ScreenSponsor, 12, "deploy-check (command) changed: " + acmeDeployChange, false, ""}}})
	g.Story(StoryKey{ID: "two-changes", Week: 10, Title: "Two changes in one week",
		Screen:  "/timeline and the standards change's page",
		Expect:  "The standards rule is rewritten on 7 April, the day Claude Code 2.1.94 reaches Platform and Payments: the change's page says it cannot separate them, and has nothing to check against",
		Decides: "Do not credit the rewrite alone",
		Shows: []ScreenFact{
			{ScreenTimeline, 12, "Team event: deploy checks", false, ""},
			{ScreenTimeline, 12, "Also that week: Claude Code 2.1.94 reaches Platform and Payments", false, ""},
			{ScreenTimeline, 12, "[Claude Code] W15 Claude Code 2.1.94 became the version most people ran", false, ""},
			{ScreenChange, 12, "Also that week: Claude Code 2.1.94 reaches Platform and Payments", false, acmeStandardsChange},
			{ScreenChange, 12, "Nothing to check against: these people have no sessions without acme-standards.md", false, acmeStandardsChange},
			{ScreenTimeline, 8, acmeStandardsChange, true, ""},
			{ScreenSponsor, 12, "[delivery-repos]", false, ""},
			{ScreenSponsor, 12, "example/warehouse", true, ""},
			{ScreenSponsor, 12, " merged · median merge ", false, ""},
			{ScreenSponsor, 12, "[denials-trend]", false, ""}}})
}
