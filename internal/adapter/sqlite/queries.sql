-- cardo-flash page queries - the reads every screen in UI.md is built from. sqlc generates Go
-- from this file and schema.sql; nothing here is hand-edited into Go.
--
-- Rules (SPEC.md, UI.md): every screen reads rollups, never raw rows; every rate is computed with
-- its volume in the same row; service runs are never people (person_week has none); the floor (a
-- home-grown name only at >= min_group_size people) is applied by the caller on top of these rows
-- - a query never hides data.
--
-- Every statement names the page-shaped covering index it reads with INDEXED BY, so every page
-- plan is `SEARCH ... USING COVERING INDEX` and no page query can fall back to a table scan when
-- the schema grows. The columns each query returns carry the volumes its rates are computed from;
-- the volume manifest in pagequeries_test.go fails the build when one of them is dropped.

-- name: FleetSeries :many
--
-- The fleet's week sums from the person rollup, one row per week (screens: Overview numbers and
-- their 12-week sparklines; /api/overview). The caller turns these sums into the named metrics
-- (spend with its estimated share, failed calls / 100 with tool calls as volume, cost per commit
-- with commits as volume) and marks anything uncollected NotObserved - "not observed" is not
-- zero. Volume columns: people, sessions, turns, commits, prs, tool_calls.
SELECT
  week,
  COUNT(*)                                                       AS people,
  CAST(COALESCE(SUM(sessions), 0) AS INTEGER)                    AS sessions,
  CAST(COALESCE(SUM(turns), 0) AS INTEGER)                       AS turns,
  CAST(COALESCE(SUM(input_tokens), 0) AS INTEGER)                AS input_tokens,
  CAST(COALESCE(SUM(output_tokens), 0) AS INTEGER)               AS output_tokens,
  CAST(COALESCE(SUM(cache_read_tokens), 0) AS INTEGER)           AS cache_read_tokens,
  CAST(COALESCE(SUM(cache_write_tokens), 0) AS INTEGER)          AS cache_write_tokens,
  CAST(COALESCE(SUM(cost_usd), 0) AS REAL)                       AS cost_usd,
  CAST(COALESCE(SUM(cost_estimated_usd), 0) AS REAL)             AS cost_estimated_usd,
  CAST(COALESCE(SUM(tool_calls), 0) AS INTEGER)                  AS tool_calls,
  CAST(COALESCE(SUM(failed_calls), 0) AS INTEGER)                AS failed_calls,
  CAST(COALESCE(SUM(loops), 0) AS INTEGER)                       AS loops,
  CAST(COALESCE(SUM(compactions), 0) AS INTEGER)                 AS compactions,
  CAST(COALESCE(SUM(commits), 0) AS INTEGER)                     AS commits,
  CAST(COALESCE(SUM(prs), 0) AS INTEGER)                         AS prs,
  CAST(COALESCE(SUM(permission_wait_ms), 0) AS INTEGER)          AS permission_wait_ms
FROM person_week INDEXED BY idx_person_week_week
WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
  AND pseudonym <> ''
GROUP BY week
ORDER BY week;

-- name: ArtifactReach :many
--
-- Every artifact's reach in the week (screen: Artifacts): distinct people, sessions and uses,
-- plus how many team labels its people carry (a count, never which teams). Ordered by people so
-- the caller can apply the floor and fold the tail into 'other'. is_builtin is what keeps Claude
-- Code's own names out of the fold; is_org does the same for the organization's. Volume columns:
-- people, sessions, uses.
SELECT week, artifact, kind, is_org, is_builtin, people, sessions, uses, teams, first_week
FROM artifact_week INDEXED BY idx_artifact_week_week
WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
ORDER BY people DESC, artifact ASC;

