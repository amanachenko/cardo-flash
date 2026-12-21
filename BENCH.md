### 1.00M raw rows — 2026-11-07 14:34 UTC

- machine: darwin/arm64, load 6.47
- seed: 1040370 rows in 3.74s (130 delivery_week, 160.0k artifact_loads, 240 enrollments, 320.0k turns, 40.0k context_events, 40.0k policy_events, 400.0k tool_calls, 80.0k sessions); db 147.75M after ANALYZE
- rollup rebuild: 4.042s for 27 weeks — PASS (budget 5 s at 1M)
- rollup sizes: person_week 6.2k, artifact_person_week 61.7k, artifact_week 2.0k, team_week 212

#### Page queries (budget 200ms; each figure is the median of 15 runs, warm cache)

| query | p50 | max | rows | verdict |
|---|---|---|---|---|
| overview week (FleetSeries) | 199µs | 211µs | 1 | PASS |
| overview sparkline 12 weeks (FleetSeries) | 1.97ms | 1.987ms | 12 | PASS |
| artifacts week (ArtifactReach) | 129µs | 164µs | 75 | PASS |
| artifact detail reach 8 weeks (ArtifactReachSeries) | 26µs | 33µs | 8 | PASS |
| artifact first seen (ArtifactFirstSeen) | 10µs | 12µs | 1 | PASS |
| before/after first uses (ArtifactFirstUses) | 179µs | 381µs | 32 | PASS |
| /me + before/after windows (PersonWeekSeries) | 313µs | 323µs | 0 | PASS |
| before/after full comparison (Compare) | 5.256ms | 5.535ms | 4 | PASS |
| teams week (TeamWeeks) | 26µs | 29µs | 8 | PASS |
| delivery week (Delivery) | 34µs | 37µs | 5 | PASS |
| enrollments summary (EnrollmentsSummary) | 3.751ms | 3.777ms | 1 | PASS |
| team roster (TeamRoster) | 3.124ms | 3.277ms | 240 | PASS |

#### EXPLAIN QUERY PLAN (every page query)

`overview week (FleetSeries)`

```
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>? AND week<?)
```

`overview sparkline 12 weeks (FleetSeries)`

```
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>? AND week<?)
```

`artifacts week (ArtifactReach)`

```
SEARCH artifact_week USING COVERING INDEX idx_artifact_week_week (week>? AND week<?)
USE TEMP B-TREE FOR ORDER BY
```

`artifact detail reach 8 weeks (ArtifactReachSeries)`

```
SEARCH artifact_week USING COVERING INDEX idx_artifact_week_name (artifact=? AND kind=? AND week>? AND week<?)
```

`artifact first seen (ArtifactFirstSeen)`

```
SEARCH artifact_first_seen USING COVERING INDEX idx_artifact_first_seen_name (artifact=? AND kind=?)
```

`before/after first uses (ArtifactFirstUses)`

```
SEARCH artifact_person_week USING COVERING INDEX idx_artifact_person_week_name (artifact=? AND kind=?)
```

`/me + before/after windows (PersonWeekSeries)`

```
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>? AND week<?)
```

`before/after full comparison (Compare)`

```
SEARCH artifact_person_week USING COVERING INDEX idx_artifact_person_week_name (artifact=? AND kind=?)
```

`teams week (TeamWeeks)`

```
SEARCH team_week USING COVERING INDEX idx_team_week_week (week>? AND week<?)
USE TEMP B-TREE FOR ORDER BY
```

`delivery week (Delivery)`

```
SEARCH delivery_week USING COVERING INDEX idx_delivery_week_week (week>? AND week<?)
USE TEMP B-TREE FOR ORDER BY
```

`enrollments summary (EnrollmentsSummary)`

```
SEARCH e USING COVERING INDEX idx_enrollments_summary (status>?)
CORRELATED SCALAR SUBQUERY 1
SEARCH pw USING COVERING INDEX idx_person_week_week (week>? AND week<?)
SCALAR SUBQUERY 2
SEARCH enrollments USING COVERING INDEX idx_enrollments_team (team>?)
```

`team roster (TeamRoster)`

```
MATERIALIZE pw
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>?)
USE TEMP B-TREE FOR GROUP BY
SEARCH e USING COVERING INDEX idx_enrollments_roster (pseudonym>?)
BLOOM FILTER ON pw (pseudonym=?)
SEARCH pw USING AUTOMATIC COVERING INDEX (pseudonym=?) LEFT-JOIN
```

#### Retention trim (informational)

- delete raw rows older than 90 days: 2.602s (721374 rows removed); rollups untouched

#### Budget verdicts

- overview week (FleetSeries): PASS
- overview sparkline 12 weeks (FleetSeries): PASS
- artifacts week (ArtifactReach): PASS
- artifact detail reach 8 weeks (ArtifactReachSeries): PASS
- artifact first seen (ArtifactFirstSeen): PASS
- before/after first uses (ArtifactFirstUses): PASS
- /me + before/after windows (PersonWeekSeries): PASS
- before/after full comparison (Compare): PASS
- teams week (TeamWeeks): PASS
- delivery week (Delivery): PASS
- enrollments summary (EnrollmentsSummary): PASS
- team roster (TeamRoster): PASS

