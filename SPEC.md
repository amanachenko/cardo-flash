# cardo-flash — spec v0.2

**Language:** English throughout: docs, code, comments and commit messages.
**One sentence:** one binary, one SQLite file, one page — an instrument that tells one organization which of its own Claude Code artifacts are spreading, what the work cost, and whether the work got better, without watching anyone.

## What it answers

1. **Who is on the team:** who enrolled from this server, who is active, who installed but sent nothing.
2. **This week:** sessions, spend (with the estimated share named), commits and PRs, and how often the agent struggled.
3. **Which artifacts:** which of the organization's own skills, commands, subagents, MCP servers and instructions files are used, by how many people, and which are dead.
4. **Did it help:** for one chosen artifact, did the same people get better after they started using it, compared with their own weeks before.

## What it refuses

- No transcripts, prompts, code, file paths or tool parameters. Counts and names only. The server never reads a transcript on its own. The one command that does, `cardo-flash import`, is run by hand, reads only the transcript files it is given, and writes counts into a separate demo database (`demo.db`) through the same allowlist and pseudonyms as live data.
- No per-person performance view. Settings shows team totals only, never a person or their code. No rankings, no league tables.
- No "hours saved", no ROI, no per-person cost list, no external benchmark.
- Nothing the server collects leaves the network, except the answers an agent connected to `/mcp` passes to its own model provider. Two outbound calls exist, both off until the admin turns them on in Settings: a public price-list GET to OpenRouter, which carries nothing about the organization, and the GitHub sync, which reads the repositories the admin lists from `api.github.com` with the admin's token.
- No ClickHouse, Grafana, sidecar collector, migration chain, ADR set, catalog CRUD, simulator, multi-tenant, SSO. Docker is optional: `deploy/` has a Compose file, and the binary runs without it.

## Shape

- **Go 1.26+, one static binary.** Pure-Go SQLite (`modernc.org/sqlite`), UI embedded with `embed`.
- **One data file** in WAL mode. Raw events kept 90 days; weekly rollups kept forever.
- **Storage pragmas:** `journal_mode=WAL`, `synchronous=NORMAL`, `temp_store=MEMORY`, `cache_size=-65536`, `mmap_size=268435456`, `page_size=8192` before the first table; `ANALYZE` after a bulk import; `PRAGMA optimize` on close. Raw tables are `STRICT`; rollups are `WITHOUT ROWID`.
- **Ingest in the binary:** `POST /v1/hooks` (8 Claude Code hook events registered at enrollment; the permission-request, prompt, subagent-stop and settings-change events are also accepted from a machine whose settings still name them, though enrollment does not register them), `POST /v1/logs`, `POST /v1/metrics` (OTLP/HTTP protobuf). No sidecar collector.
- **Privacy:** pseudonym = SHA-256(salt + email), salt 32 random bytes hex in a 0600 file; email never stored; hook payloads pass an allowlist; an unscrubbed email-shaped value aborts the batch.
- **Floor:** a home-grown artifact name is shown only when at least `min_group_size` people (default 5, never below 5) used it that week; a team row only when at least that many people were active in it. Below the floor: artifact → `other`, team → no row. Org artifacts and Claude Code built-ins are always named.
- **UI:** an Overview built from widgets the owner picks (layout saved server-side), Artifacts (who uses each, labelled org, home-grown, third-party or built-in), an artifact's page with "Did it help?", Spend, Friction, Delivery, Timeline, Settings — plus one private `/me` page, opened only with the person's own link. `UI.md` describes each screen.

## Where the code came from