-- name: ArtifactReachSeries :many
--
-- One artifact's weekly reach (screen: Artifact detail, the reach chart and its first-week
-- marker). The rows are the named groups the rollups publish; the fold into 'other' happens in
-- the caller and only for names below the floor. Volume columns: people, sessions, uses.
SELECT week, artifact, kind, is_org, is_builtin, people, sessions, uses, teams, first_week
FROM artifact_week INDEXED BY idx_artifact_week_name
WHERE artifact = sqlc.arg(art_name) AND kind = sqlc.arg(art_kind)
  AND week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
ORDER BY week;

-- name: ArtifactFirstSeen :one
--
-- The week an artifact's name was first used (screen: Artifact detail marker). From the rollup
-- that is kept forever, so the marker survives retention. Not computed for the folded aggregate -
-- the fold exists to keep small groups untraceable.
SELECT artifact, kind, first_week, is_org, is_builtin
FROM artifact_first_seen INDEXED BY idx_artifact_first_seen_name
WHERE artifact = sqlc.arg(art_name) AND kind = sqlc.arg(art_kind);

-- name: ArtifactFirstUses :many
--
-- Each person's first-use week of one artifact (screen: Artifact detail, the before/after
-- comparison). MIN(week) is served by the index order per person. The caller builds the two
-- four-week windows in Go on the week's Monday (rollup.Weeks) and reads the person's own weeks
-- with PersonWeekSeries - a person is a dot, never a row.
SELECT pseudonym, MIN(week) AS first_week
FROM artifact_person_week INDEXED BY idx_artifact_person_week_name
WHERE artifact = sqlc.arg(art_name) AND kind = sqlc.arg(art_kind)
GROUP BY pseudonym;

-- name: PersonWeekSeries :many
--
-- One person's own weeks (page: /me, and the before/after windows). Scoped by pseudonym and
-- week range - it can return no other person's figures. The /me page reads its own week and
-- 8-week median from these rows. Volume columns: sessions, turns, tool_calls, commits, prs.
SELECT pseudonym, week, sessions, active_days, turns, input_tokens, output_tokens,
       cache_read_tokens, cache_write_tokens, cost_usd, cost_estimated_usd,
       tool_calls, failed_calls, loops, compactions, permission_wait_ms,
       context_start_tokens, commits, prs
FROM person_week INDEXED BY idx_person_week_week
WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
  AND pseudonym = sqlc.arg(pseudonym)
ORDER BY week;

-- name: TeamWeeks :many
--
-- The week's team rows (teams are a label on enrollments, never a directory). A row below the
-- floor has no row on the screen at all - the caller applies the team floor and drops it. Every
-- team counts in an artifact's teams figure, including one too small to be named. Volume
-- columns: people, sessions, tool_calls.
SELECT week, team, area, people, sessions, cost_usd, tool_calls, failed_calls, loops, compactions
FROM team_week INDEXED BY idx_team_week_cover
WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
ORDER BY people DESC, team ASC;

-- name: AreaWeeks :many
--
-- The week's area rows: team_week one level up. The caller applies the floor
-- (rollup.Areas): an area below it has no row. Volume columns: people, sessions, tool_calls.
SELECT week, area, teams, people, sessions, cost_usd, tool_calls, failed_calls, loops, compactions
FROM area_week INDEXED BY idx_area_week_cover
WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
ORDER BY people DESC, area ASC;

-- name: Delivery :many
--
-- Per-repository commits and PRs for the week (screen: Delivery). Median merge hours and revert
-- rate come from these counts; cost per commit says "not observed" when commits are absent. Per
-- repository, never per person. Volume columns: commits, prs_opened, prs_merged, sessions. people
-- is the repo floor's count; the app layer folds a repo below the floor (rollup.Repos).
SELECT week, repo, commits, prs_opened, prs_merged, median_merge_hours,
       reverted, claude_assisted, cost_usd, sessions, people, spend_people
FROM delivery_week INDEXED BY idx_delivery_week_cover
WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
ORDER BY commits DESC, repo ASC;

