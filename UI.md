# cardo-flash — screens and API

**Status:** describes the screens as built. They are designed in the app, on the demo data ("Design in the app, on the demo data" below).

## Rules that shape every screen

- **No person is a row.** The only per-person screen is `/me`, opened with the person's own link (`/me#t=<token>`); the admin UI never selects a pseudonym. The one exception is `/demo/me`, which shows one invented engineer and exists only on invented demo data. Teams are assigned by CSV and shown as counts.
- **Every rate shows its volume.** A rate without `tool_calls`, `sessions`, `commits` or `active_people` beside it is a bug.
- **"Not observed" is not zero.** Missing signals render `—` plus the word; zero money with tokens reads "unpriced models".
- **The floor is visible.** Below the floor (`min_group_size`, default 5, minimum 5) an artifact is `other` and a team has no row; the screen says why, once, in a footnote.
- **Professional surface.** Light neutral canvas, white cards with a thin border and a restrained shadow, slate text, one blue interaction accent and eight categorical series colours; a dark theme is available in the topbar. Mono numerals, sans labels. Green/amber/red are semantic only; no gradients, no chartjunk. The tokens live in `web/assets/app.css`.
- **A panel answers one question, and its title says which.** "By area", "Share of input read from cache, by Claude Code version". There is no hint line under the title: the definition sits behind an ⓘ beside it (the `panelhead` partial in `web/templates/layout.html`). Example: the artifact page's "By area" title shows only the title; hovering the ⓘ shows "people in the area who used it, of the area's active people".
- **One visual per panel:** a number, a chart or a table. A panel that needs two is two panels.
- **A breakdown is a table** (the `breakdown` partial, `ui.BreakdownTable`): name, a bar for the share, one number, and the volume behind it in a muted column. One number per cell; secondary facts go in the row's hover title or on the page it opens, never joined into the row with "·". Example: By area on an artifact's page reads `Payments ▬▬▬ 9 · 18`, columns *Used it* and *Active*, and the hover says "9 of 18 active people in Payments used it this week (50%)".
- **The floor and "not observed" are said once per page,** in the footer (`.page-foot`), not on every card. They are still always said.
- **One main measure, the others behind a switch.** Where a question can be read several ways, the panel opens on one main measure, fixed in advance by what is measured (an artifact's kind, or the goal its rollout names on Rollouts and changes), never by which number moved. The others sit behind the same switch, labelled "Other views". The switch is radio buttons and CSS, so it works without JavaScript. Example: "Did it help?" on `/deploy-check`'s page opens on retry loops, the main measure for a command, and a person's own page opens on cost per session.
- **Every weekly chart shows the organization's changes** as a solid line at their week with a filled label above the plot: rollouts, recorded changes, hand entries and an artifact's first week (`ui.ChartMark`, drawn by `web/charts_marks.go`). The label is the short name ("acme-review", "Team event: deploy chec…"), and a recorded change says what changed ("deploy-check changed", "org CLAUDE.md changed"); several changes in one week share a line and a label ("acme-standards changed +1"); the tooltip for that week names each change in full. The event color (`--event`, near-black, near-white in dark mode) is used for nothing else, so a change never reads as a series; an artifact's first week uses the accent ("first use"). Labels that would collide step to a second row, and the browser fits each label to its text once the chart's scale is known. Example: the W15 line on any Acme chart reads "acme-standards changed +1", and its tooltip lists "7 Apr · acme-standards.md (rule or instructions file): Build and test through make" and "7 Apr · Claude Code 2.1.94 reaches Platform and Payments". Claude Code releases stay on the Timeline's own lane: on every chart they would mark most weeks. A person's own page is the one exception, and it marks a version only when most of their sessions moved onto or off a version that reads less from cache across the organization ("2.1.89" in W14 on the invented engineer's page).
- **Pages, not modals.** Every drill-down is an addressable page (`/measure/{key}`, `/artifacts/{kind}/{name}`, `/delivery`); a Back action and browser back return to the previous view.

## 1. Overview `/`

Top bar, on every screen: the crumb, the week picker, the data picker and the database size. Every part of the crumb but the page itself is a link: on `/artifacts/command/deploy-check`, *artifacts* opens the list and *command* the list filtered to commands. On a demo the data picker reads "Invented data · Acme", and its tooltip says nothing on the page is a finding; that is the demo's only marker, so no box sits over the page.

The page is a grid of **widgets** the owner picks. Each widget is one registry entry (`internal/app/ui/widgets.go`): an ID, a title, a one-line definition, the sizes it can take and a build function over the read ports. **S** is a third of the row, **M** half, **L** the whole row; a measure is a compact number at S, a card with its sparkline at M and its 12-week chart at L.

**Customize** (top right) opens a panel that lists the widgets on the page — reorder, resize S/M/L, remove — and a gallery to add more. **Save** writes one JSON list of `{id, size}` to the settings table (`overview_layout`, via `POST /api/settings/overview`, admin token, audited), so the layout is the same in every admin browser. An unknown ID, a repeated ID or a size the widget cannot take is refused; a broken stored value draws the default.

The **default layout** opens with **This week**, a feed of stories that fired this week (empty in a quiet week), then **Numbers, 12 weeks**, *What changed*, *Artifacts this week*. *Numbers, 12 weeks* is the eight measures below as one row of small charts, each with this week's value and its volume, and each opens its own page `/measure/{key}`: twelve weeks and the breakdown behind it (Spend opens `/spend`). Example: on the Acme demo in W17, the Sessions chart reads "574" over "60 active · 11,672 turns" and opens `/measure/sessions`. Each measure is also a widget of its own in the gallery, as a number, a card or a 12-week chart. Each story in *This week* is one line linking to its page:

| Story | Fires when |
|---|---|
| Rollout stalled | an org rollout is short of everyone enrolled and gained nobody in 3 weeks |
| Installed, not used | a skill or plugin is in the context of at least the floor of people and fewer than 15% of them used it |
| Crossed the floor | an org or home-grown artifact reached the floor this week (below it last week) |
| Instructions drift | an older version of an org instructions file (`name-v1.md`) is still loaded after a newer one appeared |
| Team spend jumped | a team at or above the floor spent over 50% more than last week (from $5 or more); the model whose spend grew most is named |
| Retry storm | failed calls per 100 rose by half and by 2 points on 200+ tool calls |

A plugin's hooks run wherever it is enabled, so they are not use; only a hooks-only plugin (never loaded by anyone, such as a policy guard) is measured by the people its hooks ran for.

*What changed* reports changes, not levels: artifacts (org and home-grown) that gained or lost people since last week, the ones that crossed the floor, a home-grown name that fell below the floor (without a number), and who joined this week. The old readings cards stay in the gallery as *Readings*. The eight measures:

| Number | Beside it |
|---|---|
| Enrolled / active people | enrolled, no data |
| Sessions | turns |
| Spend | estimated share, turns |
| Commits | sessions |
| PRs merged | PRs opened, sessions |
| Cost per commit | commits |
| Failed calls / 100 | tool calls |
| Retry loops + compactions / 100 sessions | sessions |

The gallery adds, each with its volume in the note under the chart:

| Widget | Chart | Beside it |
|---|---|---|
| Numbers, 12 weeks | one row of small charts, each a link to its page | each measure's volume |
| Spend by model | stacked area, 12 weeks | turns |
| Cache hit rate | line, % of input tokens from cache | input tokens |
| Context cost | bars, spend by starting context | prompts |
| Sub-agent spend | stacked bars by agent type | sub-agent turns |
| Tool failure rate | bars, failed / 100 per tool | calls per tool |
| Permission wait | line, minutes waited; with no wait in 12 weeks, a note that waits are not measured and that the prompts people answered are on Workflow | tool calls |
| Hook time | stacked bars by hook source | hook runs |
| When the team works | weekday × hour heatmap (UTC, 4 weeks) | turns; an hour under the floor is blank, as an hour with nobody is |
| Skill adoption funnel | installed → loaded → used 2+ sessions → came back | people at each step |
| Top skills by reach | bars | share of active people |
| Skill spread | stacked bars, first-time users per week | first loads |
| Rollout progress | N of M bars per rolled-out artifact | enrolled |
| Installed, not used | loaded of installed per skill | installed people |
| Before / after an artifact | the artifact detail's dot panel (newest rollout) | n people, tool calls |
| Commits by repository | stacked bars, 12 weeks | sessions |
| What moved spend | the changes behind the cost, each with its dates: versions that read less from cache, the jump in tokens every session starts with, rollouts, recorded changes and hand entries | each change's evidence |
| Rollouts: reach and effect | each rollout's reach and its "Did it help?" main measure, then the tools nobody rolled out that spread past the floor on their own | people compared |
| Delivery by repository | merges, median merge time and reverts per repository this week | merged PRs |
| Permission denials | tool calls stopped by a permission, by week, no names | all decisions |

The last four make up the **Sponsor layout** (`ui.SponsorLayout`), the Overview for the person who pays for the tool, with spend as one small number beside them.

Names follow the floor: a home-grown skill, sub-agent, MCP server or hook source below the floor is drawn as `other`. *Installed, not used* names a home-grown artifact only once five people load it: being installed for five is not enough, since the few who do load it would be the ones it names.

Below: `Data as of` (last rollup), and a health line: last hook, last OTLP batch, last git sync, last pricing sync, errors in 24 h. Empty state: "No session yet — invite a developer from Settings → Developers." Link to the invite group; no shared token.

## 2. Artifacts `/artifacts`

One row per artifact for the week: `artifact | kind | scope | people this week | share of active | 12 weeks` (the last a small trend line). Click a column head to sort by name, kind, people or share; click a row for the artifact's page.

The scope is one of four labels:

- *Org*: the name matches the organization's patterns in Settings (`acme-review`, `jira`).
- *Home-grown*: made inside the organization and not on that list (`deploy-check`).
- *Third-party*: a public tool, matched by the third-party patterns in Settings (`github`, `sentry`). It is a label only: the floor treats it like a home-grown name, so a third-party tool fewer than five people use is still `other`.
- *Built-in*: Claude Code's own commands and subagents (`/review`, `Explore`).

The filters are *Org and home-grown* (the default), *Org*, *Home-grown*, *Third-party*, *Built-in*, *Dead* (no use in four weeks) and *All*, plus a search by name or kind. A home-grown row below the floor is folded into `other`, never hidden silently.

Two tabs sit above the list: *All artifacts* and *Rollouts and changes*.

### Rollouts and changes `/artifacts/rollouts`

The organization's own record of what it rolled out and what it changed. Claude Code reports which skill, rule file or CLAUDE.md a session loaded, never what the file said, and never which managed settings it ran under, so when someone edits one nothing in the data moves: a change exists only once a person records it here. Each entry draws a line on the weekly charts and on the Timeline.

1. **Rollouts:** artifact and kind, since when, *who decided* ("the organization" or "teams chose it"), *what should improve*, note; Edit and Delete on live data. Who decided sets how spread reads: for a rollout it is reach, for a team's choice it is a vote.
2. **Changes to what people already use:** when, what changed (an artifact, *the organization's CLAUDE.md*, *the managed settings*, or *CLAUDE.md in* a repository), the change in a few words, what should improve. Example: "7 Apr · deploy-check (command) · Added a staging smoke test step".
3. **Two forms**, side by side, with plain labels. *Register a rollout*: artifact, kind, since, who decided ("The organization rolled it out to everyone" or "Teams picked it up themselves"), what should improve, note. Saving an artifact and kind that is already registered replaces its row. *Record a change*: what changed, then the artifact and kind or the repository, when, the change, what should improve, note.

**A change's page** (`/artifacts/rollouts/{id}`, linked from the change's title, its dot on the Timeline and "Did the change of 7 Apr help?" on the artifact's page) asks **Did the change help?**: the same people's sessions the change touched, in the four weeks before it against the weeks after it (up to four, and never past the week on screen), the change's own week left out. The numbers on top: when it changed, the measure it should improve, and the people compared ("13 · W09 to W12 before, W14 to W17 after"). The panel is the artifact page's switch over the five measures, and under each measure's numbers sits the check: the same people's other sessions in the same weeks, before and after. Example, the Acme change to `/deploy-check` on 24 March: "In sessions with deploy-check: 4.7 failed calls per 100 tool calls after the change, 7.4 in the four weeks before" over "Their other sessions in the same weeks: 9.4 after, 8.8 before (+8%)": the other sessions did not fall, so the weeks are not what moved it. Had they fallen as much, the change would not be the reason. Which sessions a change touched:

- *An artifact:* the sessions that loaded it.
- *A repository's CLAUDE.md:* the sessions that committed to that repository, the only ones known to work there. The ⓘ says that sessions which read or planned without committing count on neither side.
- *The organization's CLAUDE.md* and *the managed settings* (an environment variable or a permission, such as turning on tool search): every session. There is nothing to check against, and the line under the numbers says so: a release or another change in those weeks moves the number too. The same line shows when the people a change touched have no other sessions, as with a rule file every session in their repositories loads (Acme's `acme-standards.md`).

Example, the Acme change to the managed settings on 31 March, which turned tool search on behind the gateway: "In all sessions: 29K tokens at the start of a session after the change, 58K in the four weeks before" (−50%), with nothing to check against. Its *cost per prompt* goes up over the same weeks, $0.07 to $0.08: the weeks before end as the caching bug starts, and a session that reads its start from the cache pays little for it. That is why the main measure is the one recorded with the change, never whichever moved.

A change whose weeks after have not come yet says so; fewer than five people on both sides draws nothing; another change in the same week raises the two-changes warning.

*What should improve* picks the measure the artifact's "Did it help?" opens on: *The usual for its kind* (retry loops for a skill, a command or a rule file, failed calls for the rest), *Fewer retry loops*, *Fewer failed calls*, *Fewer compactions*, *Lower cost per prompt*, *Smaller starting context*, or *Something Cardo Flash can't see*. The forms suggest names only where a screen would name them: the organization's own artifacts and Claude Code's built-ins always, anything else once five people used it this week, and repositories once five people worked in them. On a demo the forms show disabled, with one line saying they work on the live data: a write never lands in a demo.

The adoption figures behind each row are still computed but no longer drawn on this page: loaded of installed, used in two or more sessions, kept over four weeks, new this week. They are in `/api/artifacts` and the MCP tools, from `internal/app/adoption.Adoption`, which applies the floor inside it.

## 3. An artifact's page `/artifacts/{kind}/{name}`

From the top:

At the top right, **Record a change** and **Register as a rollout** (or **Edit the rollout**) open Rollouts and changes with the form filled in for this artifact.

Under "Did it help?", a link for each recorded change opens its own page ("Did the change of 24 Mar help?").

1. **Two numbers:** the week it was first used (or its rollout date), and the people using it this week out of the active (on the Acme demo, `/deploy-check` reads "22 of 60 active (37%)"). When a change to it is recorded, **Last changed** sits between them: the day and the change in a few words.
2. **Who uses it, by week:** people per week, with the first week and the organization's changes drawn on it and the median as a dashed line. The week-by-week table is folded under it.
3. **By area:** a breakdown, *Used it* against *Active* per area, never by person. For an instructions file named with versions (`style-v2.md`, `style-v3.md`), **Which version each area loads** sits beside it: areas as rows, versions as columns. Claude Code reports a file by its path alone, never a version or what it says, so the panel shows only where an organization puts the version in the name. Acme's standards rule keeps one name, as most do, and an edit to it is a recorded change.
4. **Did it help?** One switch over five measures: retry loops per 100 sessions, failed calls per 100 tool calls, compactions per 100 sessions, cost per prompt, and tokens every session starts with.
   - **How the two sides are made.** For most artifacts, the same people's sessions with the artifact against their other sessions in the same weeks, pooled over at least five people (eight weeks up to the week shown). Example: "In sessions with deploy-check, 1.7 retry loops per 100 sessions. In the same people's other sessions, 3.2." An instructions file loads in every session, so it has no "without": it gets each person's weeks before their first load against the weeks after, with the caveat that learning and upgrades also explain a change, and a warning when another change landed the same week.
   - **The main measure** is fixed by kind: retry loops for a command, a skill or an instructions file; failed calls for anything else. A rollout's goal (*What should improve*, on Rollouts and changes) overrides it. Starting tokens can only be the main measure for an instructions file, since with and without in the same weeks start from the same context.
   - **When the goal is something Cardo Flash cannot see**, no measure is main. Cardo Flash knows an artifact only by its name and kind, so this comes from whoever registered the rollout: Acme says acme-review is for better reviews. One line says so and points to merges and reverts on Delivery: "Cardo Flash does not see what acme-review is for, so these are side effects." Why sits behind its ⓘ.
   - The panel states the two numbers and who they come from ("Same 22 people, same weeks: W10 to W17"), never whether the difference is good enough: that is the adoption owner's call. How the two sides were made sits behind an ⓘ beside the sentence, as on the person's page. A measure with too few people says so instead of showing numbers.

If the artifact is below the floor, the page shows `other` and the aggregate, not the name.

## 4. Spend `/spend`

1. **Spend by week**, with the organization's changes drawn on it.
2. **Where it goes, by area:** a breakdown, area then its teams of five or more, with *Spend* and its change on last week, *Cache read* and *Model calls* as the volume.
3. **Share of input read from cache, by Claude Code version:** one line per version by week; this week's numbers per version are folded under it.
4. **Tokens every session starts with:** one median line by week; this week by set of MCP servers called is folded under it.
5. **By model:** share of spend, with model calls as the volume.

Spend per commit by repository is on Delivery.

## 5. Friction `/workflow`

Its title says what it answers: "Where sessions get stuck". Tools and steps, never teams: a team's failure rate would rank its people.

1. **Repeated failures:** retry loops by week, then a breakdown *by tool and repository* with sessions as the volume. "repository unknown" sits muted at the bottom.
2. **Permission friction:** tool calls stopped by a permission, by tool, with the permission prompts a person answered in a line under it. How long people waited is not measured: only a machine an older release enrolled with the permission hook adds its waits to that line. A tool fewer than five people had stopped folds into "other (below 5 people)", as hook names do: an MCP tool names its server, and a home-grown server can name the one person who runs it.
3. **Hook time:** time hooks added, by plugin, with runs as the volume. Shown only in a week when hooks ran.

## 6. Delivery `/delivery`

Per repository, never per person.

1. **This week, as numbers:** pull requests merged (of opened), median time to merge (over merged), reverted as a count ("2 of 31"), Claude-assisted share of commits, cost per commit.
2. **Two weekly charts** with the organization's changes drawn on them: *Pull requests each week* (opened and merged) and *Hours to merge* (the median). A week with nothing merged has no point rather than a zero.
3. **By repository:** commits with a bar, then *Merged*, *Median merge*, *Reverted*, *Cost / commit* and *Claude-assisted*, one number per cell. A repository fewer than five people worked in that week folds into "other repositories", drawn muted at the bottom with no median, since medians do not add up. A named repository's 12-week line reads 0 for any week fewer than five people committed there, as for a week with no commits.

Without a git adapter, the counts come from Claude Code alone. The page then says so, every merge figure reads `—` "not observed", and a line explains why there are no charts. A repository with no merged pull request shows `—`, not `0%`.

## 7. Timeline `/timeline`

The one page that puts Anthropic's changes and the organization's own on one line, and says what each of the organization's did.

1. **What changed, and when:** the quarter as a picture, in four lanes.
   - *Claude Code* holds the versions that reached most active people. A version the Spend page finds reading clearly less from cache than every other is drawn in red, and the Spend page's sentence sits under the picture. On Acme, where the demo plants a cache effect on real release numbers, 2.1.89 and 2.1.94 are red, and the line reads "Read less from cache: 2.1.85, 2.1.89, 2.1.92, 2.1.94 · 29% cached over 1.9B input tokens, against 80% for every other version over 9.6B".
   - *Rollouts* and *Changes* are the organization's record from the Artifacts page. A change's label is only what it changed ("deploy-check", "settings"), since its lane says it is a change.
   - *Hand entries* are other events someone typed in, such as a team event.

   A ring marks a week with two changes. Each label sits right above or right below its dot, whichever is free, and is cut short only where both are taken. Click a rollout or a change to open its page.
2. **Rollouts, changes and hand entries:** the same changes as a table, a recorded change with what it changed above its title. *What the data says*:
   - for a rollout, how many people used it in the week on screen, and under it the measure its page opens on, in sessions with it and the same people's other sessions ("cost per prompt: $0.07 without it, $0.06 with it (−20%)");
   - for a change, that measure in the four weeks before it and the weeks after, then the check ("failed calls per 100 tool calls: 7.4 before, 4.7 after (−37%)", then "their other sessions: 8.8 before, 9.4 after"), or "nothing to check against" for one that touches every session;
   - for a hand entry, "no judgement".

   Under it, the form for a hand entry, with Delete beside each entry on live data; on a demo the form shows disabled. One line points to Rollouts and changes for a change to a skill, a rule file, a CLAUDE.md or the managed settings, so it links to what changed.
3. **Claude Code versions, week by week:** folded. Versions are kept out of the two-changes warning, since Claude Code ships most weeks and the warning would fire every week.

## 8. Settings `/settings`

- **Server:** public URL, server id, look (`classic|studio`), admin token (rotate; shown once), "enroll open" toggle. The admin token is separate from developer enrollment.
- **Developers:** create a one-time invite with a label; list state (active/used/expired/revoked), creation and expiry; revoke an unused invite. The raw invite is shown once; only its SHA-256 is stored. The table says an invite was used, never by whom. A spent invite gets the script that runs only `--me` and `--remove`.
- **Teams:** upload `email,team` CSV (rows read, hashed, matched, not enrolled) and a table of **team totals**: each team label and how many people carry it. No code, no last seen, no row per person.
- **Floor and retention:** floor (default 5, minimum 5), retention days (default 90).
- **Artifacts:** `org_artifacts` patterns, `third_party_artifacts` patterns (public tools labelled *Third-party*; empty uses the default list, `github`, `sentry`, `slack` and others; an invalid pattern is refused). Rollouts and changes are recorded on Artifacts › Rollouts and changes, hand entries on the Timeline; this group links to both.
- **Costs:** source (`bundled|openrouter`), last sync with **Sync now**, stale badge, and a note that OpenRouter sync is one request to a public price list, made at start and on **Sync now**.
- **GitHub:** token (write-only), repositories, commit source (`otel|git`), last sync with **Sync now**; nothing syncs on a timer. OTel counts are shown when the adapter is off.
- **Personal pages:** how a person gets and replaces their own link. Nothing here makes, lists or opens one: the enroll command prints the link on the person's machine, and `enroll.sh --me` there replaces it. Only hashes are stored.
- **Danger:** export DB (`VACUUM INTO`), uninstall instructions.

Every change is written to `settings_audit`; secrets are shown as `set` / `not set`, never revealed.

## 9. Private page `/me#t=<token>`

Remote by default: the server holds the data, so the page reads from it. The shell carries no data; the token is in the URL fragment (never in access logs) and is sent to `/api/me` in an `Authorization` header. HTTPS is required off-LAN; the token is stored hashed and can be revoked.

- **Own week, eight numbers:** sessions, spend ("partly estimated" when some came from token prices), commits, PRs, failed calls per 100, retry loops (a count, with the sessions behind it), compactions per session, and tokens at session start per session ("78k"). Each one against the person's own 8-week median, never against other people.
- **Your last 8 weeks:** a switch over four of their own weekly lines. It opens on **cost per session**: every session has one, it is in money, and what moves it can be drawn on it. The other views are tokens at session start, compactions per session, and failed calls per 100 tool calls. Each line has the person's own median as a dashed line, a sentence with the week against it ("$11.80 per session in W17 · your own median $11.54"), and the volume under the chart ("3 sessions this week"). How the line is made sits behind an ⓘ beside the sentence. A week with no sessions, or only unpriced models, has no point rather than a zero. Retry loops stay a number, not a line: one person gets stuck about once a week, so their line would be flat.
- **One suggestion at most,** and only one of two kinds: something at least five people in their own area use ("9 people in your area (Payments) use deploy-check. You have not tried it yet."), or one of the organization's own, used by at least five people ("20 people here use acme-review, one of the organization's own."). Never an instructions file (a repository loads it, not a person) and never Claude Code's own commands and subagents. When nothing fits, there is no suggestion. No catalog, no score.
- **Who opened this page:** the last ten opens, with "you" or "admin".
- Footer, one line each: what is stored ("Counts and names only; never prompts, code, paths or email.", the full list behind an ⓘ), a link to **What we don't collect** (`/not-collected`, open without the admin token: rankings, spend per engineer, a team median, hours saved, how much work is planned first, and what is shown instead of each), and the command that takes it off the machine, `curl -fsSL "<this server>/enroll.sh" | sh -s -- --remove` (the server keeps what it already received).

The page carries few words: each number and line says what it is, and the why (how the token stays out of logs, how a line is made, the one-suggestion rule, what `--remove` restores) sits behind an ⓘ beside it.

The private page's numbers and lines arrive from `/api/me` after the page loads: the lines as HTML (`trends_html`), so the page and the demo render them from one template block.

**On a demo,** the admin opens `/demo/me`: the same page, rendered on the server for one invented engineer the demo names (Acme's is person 17, in Payments), its subtitle saying so ("Private · one invented engineer") and an Overview button beside the week. Anywhere else, live data or imported transcripts, `/demo/me` does not exist (404): there a person's page opens only with their own link.

## API

| Method | Path | Returns |
|---|---|---|
| GET | `/api/overview?week=` | eight numbers + sparklines + health |
| GET | `/api/artifacts?week=&filter=` | artifact rows |
| GET | `/api/artifacts/{kind}/{name}?weeks=8` | reach, by area, versions by area, and "Did it help?" with every measure and its volume |
| GET | `/api/measure/{key}?week=` | one measure's 12 weeks and its breakdown |
| GET | `/api/delivery?week=` | per-repo delivery rows |
| GET | `/api/enrollments/summary` | enrolled, active, unassigned counts only |
| GET | `/api/teams/roster` | each team label and its number of people, nothing per person |
| GET | `/api/rollouts` | rollout table rows |
| POST | `/api/rollouts` | add or edit a rollout row |
| DELETE | `/api/rollouts/{artifact}/{kind}` | delete a rollout row |
| GET | `/api/me` | one person's own figures, and their weekly lines as HTML in `trends_html` (Authorization header) |
| POST | `/v1/me` | a new link to the caller's own page, for the key their machine kept at enrollment (Authorization header); not an admin route |
| POST | `/api/settings/{group}` | writes settings (token auth, audited); group `overview` takes `overview_layout` |
| GET | `/artifacts/rollouts` | Rollouts and changes; `?form=rollout&artifact=…&kind=…` or `?what=artifact&artifact=…&kind=…` fills a form |
| POST | `/api/timeline`, `/api/timeline/delete` | adds or deletes a hand entry or a recorded change (audited). A change sends `what` (`artifact` with `artifact` and `kind`, `org`, or `repo` with `repo`) or `target` as stored (`artifact:command/deploy-check`, `claude-md:org`, `claude-md:repo:example/payments-api`), and may send `goal` |
| GET | `/artifacts/rollouts/{id}` | one recorded change: did it help? |
| POST | `/api/teams` | CSV upload, hashed on load |
| POST | `/api/pricing/sync` | one OpenRouter sync now |
| POST | `/api/git/sync` | one git sync now |
| POST | `/v1/hooks` | hook ingest (allowlist) |
| POST | `/v1/logs`, `/v1/metrics` | OTLP/HTTP protobuf ingest |
| POST | `/v1/enroll` | enrollment with token; email hashed at receipt |

Auth: admin token in an HttpOnly cookie, minted at install, printed once, and exchanged for the cookie by posting it to the `/login` form (never in an address); `/me` uses a bearer token in the fragment, sent in an `Authorization` header, so it never reaches access logs; every write is POST + token. Bind loopback by default; `--bind 0.0.0.0` requires `--token`.

## Design in the app, on the demo data

The screens are designed in the app itself, on the demo datasets, and `web/assets/app.css` is the source of truth.

1. Set `CARDO_FLASH_WEB_DIR` to the repository's `web` folder and run `cardo-flash serve`: templates and CSS are then read from disk on every request, so an edit shows on refresh. A release never sets it.
2. Seed a demo (`cardo-flash demo seed --scenario acme`) and look at every screen you touch on it, light and dark.
3. A pull request that changes a screen carries before and after screenshots of it.

## Acceptance for the UI

1. First paint < 1 s on a 1-vCPU VM with 1M rows; every page query < 200 ms; no page triggers a full scan (`EXPLAIN QUERY PLAN`).
2. No screen selects a pseudonym except `/api/me`, which resolves it from the bearer token; a test greps the handlers.
3. Every rate has its volume in the same response and the same tile.
4. Empty, one-person and 3-person states are designed, not accidental: they say what is missing and why.
5. Every screen is seen on the demo data, light and dark, and a pull request that changes one carries before and after screenshots.
6. Settings and the roster API show team totals only; a test fails if a code, full or short, appears on either, or if an admin route can make a personal link.
7. `/me`: the token is in the fragment, stored hashed, replaced from the person's own machine; `/api/me` returns rows for that token's pseudonym only.
8. The GitHub adapter shows commits, PRs, median merge time and revert rate with volumes; the token is write-only.
