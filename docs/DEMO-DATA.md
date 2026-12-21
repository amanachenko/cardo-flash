# Demo data

*An invented organization for cardo-flash: what it is for, where it comes from, the rules that
keep it believable, and the six stories it tells.*

---

## What it is for

- **Checking the screens.** Each story is planted so that a screen can be checked against it. For
  example, the artifacts screen should show a rolled-out plugin loaded by 14 of 18 people.
- **A guided tour.** In the order below, the six stories show the decision each role makes with
  flash: the operator, the adoption owner and the champion.

**Nothing seen in it is a finding.** If failed calls fall from 9 to 6 per 100, that is because the
generator was told to make them fall. The dataset shows that a screen tells the story put into it.
It says nothing about real engineers or real organizations.

## Where it comes from

Cardo, the larger edition, has the same kind of dataset:
[the made-up organization](https://github.com/amanachenko/cardo/blob/main/docs/made-up-organization.md).
It has 60 invented engineers in six teams, twelve weeks of sessions and 14 planted stories, plus an
answer key that records what was planted. Flash's generator follows it; the table names the Cardo
files its rules and figures came from.

| What | Where in the Cardo repository |
|---|---|
| Every figure: spend ranges, model prices, how fast people upgrade | `internal/madeup/calibration.go` |
| Sizes, teams and their timelines | `internal/madeup/org.go` |
| The stories, and the answer key | `internal/madeup/stories.go`, `key.go`, `storykey.go` |
| Sessions, in the shapes Claude Code sends | `internal/madeup/session.go`, `wire.go` |
| Sending, loading and the check | `send.go`, `cmd/cardo-madeup/`, `scripts/made-up.sh`, `test/madeup_check_test.go` |

Both send Claude Code's own hook payloads and OTLP records. Flash keeps Cardo's people, figures
and session shapes, and has its own way of loading events with their invented time (below) and its
own check against the answer key.

## The rules that keep it believable

- **It goes in through the front door.** The generator's sessions go through flash's real ingest
  pipeline, not rows straight into tables, so the allowlist, the tripwire, the pseudonyms, the code
  names and the weekly rollups all run on it. Where a real payload carries content, such as a
  prompt or a command line, the invented one carries nothing at all.
- **It sends only what flash already takes in.** That is Claude Code's own hook payloads and OTLP
  records, plus the attributes `cardo-flash import` adds from transcripts (which plugin or skill a
  model call ran under, which skills and plugins were present). A story that needs a field neither
  sends is a gap to write down, not a field to invent.
- **Invented time never crosses the network.** A hook event carries no time, so the server stamps
  it on arrival, and ten weeks loaded in ten minutes would land on one day. `cardo-flash demo seed`
  therefore loads in-process, like `import`: it sets the pipeline's clock to each event's time
  before ingesting it. The HTTP ingest never takes a time from the sender, and
  `TestHooksEndpointNeverTakesTheSendersTime` fails if it ever does.
- **People have ways of working, not one average.** Steady editor users, long autonomous runs,
  many short sessions, several sessions at once, scripted runs and occasional users. Spend and
  session counts are drawn separately: someone with 20 long sessions a month can spend more than
  someone with a thousand short ones.
- **People come and go.** Some start weeks in, some take a week off, and a few upgrade Claude Code
  weeks after everyone else. Without that, charts look drawn rather than recorded.
- **Every figure is a rounded placeholder kept in one file.** No figure is copied from a real
  console.
- **The same seed gives the same organization.** The history ends with last week, so a load on
  another day moves the dates, not the stories.
- **An answer key holds the truth.** It records what was planted, and a check compares each screen
  with it. The check applies the five-person minimum to the key's own counts, so it also knows
  which names must show as "other", and in which weeks.
- **It says it is not real wherever it shows.** Every page's data picker reads "Invented data", every address is at
  `example.com`, and it never goes into a server that holds real data. No name, repository or
  figure comes from a real organization.

## The organization

18 engineers in three teams of 8, 6 and 4, over ten weeks. Every story below fits that size. The
four-person team is never named, because of the five-person minimum. Ten weeks rather than twelve
keeps the first day inside the 90 days the raw tables keep.

## The six stories

These are told in this order, in the weeks of a ten-week history.

| Week | Planted | What the screen should show | Who decides what |
|---|---|---|---|
| 4 | The organization rolls out a review plugin to everyone. By week 6, 14 of 18 load it and 4 don't. | The plugin in the rollout list with its date, and "14 of 18" beside it | The operator: chase the four, or find out what stops them |
| 1 | A docs plugin is installed for all 18. Two people use it in the last month, and its hooks add 40 minutes of waiting a week across everyone. | Installed by 18, used by 2, with its hook time beside it | The operator: retire it, or fix its hooks |
| 3 to 7 | One engineer writes `/standup`. It spreads from one person to four, crosses five in week 6, and its author registers it in week 7 as chosen. In week 9 it dips to four people. | "Other" until week 6, then named. Once registered it stays named, in week 9 too, and its spread counts as a vote because people chose it | The champion and the adoption owner: make it official |
| all | A personal tool that three people use, and the four-person team | Folded into "other" every week. Nothing on any screen points to them | Engineers: trust that the minimum holds |
| 5 | Eight people take up a skill. Their failed calls fall from 9 to 6 per 100. Three others take up a different skill. | A before and after for the eight, with the number of calls beside the rate. For the three, no chart, and a line saying there are too few people to compare | The adoption owner: keep it or drop it, knowing it shows a direction, not proof |
| 6 to 10 | The organization updates its shared instructions in week 6. Three machines still load the old version in week 10. | Planted now, shown later. Until a screen shows it, the check lists it as a gap | The operator: ask them to update |

**Known limit: telling one private plugin from another.** Live, Claude Code sends no name for a
private plugin, only a `plugin_id_hash`, and it is not known whether that hash is the same on every
machine. The generator sidesteps it the way `import` does: the plugin's name arrives in the
importer's attribution attributes. So on live data, the first two stories show only when flash can
match the hash to a name.

## Also in Cardo's dataset

Three of Cardo's stories fit screens flash already has, and its generator already plants them:

- **A team makes the most expensive model its default,** and its spend for the same work rises
  about three times. The spend screen shows the rise, and the model behind it in the same week.
- **One team's test command fails now and then,** and sessions run it three to seven times in a row
  until it passes. Repeated failing calls stand out on the workflow screen.
- **One person runs a command from a script,** dozens of times a day. Reach counts people, not
  sessions, so the command's reach does not jump.

## Run it

```
cardo-flash demo list                                   # the scenarios, and which are loaded
cardo-flash demo seed --scenario acme --key key.json    # the Acme demo, plus its answer key
cardo-flash demo seed --scenario all                    # Acme and the four test fixtures
cardo-flash demo wipe [--scenario NAME]                 # remove invented datasets (demo.db stays)
```

Each scenario is its own database beside the live one, `demo-<scenario>.db`, and never receives
live telemetry. `cardo-flash serve` mounts every demo database it finds when it starts (restart it after a seed); the owner picks one in
the header's data picker, which then reads "Invented data · Acme" on every page (its tooltip says
nothing there is a finding, and that Settings changes still go to the live server). Each scenario
opens on its own Overview: the widgets its stories show on (rollout: rollout progress, installed
but unused, skill spread, before/after; spend: spend by model, cache, context and sub-agent spend;
workflow: tool failures, permission denials, hook time; Acme: the week's stories, rollout progress, the
cache hit rate, and three numbers: people, spend, failed calls per 100). The layout lives in the demo database's
settings, and Customize while a demo is shown saves to that demo, never to live data. Seeding again
starts from an empty file, so the same seed gives the same organization; the history always ends
with last week.