The expensive, already-tested parts (salted pseudonyms, the hook allowlist and its tripwire, the price table, retention, the five-person floor and the before/after comparison) were ported from [Cardo](https://github.com/amanachenko/cardo), a larger self-hosted project that asks the same question. [ARCH.md](ARCH.md#where-the-code-came-from) lists each piece and what changed. Cardo's ClickHouse store, Grafana dashboards, catalog and Admin API poller were not taken: they are the weight this project exists to drop.

## Architecture

```
cmd/cardo-flash/            main, flags, wiring only
internal/domain/            pure types and invariants; stdlib only
internal/app/               use cases; depends on ports, never on adapters
internal/port/              small interfaces, one per consumer
internal/adapter/http/      handlers, auth, templates
internal/adapter/sqlite/    sqlc-generated code, repositories, schema
internal/adapter/claude/    settings merge, hook allowlist
internal/adapter/openrouter/ pricing client
internal/adapter/github/    commits and PRs from GitHub (optional)
internal/platform/          config, clock, ids
web/                        embedded assets
```

**SOLID, concretely:** one package has one reason to change; a new artifact kind is a registry entry, not a new `switch` in a god service; repositories are interfaces declared in `internal/port` and implemented in `internal/adapter`; `internal/app` depends on ports, never on sqlc or HTTP; a test can replace any adapter with a fake.

**YAGNI, concretely:** no event bus, no plugin system, no CQRS, no multi-tenant, no microservices, no generic "metric framework". One binary, one database, one page. Every abstraction must have two real callers or a test that needs it.

**ORM: typed SQL, not a heavyweight ORM.** `sqlc` generates structs and query methods from `schema.sql` and `queries.sql`; generated code lives in `internal/adapter/sqlite` and is never imported by `internal/app` or `internal/domain`. Why not GORM/ent: five rollup tables have composite primary keys and window functions; both would either fight the schema or generate god-models. If relations become dynamic, `ent` is the fallback — not now.

## Enrollment and teams

- The server gets a `server_id`, an admin token and an ingest token at init. The admin token opens the page. A developer uses a one-time invite minted in Settings; `enroll.sh` enrolls only with a valid invite and embeds the server URL and id; the ingest token comes back only in the answer to the enrollment POST, so the script a link preview fetches holds no way to send data. There is no shared enrollment token and no open registration: the email is whatever the developer types, so a credential that worked twice would let anyone enroll as anyone.
- The developer runs `curl -fsSL https://<server>/enroll.sh?i=<invite> | sh`. The one-shot binary writes `~/.cardo-flash/client.json` with `server_url`, `server_id`, `enrolled_at` and `me_key` (the key that asks for a new link to the person's own page), then merges Claude Code settings. The invite is spent on the first successful enrollment. A spent invite, or no invite at all, gets a script that runs only `--me` and `--remove`.
- **One server per developer.** If `client.json` exists with a different `server_url`, `enroll` aborts and prints the current server. `--switch` backs up the old binding and enrolls to the new one; without `--switch`, nothing is written.
- **Teams are built from enrollments.** Only a pseudonym that exists in `enrollments` can be in a team. The owner assigns teams by uploading `email,team` in Settings; emails are hashed on load and matched to enrollments, never stored. A person who enrolled but sent nothing appears in the "enrolled, no data" count, not as a team row.
- The enroll POST carries the email once; the server hashes it at receipt and never logs it. The script and the binary refuse a plain `http://` server or release address unless it is the same machine (`127.0.0.1`, `::1`, `localhost`), because the email and the ingest token would cross the network unencrypted.

## Install — server (owner)

```sh
curl -fsSL https://releases.example.com/cardo-flash/install.sh | sh
```

The script, with no questions:

1. detects OS/arch, downloads `cardo-flash_<version>_<os>_<arch>.tar.gz` and its `.sha256`, verifies the checksum;
2. installs the binary to `/usr/local/bin` (or `~/.local/bin` without root);
3. creates the data dir (`/var/lib/cardo-flash` or `~/.cardo-flash`), generates `server_id`, the salt, an admin token and an ingest token, writes config;
4. installs and starts a `systemd` unit (Linux server target);
5. waits for `/healthz`, sends nothing else;
6. prints: the page URL with the admin token, the data dir, and a pointer to Settings → Developers for one-time invites.

Idempotent. `install.sh --uninstall` stops the service and removes the unit; `--purge` also deletes data.

**Acceptance:** fresh Linux server (1 vCPU, 1 GB), install ≤ 2 minutes measured, `/healthz` returns `ok`, `--uninstall` leaves no service and no binary.

## Install — developer (from the owner's server only)

`enroll`:

1. refuses a plain-`http://` server on another machine, then checks `/healthz` and refuses if the server is down or the salt is missing;
2. checks `~/.cardo-flash/client.json`; a different server aborts unless `--switch`;
3. checks the settings file: if another tool already set where telemetry goes (`OTEL_EXPORTER_OTLP_ENDPOINT`, a per-signal endpoint, or OTLP headers), it stops unless `--replace-otel`, before the invite is spent;
4. posts the email once to `/v1/enroll` with the invite; the server stores only the pseudonym and the enrollment, spends the invite, and answers with the link to the person's own page and the key the binary keeps in `client.json`;
5. backs up `~/.claude/settings.json` the first time (`settings.json.cardo-flash.bak`) and merges the telemetry env keys and the 8 HTTP hooks (1 s timeout each, each URL carrying `sid=<server_id>`). It never registers PermissionRequest: Claude Code lets that hook's answer approve or deny a permission prompt, or change the tool's input. Every key it does not own keeps its place and its bytes; a hook is replaced only when it carries this server's id (or the previous binding's), or carries no id and sits at that server's exact address. Such a hook under an event enrollment does not register is taken out. `client.json` records each env key it changed: a hash of the value written and the value before;
6. prints the diff, the server name, the link to the person's own page and a one-line confirmation;
7. `--remove` takes out the server's hooks and puts each recorded env key back to its earlier value while it still holds what enroll wrote, then deletes `client.json`. A value or key the developer changed since stays. When the result is the same JSON as the backup, the backup's bytes are written back and the backup is deleted. `--me` trades the kept key for a new page link at `/v1/me`, and the old link stops opening.

**Acceptance:** on macOS and Linux, one command → a session visible on the page within 60 seconds; `--remove` after no other edits gives back the original bytes, and after other edits keeps them; another tool's telemetry endpoint is never replaced without `--replace-otel`; a failed health check or a plain-http server writes nothing; a second server is refused without `--switch`.

## Settings — everything tunable lives here

`settings(key, value)` is the single source of truth; a `settings_audit` row records each settings change, team upload and export, with its time and new value (a secret as set or unset). The actor is always `admin`: there is one admin token, so a row says what changed and when, not who changed it. Bootstrap-only values (data dir, bind, port, salt) are not in the UI; the salt is never shown.

| Group | Keys |
|---|---|
| Floor and retention | `min_group_size` (5, minimum 5), `retention_days` (90) |
| Server | `public_url` (the address in invites and page links), `ui_design` (`classic|studio`) |
| Artifacts | `org_artifacts` patterns, `third_party_artifacts` patterns. Rollouts (`artifact, kind, arrived_at, org|chosen, note, goal`) and recorded changes (`timeline_entries` with a `target` and a `goal`) are kept on Artifacts › Rollouts and changes |
| Enrollment | One-time invites only. The admin token and `server_id` live in `config.json`; the token is rotated from Settings. One-time invites live in `enroll_invites` and are created and revoked from the UI |
| Teams | a CSV of `email,team`, hashed on upload and matched to enrollments; the CSV itself is not kept. Settings shows team totals only |
| Costs | `pricing_source` (`bundled|openrouter`), `pricing_stale_after_hours` (72) |
| Delivery | `commit_source` (`otel|git`), `git_token` (write-only), `git_repos`; saving the GitHub group sets `git_provider=github`. github.com only: GitHub Enterprise Server is not supported |
| Overview | `overview_layout` (the widgets the owner picked and their sizes) |

Secrets (`admin_token`, `git_token`) are write-only: the UI shows "set" or "not set", never the value. Invite raw tokens are shown once and stored only as SHA-256.

## Costs — OpenRouter price list

- Default `pricing_source=bundled`: a small `pricing.json` shipped with the binary, updated at release.
- `pricing_source=openrouter`: the server GETs `https://openrouter.ai/api/v1/models` when it starts and when the admin clicks **Sync now** (nothing runs it on a timer), parses `pricing.prompt` and `pricing.completion` per token (and cache read/write when present), and upserts `pricing_models`.
- The request carries no organization data and no key. Settings shows the last sync, the source, and `stale` when the table is older than `pricing_stale_after_hours`.
- Cost per turn = `input_tokens × prompt + output_tokens × completion` (+ cache prices when present), `cost_estimated=1`. If Claude Code's own cost metric is present, it wins and `cost_estimated=0`.
- A model missing from the table and from the metric leaves cost at 0 with `unpriced=1`; the UI says "unpriced models", never `$0.00`.

## Delivery — commits and PRs

- **Counts:** Claude Code's OTel carries `commit.count` and `pull_request.count` per session; store them on `sessions`. Every week shows commits and PRs, each with sessions as volume.
- **GitHub adapter in v1:** reads the organization's repos only. It stores `commits(sha, repo, pseudonym, authored_at, lines_added, lines_removed, claude_assisted)` and `pull_requests(number, repo, opened_at, merged_at, state, reverted, claude_assisted)`. The author's git email is hashed with the same salt; no names, no titles, no code. The token is write-only in Settings.
- Delivery page: commits/week, PRs opened/merged, median time to merge, revert rate, cost per commit, Claude-assisted share. Every rate with its volume; per repository, never per person.
- Cost per commit = spend / commits; if commits are absent, "not observed".

## Private page — remote, token, no data in the shell

- `/me` is a static shell with no data; the per-person token sits in the URL fragment (`/me#t=...`), so it never reaches access logs.
- The shell calls `/api/me` with an `Authorization` header carrying the token; the server hashes it (SHA-256), finds `personal_tokens.pseudonym`, and returns only that person's rollups.
- The raw token is stored nowhere; `personal_tokens` holds the hash, `created_at`, `last_used_at`, `revoked_at`, and the hash of the machine key. Nothing in Settings makes, lists or opens a link: the enroll command prints it once on the person's machine, and `--me` there replaces it.
- The server is reached over HTTPS (Caddy in the Compose setup, or the organization's own proxy); enroll refuses plain `http://` except on the same machine.
- A token is a bearer capability: anyone who has the link sees that page, so the person can replace it with `--me` and the old link stops opening. The operator can read the database anyway; the promise is that no manager's screen shows one person's figures.

## Metrics — exact definitions

| Metric | Definition | Volume shown beside it |
|---|---|---|
| Active people | distinct `pseudonym` with ≥1 session in the week, `actor_kind='person'` | — |
| Enrolled, no data | enrollments with no session in the week | enrolled |
| Sessions | count of sessions in the week | — |
| Spend | `sum(cost_usd)`; estimated share = `sumIf(cost_usd, cost_estimated=1)/sum(cost_usd)`; zero with tokens = "unpriced models" | turns |
| Commits / PRs | `sum(commits_count)`, `sum(prs_count)` per week | sessions |
| Cost per commit | spend / commits | commits |
| Failed calls / 100 | `100 × failed_calls / tool_calls` | tool calls |
| Retry loops / 100 sessions | runs of ≥3 consecutive failed calls of one tool in a session | sessions |
| Compactions / 100 sessions | `100 × compactions / sessions` | sessions |
| Time to merge | median hours from `opened_at` to `merged_at` | merged PRs |
| Revert rate | reverted / merged PRs | merged PRs |
| Artifact reach | distinct people who loaded the artifact in the week | active people |
| Artifact spread | `people / active_people` | active people |
| Did it help: with and without | per person: their sessions with the artifact against their other sessions in the same 8 weeks, pooled over at least the floor of people; one main measure, by the artifact's kind (retry loops for a command, skill or instructions file; failed calls / 100 otherwise) or by its rollout's goal | sessions or tool calls, people |
| Did it help: before and after | instructions files only, since they load in every session: per person, 4 weeks before first load vs 4 weeks after, with the caveat that learning and upgrades also explain a change | sessions, people |

Rules: every rate carries its volume; a signal nobody collected renders "—" and "not observed", never `0`; `cost_estimated` is named wherever a total mixes estimated and counted money.

## Design — in the app, on the demo data

Screens are designed in the app itself on the demo datasets, and `web/assets/app.css` is the source of truth. The steps are in `UI.md`, "Design in the app, on the demo data".

## Acceptance for v0.2

1. Server install ≤ 2 min; one-time invite enroll ≤ 60 s to first stored event; a second server refused without `--switch`.
2. 3 people × 2 weeks: DB ≤ 300 MB; every page query ≤ 200 ms; rollup rebuild ≤ 5 s.
3. 10M raw rows: every page query ≤ 300 ms with the shipped indexes; no full scan on a page.
4. Invariants proven by tests: an email marker never reaches storage; a prompt marker never reaches storage; 3 people using a home-grown artifact show `other`; 5 show the name; a team of 3 has no row.
5. Settings: every key in the table above is editable (secrets write-only) and every change writes a `settings_audit` row.
6. Pricing: a bundled table works offline; an OpenRouter sync updates the table, and a failed sync keeps the old one marked `stale`.
7. Delivery: commits and PRs show with volumes; cost per commit says "not observed" when commits are absent.
8. Every screen has been seen on the demo data, light and dark; a change to a screen carries before and after screenshots.
9. The GitHub adapter is in v1: a seeded repo shows commits, PRs, median merge time and revert rate; the token is write-only and never logged.
10. Teams: the CSV assigns; Settings and `/api/teams/roster` show team totals only, and a test fails if either shows a code.
11. `/me`: the token is in the fragment, never in access logs; stored hashed; revocable; `/api/me` returns only that person's rows.

## Non-goals for v1

A performance view of people (the admin sees team totals only); per-person cost ranking; multi-org; SSO; Windows server; TLS termination (a reverse proxy is the owner's choice); importing transcripts into the live database; model-switch cost; a plugin system.

## References

- Entities and storage: `ENTITIES.md`
- Screens and API: `UI.md`
- The long version this learns from: [Cardo's vision](https://github.com/amanachenko/cardo/blob/main/docs/vision.md), [Cardo's architecture](https://github.com/amanachenko/cardo/blob/main/docs/design/architecture.md)