### 10.00M raw rows — 2026-11-07 14:03 UTC

- machine: darwin/arm64, 10 cores
- seed: 10400370 rows in 1m5.036s (1.60M artifact_loads, 130 delivery_week, 240 enrollments, 3.20M turns, 4.00M tool_calls, 400.0k context_events, 400.0k policy_events, 800.0k sessions); db 1.58B after ANALYZE
- rollup rebuild: 1m11.203s for 27 weeks
- rollup sizes: person_week 6.2k, artifact_person_week 62.0k, artifact_week 2.0k, team_week 212

#### Page queries (budget 300ms; each figure is the median of 15 runs, warm cache)

| query | p50 | max | rows | verdict |
|---|---|---|---|---|
| overview week (FleetSeries) | 321µs | 369µs | 1 | PASS |
| overview sparkline 12 weeks (FleetSeries) | 3.115ms | 4.008ms | 12 | PASS |
| artifacts week (ArtifactReach) | 204µs | 231µs | 75 | PASS |
| artifact detail reach 8 weeks (ArtifactReachSeries) | 41µs | 50µs | 8 | PASS |
| artifact first seen (ArtifactFirstSeen) | 16µs | 19µs | 1 | PASS |
| before/after first uses (ArtifactFirstUses) | 283µs | 301µs | 32 | PASS |
| /me + before/after windows (PersonWeekSeries) | 507µs | 512µs | 0 | PASS |
| before/after full comparison (Compare) | 8.447ms | 9.542ms | 0 | PASS |
| teams week (TeamWeeks) | 41µs | 51µs | 8 | PASS |
| delivery week (Delivery) | 56µs | 76µs | 5 | PASS |
| enrollments summary (EnrollmentsSummary) | 5.715ms | 6.013ms | 1 | PASS |
| team roster (TeamRoster) | 5.122ms | 5.421ms | 240 | PASS |

#### EXPLAIN QUERY PLAN (every page query)

`overview week (FleetSeries)`

```
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>? AND week<?)
```

`overview sparkline 12 weeks (FleetSeries)`

```
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>? AND week<?)
```

`artifacts week (ArtifactReach)`

```
SEARCH artifact_week USING COVERING INDEX idx_artifact_week_week (week>? AND week<?)
USE TEMP B-TREE FOR ORDER BY
```

`artifact detail reach 8 weeks (ArtifactReachSeries)`

```
SEARCH artifact_week USING COVERING INDEX idx_artifact_week_name (artifact=? AND kind=? AND week>? AND week<?)
```

`artifact first seen (ArtifactFirstSeen)`

```
SEARCH artifact_first_seen USING COVERING INDEX idx_artifact_first_seen_name (artifact=? AND kind=?)
```

`before/after first uses (ArtifactFirstUses)`

```
SEARCH artifact_person_week USING COVERING INDEX idx_artifact_person_week_name (artifact=? AND kind=?)
```

`/me + before/after windows (PersonWeekSeries)`

```
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>? AND week<?)
```

`before/after full comparison (Compare)`

```
SEARCH artifact_person_week USING COVERING INDEX idx_artifact_person_week_name (artifact=? AND kind=?)
```

`teams week (TeamWeeks)`

```
SEARCH team_week USING COVERING INDEX idx_team_week_week (week>? AND week<?)
USE TEMP B-TREE FOR ORDER BY
```

`delivery week (Delivery)`

```
SEARCH delivery_week USING COVERING INDEX idx_delivery_week_week (week>? AND week<?)
USE TEMP B-TREE FOR ORDER BY
```

`enrollments summary (EnrollmentsSummary)`

```
SEARCH e USING COVERING INDEX idx_enrollments_summary (status>?)
CORRELATED SCALAR SUBQUERY 1
SEARCH pw USING COVERING INDEX idx_person_week_week (week>? AND week<?)
SCALAR SUBQUERY 2
SEARCH enrollments USING COVERING INDEX idx_enrollments_team (team>?)
```

`team roster (TeamRoster)`

```
MATERIALIZE pw
SEARCH person_week USING COVERING INDEX idx_person_week_week (week>?)
USE TEMP B-TREE FOR GROUP BY
SEARCH e USING COVERING INDEX idx_enrollments_roster (pseudonym>?)
BLOOM FILTER ON pw (pseudonym=?)
SEARCH pw USING AUTOMATIC COVERING INDEX (pseudonym=?) LEFT-JOIN
```

#### Retention trim (informational)

- delete raw rows older than 90 days: 1m10.96s (7180476 rows removed); rollups untouched

#### Budget verdicts

- overview week (FleetSeries): PASS
- overview sparkline 12 weeks (FleetSeries): PASS
- artifacts week (ArtifactReach): PASS
- artifact detail reach 8 weeks (ArtifactReachSeries): PASS
- artifact first seen (ArtifactFirstSeen): PASS
- before/after first uses (ArtifactFirstUses): PASS
- /me + before/after windows (PersonWeekSeries): PASS
- before/after full comparison (Compare): PASS
- teams week (TeamWeeks): PASS
- delivery week (Delivery): PASS
- enrollments summary (EnrollmentsSummary): PASS
- team roster (TeamRoster): PASS