The generator lives in `internal/demo`: `calibration.go` holds every figure, `scenarios.go` the
organizations and their stories, `gen.go` the sessions, `key.go` the answer key.
`cmd/cardo-flash/demo_test.go` is the check. It seeds each scenario into a temporary directory
and compares what was loaded with the key: the weekly rollups, the artifact pages (the floor week
by week, no before/after under it), and every screen fact a story lists in `Shows`. Those are what
a screen must say in a given week, or must never say (a name or a team under the floor). The
screens they can check: the Overview's "This week" feed and every widget in its gallery, the
Artifacts table, an artifact's page, a recorded change's page, Spend by area, by Claude Code
version and by starting tokens, Friction's permission stops, repeated failures and hook time, the
Timeline, the Sponsor layout and the invented engineer's page. Friction never has a team row: the
check fails if one appears.

## Acme: the main demo

`acme` is the one scenario the demo picker shows (`demo.DemoScenarios`); the four below are test
fixtures, still seeded by the tests and by `--scenario all`, never mounted by `serve`. Acme is 60
engineers in four areas and thirteen teams, **Monday 2 February to Sunday 26 April 2026**. The
window is fixed (`Scenario.End`): seeding it today or next year gives the same dates, and the same
seed the same organization.

| Area | People | Teams (size) | Teams with their own line | Updates Claude Code |
|---|---|---|---|---|
| Payments | 18 | pay-checkout 6, pay-ledger 5, pay-fraud 4, pay-billing 3 | 2 | within 2 days |
| Platform | 15 | plat-infra 6, plat-deploy 6, plat-observability 3 | 1 | within 2 days |
| Data | 15 | data-pipelines 5, data-warehouse 5, data-ml 5 | 3 | within a week |
| Mobile | 12 | mobile-ios 5, mobile-android 4, mobile-web 3 | 1 | every 2 weeks, together, on 17 April |

