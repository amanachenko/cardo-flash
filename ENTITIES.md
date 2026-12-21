# cardo-flash — entities and storage

Every table exists to answer one of the four questions in `SPEC.md`; nothing is stored "just in case".

## Raw tables (kept 90 days)

All raw tables are `STRICT`; rollups are `WITHOUT ROWID`. Raw rows carry a retention cut-off; `ANALYZE` runs after a bulk import, `PRAGMA optimize` on close.

```sql
sessions(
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
);

turns(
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
);

tool_calls(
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
);

artifact_loads(
  id          INTEGER PRIMARY KEY,
  session_id  TEXT NOT NULL,
  ts          INTEGER NOT NULL,
  kind        TEXT NOT NULL,   -- 'skill' | 'command' | 'subagent' | 'mcp' | 'instructions'
  name        TEXT NOT NULL,
  file_kind   TEXT,            -- 'org' | 'project' | 'user' | 'builtin'
  load_reason TEXT,
  is_org      INTEGER NOT NULL
);

context_events(
  id                 INTEGER PRIMARY KEY,
  session_id         TEXT NOT NULL,
  ts                 INTEGER NOT NULL,
  kind               TEXT NOT NULL,  -- 'compaction' | 'model_switch'
  tokens_before      INTEGER,
  tokens_after       INTEGER,
  cache_read_tokens  INTEGER,
  cache_write_tokens INTEGER,
  cost_usd           REAL
);

policy_events(
  id         INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL,
  ts         INTEGER NOT NULL,
  tool_name  TEXT,
  decision   TEXT NOT NULL,  -- 'allow' | 'deny' | 'ask'
  source     TEXT,           -- 'user' | 'config' | 'auto'
  wait_ms    INTEGER
);

enrollments(
  pseudonym    TEXT PRIMARY KEY,
  server_id    TEXT NOT NULL,
  team         TEXT,
  enrolled_at  INTEGER NOT NULL,
  last_seen_at INTEGER,
  app_version  TEXT,
  status       TEXT NOT NULL DEFAULT 'active',  -- 'active' | 'removed'
  removed_at   INTEGER
);

commits(
  id            INTEGER PRIMARY KEY,
  sha           TEXT NOT NULL,
  repo          TEXT NOT NULL,        -- org repo only: host/owner/name
  pseudonym     TEXT,                 -- hashed git author email
  authored_at   INTEGER NOT NULL,
  lines_added   INTEGER,
  lines_removed INTEGER,
  session_id    TEXT,                 -- matched by repo + time when possible
  claude_assisted INTEGER NOT NULL,   -- co-author marker
  source        TEXT NOT NULL         -- 'otel_count' | 'git'
);

pull_requests(
  id             INTEGER PRIMARY KEY,
  number         INTEGER NOT NULL,
  repo           TEXT NOT NULL,
  pseudonym      TEXT,
  opened_at      INTEGER,
  merged_at      INTEGER,
  closed_at      INTEGER,
  state          TEXT NOT NULL,       -- 'open' | 'merged' | 'closed'
  reverted       INTEGER NOT NULL,
  claude_assisted INTEGER NOT NULL,
  source         TEXT NOT NULL        -- 'otel_count' | 'git'
);

pricing_models(
  model_id              TEXT PRIMARY KEY,
  prompt_per_token      REAL NOT NULL,
  completion_per_token  REAL NOT NULL,
  cache_read_per_token  REAL,
  cache_write_per_token REAL,
  source                TEXT NOT NULL,  -- 'bundled' | 'openrouter'
  updated_at            INTEGER NOT NULL
);

settings(
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

settings_audit(
  id        INTEGER PRIMARY KEY,
  ts        INTEGER NOT NULL,
  key       TEXT NOT NULL,
  old_value TEXT,   -- secrets redacted to 'set' / 'unset'
  new_value TEXT,
  actor     TEXT NOT NULL
);

rollouts(
  artifact   TEXT NOT NULL,
  kind       TEXT NOT NULL,
  arrived_at TEXT NOT NULL,   -- date the artifact reached the org
  mode       TEXT NOT NULL,   -- 'org' (rolled out) | 'chosen' (picked up by teams)
  note       TEXT,
  PRIMARY KEY(artifact, kind)
) WITHOUT ROWID;

personal_tokens(
  pseudonym    TEXT PRIMARY KEY,
  token_hash   TEXT NOT NULL,  -- sha256 of the link token; the raw token is never stored
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked_at   INTEGER,
  key_hash     TEXT            -- sha256 of the key the person's machine keeps to ask for a new link
);

enroll_invites(
  id              TEXT PRIMARY KEY,
  token_hash      TEXT NOT NULL UNIQUE,  -- sha256 of the one-time invite; raw is never stored
  label           TEXT NOT NULL,         -- cleared once the invite is used
  created_at      INTEGER NOT NULL,
  expires_at      INTEGER,
  used_at         INTEGER,
  reservation     TEXT,                  -- random, held only while an enrollment is being recorded
  revoked_at      INTEGER
);
```

**Indexes** (the ones the page actually uses):

```sql
sessions(pseudonym, started_at);
sessions(started_at);
turns(session_id);
turns(ts);
tool_calls(session_id, ts);
tool_calls(tool_name, ts);
artifact_loads(name, ts);
artifact_loads(session_id);
context_events(session_id);
policy_events(session_id);
enrollments(team);
enrollments(last_seen_at);
commits(repo, authored_at);
commits(pseudonym, authored_at);
pull_requests(repo, merged_at);
pull_requests(pseudonym, opened_at);
rollouts(kind, arrived_at);
personal_tokens(pseudonym);
enroll_invites(token_hash);
```