-- name: EnrollmentsSummary :one
--
-- The roster counts (screen: Overview): who enrolled from this server, who sent data this week,
-- who installed but sent nothing. "Enrolled, no data" is counted against the person rollup for
-- the week; a person who never sent anything is a count here, never a team row. Volume columns:
-- enrolled, active, removed, enrolled_no_data, teams (they are counts - each is its own volume).
SELECT
  COUNT(*)                                                                   AS enrolled,
  CAST(SUM(CASE WHEN e.status = 'active'  THEN 1 ELSE 0 END) AS INTEGER)     AS active,
  CAST(SUM(CASE WHEN e.status = 'removed' THEN 1 ELSE 0 END) AS INTEGER)     AS removed,
  CAST(SUM(CASE WHEN e.status = 'active' AND NOT EXISTS (
        SELECT 1 FROM person_week pw INDEXED BY idx_person_week_week
        WHERE pw.week >= sqlc.arg(from_week) AND pw.week <= sqlc.arg(to_week)
          AND pw.pseudonym = e.pseudonym
      ) THEN 1 ELSE 0 END) AS INTEGER)                                       AS enrolled_no_data,
  (SELECT COUNT(DISTINCT team) FROM enrollments INDEXED BY idx_enrollments_team
    WHERE team IS NOT NULL)                                                  AS teams
FROM enrollments e INDEXED BY idx_enrollments_summary
WHERE e.status > '';

-- name: TeamRoster :many
--
-- The team roster (screen: Settings): a short pseudonym code, the team label, the last-seen date
-- and the session count - and nothing else. No cost, no failed calls, no efficiency, no ranking:
-- the roster exists to assign teams, not to evaluate people (ENTITIES.md). The session count is
-- read from the person rollup, never from raw. Volume columns: sessions.
SELECT
  e.pseudonym        AS code,
  e.team             AS team,
  e.last_seen_at     AS last_seen_at,
  COALESCE(pw.sessions, 0) AS sessions
FROM enrollments e INDEXED BY idx_enrollments_roster
LEFT JOIN (
  SELECT pseudonym, SUM(sessions) AS sessions
  FROM person_week INDEXED BY idx_person_week_week
  WHERE week > ''
  GROUP BY pseudonym
) pw ON pw.pseudonym = e.pseudonym
WHERE e.pseudonym > ''
ORDER BY e.pseudonym;

-- name: UpsertEnrollment :exec
--
-- One enrollment (POST /v1/enroll). Upsert semantics: a person who enrolls again - a
-- re-run of the enroll command, or a return after --switch - refreshes the binding (server_id,
-- last_seen_at, app_version) and is active again. The first enrolled_at is kept: it is "since
-- when is this person part of this server", not "when did they last log in". The team label is
-- the owner's and survives every re-enroll. The email never reaches this query - the pseudonym
-- is the identity (ENTITIES.md).
INSERT INTO enrollments (pseudonym, server_id, team, enrolled_at, last_seen_at, app_version, status, removed_at)
VALUES (?, ?, NULL, ?, ?, ?, 'active', NULL)
ON CONFLICT (pseudonym) DO UPDATE SET
  server_id    = excluded.server_id,
  last_seen_at = excluded.last_seen_at,
  app_version  = excluded.app_version,
  status       = 'active',
  removed_at   = NULL;

-- ---- Developer invites (Settings + /enroll.sh?i=) -------------------------------------------

-- name: InsertEnrollInvite :exec
INSERT INTO enroll_invites (id, token_hash, label, created_at, expires_at)
VALUES (?, ?, ?, ?, ?);

-- name: ListEnrollInvites :many
SELECT id, label, created_at, expires_at, used_at, revoked_at
FROM enroll_invites INDEXED BY idx_enroll_invites_created
ORDER BY created_at DESC, id;

-- name: FindEnrollInviteByHash :one
SELECT id, label, created_at, expires_at, used_at, revoked_at
FROM enroll_invites
WHERE token_hash = ?;

-- name: ConsumeEnrollInvite :execrows
UPDATE enroll_invites
SET used_at = ?, reservation = ?
WHERE id = ?
  AND used_at IS NULL
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > ?);

