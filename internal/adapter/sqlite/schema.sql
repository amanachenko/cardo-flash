-- cardo-flash storage, from ENTITIES.md one to one.
--
-- One SQLite file, WAL mode. The pragmas (journal_mode=WAL, synchronous=NORMAL, temp_store=MEMORY,
-- cache_size=-65536, mmap_size=268435456, page_size=8192) are set by the adapter at open time
-- before the first table is touched - page_size cannot live in a schema file.
--
-- Raw tables are STRICT (SQLite >= 3.37) and kept 90 days; rollups are WITHOUT ROWID and kept
-- forever. `ANALYZE` runs after a bulk import; `PRAGMA optimize` runs on close. This file is the
-- only definition of the shape; sqlc generates the Go code from it and from queries.sql.

-- ---- Raw tables (kept 90 days) ------------------------------------------------------------

CREATE TABLE IF NOT EXISTS sessions (
  session_id    TEXT PRIMARY KEY,
  pseudonym     TEXT NOT NULL,
  team          TEXT,              -- copied from the enrollment at rollup time
  started_at    INTEGER NOT NULL,  -- unix seconds
  ended_at      INTEGER,
  app_version   TEXT,
  actor_kind    TEXT NOT NULL,     -- 'person' | 'service'
  workflow      TEXT,              -- service runs only
  source        TEXT NOT NULL,     -- 'otel' | 'hook'
  commits_count INTEGER NOT NULL DEFAULT 0,  -- claude_code.commit.count
  prs_count     INTEGER NOT NULL DEFAULT 0   -- claude_code.pull_request.count
) STRICT;