plat-infra has six people and still no line of its own. Platform's total minus plat-infra and
plat-deploy would be plat-observability's three people, so one of the two six-person teams is
left out as well. In Payments and Mobile the small teams together make seven, and nothing more
has to go.

| Theme | Story | What is planted |
|---|---|---|
| Adoption | Only two areas have the standards rule | `acme-standards.md` sits in `.claude/rules/` in every Platform and Payments repository from before the quarter, so it loads in every session there; Mobile's and Data's repositories have no copy. It keeps one name all quarter: Claude Code reports a rule file by its path, never a version or what it says |
| Adoption | The review skill stalled at 40 of 60 | `acme-review` rolled out to everyone on 16 February; nobody new after mid-March; 20 missing, 17 of them in Mobile and Data |
| Adoption | The Jira connector is installed and not used | rolled out (`mcp`, org) on day one; the same 3 people call it |
| Adoption | `/deploy-check` is spreading | 2 people in plat-deploy from 9 February, 6 in the week of 23 February, 22 in three areas at the end; faster after 12 March |
| Adoption | A personal tool stays unnamed | `notes-to-self` installed for 5, loaded by 3: named nowhere |
| Releases | The caching bug | sessions on releases published from 26 March write their whole context every turn; 2.1.101 (10 April) fixes it; Mobile reaches it on 17 April |
| Releases | "It got lazier" | from 2.1.68 to 2.1.94: 30% less output per request, 45% of reads replaced by edits |
| Releases | MCP servers in every session's context | from 2.1.70, behind Acme's gateway, 40K more tokens at session start, until the organization turns tool search on in the managed settings on 31 March (a recorded change, below): from then on 4K |
| Releases | A step retried 3 to 7 times | flaky `Bash` runs in Mobile, whose commits land in `mobile-app` |
| Did it help | `/deploy-check` works | sessions that run it fail about 30% fewer calls and get stuck in a retry loop less than half as often, same people, same weeks. Its page opens on retry loops: 1.7 per 100 sessions with it, 3.2 without |
| Did it help | The review skill changed nothing | no effect planted. Cardo Flash knows the skill only by its name; whoever registered the rollout set its goal to "Something Cardo Flash can't see" (it is meant for better reviews), so its "Did it help?" names no main measure and shows side effects |
| Did it help | `repo-map` makes prompts cheaper | Data's own skill, from 2 March: Claude reads a map of the repository on the first prompt, so each later request sends 40% less context. Registered with the goal "lower cost per prompt", so its page opens on cost: $0.06 per prompt with it, $0.07 without (−20%), same 15 people, same weeks; nothing else moves |
| Did it help | Changes the telemetry cannot see | three edits recorded by hand on Artifacts › Rollouts and changes, each with its own page (below) |
| Did it help | Two changes in one week | the standards rule is rewritten on 7 April, the day 2.1.94 reaches Platform and Payments |