-- name: RevokeEnrollInvite :execrows
UPDATE enroll_invites
SET revoked_at = ?
WHERE id = ? AND revoked_at IS NULL;

-- ---- Adoption (screens: Artifacts funnel columns, Overview adoption widgets, app/adoption) --
--
-- Installed -> loaded -> used. "Installed" is an artifact present in a person's session context
-- (artifact_available, raw, kept 90 days); "loaded" is a person with at least one load in the
-- window (artifact_person_week); "used" is a person who loaded it in two or more sessions in the
-- window. Every count is distinct people; the floor is applied by the caller (rollup.Adoption).

-- name: AdoptionInstalled :many
--
-- People who had each artifact in context in [from_ts, to_ts), person sessions only. Volume
-- columns: people, sessions.
SELECT a.kind, a.name,
       COUNT(DISTINCT s.pseudonym)  AS people,
       COUNT(DISTINCT a.session_id) AS sessions
FROM artifact_available a
JOIN sessions s ON s.session_id = a.session_id
WHERE a.ts >= sqlc.arg(from_ts) AND a.ts < sqlc.arg(to_ts)
  AND s.actor_kind = 'person' AND s.pseudonym <> ''
GROUP BY a.kind, a.name;

-- name: AdoptionUse :many
--
-- People who loaded each artifact in the week range, and how many of them did so in two or more
-- sessions. Volume columns: people, sessions, uses.
SELECT artifact, kind,
       COUNT(*)                                            AS people,
       CAST(SUM(CASE WHEN sessions >= 2 THEN 1 ELSE 0 END) AS INTEGER) AS repeat_people,
       CAST(COALESCE(SUM(sessions), 0) AS INTEGER)         AS sessions,
       CAST(COALESCE(SUM(uses), 0) AS INTEGER)             AS uses
FROM (
  SELECT artifact, kind, pseudonym, SUM(sessions) AS sessions, SUM(uses) AS uses
  FROM artifact_person_week INDEXED BY idx_artifact_person_week_name
  WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
  GROUP BY artifact, kind, pseudonym
)
GROUP BY artifact, kind;

-- name: AdoptionNewAdopters :many
--
-- New adopters per artifact and week: people whose first-ever load of the artifact falls in the
-- week (view artifact_person_first). Only weeks in [from_week, to_week]. Volume column: adopters.
SELECT artifact, kind, first_week, COUNT(*) AS adopters
FROM artifact_person_first
WHERE first_week >= sqlc.arg(from_week) AND first_week <= sqlc.arg(to_week)
GROUP BY artifact, kind, first_week
ORDER BY artifact, kind, first_week;

-- name: AdoptionRetention :many
--
-- Four-week retention: of the people whose first load was on or before cohort_to (four weeks
-- before the selected week), how many loaded it again in [recent_from, to_week]. Volume column:
-- cohort.
SELECT f.artifact, f.kind,
       COUNT(*) AS cohort,
       CAST(SUM(CASE WHEN EXISTS (
         SELECT 1 FROM artifact_person_week r INDEXED BY idx_artifact_person_week_name
         WHERE r.artifact = f.artifact AND r.kind = f.kind AND r.pseudonym = f.pseudonym
           AND r.week >= sqlc.arg(recent_from) AND r.week <= sqlc.arg(to_week)
       ) THEN 1 ELSE 0 END) AS INTEGER) AS retained
FROM artifact_person_first f
WHERE f.first_week <= sqlc.arg(cohort_to)
GROUP BY f.artifact, f.kind;

