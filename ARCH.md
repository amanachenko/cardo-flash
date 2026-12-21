# cardo-flash — architecture

One sentence: one binary, one SQLite file, one page. Where this file and the code disagree, one
of them is wrong and gets fixed.

## Package map — and each package's one reason to change

```
cmd/cardo-flash/            main, flags, wiring only            <- a flag, subcommand or wiring change
internal/domain/            pure types; stdlib only             <- the entity model (ENTITIES.md) changes
internal/port/              small interfaces, one per consumer  <- a use case needs a new capability
internal/app/               use cases, on ports                 <- the product answers a new question
internal/adapter/http/      handlers, auth, templates           <- the UI/API surface changes
internal/adapter/sqlite/    schema, sqlc code, repositories     <- the storage shape changes
internal/adapter/claude/    settings merge, hook allowlist      <- Claude Code's settings/hooks change
internal/adapter/openrouter/ pricing client                     <- OpenRouter's API changes
internal/adapter/github/    commits and PRs                     <- GitHub's API changes
internal/platform/          config, clock, ids (incl. pseudonym) <- the runtime environment changes
web/                        embedded assets                     <- the design changes
```

**Dependency rule:** `domain <- port <- app <- adapters <- cmd`, and nothing points back.
`internal/domain` imports stdlib only. `internal/port` imports domain only. `internal/app` imports
domain and port — never an adapter, sqlc, SQL, HTTP or a concrete clock. Adapters implement the
ports and import domain; `cmd` wires adapters into ports. Enforced today by
`grep -R "internal/adapter" internal/app internal/domain` (must print nothing); an import-rule test
joins when a second enforcement point exists.

**SOLID, concretely:** *S* — the table above is the list of reasons to change, one each. *O* — a new
artifact kind is a row in `artifact_loads.kind` and a registry entry, not a new `switch` in a god
service. *L* — every adapter is substitutable at its port; the app tests run on fakes. *I* — the
ports are the list below, one per consumer; there is no `Store` with twenty methods. *D* — app and
adapters both depend on the port abstractions; nothing depends on a concrete store.

**YAGNI:** no event bus, no plugin system, no CQRS, no multi-tenant, no microservices, no generic
metric framework, no `utils` package. Every abstraction must have two real callers or a test that
needs it.

## Ports and their consumers

| Port | Consumer | Note |
|---|---|---|
| `Clock` | any use case that windows or ages data | nothing outside `internal/platform` calls `time.Now` |
| `SessionReader` | session detail page, `/me` session list | raw rows: older than retention returns nothing |
| `SessionWriter` | hook + OTLP ingest (`/v1/hooks`, `/v1/logs`) | one method per batch; raw tables only |
| `ArtifactReader` | Artifacts screen, artifact detail | the floor is applied by the caller, never in the reader |
| `RollupReader` | Overview, Delivery, `/me` (one person only) | reads weekly rollups |
| `EnrollmentStore` | enroll endpoint, team CSV + roster, Overview summary | email hashed before `Enroll` ever sees it |
| `SettingsStore` | every tunable consumer, Settings screen | `Set` writes `settings_audit`; secrets as `set`/`unset` |
| `PricingSource` | pricing sync, turn-cost estimation | bundled table default; OpenRouter is the one allowed GET |
| `GitSource` | delivery sync (`git_provider`) | hashes author emails with the ingest salt |

## sqlc layout

```
sqlc.yaml                            run `sqlc generate` from the repository root
internal/adapter/sqlite/schema.sql   the one definition of the shape (from ENTITIES.md)
internal/adapter/sqlite/queries.sql  typed SQL, five starter queries: Overview, ArtifactReach,
                                     BeforeAfter, Delivery, EnrollmentsSummary
internal/adapter/sqlite/*.go         generated (db.go, models.go, querier.go, queries.sql.go)
```

Generated code is never hand-edited and never imported outside `internal/adapter/sqlite`. Schema
changes go in `schema.sql` first, then `sqlc generate`; determinism is checked by rerunning
generate and diffing (must be empty). **Pitfall, proven on sqlc 1.31:** `queries.sql` must be pure
ASCII — an em-dash in a comment breaks the SQLite lexer's UTF-8 handling and the query fails to
parse with token fragments. The storage pragmas (WAL, `synchronous=NORMAL`, `page_size=8192`, ...)
are applied at open time, before the first table; they cannot live in a schema file.

## Fake strategy

One fake per port, defined beside the test that needs them (`internal/app/app_test.go` today),
returning fixed data. App tests run with no sqlite, no files, no network and no real clock — if one
ever needs a database, the dependency rule is broken. Fakes promote to a shared test helper only
when a second test file needs them; there is no `testutil` package on one caller.

## Where the code came from