The team event of 12 March and "Claude Code 2.1.94 reaches Platform and Payments" are hand
entries on the timeline (`acmeNotes` in `internal/demo/acme.go`), not telemetry. `cardo-flash demo seed --scenario acme --key key.json` writes the answer key; stories
whose screen is not built yet carry a `gap` instead of a screen fact.

### Changes recorded by hand

Claude Code reports which file a session loaded, by its path, and which skill or command it ran,
by its name: never what the file or the command says. An edit keeps the name, so nothing in the
telemetry marks the day a CLAUDE.md, a rule or a command changed, and none of it says which managed
settings a session ran under. In a real organization the person who made the change records it on
Artifacts › Rollouts and changes, with what it should improve; from then on the change draws a
line on every chart, says what it did in the Timeline's list, and has a page asking whether it
helped. The seed types in four, as that person would:

| Day | What changed | Should improve | What is planted | What its page shows in W17 |
|---|---|---|---|---|
| 17 March | The organization's CLAUDE.md: "Stop and say so after two failed tries" | Retry loops | a third fewer stuck sessions everywhere from that day | 7.9 retry loops per 100 sessions after, 10.8 before (−27%). Nothing to check against: it loads in every session. Its cost per prompt doubles over the same weeks ($0.05 to $0.10), which is the caching bug, and the line under each number says a release moves it too |
| 24 March | `/deploy-check`: "Checks the migration lock first" | Failed calls | its sessions fail a quarter fewer calls from that day | 4.7 failed calls per 100 after, 7.4 before (−37%), for 13 people; their other sessions 9.4 after, 8.8 before (+8%). The weeks did not move it; the change did |
| 31 March | The managed settings: "Tool search on behind the gateway" (`ENABLE_TOOL_SEARCH=true`, once the gateway passes tool search through) | Starting context | a session's connector tools load when it needs them: 4K tokens at its start instead of 40K, on 2.1.70 and later | 29K tokens at a session's start after, 58K before (−50%), and 23% fewer compactions. Nothing to check against: the settings apply to every session. Its cost per prompt rises over the same weeks ($0.07 to $0.08): the weeks before end as the caching bug starts, and a start read from the cache costs little. Why the main measure is the one recorded |
| 7 April | `acme-standards.md`: "Build and test through make" | Failed calls | 15% fewer failed calls in Platform and Payments from that day | 6.1 after, 9.5 before (−35%), more than planted, because `/deploy-check`'s lock check and its spread fall in the same weeks. The page warns of the second change that day (2.1.94) and has nothing to check against: these people have no sessions without the rule |

No change is to a repository's CLAUDE.md. Its page compares the sessions that committed to the
repository with the same people's other sessions, and every Acme engineer works in one
repository, so those other sessions are the same repository too and the check would move with it.

### What else Acme carries, so it does not look planted

- **The cache share varies.** Each session reads its own share of context from the cache, drawn
  between 72% and 90% when the cache works and between 20% and 40% on a release that misses it
  (`CacheHealthy`, `CacheBroken` in `internal/demo/calibration.go`). A person's habits and the week
  move it a few points more. Without that the cache chart was one flat line at exactly 85%.
