# Hook payload fixtures

Copied from [Cardo's fixtures](https://github.com/amanachenko/cardo/tree/main/test/fixtures/hooks).
`internal/ingest/hook_test.go` replays every file through the ingest pipeline and checks that only
the allowlisted fields reach storage.

Every content-bearing value in a fixture contains a marker: `CONTENT-MARKER`, a path under
`marker-user`, or an address at `example-corp.example`. The test fails if any marker reaches storage.
That makes the no-content rule a byte search over what was actually written, rather than an inspection of what
was configured. Artifact names carry no marker, because by default they are stored
(Cardo's [ADR-0025](https://github.com/amanachenko/cardo/blob/main/docs/adr/0025-artifact-names-kept-with-guardrails.md)).

## `2.1.281/`: observed field names, synthetic values

The **field names** are those Claude Code 2.1.281 sent on 2026-09-24, as recorded in
`cardo.received_keys` during two real sessions
([first](https://github.com/amanachenko/cardo/blob/main/docs/research/2026-09-24-first-real-hook-payloads.md),
[second](https://github.com/amanachenko/cardo/blob/main/docs/research/2026-09-24-second-real-session.md)). The **values** are
invented. Cardo's collector never stored a dropped field's value, so no raw payload was captured, and
none is here.

- **Types confirmed:** the `PreModelSwitch` cost fields, by a stored row in the second session. Its
  enum values (`source` `command`, `cache_ttl` `1h`) are used here too.
- **Types still guessed**, because the field was never kept: `pricing`, `globs`,
  `background_tasks` and `permission_suggestions`.

`SessionStart` and `PermissionDenied` are missing: the first never ran, and the second was not
provoked. `2.1.290/` has `PermissionDenied`, and `documented/` has `SessionStart`.

| Fixture | Covers |
|---|---|
| one per observed event, 11 | The observed shape, carrying content wherever the event carries it |
| `InstructionsLoaded.user` / `.nested` / `.org-rule` / `.managed-windows` | The derivations from `file_path`, including an organization's versioned rule name, which is kept only when it matches `CARDO_ORG_ARTIFACTS` |
| `InstructionsLoaded.include` | A versioned file that a `CLAUDE.md` imports with `@`: `load_reason=include`, and the importer's path in `parent_file_path`, which is not stored |
| `UserPromptExpansion.personal` | A command an engineer defined, kept by name |
| `PermissionRequest.subagent` / `.mcp` | A request from inside a subagent; an MCP tool name |
| `SessionEnd.prose-reason` | Prose under a field that should be an enum: not stored |
| `PreModelSwitch.wrong-types` | Text under numeric and boolean names: not stored |

The test adds one payload of its own: a `SubagentStop` past the receiver's default 100 KiB limit.

## `2.1.289/` to `2.1.291/`: one event each, observed later

Field names recorded the same way, values invented.

- **`2.1.289/PostModelSwitch`**: the keys Claude Code 2.1.289 sent on 2026-10-06 when a resumed
  session restored its model ([note](https://github.com/amanachenko/cardo/blob/main/docs/research/2026-10-06-http-hooks-wait.md)). The
  bundle hooks it in place of `PreModelSwitch`
  ([ADR-0039](https://github.com/amanachenko/cardo/blob/main/docs/adr/0039-hooks-wait-at-most-one-second.md)). `source` was not kept
  then, so its values are the documented ones: `picker` here, `resume` in `.resume`.
- **`2.1.290/PermissionDenied`**: the keys Claude Code 2.1.290 sent on 2026-10-06 when auto mode
  denied a `Bash` call ([note](https://github.com/amanachenko/cardo/blob/main/docs/research/2026-10-06-first-permission-denied.md)). It
  carries a `reason` the documentation's shape did not, under a generic name, so it is not kept.
- **`2.1.291/PostModelSwitch`**: the keys Claude Code 2.1.291 sent on 2026-10-06 for a `/model`
  before the session's first request
  ([note](https://github.com/amanachenko/cardo/blob/main/docs/research/2026-10-06-model-switch-observed.md)). It has two keys more than
  2.1.289's, `prompt_id` and `scratchpad_dir`. The source (`command`) and the zero and false
  values of the cost fields are the ones observed.

## `documented/`: from the documentation of 2026-09-23

Transcribed from the hooks documentation as fetched on 2026-09-23. **Several names in them are not
what Claude Code sends** (`user_input`, `session_end_reason`, `compaction_reason`, `config_source`,
`content_hash`, `tool_use_id`). They stay because Cardo's collector still accepts those names, so an
older or newer Claude Code release using them keeps working, and because they hold the only shape for
`SessionStart`, the one event never observed. Two variants use made-up names: `SubagentStop.private-agent` and
`PermissionRequest.mcp`.

## Recording the next version

Record a new Claude Code version the way Cardo does (its fixtures README describes it), then copy the
new directory here. Leave the existing directories as the record. That is the fixture corpus
[ADR-0014](https://github.com/amanachenko/cardo/blob/main/docs/adr/0014-version-drift.md) asks for, built without anyone's prompt text
ever having been captured.