-- name: AdoptionKindInstalled :one
--
-- Distinct people with any artifact of one kind in context in [from_ts, to_ts) (the first step
-- of the kind's funnel). Volume column: people.
SELECT COUNT(DISTINCT s.pseudonym) AS people
FROM artifact_available a
JOIN sessions s ON s.session_id = a.session_id
WHERE a.kind = sqlc.arg(kind) AND a.ts >= sqlc.arg(from_ts) AND a.ts < sqlc.arg(to_ts)
  AND s.actor_kind = 'person' AND s.pseudonym <> '';

-- name: AdoptionKindUse :one
--
-- Distinct people who loaded any artifact of one kind in the week, who loaded one in two or more
-- sessions, and who had also loaded one in the four weeks before (came back). Volume: people.
SELECT COUNT(DISTINCT a.pseudonym) AS people,
       COUNT(DISTINCT CASE WHEN a.sessions >= 2 THEN a.pseudonym END) AS repeat_people,
       COUNT(DISTINCT CASE WHEN EXISTS (
         SELECT 1 FROM artifact_person_week p INDEXED BY idx_artifact_person_week_name
         WHERE p.kind = a.kind AND p.pseudonym = a.pseudonym
           AND p.week >= sqlc.arg(prior_from) AND p.week < a.week
       ) THEN a.pseudonym END) AS returning_people
FROM artifact_person_week a INDEXED BY idx_artifact_person_week_name
WHERE a.kind = sqlc.arg(kind) AND a.week = sqlc.arg(week);

-- name: ArtifactFirstSeenAll :many
--
-- Every artifact's first-seen week (kept forever, survives retention).
SELECT artifact, kind, first_week, is_org, is_builtin
FROM artifact_first_seen INDEXED BY idx_artifact_first_seen_name
WHERE artifact > '';

-- name: RolloutReach :many
--
-- Each rollout row with the distinct people who have ever loaded the artifact up to to_week
-- (rollout progress: N of M enrolled). Volume column: people.
SELECT r.artifact, r.kind, r.arrived_at, r.mode,
       (SELECT COUNT(DISTINCT a.pseudonym) FROM artifact_person_week a INDEXED BY idx_artifact_person_week_name
         WHERE a.artifact = r.artifact AND a.kind = r.kind AND a.week <= sqlc.arg(to_week)) AS people
FROM rollouts r
ORDER BY r.arrived_at DESC, r.artifact;

-- ---- Overview widgets over the raw window (kept 90 days; 12 weeks fit) ----------------------

-- name: ModelSpendDaily :many
--
-- Spend and turns per model and UTC day, person sessions only (widget: spend by model). The
-- caller buckets days into ISO weeks. Volume column: turns.
SELECT CAST(t.ts / 86400 AS INTEGER) AS day,
       COALESCE(NULLIF(t.model, ''), 'unknown') AS model,
       COUNT(*) AS turns,
       CAST(COALESCE(SUM(t.cost_usd), 0) AS REAL) AS cost_usd
FROM turns t
WHERE t.ts >= sqlc.arg(from_ts) AND t.ts < sqlc.arg(to_ts)
  AND t.session_id IN (SELECT session_id FROM sessions WHERE actor_kind = 'person' AND pseudonym <> '')
GROUP BY day, model;

-- name: AttributedSpendDaily :many
--
-- Spend attributed to one kind of artifact (e.g. 'subagent') per name and UTC day (widget:
-- sub-agent spend). Volume column: turns.
SELECT CAST(c.ts / 86400 AS INTEGER) AS day, c.name,
       COUNT(*) AS turns,
       CAST(COALESCE(SUM(c.cost_usd), 0) AS REAL) AS cost_usd
FROM artifact_costs c
WHERE c.kind = sqlc.arg(kind) AND c.ts >= sqlc.arg(from_ts) AND c.ts < sqlc.arg(to_ts)
  AND c.session_id IN (SELECT session_id FROM sessions WHERE actor_kind = 'person' AND pseudonym <> '')
GROUP BY day, c.name;

-- name: ToolFailures :many
--
-- Calls and failures per tool name in the window (widget: tool failure rate). Volume column:
-- calls.
SELECT tool_name, COUNT(*) AS calls,
       CAST(SUM(CASE WHEN succeeded = 0 THEN 1 ELSE 0 END) AS INTEGER) AS failed,
       CAST(COALESCE(SUM(permission_wait_ms), 0) AS INTEGER) AS wait_ms,
       CAST(SUM(CASE WHEN permission_wait_ms > 0 THEN 1 ELSE 0 END) AS INTEGER) AS waited
FROM tool_calls
WHERE ts >= sqlc.arg(from_ts) AND ts < sqlc.arg(to_ts)
  AND session_id IN (SELECT session_id FROM sessions WHERE actor_kind = 'person' AND pseudonym <> '')
GROUP BY tool_name
ORDER BY calls DESC;

-- name: ActivityHeatmap :many
--
-- Turns and distinct people per UTC weekday (0 = Sunday) and hour (widget: weekday x hour). The
-- caller blanks cells below the floor. Volume columns: turns, people.
SELECT CAST(strftime('%w', t.ts, 'unixepoch') AS INTEGER) AS weekday,
       CAST(strftime('%H', t.ts, 'unixepoch') AS INTEGER) AS hour,
       COUNT(*) AS turns,
       COUNT(DISTINCT s.pseudonym) AS people
FROM turns t
JOIN sessions s ON s.session_id = t.session_id
WHERE t.ts >= sqlc.arg(from_ts) AND t.ts < sqlc.arg(to_ts)
  AND s.actor_kind = 'person' AND s.pseudonym <> ''
GROUP BY weekday, hour;

-- name: HookTimeDaily :many
--
-- Hook runs and time per source and UTC day (widget: hook time). Volume column: runs.
SELECT CAST(h.ts / 86400 AS INTEGER) AS day, h.source,
       COUNT(*) AS runs,
       CAST(COALESCE(SUM(h.duration_ms), 0) AS INTEGER) AS duration_ms,
       COUNT(DISTINCT s.pseudonym) AS people
FROM hook_runs h
JOIN sessions s ON s.session_id = h.session_id
WHERE h.ts >= sqlc.arg(from_ts) AND h.ts < sqlc.arg(to_ts)
  AND s.actor_kind = 'person' AND s.pseudonym <> ''
GROUP BY day, h.source;

-- ---- Overview stories -------------------------------------------------------------------------

-- name: EnrollmentsJoined :one
--
-- People who enrolled in [from_ts, to_ts) (screen: Overview, What changed). A count only.
SELECT COUNT(*) AS joined
FROM enrollments
WHERE enrolled_at >= sqlc.arg(from_ts) AND enrolled_at < sqlc.arg(to_ts) AND status > '';

-- name: TeamModelSpend :many
--
-- Spend and turns per team label and model in [from_ts, to_ts), person sessions only (story: a
-- team's spend jumped, and the model behind it). The caller keeps only teams at or above the floor.
-- Volume column: turns.
SELECT e.team AS team,
       COALESCE(NULLIF(t.model, ''), 'unknown') AS model,
       COUNT(*) AS turns,
       CAST(COALESCE(SUM(t.cost_usd), 0) AS REAL) AS cost_usd
FROM turns t
JOIN sessions s ON s.session_id = t.session_id
JOIN enrollments e ON e.pseudonym = s.pseudonym
WHERE t.ts >= sqlc.arg(from_ts) AND t.ts < sqlc.arg(to_ts)
  AND s.actor_kind = 'person' AND s.pseudonym <> '' AND e.team IS NOT NULL AND e.team <> ''
GROUP BY e.team, model;

-- name: VersionWeeks :many
--
-- The fleet by Claude Code version for a span of weeks (screen: Spend by version). The caller
-- applies the floor (rollup.Versions). Volume columns: people, sessions, requests, tool_calls.
SELECT week, version, people, sessions, requests, input_tokens, cache_read_tokens,
       cache_write_tokens, output_tokens, tool_calls, file_reads, edits
FROM version_week INDEXED BY idx_version_week_cover
WHERE week >= sqlc.arg(from_week) AND week <= sqlc.arg(to_week)
ORDER BY week ASC, people DESC, version ASC;
