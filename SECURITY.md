# Security

Cardo Flash keeps data about how developers work, and its main promises are about what it will not
keep or show. A way to break one of those promises is a security problem, even when nothing crashes.

## Reporting a problem

Report it privately, with the **Report a vulnerability** button on this repository's Security tab.
Please do not open a public issue for it.

Leave out anything from a real organization: no salt, no token, no email address, no telemetry. A
report built on invented data is enough. `cardo-flash demo seed` makes a demo database, and the
hook payloads under `test/fixtures/hooks/` show the shapes Claude Code sends.

Cardo Flash is pre-1.0. Expect an acknowledgement within a week; there is no guaranteed date for a
fix. Only `main` is supported.

## What counts

Anything that breaks one of the product's promises, for example:

- an email address reaching the database, a log line or an error message unhashed;
- a person's code that can be traced back to them without the salt;
- prompt text, code, file paths or tool parameters reaching the database;
- a hook field getting past the allowlist in `internal/ingest/allowlist.go`;
- an admin screen, JSON endpoint or MCP tool that shows one person, or a home-grown artifact or team
  below the five-person floor;
- a way to open someone's `/me` page other than the one listed below;
- anything the server sends outside the network besides the two calls the admin turns on (OpenRouter
  prices and the GitHub sync);
- an invite that enrolls twice, or a request that enrolls without one.

The ordinary kinds count too: SQL injection, cross-site scripting, a cross-site request that changes
a setting, a secret written to a log, and so on.

## Known, and documented

These are limits of this version, listed in
[the admin guide](docs/ADMIN.md#before-you-install) with what to do about each. A report that
improves on one is still welcome.

- **Anyone with the salt and the database can find one person's rows** by hashing their email. With
  the GitHub sync on, the database alone is enough: a stored commit looked up on
  GitHub names the author behind a pseudonym.
- **An invite trusts whatever email is typed into it.** Whoever holds an invite can enroll as anyone
  and so open that person's page, the admin included. The real person's link then stops working.
- **Every enrolled machine shares one ingest token**, so any of them can send made-up events.
- **The GitHub token is stored as plain text** in the database.
- **Team totals can be subtracted** across two team CSV uploads to reveal one person's week.
- **The checksum the installers check comes from the same place as the release.**
- **The server does not terminate TLS.** A reverse proxy in front does; `deploy/` puts Caddy there.
- **A server could answer hooks in ways that change sessions.** Claude Code lets a hook's answer
  add text Claude reads or stop a compaction. Cardo Flash only answers `{"ok":true}`; a server
  or release someone else controls need not. Enrollment never registers the PermissionRequest
  hook, whose answer could approve, deny or rewrite a tool call, so no answer from the server can
  approve anything.
- **Weekly totals per person are kept for good**, and there is no command yet to erase one person.
- **What the admin declares the organization's is counted at any size**: names matching the
  artifact patterns, and any name registered as a rollout, even a guess at a personal skill.
- **The GitHub sync covers every author** in the listed repositories, enrolled or not.
- **The agent endpoint's answers go to the connected agent's model provider.**
- **"Did it help?" draws one dot per person** once five people qualify; a dot has no name, but
  someone who knows a person's habits can pick theirs out.
- **The organization's own totals show in any week**, so a week with one active person shows that
  person's numbers.
- **Some breakdowns have no floor**: spend per model, spend per subagent, the retry-loop tooltips,
  sessions by editor and by effort level, prompts by source, API errors and spend by context size.
  A model only one person uses shows that person's spend.

## Not Cardo Flash

Problems in Claude Code itself go to Anthropic. Problems in SQLite, Go or Caddy go to those projects.