Several packages were ported from [Cardo](https://github.com/amanachenko/cardo), a larger
self-hosted project that asks the same question, rather than written again. Each row names the path
in Cardo as it was when the code was ported, and what changed. "Verbatim" means the file was copied
with its tests; "adapt" is the change; "leave" was deliberately not taken.

| Cardo path | Verbatim | Adapt | Leave |
|---|---|---|---|
| `internal/pseudonym/pseudonym.go`, `identity.go` (+ tests) | `Hasher` (hex salt >= 32, normalization, 0x1f separator, redacted `String`), `ForEmail`, `MinSaltLen` | lands in `internal/platform/pseudonym`, package name kept; ENTITIES.md carries no salt-version column — keep the `version` argument, source it from settings | — |
| `internal/pseudonym/scrub.go` (+ `scrub_test.go`) | the `Scrubbed` sealed-type pattern, `ErrIdentityLeak` tripwire, "write back what the source sent" | rewrite `Scrub` against hook/OTLP payloads — cardo's `source.Record` and its organization and terminal fields do not exist here | the extra identity fields |
| `internal/directory/directory.go` | `Parse`, `Preview`, `Problem`, `BelowFloor` (stdlib + pseudonym only) | `Hash` writes `enrollments.team` labels — a team is a label on an enrollment, not a directory table | — |
| `internal/pricing/pricing.go` | `Price`, `Table`, `Resolve`, `normalize`, `Cost` — model-name resolution incl. date-suffix stripping | `Load()` becomes a `PricingSource`: bundled `pricing.json` embedded in the binary (default) + the OpenRouter adapter; `cost_estimated`/`unpriced` surface on `turns` | the `overridePath()` cache-dir escape hatch (sources are settings-driven) |
| `internal/retention/retention.go` | the contract: `Report`, dry run, `days=0` keeps everything and says so | rewrite as `DELETE` over SQLite raw tables by cut-off; rollups are never deleted | TTL `ALTER`s, stored-silver refreshers, the ClickHouse `EffectiveWindow` query (reads `settings` instead) |
| `internal/launcher/ports.go` | `BusyPorts`, `WaitHTTP`, `portOwnerCommand`/`portOwner` (stdlib only) | comments drop the Docker assumption | — |
| `internal/launcher/securefile_unix.go` | `RestrictFile` (0600) for salt, tokens, `client.json` | copied as is; `init`, `enroll` and `service` call it for every secret file | `securefile_windows.go` (Windows server is a non-goal) |
| `internal/launcher/readback.go` | the probe-marker read-back shape: send, read back, delete | the read-back proves a real SQLite write/read through `/healthz`, not an open port | ClickHouse counting and session-row scraping |
| `internal/launcher/steps.go` | `Meta`/`Result` + one ordered step list feeding CLI and tests | the step model for `install.sh`'s stages (detect, download, verify, install, init, service, health) | Docker/ClickHouse/Grafana/collector steps (`stepStack` et al.) |
| `internal/launcher/server_teams.go` | CSV upload + hashing flow | matched to `enrollments` (`AssignTeam`): hash the email at receipt, match, never store | the ClickHouse-backed `teamsView` and console rendering |
| `sql/clickhouse/018_gold_enablement_review.sql` | floor semantics (`min_group_size` -> `other`), weekly team sizing, `first_week`, loops = >= 3 consecutive failed calls of one tool with nothing in between, rates with volume | rewrite as SQLite queries over the rollups — `queries.sql` holds them (before/after windows are computed on the week's Monday, per `BeforeAfter`) | the ClickHouse dialect; the cohort/version-staleness/cache views the four questions do not ask |
| `deploy/managed-settings/managed-settings.json` | the hook event names, of which `enroll` registers eight of twelve, and the `env` block field list — the shape `enroll` merges | URL points at the cardo-flash server; the merge runs in Go (`internal/adapter/claude`) at enroll time | `local-evaluation.json`; managed-settings deployment |
| `deploy/collector/config.yaml` | the `keep_keys` hook allowlist (pinned field list) and the no-email tripwire (refuse the batch when an email-shaped value survives) | enforcement moves into the Go ingest path | the collector itself — no sidecar; it is the weight this project drops |
| `test/collector_test.go` | the pinned-in-two-places allowlist test and the `contentMarkers` pattern | becomes Go tests over the merged settings + fixture POSTs to `/v1/hooks` | live tests against the reference stack |
| `test/invariants_test.go` | the no-transcript check (no transcript path in any source) and the no-email check (behavioral: run the pipeline with an email in the payload, scan every stored byte) | point them at SQLite storage | `recordingStore` (a recording fake or in-memory sqlite instead) |

**Not taken at all:** the ClickHouse store and SQL, Grafana dashboards, the console UI, the
catalog, `internal/madeup`, the Admin API poller, the ADR set. The table above says
where each copied piece landed.

## Rejected alternatives

- **GORM / ent.** Five rollup tables with composite primary keys plus window-shaped queries would
  fight either ORM or generate god-models. sqlc gives typed SQL and generated structs that stay
  inside one adapter package. If relations ever become dynamic, `ent` is the fallback — not now.
- **Event bus.** One binary, synchronous HTTP handlers, one writer. A bus adds ordering questions
  and indirection with no second consumer; every abstraction needs two real callers first.
- **CQRS.** One file, one writer, one reader, one process. Separating read and write models would
  double the schema to serve a page that must answer in 200 ms from a 300 MB database.
- **A god `Store` interface.** A twenty-method `Store` hides the dependency surface and forces every
  consumer to depend on all of it. One interface per consumer, in `internal/port`, is the whole
  point of the ports layer.
- **A `utils` package.** A helper lives beside its one consumer; a shared dumping ground is a
  package with no reason to change and every reason to rot.