- **Pull requests merge, close and revert.** A pull request a session opens is merged 82% of the
  time, a median of 18 hours later (from under an hour to a few days); 8% are closed unmerged and
  the rest are still open. 4% of the merged ones are reverted later, one or two a week. The demo
  stands in for the git adapter (`commit_source=git`), so Delivery and the Sponsor layout show
  merges rather than "0 merged".
- **Public tools are labelled third-party.** `github` and `sentry` match the default third-party
  patterns, so they read *Third-party*, not *Home-grown*; `jira` is the organization's own
  (`OrgPattern`).
- **One engineer's own page.** Person 17 (Payments, `pay-billing`) is the engineer whose page
  `/demo/me` shows: long autonomous runs, sessions every week, and peers in Payments use
  `/deploy-check`, which they have not tried. Their page opens on cost per session, about $8 to
  $11 in W10 to W12, which rises to $24.57 and $26.91 in W14 and W15 and falls back to $9.31 in
  W16. The chart explains it: a line in W14 where most of their sessions moved to Claude Code
  2.1.89, a version that reads less from cache across the organization, and another in W16 where
  they moved to 2.1.105, off those versions. In W17 they ran 3 sessions against their usual 7, so
  the week's spend is low ($35 against a median of $93), while each session cost what it usually
  does ($11.80 against $11.54). Their sessions start lighter from W14 (90K tokens in W12, 51K in
  W16), which is the organization turning tool search on, drawn on that line.

### What Claude Code sent in March 2026

- **Release dates** are real: every version in `Releases` (`internal/demo/calibration.go`) carries
  its publish date from the npm registry (`npm view @anthropic-ai/claude-code time`, read
  7 December 2026). What a release does to a session in the stories (the caching bug, "It got
  lazier", the tool tokens at a session's start) is planted by the demo, not measured from
  Claude Code: read it as a shape to find on a screen, never as a fact about that release. The ones the stories name: 2.1.68 on 4 March, **2.1.70 on 6 March**, 2.1.85 on
  26 March, 2.1.94 on 7 April, 2.1.101 on 10 April, 2.1.117 on 21 April.
- **Effort** is sent only from 2.1.117; earlier sessions carry none, so the "lazier" story plants
  its effects (output, reads per edit), never the setting.
- **Cache tokens, the version and tool names** are the fields flash ingests today
  (`api_request` cache read and creation tokens, `app.version`, `tool_result` tool names).
  Whether each was already sent in March 2026 is **not confirmed** against Claude Code's
  changelog and monitoring docs for 2.1.6x. If one was not sent, its story is a gap, not an
  invented field.

## The four scenarios

| Scenario | Organization | What it plants |
|---|---|---|
| `rollout` | 18 engineers, teams of 8, 6 and 4, ten weeks | The six stories above |
| `spend` | 25 engineers, teams of 6, 6, 6, 4 and 3, ten weeks | One team makes the most expensive model its default (week 4); a broken prompt cache doubles another team's bill (weeks 6 and 7); a custom reviewer subagent on Opus (week 5); an org plugin with its own spend; the two small teams never named |
| `workflow` | 20 engineers, teams of 7, 7 and 6, eight weeks | A flaky test command run 3 to 7 times until it passes (weeks 3 to 6); one person running a command from a script dozens of times a day, so uses jump and reach does not; a team stuck on permission prompts until it adds allow rules (week 5); a slow plugin hook (weeks 3 to 5) |
| `large` | About 450 engineers in 40 teams, eight weeks | Sixty home-grown skills in a long tail, most folded into "other"; two org rollouts at scale; small teams never named |

The answer key (`--key`) lists every story with the screen it shows on, what the screen should
show, who decides what, and the figures actually sent.

## What is checked

- `go test ./cmd/cardo-flash/` seeds every scenario and checks each screen against the answer key,
  including that nothing fewer than five people use is named.
- Each of the six stories can be seen on its screen, in the order above.
- The picker reads "Invented data" on every page, and a demo database can be wiped and loaded
  again from its seed.