## Rollups (kept forever, rebuilt from raw)

```sql
person_week(
  pseudonym TEXT, week TEXT,
  sessions INTEGER, active_days INTEGER,
  turns INTEGER, input_tokens INTEGER, output_tokens INTEGER,
  cache_read_tokens INTEGER, cache_write_tokens INTEGER,
  cost_usd REAL, cost_estimated_usd REAL,
  tool_calls INTEGER, failed_calls INTEGER, loops INTEGER,
  compactions INTEGER, permission_wait_ms INTEGER,
  context_start_tokens INTEGER,
  commits INTEGER, prs INTEGER,
  PRIMARY KEY(pseudonym, week)
) WITHOUT ROWID;

artifact_week(
  week TEXT, artifact TEXT, kind TEXT,
  is_org INTEGER, people INTEGER, sessions INTEGER, uses INTEGER,
  teams INTEGER, first_week TEXT,
  PRIMARY KEY(week, artifact, kind)
) WITHOUT ROWID;

artifact_person_week(
  week TEXT, artifact TEXT, kind TEXT, pseudonym TEXT,
  uses INTEGER, sessions INTEGER, turns INTEGER,
  tool_calls INTEGER, failed_calls INTEGER, cost_usd REAL,
  PRIMARY KEY(week, artifact, kind, pseudonym)
) WITHOUT ROWID;

-- the sessions that committed to one repository (commits.session_id): what a change to that
-- repository's CLAUDE.md is compared over
repo_person_week(
  week TEXT, repo TEXT, pseudonym TEXT,
  sessions INTEGER, turns INTEGER, tool_calls INTEGER, failed_calls INTEGER,
  cost_usd REAL, loops INTEGER, compactions INTEGER, context_start_tokens INTEGER,
  PRIMARY KEY(week, repo, pseudonym)
) WITHOUT ROWID;

team_week(
  week TEXT, team TEXT,
  people INTEGER, sessions INTEGER, cost_usd REAL,
  tool_calls INTEGER, failed_calls INTEGER, loops INTEGER,
  compactions INTEGER,
  PRIMARY KEY(week, team)
) WITHOUT ROWID;

delivery_week(
  week TEXT, repo TEXT,
  commits INTEGER, prs_opened INTEGER, prs_merged INTEGER,
  median_merge_hours REAL, reverted INTEGER, claude_assisted INTEGER,
  cost_usd REAL, sessions INTEGER,
  PRIMARY KEY(week, repo)
) WITHOUT ROWID;

artifact_first_seen(
  artifact TEXT, kind TEXT,
  first_week TEXT, is_org INTEGER,
  PRIMARY KEY(artifact, kind)
) WITHOUT ROWID;
```

## Why each table exists

| Table | Answers | Retention |
|---|---|---|
| `sessions` | who worked, on what release, person vs service, commit/PR counts | 90 days |
| `turns` | spend, tokens, models, estimated vs counted cost | 90 days |
| `tool_calls` | failed calls, loops, edits, permission waits (only from a machine an earlier release registered the permission hook on) | 90 days |
| `artifact_loads` | reach and spread of names | 90 days |
| `context_events` | compactions and context pressure | 90 days |
| `policy_events` | denials, and the permission prompts a person answered (from tool decisions) | 90 days |
| `enrollments` | who installed from this server, team label, last seen | until removed |
| `commits` | per-commit detail when the git adapter is on | 90 days |
| `pull_requests` | merge time, revert rate, Claude-assisted share | 90 days |
| `pricing_models` | cost per model from the bundled table or OpenRouter | forever |
| `settings` | every tunable; one source of truth | forever |
| `settings_audit` | who changed which setting, when | forever |
| `rollouts` | which artifacts were rolled out or chosen, and when | forever |
| `timeline_entries` | hand entries, and changes to what people already use (a skill, a rule file, a CLAUDE.md) with what they touched | forever |
| `personal_tokens` | the hash of each person's `/me` link and of the key their machine keeps to ask for a new one | until replaced |
| `enroll_invites` | one-time developer invites, hashed and expiring | until used, revoked or expired |
| rollups | every screen, before/after, history beyond 90 days | forever |

## Why teams are a label, not a separate directory

A team is a label on an enrollment. The owner assigns it by uploading `email,team` or `email,team,area`: each address is hashed with the same salt, matched to an enrollment and dropped. Settings shows how many people each team has and nothing per person: no code, no last seen, no session count. A label reaches a person only through an address the owner already has; it exists to group people, not to evaluate them. An email with no enrollment is counted as "not enrolled", never created.

## What is deliberately not stored

- email, name, GitHub handle, machine id, IP; only the salted pseudonym.
- prompt text, model output, code, file paths, tool input, repository URL beyond the org allowlist.
- per-person cost as a comparison; only the person's own page reads a pseudonym.
- service runs in people counts; they are labeled and excluded.
- secrets in plain text in the audit: `admin_token` and `git_token` are recorded as `set`/`unset`; an invite raw token is never written to the audit.

## Decisions

1. **Teams:** a CSV of `email,team`, hashed on upload. Settings shows team totals only; there is no per-person roster.
2. **Rollout:** a table in the UI (`artifact, kind, arrived_at, org|chosen, note`), not a textarea.
3. **Delivery:** GitHub adapter in v1, alongside the OTel counts.
4. **Costs:** bundled table by default; OpenRouter sync opt-in.
5. **Retention:** 90 days raw, rollups forever — unchanged.
6. **Private page:** `/me` over HTTPS, token in the URL fragment, stored hashed. The person gets the link when they enroll and replaces it from that machine; no admin screen can make, list or open one.