-- OTLP counter datapoints, deduplicated by (session_id, metric, timestamp). The exporter retries
-- a batch after a transient transport failure; without this identity the session counters would
-- add the same datapoint twice.
CREATE TABLE IF NOT EXISTS session_metrics (
  session_id TEXT NOT NULL,
  name       TEXT NOT NULL,
  ts         INTEGER NOT NULL,
  value      INTEGER NOT NULL,
  delta      INTEGER NOT NULL,  -- 1 when the datapoint is a delta, 0 when cumulative
  PRIMARY KEY (session_id, name, ts, value, delta)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS turns (
  id                 INTEGER PRIMARY KEY,
  session_id         TEXT NOT NULL,
  ts                 INTEGER NOT NULL,
  prompt_id          TEXT,
  model              TEXT,
  input_tokens       INTEGER NOT NULL,
  output_tokens      INTEGER NOT NULL,
  cache_read_tokens  INTEGER NOT NULL,
  cache_write_tokens INTEGER NOT NULL,
  cost_usd           REAL NOT NULL,
  cost_estimated     INTEGER NOT NULL,  -- 1 when priced from the table
  unpriced           INTEGER NOT NULL,  -- 1 when the model is unknown
  duration_ms        INTEGER
) STRICT;

CREATE TABLE IF NOT EXISTS tool_calls (
  id                 INTEGER PRIMARY KEY,
  session_id         TEXT NOT NULL,
  ts                 INTEGER NOT NULL,
  tool_use_id        TEXT,
  tool_name          TEXT NOT NULL,
  succeeded          INTEGER NOT NULL,
  duration_ms        INTEGER,
  is_edit            INTEGER NOT NULL,
  denied             INTEGER NOT NULL,
  permission_wait_ms INTEGER
) STRICT;

CREATE TABLE IF NOT EXISTS artifact_loads (
  id          INTEGER PRIMARY KEY,
  session_id  TEXT NOT NULL,
  ts          INTEGER NOT NULL,
  kind        TEXT NOT NULL,   -- 'skill' | 'command' | 'subagent' | 'mcp' | 'instructions'
  name        TEXT NOT NULL,
  file_kind   TEXT,            -- 'org' | 'project' | 'user' | 'builtin'
  load_reason TEXT,
  is_org      INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS context_events (
  id                 INTEGER PRIMARY KEY,
  session_id         TEXT NOT NULL,
  ts                 INTEGER NOT NULL,
  kind               TEXT NOT NULL,  -- 'compaction' | 'model_switch'
  tokens_before      INTEGER,
  tokens_after       INTEGER,
  cache_read_tokens  INTEGER,
  cache_write_tokens INTEGER,
  cost_usd           REAL
) STRICT;

CREATE TABLE IF NOT EXISTS policy_events (
  id         INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL,
  ts         INTEGER NOT NULL,
  tool_name  TEXT,
  decision   TEXT NOT NULL,  -- 'allow' | 'deny' | 'ask'
  source     TEXT,           -- 'user' | 'config' | 'auto'
  wait_ms    INTEGER
) STRICT;

-- Spend attributed to an artifact, one row per attributed turn (identity mirrors turns).
CREATE TABLE IF NOT EXISTS artifact_costs (
  id         INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL,
  ts         INTEGER NOT NULL,
  prompt_id  TEXT NOT NULL DEFAULT '',
  model      TEXT NOT NULL DEFAULT '',
  kind       TEXT NOT NULL,   -- 'skill' | 'plugin' | 'mcp'
  name       TEXT NOT NULL,
  cost_usd   REAL NOT NULL,
  estimated  INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX IF NOT EXISTS ux_artifact_costs_identity
  ON artifact_costs (session_id, ts, prompt_id, model, kind, name);
CREATE INDEX IF NOT EXISTS idx_artifact_costs_ts ON artifact_costs (ts);

-- Artifacts present in a session's context (the adoption denominator), once per session and name.
CREATE TABLE IF NOT EXISTS artifact_available (
  id         INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL,
  ts         INTEGER NOT NULL,
  kind       TEXT NOT NULL,
  name       TEXT NOT NULL
) STRICT;
CREATE UNIQUE INDEX IF NOT EXISTS ux_artifact_available_identity
  ON artifact_available (session_id, kind, name);
CREATE INDEX IF NOT EXISTS idx_artifact_available_ts ON artifact_available (ts);

-- Hook executions: event, source plugin, time, timeout, injected context size. Never the command.
CREATE TABLE IF NOT EXISTS hook_runs (
  id            INTEGER PRIMARY KEY,
  session_id    TEXT NOT NULL,
  ts            INTEGER NOT NULL,
  event         TEXT NOT NULL,
  source        TEXT NOT NULL,
  duration_ms   INTEGER NOT NULL,
  timed_out     INTEGER NOT NULL,
  context_chars INTEGER NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS idx_hook_runs_ts ON hook_runs (ts);

-- How a session ran: surface, effort, the agent's wait per prompt, API errors, prompt sources.
CREATE TABLE IF NOT EXISTS session_events (
  id         INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL,
  ts         INTEGER NOT NULL,
  kind       TEXT NOT NULL,
  label      TEXT NOT NULL,
  value      INTEGER NOT NULL
) STRICT;
CREATE UNIQUE INDEX IF NOT EXISTS ux_session_events_identity ON session_events (session_id, ts, kind, label);
CREATE INDEX IF NOT EXISTS idx_session_events_ts ON session_events (ts);

CREATE TABLE IF NOT EXISTS enrollments (
  pseudonym    TEXT PRIMARY KEY,
  server_id    TEXT NOT NULL,
  team         TEXT,
  area         TEXT,  -- the group above the team; like team, a label, never a directory
  enrolled_at  INTEGER NOT NULL,
  last_seen_at INTEGER,
  app_version  TEXT,
  status       TEXT NOT NULL DEFAULT 'active',  -- 'active' | 'removed'
  removed_at   INTEGER
) STRICT;

CREATE TABLE IF NOT EXISTS commits (
  id             INTEGER PRIMARY KEY,
  sha            TEXT NOT NULL,
  repo           TEXT NOT NULL,        -- org repo only: host/owner/name
  pseudonym      TEXT,                 -- hashed git author email
  authored_at    INTEGER NOT NULL,
  lines_added    INTEGER,
  lines_removed  INTEGER,
  session_id     TEXT,                 -- matched by repo + time when possible
  claude_assisted INTEGER NOT NULL,    -- co-author marker
  source         TEXT NOT NULL         -- 'otel_count' | 'git'
) STRICT;

CREATE TABLE IF NOT EXISTS pull_requests (
  id              INTEGER PRIMARY KEY,
  number          INTEGER NOT NULL,
  repo            TEXT NOT NULL,
  pseudonym       TEXT,
  opened_at       INTEGER,
  merged_at       INTEGER,
  closed_at       INTEGER,
  state           TEXT NOT NULL,       -- 'open' | 'merged' | 'closed'
  reverted        INTEGER NOT NULL,
  claude_assisted INTEGER NOT NULL,
  source          TEXT NOT NULL        -- 'otel_count' | 'git'
) STRICT;

CREATE TABLE IF NOT EXISTS pricing_models (
  model_id              TEXT PRIMARY KEY,
  prompt_per_token      REAL NOT NULL,
  completion_per_token  REAL NOT NULL,
  cache_read_per_token  REAL,
  cache_write_per_token REAL,
  source                TEXT NOT NULL,  -- 'bundled' | 'openrouter'
  updated_at            INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS settings (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS settings_audit (
  id        INTEGER PRIMARY KEY,
  ts        INTEGER NOT NULL,
  key       TEXT NOT NULL,
  old_value TEXT,   -- secrets redacted to 'set' / 'unset'
  new_value TEXT,
  actor     TEXT NOT NULL
) STRICT;

CREATE TABLE IF NOT EXISTS rollouts (
  artifact   TEXT NOT NULL,
  kind       TEXT NOT NULL,
  arrived_at TEXT NOT NULL,   -- date the artifact reached the org
  mode       TEXT NOT NULL,   -- 'org' (rolled out) | 'chosen' (picked up by teams)
  note       TEXT,
  -- what the rollout is for, as "Did it help?" reads it: a measure key ('failed' | 'loops' |
  -- 'compactions' | 'cost' | 'start'), 'unseen' (nothing Cardo sees), or NULL (by kind)
  goal       TEXT,
  PRIMARY KEY (artifact, kind)
) WITHOUT ROWID;

-- personal_token_opens: every open of a person's /me page, shown to that person. role is
-- "you" (the link alone) or "admin" (the link opened by a browser that also holds the admin
-- cookie). No address, no user agent.
CREATE TABLE IF NOT EXISTS personal_token_opens (
  pseudonym  TEXT NOT NULL,
  at         INTEGER NOT NULL,
  role       TEXT NOT NULL
) STRICT;
CREATE INDEX IF NOT EXISTS idx_personal_token_opens ON personal_token_opens (pseudonym, at);

-- timeline_entries: changes typed in by hand: a team event, a policy change. The
-- timeline shows them beside the rollouts and never judges them. Every change is audited.
CREATE TABLE IF NOT EXISTS timeline_entries (
  id     INTEGER PRIMARY KEY,
  day    TEXT NOT NULL,   -- YYYY-MM-DD
  title  TEXT NOT NULL,
  note   TEXT,
  -- what a change touched, for an entry that records one (Rollouts and changes): an artifact
  -- ('artifact:skill/acme-review'), the organization's CLAUDE.md ('claude-md:org') or one
  -- repository's ('claude-md:repo:example/payments-api'). NULL for an event that changed nothing
  -- Cardo tracks, such as a team event. Telemetry never shows a file's text changing, so a
  -- change exists only as this entry.
  target TEXT,
  goal   TEXT     -- what the change should improve, as rollouts.goal; NULL = the usual for its kind
) STRICT;

CREATE TABLE IF NOT EXISTS personal_tokens (
  pseudonym    TEXT PRIMARY KEY,
  token_hash   TEXT NOT NULL,  -- sha256 of the link token; the raw token is never stored
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked_at   INTEGER,
  key_hash     TEXT            -- sha256 of the key the person's machine keeps to ask for a new link
) STRICT;

-- One row per developer invite. The raw token is shown once and never stored; the hash is
-- enough to resolve it at enroll time. An invite is one-time by default, can expire, and can be
-- revoked from Settings. It is not the admin token and cannot open the UI.
CREATE TABLE IF NOT EXISTS enroll_invites (
  id              TEXT PRIMARY KEY,
  token_hash      TEXT NOT NULL UNIQUE,
  label           TEXT NOT NULL,
  created_at      INTEGER NOT NULL,
  expires_at      INTEGER,
  used_at         INTEGER,
  reservation     TEXT,  -- random; ties a reservation to the request that made it, never a pseudonym
  revoked_at      INTEGER
) STRICT;

-- ---- Indexes (the ones the page actually uses) ----------------------------------------------

CREATE INDEX IF NOT EXISTS idx_sessions_pseudonym_started ON sessions (pseudonym, started_at);
CREATE INDEX IF NOT EXISTS idx_sessions_started           ON sessions (started_at);
CREATE INDEX IF NOT EXISTS idx_turns_session              ON turns (session_id);
CREATE INDEX IF NOT EXISTS idx_turns_ts                   ON turns (ts);
CREATE INDEX IF NOT EXISTS idx_tool_calls_session_ts      ON tool_calls (session_id, ts);
CREATE INDEX IF NOT EXISTS idx_tool_calls_name_ts         ON tool_calls (tool_name, ts);
CREATE INDEX IF NOT EXISTS idx_artifact_loads_name_ts     ON artifact_loads (name, ts);
CREATE INDEX IF NOT EXISTS idx_artifact_loads_session     ON artifact_loads (session_id);
CREATE INDEX IF NOT EXISTS idx_context_events_session     ON context_events (session_id);
CREATE INDEX IF NOT EXISTS idx_policy_events_session      ON policy_events (session_id);
CREATE INDEX IF NOT EXISTS idx_enrollments_team           ON enrollments (team);
CREATE INDEX IF NOT EXISTS idx_enrollments_last_seen      ON enrollments (last_seen_at);
CREATE INDEX IF NOT EXISTS idx_commits_repo_authored      ON commits (repo, authored_at);
CREATE INDEX IF NOT EXISTS idx_commits_pseudonym_authored ON commits (pseudonym, authored_at);
CREATE INDEX IF NOT EXISTS idx_prs_repo_merged            ON pull_requests (repo, merged_at);
CREATE INDEX IF NOT EXISTS idx_prs_pseudonym_opened       ON pull_requests (pseudonym, opened_at);
CREATE INDEX IF NOT EXISTS idx_rollouts_kind_arrived      ON rollouts (kind, arrived_at);
-- Listed in ENTITIES.md although the primary key already covers it; kept to match the doc.
CREATE INDEX IF NOT EXISTS idx_personal_tokens_pseudonym  ON personal_tokens (pseudonym);
-- The /me bearer lookup resolves by token hash; without this it would scan the table.
CREATE INDEX IF NOT EXISTS idx_personal_tokens_hash       ON personal_tokens (token_hash);
CREATE INDEX IF NOT EXISTS idx_enroll_invites_created     ON enroll_invites (created_at DESC);

-- ---- Rollups (kept forever, rebuilt from raw) -----------------------------------------------

CREATE TABLE IF NOT EXISTS person_week (
  pseudonym             TEXT,
  week                  TEXT,
  sessions              INTEGER,
  active_days           INTEGER,
  turns                 INTEGER,
  input_tokens          INTEGER,
  output_tokens         INTEGER,
  cache_read_tokens     INTEGER,
  cache_write_tokens    INTEGER,
  cost_usd              REAL,
  cost_estimated_usd    REAL,
  tool_calls            INTEGER,
  failed_calls          INTEGER,
  loops                 INTEGER,
  compactions           INTEGER,
  permission_wait_ms    INTEGER,
  context_start_tokens  INTEGER,
  commits               INTEGER,
  prs                   INTEGER,
  PRIMARY KEY (pseudonym, week)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS artifact_week (
  week       TEXT,
  artifact   TEXT,
  kind       TEXT,
  is_org     INTEGER,
  is_builtin INTEGER,
  people     INTEGER,
  sessions   INTEGER,
  uses       INTEGER,
  teams      INTEGER,
  first_week TEXT,
  PRIMARY KEY (week, artifact, kind)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS artifact_person_week (
  week        TEXT,
  artifact    TEXT,
  kind        TEXT,
  pseudonym   TEXT,
  uses        INTEGER,
  sessions    INTEGER,
  turns       INTEGER,
  tool_calls  INTEGER,
  failed_calls INTEGER,
  cost_usd    REAL,
  -- retry loops, compactions and starting context in those sessions ("Did it help?" measures);
  -- NULL in a week rolled up before they were kept, read as "not recorded"
  loops                INTEGER,
  compactions          INTEGER,
  context_start_tokens INTEGER,
  PRIMARY KEY (week, artifact, kind, pseudonym)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS team_week (
  week         TEXT,
  team         TEXT,
  area         TEXT,  -- the team's area (its members' label; one area per team by convention)
  people       INTEGER,
  sessions     INTEGER,
  cost_usd     REAL,
  tool_calls   INTEGER,
  failed_calls INTEGER,
  loops        INTEGER,
  compactions  INTEGER,
  PRIMARY KEY (week, team)
) WITHOUT ROWID;

-- version_week: the fleet's week by Claude Code version (sessions.app_version). A version
-- fewer than the floor run folds into "other versions" on read. Volume columns: sessions,
-- requests, tool_calls, people.
CREATE TABLE IF NOT EXISTS version_week (
  week               TEXT,
  version            TEXT,
  people             INTEGER,
  sessions           INTEGER,
  requests           INTEGER,
  input_tokens       INTEGER,
  cache_read_tokens  INTEGER,
  cache_write_tokens INTEGER,
  output_tokens      INTEGER,
  tool_calls         INTEGER,
  file_reads         INTEGER,
  edits              INTEGER,
  PRIMARY KEY (week, version)
) WITHOUT ROWID;

-- mcp_set_week: sessions by the set of MCP servers they called and the tokens they started
-- with. servers is the sorted, comma-joined server names; '' is a session that called none.
-- Sessions only record calls, not which servers were loaded, so a set is the servers used. The
-- median is per set and week; a set fewer than the floor have folds into "other sets" on read,
-- with no median (medians do not add). Volume columns: sessions, people.
CREATE TABLE IF NOT EXISTS mcp_set_week (
  week       TEXT,
  servers    TEXT,
  sessions   INTEGER,
  people     INTEGER,
  start_p50  INTEGER,
  PRIMARY KEY (week, servers)
) WITHOUT ROWID;

-- loop_week: retry loops by the tool that failed and the session's repository (fix the
-- step, not the team). repo comes from commits.session_id; '' is a session with no commit
-- ("repository unknown"). A repository fewer than the floor work in folds on read (P0-3).
-- Volume columns: sessions, people.
CREATE TABLE IF NOT EXISTS loop_week (
  week      TEXT,
  tool      TEXT,
  repo      TEXT,
  loops     INTEGER,
  sessions  INTEGER,
  people    INTEGER,
  PRIMARY KEY (week, tool, repo)
) WITHOUT ROWID;

-- repo_person_week: a person's sessions that committed to one repository, per week, with the
-- "Did it help?" sums. It is what a change to a repository's CLAUDE.md is compared over: the
-- sessions known to work in that repository. A session is known to be in a repository only when
-- it committed there (commits.session_id); one that committed to two counts in both, as a session
-- counts for every artifact it loaded. Never read per person: a screen pools at least the floor.
CREATE TABLE IF NOT EXISTS repo_person_week (
  week                 TEXT,
  repo                 TEXT,
  pseudonym            TEXT,
  sessions             INTEGER,
  turns                INTEGER,
  tool_calls           INTEGER,
  failed_calls         INTEGER,
  cost_usd             REAL,
  loops                INTEGER,
  compactions          INTEGER,
  context_start_tokens INTEGER,
  PRIMARY KEY (week, repo, pseudonym)
) WITHOUT ROWID;

-- area_week: team_week one level up. An area below the floor has no row on any screen.
CREATE TABLE IF NOT EXISTS area_week (
  week         TEXT,
  area         TEXT,
  teams        INTEGER,  -- team labels in the area this week (a count: small teams included)
  people       INTEGER,
  sessions     INTEGER,
  cost_usd     REAL,
  tool_calls   INTEGER,
  failed_calls INTEGER,
  loops        INTEGER,
  compactions  INTEGER,
  PRIMARY KEY (week, area)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS delivery_week (
  week               TEXT,
  repo               TEXT,
  commits            INTEGER,
  prs_opened         INTEGER,
  prs_merged         INTEGER,
  median_merge_hours REAL,
  reverted           INTEGER,
  claude_assisted    INTEGER,
  cost_usd           REAL,
  sessions           INTEGER,
  people             INTEGER, -- distinct authors of the week's commits and PRs: the repo floor
  spend_people       INTEGER, -- distinct people whose sessions are behind cost_usd: its own floor
  PRIMARY KEY (week, repo)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS artifact_first_seen (
  artifact   TEXT,
  kind       TEXT,
  first_week TEXT,
  is_org     INTEGER,
  is_builtin INTEGER,
  PRIMARY KEY (artifact, kind)
) WITHOUT ROWID;

-- ---- Page-shaped covering indexes (rollups) -------------------------------------------------
-- Every page query in queries.sql reads its rollup through exactly one of these (INDEXED BY), so
-- every page plan is a covering SEARCH: no table lookup, and never a scan of a raw table. The
-- rollup tables are read-models, so their secondary indexes ARE the read shape; ENTITIES.md lists
-- the 18 indexes the raw pages use, and these are reported to the owner for folding into the
-- spec (like is_builtin above: the floor rule "built-ins are always named" needs to know a name
-- was builtin, and is_org alone cannot say so).
CREATE INDEX IF NOT EXISTS idx_person_week_week ON person_week (
  week, pseudonym, sessions, active_days, turns, input_tokens, output_tokens,
  cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated_usd,
  tool_calls, failed_calls, loops, compactions, permission_wait_ms,
  context_start_tokens, commits, prs);
CREATE INDEX IF NOT EXISTS idx_artifact_week_week ON artifact_week (
  week, people DESC, artifact, kind, is_org, is_builtin, sessions, uses, teams, first_week);
CREATE INDEX IF NOT EXISTS idx_artifact_week_name ON artifact_week (
  artifact, kind, week, people, sessions, uses, teams, first_week, is_org, is_builtin);
CREATE INDEX IF NOT EXISTS idx_artifact_person_week_name ON artifact_person_week (
  artifact, kind, pseudonym, week, uses, sessions, turns, tool_calls, failed_calls, cost_usd);
DROP INDEX IF EXISTS idx_team_week_week;
CREATE INDEX IF NOT EXISTS idx_team_week_cover ON team_week (
  week, team, area, people, sessions, cost_usd, tool_calls, failed_calls, loops, compactions);
CREATE INDEX IF NOT EXISTS idx_version_week_cover ON version_week (
  week, version, people, sessions, requests, input_tokens, cache_read_tokens, cache_write_tokens,
  output_tokens, tool_calls, file_reads, edits);
CREATE INDEX IF NOT EXISTS idx_area_week_cover ON area_week (
  week, area, teams, people, sessions, cost_usd, tool_calls, failed_calls, loops, compactions);
-- The covering index gained `people` (the repo floor). An index cannot gain a column in place, so
-- the older one is dropped by name (a no-op once gone) and the new one carries a new name.
DROP INDEX IF EXISTS idx_delivery_week_week;
CREATE INDEX IF NOT EXISTS idx_delivery_week_cover ON delivery_week (
  week, repo, commits, prs_opened, prs_merged, median_merge_hours,
  reverted, claude_assisted, cost_usd, sessions, people, spend_people);
CREATE INDEX IF NOT EXISTS idx_artifact_first_seen_name ON artifact_first_seen (
  artifact, kind, first_week, is_org, is_builtin);
CREATE INDEX IF NOT EXISTS idx_enrollments_summary ON enrollments (status, pseudonym, team);
CREATE INDEX IF NOT EXISTS idx_enrollments_roster ON enrollments (pseudonym, team, last_seen_at);

-- ---- Read views -----------------------------------------------------------------------------

-- Each person's first week with an artifact (adoption: new adopters per week, retention cohorts).
-- A view over the covering index, so it is never stored and never stale.
CREATE VIEW IF NOT EXISTS artifact_person_first AS
SELECT artifact, kind, pseudonym, MIN(week) AS first_week
FROM artifact_person_week INDEXED BY idx_artifact_person_week_name
GROUP BY artifact, kind, pseudonym;
