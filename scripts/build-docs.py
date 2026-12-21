#!/usr/bin/env python3
"""Build the static documentation site.

The output is plain HTML. There is no runtime framework and no npm build.
Run from the repository root:

    python3 scripts/build-docs.py

The pages are written to docs/site/. Open docs/site/index.html, or serve the
repository root with `python3 -m http.server 8000` and visit /docs/site/.
"""

from __future__ import annotations

import html
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "docs" / "site"
VERSION = "0.2.0"

GROUPS = [
    ("Start here", ["index", "what-is", "glossary"]),
    ("Set up", ["admin-install", "connect-developer"]),
    ("Use it", ["dashboard", "settings", "privacy"]),
    ("Keep it running", ["operations", "troubleshooting"]),
    ("Reference", ["reference"]),
]

PAGES = [
    {
        "slug": "index",
        "nav": "Documentation home",
        "group": "Start here",
        "kicker": "Start here",
        "title": "Cardo Flash documentation",
        "description": "Plain-language documentation for Cardo Flash: install the server, connect a developer, read the dashboard and keep it running.",
        "lede": "This site explains Cardo Flash in plain language. It starts with what the tool is for, then walks through the first install, the first week, and the jobs you will repeat.",
        "body": """
<p>Cardo Flash is a small, self-hosted tool for one engineering team. It shows which Claude Code skills and MCP servers people actually use, what the work costs, and whether the work changed after an artifact arrived.</p>
<p>You do not need to know Go, SQL, or how Claude Code works inside to use this site. You need to be able to paste one command into a terminal when you install the server or join it. Every other page explains the words and the steps as they come up.</p>

<div class="path-list">
  <a href="admin-install.html"><strong>I run the server</strong><span>Install the program, open the admin page, and invite the first developer.</span><span class="arrow" aria-hidden="true">→</span></a>
  <a href="connect-developer.html"><strong>I am joining a team</strong><span>Run one command, confirm that tracking works, and learn how to leave.</span><span class="arrow" aria-hidden="true">→</span></a>
  <a href="dashboard.html"><strong>I need to read the numbers</strong><span>Understand the eight measures, the artifact table, and whether a rollout helped.</span><span class="arrow" aria-hidden="true">→</span></a>
</div>

<figure class="screenshot">
  <img src="assets/screens/overview.png" alt="The Cardo Flash overview on the Acme demo: this week's stories, rollout progress and the cache hit rate.">
  <figcaption><span>The overview on the Acme demo, a made-up organization.</span><span>Invented data</span></figcaption>
</figure>

<h2 id="one-minute">The product in one minute</h2>
<p>Cardo Flash runs on a computer you control. Claude Code on each developer's machine sends small counts to that server. The server keeps the counts in one database file and shows them on a web page.</p>
<ol>
  <li>You run one program, as a <code>systemd</code> service or in Docker. There is no Node and no separate database server.</li>
  <li>You send each developer a link. They paste one command into their terminal.</li>
  <li>After a normal Claude Code session, the page shows sessions, spend, commits, failed calls and artifact use for the week.</li>
</ol>
<p>The point is not to watch people. The point is to answer a smaller question: did the skill or MCP server we gave the team reach anyone, and did the team's work change after it arrived?</p>

<h2 id="first-week">What the first week looks like</h2>
<p>On day one you install the server and connect one developer. On day two, open the overview and check that a session arrived. Give the team a few days of normal work before you read the artifact table. One session proves the pipe works. It does not tell you whether an artifact helps.</p>
<p>At the end of the week, open <strong>Artifacts</strong>. Pick one skill or MCP server. If at least five people used it, the artifact detail page compares the same people's sessions with it against their other sessions in the same weeks (for an instructions file, which loads in every session, their four weeks before and after first loading it). Treat that as a direction to investigate, not a verdict.</p>

<div class="callout plain">
  <span class="label">The short version</span>
  <p>One binary. One database file. One page. No prompts, code, file paths or per-person ranking. The admin screens never name a person. The only person-level page is private and belongs to the person holding the link.</p>
</div>

<h2 id="where-to-go">Where to go next</h2>
<p>If you are installing the server, start with <a href="admin-install.html">Install the server</a>. If someone sent you an enroll link, read <a href="connect-developer.html">Connect a developer</a>. If the server is already running and you want to understand a number, go to <a href="dashboard.html">Read the dashboard</a>.</p>
<p>For the words used across the product, open the <a href="glossary.html">glossary</a>. For file names, commands and benchmark results, open the <a href="reference.html">technical reference</a>.</p>

<h2 id="source-docs">Source documents</h2>
<p>This site is the reading path. The repository still keeps the detailed source documents. The <a href="../../README.md">README</a>, <a href="../../docs/ADMIN.md">admin guide</a> and <a href="../../docs/DEVELOPER.md">developer guide</a> are the short references. The <a href="../../SPEC.md">spec</a>, <a href="../../ARCH.md">architecture</a>, <a href="../../ENTITIES.md">data model</a>, <a href="../../UI.md">screens and API</a> and <a href="../../BENCH.md">benchmark</a> are for people who maintain the code.</p>
""",
    },
    {
        "slug": "what-is",
        "nav": "What Cardo Flash is",
        "group": "Start here",
        "kicker": "The idea",
        "title": "What Cardo Flash is",
        "description": "A plain-language explanation of Cardo Flash, what it measures, what it refuses to do, and who it is for.",
        "lede": "Cardo Flash measures the effect of the skills and tools you give a small Claude Code team. It does not measure people.",
        "body": """
<p>Most teams can list the tools they installed. Few can show which ones reached anyone, what the work cost, or whether the work changed after the tool arrived. Cardo Flash is built for that gap.</p>
<p>It runs on your server. It keeps counts and names. It shows a week of work and a comparison for one artifact at a time. The comparison is simple: what the same people did before they started using the artifact, and what they did after.</p>

<h2 id="artifact">What an artifact means here</h2>
<p>An artifact is something you add to Claude Code to change how it works. Cardo Flash groups four kinds:</p>
<ul>
  <li><strong>A skill.</strong> A reusable instruction file that Claude Code can load for a task.</li>
  <li><strong>A command.</strong> A named action a developer can invoke.</li>
  <li><strong>An instructions file.</strong> A file such as <code>CLAUDE.md</code> that changes the default context.</li>
  <li><strong>An MCP server.</strong> A separate service that gives Claude Code extra tools or data.</li>
</ul>
<p>You do not have to know how any of these work to read the page. The page uses the same four labels whenever it lists an artifact.</p>

<h2 id="questions">Four questions the product answers</h2>
<div class="metric-list">
  <div><b>Who is on the team?</b><span>Who enrolled from this server, who was active this week, and who installed but sent nothing.</span></div>
  <div><b>What did the week cost?</b><span>Sessions, spend, commits, pull requests and the cost per shipped commit.</span></div>
  <div><b>Which artifacts reached people?</b><span>Skills, commands, instructions and MCP servers, with the number of people who used them.</span></div>
  <div><b>Did the work change?</b><span>The same people's sessions with an artifact against their sessions without it, for the people who actually used it.</span></div>
</div>

<h2 id="refuses">What it refuses to do</h2>
<p>The limits are part of the product, not a policy page added later.</p>
<ul>
  <li>It does not store prompts, code, file paths, tool parameters or email addresses.</li>
  <li>It does not show a person in the admin screens. There is no ranking, league table or per-person cost list.</li>
  <li>It does not claim hours saved, return on investment, or causality. A before/after chart is a comparison, not proof.</li>
  <li>It does not send data to a hosted service. The only outgoing calls are the GitHub sync you configure and the optional OpenRouter price sync.</li>
</ul>

<div class="callout">
  <span class="label">A useful sentence</span>
  <p>&quot;This artifact reached 12 people, and the team's failed calls per 100 tool calls moved from 9.1 to 6.4 after they started using it.&quot; That is the kind of sentence Cardo Flash can support. &quot;This person is productive&quot; is not.</p>
</div>

<h2 id="floor">The five-person floor</h2>
<p>A small group can identify a person even when the name is removed. Cardo Flash uses a floor of five people by default.</p>
<ul>
  <li>An artifact used by fewer than five people in a week is shown as <code>other</code>, not by name.</li>
  <li>A team with fewer than five active people has no row at all.</li>
  <li>You can raise the floor in Settings, and never set it below five.</li>
</ul>
<p>Built-in Claude Code artifacts and artifacts your organization marks as official are exempt from the floor. They are already known to the whole team.</p>

<h2 id="shape">What you actually run</h2>
<p>One Go program, one SQLite database file, and one web page. The program serves the admin screens, the private personal page, the Claude Code ingest endpoints and the install and enroll scripts. There is no Node process, no external database and no JavaScript build for the product, and Docker is optional.</p>
<p>The default install keeps the server on the local machine only. You can put it behind a TLS reverse proxy when the team needs to reach it over a network. The <a href="admin-install.html">install page</a> covers that.</p>

<h2 id="who">Who it is for</h2>
<p>It is for a team of roughly 5 to 30 people that already uses Claude Code and wants to know whether its shared skills and MCP servers are worth the attention. It is not for a company that wants a per-person productivity score. The product will not give you one, and you should not try to turn the artifact table into one.</p>
<p>If you are a developer joining a server, the <a href="connect-developer.html">developer page</a> explains exactly what the enroll command changes on your machine and how to remove it.</p>
""",
    },
    {
        "slug": "admin-install",
        "nav": "Install the server",
        "group": "Set up",
        "kicker": "Set up · admin",
        "title": "Install the server",
        "description": "Build Cardo Flash from its source, run it with Docker Compose or as a systemd service, open the admin page and create the first developer invite.",
        "lede": "Two ways, both on Linux: Docker Compose on one host, or the program as a systemd service. Either way you build the release from the source yourself, open the admin page and invite the first developer.",
        "body": """
<div class="callout">
  <span class="label">You build it</span>
  <p>There is no shared download server. You build Cardo Flash from its source and serve it from your own host, so the server and every developer machine run code you can read.</p>
</div>

<h2 id="compose">With Docker Compose</h2>
<p>On a Linux host with Docker, the <code>deploy/</code> folder builds the release, starts the server and puts Caddy in front for HTTPS and for the files a developer's machine downloads when it enrolls:</p>
<pre><code>cd deploy
cp .env.example .env        # set CARDO_FLASH_HOST, for example cardo.example.com
docker compose build
docker compose run --rm cardo-flash init
docker compose up -d</code></pre>
<p><code>init</code> prints the admin token. The <a href="../../deploy/README.md">Compose guide</a> covers the certificate choices, who should hold the salt and the admin token, backups and upgrades.</p>

<h2 id="install">As a systemd service</h2>
<p>On a workstation with Go, build the release for the address it will be served from:</p>
<pre><code>make release VERSION=0.2.0 BASE_URL=https://releases.example.com/cardo-flash</code></pre>
<p>Upload everything in <code>dist/</code> to that address on any web server the Linux server and the developer machines can reach. The files must sit at its root, not in a subfolder. Then, on the Linux server, over SSH:</p>
<pre><code>curl -fsSL https://releases.example.com/cardo-flash/install.sh | sh</code></pre>
<p>The installer detects the architecture, downloads the release, checks its SHA-256, installs the binary, creates <code>/var/lib/cardo-flash</code> (or <code>~/.cardo-flash</code> for a non-root install), generates the server ID, salt and admin token, installs a <code>systemd</code> service, and waits for <code>/healthz</code> to pass a real SQLite write and read.</p>

<h2 id="open">Open the page and invite a developer</h2>
<p>The <code>systemd</code> install ends with these lines:</p>
<pre><code>page:    http://127.0.0.1:8080/login
admin token (shown once; paste it into the login form): &lt;admin-token&gt;
invites: open Settings -&gt; Developers and create a one-time developer invite
data:    /var/lib/cardo-flash</code></pre>
<p>Open the <strong>page</strong> address (with Docker Compose it is <code>https://&lt;your host&gt;/login</code>) and paste the admin token into the form. The token becomes an HttpOnly cookie and sends you to the dashboard; it never goes into an address. Then open <strong>Settings -&gt; Developers</strong>, create one invite, and send the link to a developer. That is the complete setup path.</p>
<div class="callout warn">
  <span class="label">Admin and enrollment are separate</span>
  <p>The admin token opens the dashboard and is not a developer invite. Each invite enrolls one machine, expires in seven days, can be revoked, and stores only its SHA-256. Rotating the admin token does not affect existing developers or their invites.</p>
</div>

<h2 id="network">If other machines need to reach it</h2>
<p>This section is for the <code>systemd</code> install; the Compose one is already reachable over HTTPS. The default bind is <code>127.0.0.1</code>, which is right for trying it on one machine. Developer machines enroll only over HTTPS (plain HTTP only on the same machine), so keep the service on <code>127.0.0.1</code> and put a TLS reverse proxy in front of it. Caddy is enough:</p>
<pre><code>cardo.example.com {
    reverse_proxy 127.0.0.1:8080
}</code></pre>
<p>Allow ports 80 and 443 on the firewall. The page becomes <code>https://cardo.example.com/login</code>. Set that address as the public URL in Settings, and developers receive matching <code>https</code> invites.</p>

<h2 id="checks">Checks and next steps</h2>
<p>The installer already waits for <code>/healthz</code>; you only need this check when something looks wrong:</p>
<pre><code>curl -fsS http://127.0.0.1:8080/healthz</code></pre>
<p>Then read the <a href="connect-developer.html">connect a developer</a> page and open the <a href="dashboard.html">dashboard guide</a> after the first session. The <a href="operations.html">operations page</a> covers backups, upgrades and removal.</p>
""",
    },
    {
        "slug": "connect-developer",
        "nav": "Connect a developer",
        "group": "Set up",
        "kicker": "Set up · developer",
        "title": "Connect a developer",
        "description": "What the Cardo Flash enroll command changes on a developer machine, how to verify tracking, and how to remove it.",
        "lede": "This page is for a developer joining a Cardo Flash server. The setup is one command. You do not install a package manager, a database, or a background program.",
        "body": """
<p>The server is a Linux machine. Your development machine can be macOS or Linux. The enroll command talks to the server; it does not install a server on your laptop.</p>
  <div class="callout warn">
    <span class="label">Your invite is one-time</span>
    <p>The owner creates a separate invite for you in Settings. It expires after seven days, can be revoked, and is shown only once. It cannot open the admin page, and it can enroll one machine. Use only the link the owner sent you.</p>
  </div>
<h2 id="need">What you need</h2>
<ul>
  <li>A Linux or macOS developer machine with <code>sh</code>, <code>curl</code> and <code>tar</code> (<code>wget</code> can stand in for <code>curl</code> only when every download is plain <code>http://</code> from this same machine: the server's address and the release it serves).</li>
  <li>Claude Code 2.1 or newer.</li>
  <li>Your one-time invite from the person who runs the server. It looks like this:</li>
</ul>
<pre><code>https://cardo.example.com/enroll.sh?i=&lt;invite&gt;</code></pre>
<p>The address starts with <code>https://</code>. The enrollment carries your email, and your settings will carry the server's ingest token, so the script refuses a plain <code>http://</code> address unless the server runs on your own machine.</p>
<p>To read the script before it runs, download it, read it, then run it: <code>curl -fsSL "&lt;link&gt;" -o enroll.sh</code>, open <code>enroll.sh</code>, then <code>sh enroll.sh</code>.</p>
<div class="callout">
  <span class="label">The invite is for one server</span>
  <p>The link is specific to the server that issued it. Do not reuse it with another host. A machine can be bound to one Cardo Flash server at a time. The script refuses a different server unless you explicitly ask to switch. A spent invite can still fetch the removal script, but it cannot enroll another machine.</p>
</div>

<h2 id="run">Run the command</h2>
<p>Paste this into your terminal, with the link from the owner:</p>
<pre><code>curl -fsSL "https://cardo.example.com/enroll.sh?i=&lt;invite&gt;" | sh</code></pre>
<p>The script asks for your email. If you prefer one line, pass it yourself:</p>
<pre><code>curl -fsSL "https://cardo.example.com/enroll.sh?i=&lt;invite&gt;" \\
  | sh -s -- --email you@example.com</code></pre>
<p>Use the email you sign in to Claude Code with. Claude Code puts that address on its telemetry, and the server finds your sessions by it. The script suggests your git email; if Claude Code knows you by another address, type that one. Otherwise your sessions still count in the organization's totals, but your own page and your team's row stay empty.</p>
<p>The email goes to the server once. The server hashes it with its local salt and does not store the address. The hash is how your sessions join the team's totals and how the private personal page finds your rows.</p>

<h2 id="changes">What the command changes</h2>
<p>The script checks the server's health and your settings file before it sends or writes anything. On success it:</p>
<ol>
  <li>Backs up <code>~/.claude/settings.json</code> as <code>settings.json.cardo-flash.bak</code>, the first time only.</li>
  <li>Adds the telemetry keys to the <code>env</code> block and 8 HTTP hooks to that settings file, none of them the PermissionRequest hook, whose answer Claude Code would let approve or deny a permission prompt for you. Each hook has a one second timeout and carries the server's id. Nothing else in the file changes: every other key keeps its place and its exact text.</li>
  <li>Writes <code>~/.cardo-flash/client.json</code>, readable only by you, with the server URL, the server ID, the enrollment time, a key that can only ask for a new link to your own page, and a note of each <code>env</code> key it changed with the value it had before. It does not keep the invite or the email.</li>
  <li>Prints <code>your_page:</code>, the link to your own page. Only you get it.</li>
  <li>Deletes the temporary binary. You do not get a <code>cardo-flash</code> command on your PATH and nothing keeps running in the background.</li>
</ol>
<p>The script prints a diff. A healthy diff shows changes only inside <code>env</code> and <code>hooks</code>. If it shows anything else, stop and ask the owner before you continue.</p>
<div class="callout warn">
  <span class="label">If Claude Code already sends telemetry somewhere</span>
  <p>Claude Code sends its telemetry to one place. If your settings already point it at another collector, the script stops, changes nothing and does not spend your invite. To send it to this server instead, run the same command with <code>| sh -s -- --replace-otel</code>. Removing Cardo Flash later puts the other collector's values back.</p>
</div>

<h2 id="verify">Check that it works</h2>
<p>Start Claude Code as usual and do a small session. The session should appear on the server's Overview within a minute. The health endpoint is a useful first check:</p>
<pre><code>curl -fsS https://cardo.example.com/healthz</code></pre>
<p>You want <code>"ok":true</code> and <code>"db":"rw"</code>. A timeout is a network or server problem, not a Claude Code settings problem. If the health check works but no session appears, restart Claude Code and check that the settings file is the one Claude Code reads.</p>

<h2 id="private">Your own page</h2>
<p>The enroll command printed the link to your own page. It looks like this:</p>
<pre><code>your_page: https://cardo.example.com/me#t=&lt;personal-token&gt;</code></pre>
<p>The page shows your sessions, spend, commits, failed calls, loops, compactions and the context at the start of a session. Each number sits beside your own eight-week median. Only you get the link: the admin cannot make, list or open one. Other developers cannot open it either.</p>
<p>The link is a password. Keep it private. If you lose it or it leaks, get a new one from the machine you enrolled; the old one stops opening:</p>
<pre><code>curl -fsSL "https://cardo.example.com/enroll.sh" | sh -s -- --me</code></pre>

<h2 id="remove">Remove Cardo Flash</h2>
<p>Run the server's enroll link, with no invite, and <code>--remove</code>. It works after your invite was used, expired or revoked:</p>
<pre><code>curl -fsSL "https://cardo.example.com/enroll.sh" | sh -s -- --remove</code></pre>
<p>It takes out what enrollment put in and nothing else: the server's hooks, found by the id they carry, and each <code>env</code> key it wrote, put back to the value it had before or taken out if it was not there. Then it deletes <code>~/.cardo-flash/client.json</code>. Anything you changed after enrolling stays. If nothing changed, the file comes back byte for byte and the backup is deleted; otherwise the backup stays for you to compare, and the command says where.</p>

<h2 id="switch">Switch to another server</h2>
<p>If you change teams, run the new server's invite link with <code>--switch</code>:</p>
<pre><code>curl -fsSL "https://new-server.example.com/enroll.sh?i=&lt;new-invite&gt;" \\
  | sh -s -- --switch</code></pre>
<p>The script backs up the old binding, replaces the old server's telemetry values and hooks with the new server's, and keeps the record of what your settings held before the first enrollment. You should end with one server's hooks, not two.</p>

<h2 id="privacy">What Cardo Flash collects from your sessions</h2>
<p>Counts and names, not content. The server keeps session events, tool call counts, failed call counts, model identifiers, token and cost numbers, artifact names, commit and pull request counters, and timestamps.</p>
<p>Some of what arrives is more than that. Claude Code sends each hook's whole payload, so every event carries your working directory, the permission events carry the tool's input, and a prompt that starts with a slash command arrives whole with the command event. These travel over <code>https</code> and are dropped on arrival, before anything is written. A prompt without a slash command is not sent: enrollment does not register the hook that would carry it. Your email is sent once, when you enroll, and hashed on arrival.</p>
<p>If you think a deployment is collecting more than that, do not enroll. Ask the owner for the server's <code>SPEC.md</code> and its settings. The privacy contract is part of the product, not a separate policy page.</p>
""",
    },
    {
        "slug": "dashboard",
        "nav": "Read the dashboard",
        "group": "Use it",
        "kicker": "Use it · the page",
        "title": "Read the dashboard",
        "description": "A plain-language guide to every number and screen in Cardo Flash, including whether a rollout helped and the private personal page.",
        "lede": "The dashboard is a reading tool, not a scoreboard. This page explains what each number means, what sits beside it, and what you should not conclude from it.",
        "body": """
<div class="callout">
  <span class="label">Start with the question</span>
  <p>Do not open the dashboard and look for the biggest number. Pick a question first: who used the artifact, what did the week cost, or did the work change after the artifact arrived. Then find the screen that answers it.</p>
</div>

<h2 id="top">The top of the page</h2>
<p>The top bar shows the selected week, the time of the last event, the database size and the version. Use the week picker to move back. The <strong>Data as of</strong> line tells you when the rollups were last rebuilt. A page that looks empty may be a week with no sessions.</p>

<h2 id="overview">Overview: the eight numbers</h2>
<figure class="screenshot">
  <img src="assets/screens/overview.png" alt="Overview on the Acme demo: this week's stories, rollout progress, and the cache hit rate with the changes of each week drawn on it.">
  <figcaption><span>Overview</span><span>Acme demo · Week 17</span></figcaption>
</figure>
<p>A new server's Overview opens with the week's stories, the eight numbers below, what changed and the artifacts of the week. The Acme demo in the picture is set up to show its stories, rollout progress and the cache hit rate instead. <strong>Customize</strong> changes which panels show. The eight numbers sit in one row of small charts, and each opens its own page with twelve weeks and the breakdown behind it.</p>
<table>
  <thead><tr><th>Number</th><th>What it means</th><th>Read it with</th></tr></thead>
  <tbody>
    <tr><td>Active people</td><td>People who sent at least one session this week.</td><td>Enrolled people, and the no-data count.</td></tr>
    <tr><td>Sessions</td><td>Claude Code sessions with events. This is the unit of work.</td><td>Nothing. It is a count, not a score.</td></tr>
    <tr><td>Spend</td><td>Measured or estimated Claude Code cost for the week.</td><td>The estimated share and the number of turns.</td></tr>
    <tr><td>Commits</td><td>Commits reported by Claude Code or the GitHub sync.</td><td>Sessions.</td></tr>
    <tr><td>Pull requests merged</td><td>PRs merged in the week.</td><td>PRs opened and sessions.</td></tr>
    <tr><td>Cost per commit</td><td>Spend divided by commits.</td><td>Commits. A cost without a denominator is noise.</td></tr>
    <tr><td>Failed calls per 100</td><td>Failed tool calls per 100 tool calls.</td><td>Tool calls. The rate must show its volume.</td></tr>
    <tr><td>Loops and compactions per 100 sessions</td><td>Retry loops and context compactions per 100 sessions.</td><td>Sessions. High values mean sessions are getting stuck.</td></tr>
  </tbody>
</table>
<p>Every rate sits beside the count that produced it. If a number has no volume, treat it as incomplete. A missing signal is shown as &quot;not observed&quot;, not zero. Spend with tokens but no known price is shown as &quot;unpriced models&quot;, not <code>$0.00</code>.</p>

<h2 id="artifacts">Artifacts: what reached people</h2>
<figure class="screenshot">
  <img src="assets/screens/artifacts.png" alt="Artifact table with kind, scope, people this week, share of active people and a 12-week trend, and a folded other row.">
  <figcaption><span>Artifacts</span><span>Named only above the floor</span></figcaption>
</figure>
<p>The table has one row per artifact for the week: its name, kind, scope, the people who used it, their share of the active people, and a small twelve-week trend. The scope is one of four labels: <strong>Org</strong> (on your organization's list in Settings), <strong>Home-grown</strong> (made inside the organization), <strong>Third-party</strong> (a public tool such as <code>github</code> or <code>sentry</code>) or <strong>Built-in</strong> (Claude Code's own commands and subagents). The page opens on org and home-grown artifacts; the chips switch to one scope, to dead artifacts (no use in four weeks) or to all of them.</p>
<p>A home-grown or third-party artifact used by fewer than five people is folded into <code>other</code>. That is not a bug. The name would identify a small group. Official artifacts and Claude Code built-ins stay named because the whole team already knows them.</p>
<p>Click any row to open the artifact page. The detail page is where you ask whether the artifact helped, and not whether people clicked it.</p>

<h2 id="registry">Rollouts and changes: what you shipped and what you changed</h2>
<p>The second tab on the Artifacts page is your organization's own record. <strong>Rollouts</strong> lists what you shipped: the artifact, since when, who decided (the organization, for everyone, or teams picking it up themselves), what should improve, and a note. Do not infer a rollout from usage: the list separates &quot;we shipped this&quot; from &quot;someone happened to load it&quot;. Who decided sets how spread reads: for a rollout it is reach, for a team's choice it is a vote.</p>
<p><strong>Changes to what people already use</strong> is for edits. Claude Code reports which skill, rule file or CLAUDE.md a session loaded, never what the file said, so when someone adds a step to a skill or rewrites the organization's CLAUDE.md, nothing in the data moves. The same goes for the managed settings: turning on tool search or allowing a command leaves no trace in a session's data. Record the change here: what changed (an artifact, the organization's CLAUDE.md, the managed settings, or one repository's CLAUDE.md), the day, and the change in a few words. Example: &quot;7 Apr, deploy-check: Added a staging smoke test step.&quot; Each rollout and change draws a line on every weekly chart and on the Timeline.</p>
<p><strong>What should improve</strong> picks the measure the artifact's &quot;Did it help?&quot; panel opens on. Leave it on &quot;The usual for its kind&quot; and a skill, a command or a rule file opens on retry loops, anything else on failed calls. Pick a goal when you know it beforehand, for example &quot;Lower cost per prompt&quot; for a skill meant to save tokens. Pick &quot;Something Cardo Flash can't see&quot; for an artifact whose purpose the telemetry cannot show, such as better reviews: the panel then names no main measure and says so. An artifact's page has <strong>Record a change</strong> and <strong>Register as a rollout</strong> buttons that open the form filled in for it.</p>
<p>Each recorded change has its own page, <strong>Did the change help?</strong> It takes the same people's sessions the change touched and compares the four weeks before it with the weeks after it; the week of the change is left out. A change to an artifact touches the sessions that loaded it. A change to a repository's CLAUDE.md touches the sessions that committed to that repository, the only ones known to work there. Under the numbers sits the check: the same people's other sessions in the same weeks. If those moved just as much, a release or a busy month moved both, and the change is not the reason. Example: &quot;In sessions with deploy-check: 4.7 failed calls per 100 tool calls after the change, 7.4 before&quot;, and under it &quot;Their other sessions in the same weeks: 9.4 after, 8.8 before (+8%)&quot;: the other sessions did not fall, so the change is the likelier reason. The organization's CLAUDE.md loads in every session and the managed settings apply to every session, so their pages have nothing to check against and say so.</p>

<h2 id="detail">An artifact's page: did it help?</h2>
<figure class="screenshot">
  <img src="assets/screens/artifact-detail.png" alt="Did it help? on /deploy-check: retry loops per 100 sessions for the same 22 people, with it and without it.">
  <figcaption><span>An artifact's page</span><span>Direction, not proof</span></figcaption>
</figure>
<p>The page opens with when the artifact was first used and how many people use it this week, then who uses it week by week and by area. For an instructions file whose name carries a version (style-v2.md, style-v3.md), a small table shows which version each area loads. Claude Code reports a file by its path, never what it says, so a file that keeps its name shows no versions: record an edit to it as a change.</p>
<p>The <strong>Did it help?</strong> panel takes the people who use the artifact and compares their sessions with it against their other sessions in the same weeks, over the last eight weeks. The same people in the same weeks: a Claude Code upgrade or a busy month falls on both sides. It needs at least five people; below that it says there are too few to compare. Example: &quot;In sessions with deploy-check, 1.7 retry loops per 100 sessions. In the same people's other sessions, 3.2.&quot; The line under it says who the numbers come from, and the ⓘ beside the sentence says how the two sides were made.</p>
<p>The panel can show five measures: retry loops, failed calls, compactions, cost per prompt and the tokens every session starts with. It opens on one, the main measure, and it is chosen before anyone looks: retry loops for a command, a skill or an instructions file, failed calls for anything else, or what you said its rollout should improve. The others are under &quot;Other views&quot;. Read the main one first; a difference in another view is not a reason to change your mind about what the artifact was for.</p>
<p>An instructions file loads in every session, so it has no &quot;without&quot;. For it, the panel compares each person's four weeks before their first load with the four weeks after, and says that learning and upgrades also explain a change. When another change landed in the same week, it warns that the two cannot be told apart.</p>
<p>When the rollout says the artifact is for something Cardo Flash cannot see, such as a review skill meant for better reviews, no measure is main. One line says so, with the reason behind its ⓘ, and points to merges and reverts on the Delivery page.</p>
<div class="callout warn">
  <span class="label">Do not over-read it</span>
  <p>A drop in failed calls after an artifact arrives is a reason to look closer. It is not proof that the artifact caused the drop. Other changes happened in the same weeks. Use the comparison to start a conversation, then run a longer comparison if the effect matters.</p>
</div>

<h2 id="spend">Spend, Friction and Timeline</h2>
<p><strong>Spend</strong> shows the week's cost by week, where it goes by area and team, the share of input read from cache for each Claude Code version, the tokens every session starts with, and the split by model. A Claude Code release that reads less from cache shows as its own line on the cache chart.</p>
<p><strong>Friction</strong> answers where sessions get stuck. It shows the steps that fail over and over, by tool and repository, and the tool calls a permission stopped. It never splits by team: a team's failure rate would rank its people.</p>
<p><strong>Timeline</strong> is the one page that puts Claude Code's releases and your own changes side by side. It shows the quarter in four lanes: Claude Code versions, your rollouts, your recorded changes, and other entries you typed in, such as a training session. A Claude Code version that read clearly less from cache than every other is drawn in red, with the numbers under the picture. The list below it says what each rollout and change did: a rollout's reach and the measure its page opens on, with it and without it; a change's measure before and after, with the same people's other sessions as the check, for example &quot;failed calls per 100 tool calls: 7.4 before, 4.7 after (−37%); their other sessions: 8.8 before, 9.4 after&quot;. Every weekly chart in the dashboard draws the rollouts, changes and entries as dark lines with a label, so you can see what else happened the week a number moved. Claude Code versions stay on the Timeline: it ships most weeks, and a line for each would cover every chart.</p>

<h2 id="delivery">Delivery: spend to shipped work</h2>
<figure class="screenshot">
  <img src="assets/screens/delivery.png" alt="Delivery screen with pull requests merged, time to merge, reverts and cost per commit, by repository.">
  <figcaption><span>Delivery</span><span>Per repository, never per person</span></figcaption>
</figure>
<p>Delivery shows the week's pull requests merged, the median time to merge, reverts, the Claude-assisted share of commits and the cost per commit. Two weekly charts show pull requests opened and merged, and the hours to merge. The table below has one row per repository, never per person; a repository fewer than five people worked in is folded into &quot;other repositories&quot;. Merges and reverts need the GitHub sync. Without it they read &quot;not observed&quot;, not zero.</p>
<p>Cost per commit is a starting point. A large refactor and a small copy change do not carry the same cost. Read the number with commit volume and the kind of work in the repository. Cardo Flash does not classify difficulty for you.</p>

<h2 id="me">Your own page</h2>
<figure class="screenshot">
  <img src="assets/screens/me.png" alt="The private page of one invented engineer: their week against their own median, and their cost per session over eight weeks.">
  <figcaption><span>Your page</span><span>Private link, own median</span></figcaption>
</figure>
<p>The private page shows your week: sessions, spend, commits, PRs, failed calls, retry loops, compactions per session and the tokens a session starts with. It compares each number with your own eight-week median, not with another person. The link belongs to you. The admin screens do not show this page.</p>
<p>Below the numbers, <strong>Your last 8 weeks</strong> opens on your cost per session, with your own median as a dashed line. A line on the chart marks a week something changed for you: most of your sessions moved onto or off a Claude Code version that reads less from cache, or the organization rolled something out. A higher cost is not worse on its own; a bigger task costs more. The other views show the tokens your sessions start with, compactions per session and failed calls per 100.</p>
<p>The page may suggest one thing: an artifact at least five people in your area use, or one of the organization's own, that you have not tried. It is a suggestion, not a score. The product does not rank people and does not tell a manager who is behind.</p>

<h2 id="not-conclude">What not to conclude</h2>
<ul>
  <li>High spend is not automatically waste. A hard architecture change can cost more than a week of small fixes.</li>
  <li>Low artifact use is not automatically failure. The team may not need that skill, or the rollout may not have reached them.</li>
  <li>&quot;Did it help?&quot; is not a controlled experiment. People choose when to use an artifact, so it shows a direction and a sample size, not proof.</li>
  <li>A missing number is not zero. &quot;Not observed&quot; means the data did not arrive.</li>
</ul>
""",
    },
    {
        "slug": "settings",
        "nav": "Settings",
        "group": "Use it",
        "kicker": "Use it · settings",
        "title": "Settings",
        "description": "How to set up teams, the rollout list, retention, GitHub and OpenRouter prices in Cardo Flash, and how people get their own page.",
        "lede": "Settings is where you tell Cardo Flash who is on the team, what you shipped, and which outside services it may contact. Every change is recorded.",
        "body": """
<figure class="screenshot">
  <img src="assets/screens/settings.png" alt="Settings page with team, artifact, cost and delivery groups.">
  <figcaption><span>Settings</span><span>The source of truth</span></figcaption>
</figure>
<p>The Settings page is the only place where product behavior changes. It writes to the server's settings table and adds an audit row for every change. Secrets are shown as <code>set</code> or <code>not set</code>; the page never prints the value back.</p>

<h2 id="server">Server and admin</h2>
<p>This group shows the server address, the server ID, the admin-token state, and the one-time actions. Rotating the admin token invalidates old login cookies; it does not affect existing developers or their invites.</p>
<p>Under <strong>Design</strong>, choose Classic (the default) or Studio. The choice is server-wide, saved as <code>ui_design</code>, audited like other settings changes, and takes effect on the next page load. It changes only how pages look: the numbers, charts, pages and privacy rules are the same in both.</p>
<div class="callout warn">
  <span class="label">Admin and enrollment are separate</span>
  <p>The admin token opens this page. It is not a developer invite. Create one-time invites under <strong>Developers</strong> below. A developer link can enroll one machine, expires after seven days, and can be revoked at any time.</p>
</div>

<h2 id="developers">Developers</h2>
<p>This group is the invite register. Each invite has a label, a created time, an expiry, and a state: active, used, expired or revoked. It never says who used an invite. The raw link is shown once when it is created; the database stores only its SHA-256. Revoke an unused invite if it was sent to the wrong person.</p>
<p>The developer command looks like <code>https://cardo.example.com/enroll.sh?i=&lt;invite&gt;</code>. It downloads the same release the server runs, enrolls one machine, and removes the binary. The server does not check that the email typed belongs to the person typing it, so send each invite only to the person it is for. A spent invite cannot enroll again; it only runs <code>--me</code> and <code>--remove</code> on the machine that used it.</p>

<h2 id="teams">Teams</h2>
<p>Upload a CSV with the columns <code>email,team</code>, or <code>email,team,area</code>. The server hashes each email with the local salt on arrival, matches the hash to an enrollment and drops the address.</p>
<p>Settings then shows how many people each team has, never who. There is no list of people or codes to read or edit: the roster exists to group people, not to look at one.</p>
<p>A team row appears only when at least five people are active in the week. Below five, the team has no row. That is deliberate: a team of one is a person.</p>

<h2 id="rollout">Artifacts</h2>
<p>What you shipped and what you changed are recorded on the Artifacts page, under <a href="dashboard.html#registry">Rollouts and changes</a>, and other events on the Timeline. This group holds the lists that tell your organization's names from the rest.</p>
<p><strong>Third-party patterns</strong> label public tools, such as <code>github</code> or <code>sentry</code>, as Third-party rather than Home-grown. Left empty, a built-in list of common services applies. The label changes nothing else: a third-party tool fewer than five people use is still folded into <code>other</code>.</p>
<p>Use the artifact patterns and repository allowlist to tell the product which names belong to your organization. Official artifacts and Claude Code built-ins stay named below the five-person floor. Home-grown artifacts do not.</p>

<h2 id="floor">Floor and retention</h2>
<p>The floor is the minimum group size. It starts at five. You can raise it, never lower it. Raising the floor hides more, not less.</p>
<p>Raw events are kept for 90 days by default. Weekly rollups stay forever. A rollup from day 91 can still answer the page; the raw rows behind it are gone. Back up before you shorten the window if you need the raw history.</p>

<h2 id="github">GitHub</h2>
<p>GitHub is optional. It adds commit and pull request detail to the Delivery page. Add a token with read access to the repositories you name, then list those repositories in Settings. It reads <code>api.github.com</code> only; GitHub Enterprise Server is not supported. It syncs when you click <b>Sync now</b>, not on a timer. The token is write-only: the page shows <code>set</code> or <code>not set</code>.</p>
<p>The adapter stores commit counts, authors hashed with the same salt, pull requests, merge time and a revert flag based on a <code>Revert ...</code> title. It does not store PR titles, descriptions, code, file paths or email addresses. Revert detection is approximate, and the page labels it that way.</p>
<p>If you do not configure GitHub, Claude Code's own OTel counters still provide commit and PR counts. You lose the per-commit detail, not the weekly totals.</p>

<h2 id="prices">OpenRouter prices</h2>
<p>The default price table is bundled with the release and works offline. Choose <code>openrouter</code> only if you want current model prices. That setting makes one request to the public OpenRouter model list when the server starts and when you click <b>Sync now</b>. The request carries no organization data and no key.</p>
<p>A failed sync keeps the previous table and marks it stale. A model that is not in the table is shown as an unpriced model. The product never turns an unknown price into <code>$0.00</code>.</p>

<h2 id="links">Personal pages</h2>
<p>Each person's <code>/me</code> page shows their own week against their own past. The enroll command prints its link on the person's machine, once. Nothing in Settings can make, list or open one, so the admin never holds a person's link.</p>
<p>If a person loses the link or shares it by mistake, they run the server's enroll link with <code>--me</code> on the machine they enrolled. They get a new link, and the old one stops opening. The database keeps only hashes.</p>

<h2 id="danger">Danger zone</h2>
<p>This group writes a copy of the database next to the live one, on the server, and shows the uninstall command. Uninstalling with <code>--purge</code> deletes the data. Make a backup first. There is no undo for a purge.</p>

<h2 id="first-setup">A safe first setup</h2>
<ol class="steps">
  <li><h3>Set the floor</h3><p>Leave it at five unless your team is larger and you want more privacy. You can raise it later.</p></li>
  <li><h3>Add teams</h3><p>Upload the <code>email,team</code> CSV. Empty teams are fine at the start.</p></li>
  <li><h3>Record what you shipped</h3><p>Add one or two artifacts to the rollout list. Do not add every skill in the catalog.</p></li>
  <li><h3>Choose prices</h3><p>Keep <code>bundled</code> for the first week. Turn on OpenRouter only if you need current model prices.</p></li>
  <li><h3>Add GitHub later</h3><p>The OTel counts work without it. Add a token when you want per-repository detail.</p></li>
</ol>

<h2 id="secrets">What is a secret here</h2>
<p>The admin token, unspent invites, the GitHub token and the data-directory salt are secrets. The page never shows a stored secret value. Do not paste any of them into a ticket, a screenshot or a chat window. If the admin token leaks, rotate it in Settings; if an invite leaks, revoke it there.</p>
""",
    },
    {
        "slug": "privacy",
        "nav": "What is stored",
        "group": "Use it",
        "kicker": "Use it · privacy",
        "title": "What is stored",
        "description": "What Cardo Flash stores, what it never stores, how the five-person floor works and where the data lives.",
        "lede": "Cardo Flash stores counts, names and hashed identities. It does not read the content of your work. This page explains the boundary in plain language.",
        "body": """
<h2 id="short">The short version</h2>
<p>Cardo Flash stores counts, artifact names, model names, timestamps and hashed identities. It does not store prompt text, code, file paths, tool parameters, git titles or email addresses. The admin screens never select a person. The only person-level page is a private link that belongs to that person.</p>

<h2 id="table">What is stored and what is not</h2>
<table>
  <thead><tr><th>Stored</th><th>Not stored</th></tr></thead>
  <tbody>
    <tr><td>Session counts and timestamps</td><td>Prompt text</td></tr>
    <tr><td>Tool call counts and failed call counts</td><td>Tool arguments or file paths</td></tr>
    <tr><td>Model names and token counts</td><td>Source code or file contents</td></tr>
    <tr><td>Artifact names and artifact kinds</td><td>PR titles, descriptions or diffs</td></tr>
    <tr><td>Spend and estimated cost</td><td>Email addresses in raw form</td></tr>
    <tr><td>Commit and pull request counters</td><td>Transcripts or chat messages</td></tr>
    <tr><td>Hashed identities and team labels</td><td>A per-person performance view</td></tr>
  </tbody>
</table>
<p>The hash uses a random salt that is created at install time and stored in the data directory. The same email always maps to the same short code on that server. Without the salt, nobody can find a person's code by hashing their email. A database copied without the salt can still name people in other ways: with the GitHub sync on, its commits can be looked up on GitHub (see the first limit below), and a team label that only one person carries names that person's code.</p>

<h2 id="floor">The floor</h2>
<p>The default floor is five people. It protects small groups from being identified by a row that contains only one or two people.</p>
<ul>
  <li>An artifact used by fewer than five people in a week is shown as <code>other</code>.</li>
  <li>A team with fewer than five active people has no row at all.</li>
  <li>Official artifacts and Claude Code built-ins are exempt, because everyone already knows them.</li>
</ul>
<p>The owner can raise the floor in Settings. It never goes below five. A raised floor can be set back down to five, so agree any raise in writing. A higher floor hides more, which is the safer direction.</p>

<h2 id="me">The private page</h2>
<p>Each person can have a private <code>/me</code> link. The link contains a bearer token. The server stores only the SHA-256 hash of that token, not the token itself. The admin screens do not show the page, and nothing in Settings can make one. If the link leaks, the person asks for a new one from the machine they enrolled, with <code>--me</code>, and the old one stops opening.</p>
<p>Whoever runs the server can still reach a person's page: by reading the database with the salt, or by enrolling a machine under that person's email with an invite. The second gives them a new link and stops the person's own, which is how the person would notice.</p>
<p>The promise is about screens, not about the database. The person who runs the server can read the database. The product's rule is that no manager's screen shows one person's figures.</p>

<h2 id="limits">Limits to know before you install</h2>
<p>These are the limits of this version, each with an example and what to do about it.</p>
<ul>
  <li><strong>Anyone who can read the server's files can pick out one person.</strong> Someone with the salt and the database can hash <code>sam@example.com</code> and find Sam's rows. With the GitHub sync on, the database alone is enough: a stored commit looked up on GitHub names the author behind a pseudonym. Give shell access, backups and copies of the data directory only to people you would trust with per-person data.</li>
  <li><strong>An invite trusts whatever email is typed into it.</strong> If Alex runs an invite and types Sam's address, Alex gets Sam's page and Sam's own link stops working. That includes the admin, so pick one who manages none of the people measured. Send each invite only to the person it is for. If someone's link stops working when they did not enroll again, give them a new invite: enrolling again moves their page back to them.</li>
  <li><strong>Every enrolled machine holds the same ingest token.</strong> It lets a machine send events, not read anything. Anyone who copies it from a settings file can send made-up sessions, and the charts will count them.</li>
  <li><strong>The GitHub token is stored as plain text in the database.</strong> Use a fine-grained token that can only read the repositories you list.</li>
  <li><strong>Team totals can be subtracted.</strong> Upload a team CSV, note a team's numbers, then upload one that moves one person out, and the difference is that person's week. Change the CSV when teams change, not to look at the difference.</li>
  <li><strong>The installers are scripts piped into <code>sh</code>.</strong> The checksum they check comes from the same place as the release, so it catches a broken download, not a changed one. Guard where the release is served like the server itself.</li>
  <li><strong>A server could answer hooks in ways that change sessions.</strong> Claude Code lets a hook's answer add text Claude reads or stop a compaction. Cardo Flash answers every hook with <code>{"ok":true}</code> and nothing else; a server someone else controls, or a changed release, need not. Enrollment never registers the PermissionRequest hook, whose answer could approve or change a permission request, so no answer can approve a tool call your developers would otherwise have been asked about.</li>
  <li><strong>Weekly totals per person are kept for good.</strong> Raw events go after the retention period. For each pseudonym and week, its totals, the artifacts it used by name and the repositories it worked in stay, with the enrollment record and the private page's open log. There is no command yet to erase one person, and removing a machine does not tell the server.</li>
  <li><strong>What the admin declares the organization's is counted at any size.</strong> A name matching the artifact patterns is always named, at any count, and a pattern such as <code>.*</code> would name what one person made. A rollout works the same way: registering a guess at someone's personal skill as a rollout shows "1 of 20 enrolled used it". Keep the patterns to your rolled-out prefix, such as <code>^acme-</code>, and register only real rollouts.</li>
  <li><strong>The GitHub sync covers everyone who commits to the listed repositories,</strong> enrolled or not, under a pseudonym of their git email. Tell them too.</li>
  <li><strong>The agent endpoint shares figures with the agent's model provider.</strong> An agent connected to <code>/mcp</code>, such as Claude Code, sends its answers to its model. Connect only one whose provider your organization already trusts with this data.</li>
  <li><strong>"Did it help?" draws one dot per person</strong> once five people qualify. A dot has no name, but someone who knows that Sam hits far more failed calls than anyone else can tell which dot is Sam's. Read the dots as a spread.</li>
  <li><strong>The organization's own totals show in any week.</strong> Team and area rows need five active people; the whole organization's numbers do not. In a week with one active person, the Overview shows that person's sessions, spend and failed calls. Enroll at least five people before you show it to anyone.</li>
  <li><strong>Some breakdowns show small groups.</strong> Spend per model each week, spend per subagent over twelve weeks, the people count in retry-loop tooltips, sessions by editor and by effort level, prompts by source, API errors and spend by context size have no floor. If Sam is the only one using a model, that model's weekly spend is Sam's.</li>
</ul>

<h2 id="where">Where the data lives</h2>
<p>Everything is in the data directory:</p>
<pre><code>config.json      bind, port, server ID, admin token, ingest token
salt             32 random bytes used to hash identities
cardo-flash.db   the SQLite database
...-wal/-shm     temporary SQLite files while the server runs
export.db        a full copy made by Settings › Export, GitHub token included
demo.db          counts from cardo-flash import, run by hand
demo-NAME.db     invented demo data</code></pre>
<p>Retention trims <code>cardo-flash.db</code> only. Move an export somewhere safe and delete it from the directory.</p>
<p>The directory should be readable only by the account that runs the server. Back up the whole directory, not the database alone. The salt is part of the identity system.</p>

<h2 id="outbound">What leaves the server</h2>
<p>If you configure neither GitHub nor OpenRouter, the program contacts no outside host. If you turn on GitHub, it sends your token and the repository names you listed to <code>api.github.com</code> and reads those repositories. If you turn on OpenRouter prices, it makes one request to the public OpenRouter model list, which carries nothing about the organization. Nothing the server collects is sent to either.</p>

<h2 id="retention">How long it stays</h2>
<p>Raw events expire after 90 days by default; a retention of 0 keeps them forever. Weekly rollups stay forever, among them each person's weekly totals, the artifacts they used and the repositories they worked in, and there is no command yet to erase one person. The page can still answer a question about an old week after the raw rows are gone. Missing data is shown as &quot;not observed&quot;, not as zero.</p>

<h2 id="developer">If you are a developer</h2>
<p>You can read this page before you enroll. If the deployment collects more than this page describes, do not enroll. Ask the owner for the server's <code>SPEC.md</code> and its settings. The contract is part of the product, not a separate marketing page.</p>
""",
    },
    {
        "slug": "operations",
        "nav": "Backups and upgrades",
        "group": "Keep it running",
        "kicker": "Keep it running",
        "title": "Backups, upgrades and removal",
        "description": "The repeat jobs for a Cardo Flash server: health checks, backups, upgrades, moving hosts and uninstalling.",
        "lede": "The server is small, but it still needs a backup, a health check and a clean exit. These are the jobs you will repeat.",
        "body": """
<h2 id="health">Everyday checks</h2>
<p>Ask the server to write and read a row:</p>
<pre><code>curl -fsS http://127.0.0.1:8080/healthz</code></pre>
<p>The answer should contain <code>"ok":true</code> and <code>"db":"rw"</code>. An open port with a failed write is still a failure. Check the page after the health check, then check the logs if a number looks stale.</p>

<h2 id="logs">Logs</h2>
<p>Use <code>journalctl -u cardo-flash</code> for a root install, or <code>journalctl --user -u cardo-flash</code> for a user install. Read the last lines first. A full disk, a read-only data directory and a busy port are the usual causes of a failed health check.</p>

<h2 id="backup">Backups</h2>
<p>Stop the service before copying the data directory. Copy the whole directory, not the database alone. The server is Linux; use <code>systemctl</code>.</p>
<pre><code># Linux, user install
systemctl --user stop cardo-flash
cp -a ~/.cardo-flash ~/cardo-flash-backup-$(date +%F)
systemctl --user start cardo-flash</code></pre>
<pre><code># Linux, root install
systemctl stop cardo-flash
cp -a /var/lib/cardo-flash /var/backups/cardo-flash-$(date +%F)
systemctl start cardo-flash</code></pre>
<p>The backup contains the salt. Keep it with the same care as the live directory. A database without its salt cannot reconnect old rows to people.</p>

<h2 id="upgrade">Upgrades</h2>
<p>Re-run the installer. The installed server can serve its own copy of the installer, which is useful when the release host is unavailable:</p>
<pre><code>curl -fsSL http://127.0.0.1:8080/install.sh | sh</code></pre>
<p>Or use the release host:</p>
<pre><code>curl -fsSL https://releases.example.com/cardo-flash/install.sh | sh</code></pre>
<p>The installer is idempotent. It keeps the data directory, the salt, the server ID and the token. Back up first if you are also changing the service manager or moving to another host.</p>

<h2 id="move">Move to another machine</h2>
<ol>
  <li>Install Cardo Flash on the new machine.</li>
  <li>Stop the new service.</li>
  <li>Copy the entire data directory from the old machine.</li>
  <li>Start the new service and check <code>/healthz</code>.</li>
</ol>
<p>Do not run two servers against the same SQLite file. One database has one writer. If you need a read-only copy, use a backup, not a shared file.</p>

<h2 id="remove">Uninstall</h2>
<p>Stop the service and remove the binary, but keep the data:</p>
<pre><code>curl -fsSL http://127.0.0.1:8080/install.sh | sh -s -- --uninstall</code></pre>
<p>Add <code>--purge</code> to delete the database, the salt and the configuration as well. There is no undo for a purge. Copy the data directory first if you may want it later.</p>
<div class="callout danger">
  <span class="label">Purging is permanent</span>
  <p><code>--purge</code> removes the salt along with the database. After that, the old pseudonyms cannot be recovered even if you have another copy of the database. Back up the whole directory before you run it.</p>
</div>

<h2 id="security">Security basics</h2>
<ul>
  <li>Keep the bind on <code>127.0.0.1</code> unless another machine needs the page.</li>
  <li>Put the server behind TLS: developer machines enroll only over <code>https</code>.</li>
  <li>Treat the admin token and unspent invites as passwords. Each person treats their own page link the same way.</li>
  <li>Keep the data directory at mode <code>0700</code> and readable only by the service account.</li>
  <li>Revoke unused invites individually; rotating the admin token is for the dashboard, not for developers.</li>
</ul>
""",
    },
    {
        "slug": "troubleshooting",
        "nav": "Fix a problem",
        "group": "Keep it running",
        "kicker": "Keep it running",
        "title": "Fix a problem",
        "description": "Common Cardo Flash problems for admins and developers, with the first check and the likely fix.",
        "lede": "Start with the health check. It tells you whether the server can write to its database before you touch settings, tokens or Claude Code.",
        "body": """
<h2 id="health">First: the health check</h2>
<pre><code>curl -fsS http://127.0.0.1:8080/healthz</code></pre>
<p>A healthy server answers with <code>"ok":true</code> and <code>"db":"rw"</code>. If that fails, the problem is the server, not the dashboard. Read the service log before you change any settings.</p>

<h2 id="admin">Admin problems</h2>
<h3>The page returns 401</h3>
<p>A request without the admin cookie that is not a browser page view, such as curl or a script, gets 401. In a browser, log in at <code>/login</code> with the admin token from the install output. From curl, send the token as <code>X-Cardo-Token</code>.</p>

<h3>The installer cannot download the release</h3>
<p>Check that the release files sit at the root of <code>BASE_URL</code>, not in a subfolder. The <code>VERSION</code> file must name the version, and the tarball and its <code>.sha256</code> file must be present. <code>CARDO_FLASH_BASE_URL</code> overrides the address stamped into the installer.</p>

<h3>The service starts but health fails</h3>
<p>Read the log with <code>journalctl -u cardo-flash</code> for a root install or <code>journalctl --user -u cardo-flash</code> for a user install. The common causes are a full disk, a data directory the service cannot write to, or a port that another process already uses.</p>

<h3>Developers cannot enroll</h3>
<p>Open the invite URL from the same address a developer will use. If you opened the page through a proxy, use the public hostname, not <code>127.0.0.1</code>. Check that the invite is still active in <strong>Settings -&gt; Developers</strong>; each invite is one-time and expires after seven days. Check that <code>/healthz</code> reports a salt version. A server without a salt refuses enrollment. Check the bind. A loopback server cannot be reached from another machine.</p>

<h3>A port change did not apply</h3>
<p><code>init</code> changes the bind and port only when you pass them explicitly. Re-run <code>init --port &lt;new-port&gt;</code> or edit <code>config.json</code> while the service is stopped, then restart. A running process does not notice a file that changed underneath it.</p>

<h3>The database keeps growing</h3>
<p>Raw rows are the largest table. Check the retention window and take a backup before you shorten it. Weekly rollups stay. The 1M-row benchmark in <a href="../../BENCH.md">BENCH.md</a> shows what a larger dataset costs.</p>

<h2 id="developer">Developer problems</h2>
<h3>The enroll link returns 404</h3>
<p>The invite is missing, expired, revoked or for a different server. Ask the owner for a fresh one-time invite. Do not edit the invite by hand.</p>

<h3>The server is unreachable</h3>
<p>Run the health check from your machine. The owner may have bound the server to <code>127.0.0.1</code>, or a firewall may block the port. On a remote network, use the public address or a VPN.</p>

<h3>The email is refused</h3>
<p>Use a normal address with one <code>@</code> and a domain. The server accepts the shape, hashes the address and never echoes it. A malformed address is rejected before it reaches storage.</p>

<h3>Claude Code sends nothing</h3>
<p>Check that Claude Code reads <code>~/.claude/settings.json</code> and that the telemetry <code>env</code> block is present. Restart Claude Code after enrollment. If you use a custom <code>CLAUDE_CONFIG_DIR</code>, point the enroll command at that settings file with <code>--settings /path/to/settings.json</code>.</p>

<h3>A hook times out</h3>
<p>Each hook has a one second timeout so Claude Code does not hang. A slow or unreachable server loses events instead of blocking your session. Fix the network path, then start a new session. The missing events will not be replayed.</p>

<h3>You need to leave</h3>
<p>Run the enroll link with <code>--remove</code>. Then check that <code>~/.claude/settings.json</code> has no <code>OTEL_EXPORTER_OTLP_ENDPOINT</code> pointing at the old server and no hook entries with <code>/v1/hooks</code> on that host.</p>

<h2 id="numbers">When a number looks wrong</h2>
<ol>
  <li>Check the selected week. A week with no sessions is empty for a reason.</li>
  <li>Check the volume beside the rate. A rate without its denominator is incomplete.</li>
  <li>Check the floor. A small artifact is shown as <code>other</code> on purpose.</li>
  <li>Check the Data as of line. The rollups may not have run yet.</li>
  <li>Read &quot;not observed&quot; as missing data, not zero.</li>
</ol>
<p>If a number still looks impossible, stop and ask the owner to check the database and the settings. Do not edit a chart or a rollup by hand.</p>
""",
    },
    {
        "slug": "glossary",
        "nav": "Glossary",
        "group": "Start here",
        "kicker": "Reference",
        "title": "Glossary",
        "description": "Plain-language definitions of the words used in Cardo Flash documentation, from artifact to rollup.",
        "lede": "The words Cardo Flash uses, in the order a new reader meets them.",
        "body": """
<dl class="glossary">
  <dt>Active person</dt><dd>A person who sent at least one Claude Code session in the selected week. Active is not the same as enrolled.</dd>
  <dt>Artifact</dt><dd>A skill, command, instructions file or MCP server that someone added to Claude Code. Cardo Flash counts which artifacts people load.</dd>
  <dt>Before/after</dt><dd>For an instructions file, which loads in every session: the same people's four weeks before their first load against their four weeks after. Learning and upgrades also explain a change, so it is a direction, not proof of cause.</dd>
  <dt>Built-in</dt><dd>An artifact that comes with Claude Code. Built-ins stay named below the five-person floor because everyone already has them.</dd>
  <dt>Claude Code</dt><dd>The coding tool that produces the sessions Cardo Flash measures. It sends counts to the server after enrollment.</dd>
  <dt>Command</dt><dd>A named action a developer can invoke in Claude Code.</dd>
  <dt>Commit</dt><dd>A saved change in a code repository. The Delivery page counts commits but does not store their messages or diffs.</dd>
  <dt>Compaction</dt><dd>The moment Claude Code shortens its context because the conversation has grown too large. A high compaction rate can mean a session is going in circles.</dd>
  <dt>Cost per commit</dt><dd>Spend divided by commits for the week. Read it with the commit count and the kind of work in the repository.</dd>
  <dt>Enrolled</dt><dd>A machine that completed the enroll script for this server. An enrolled person may still have no sessions.</dd>
  <dt>Floor</dt><dd>The minimum number of people in a group before the product shows a name or a row. The default is five and it can only be raised.</dd>
  <dt>GitHub</dt><dd>A hosting service for code repositories. The optional GitHub sync adds commit and pull request detail to the Delivery page.</dd>
  <dt>Hook</dt><dd>A small event that Claude Code sends when something happens, such as a tool call or the end of a session.</dd>
  <dt>Instructions file</dt><dd>A file such as <code>CLAUDE.md</code> that gives Claude Code standing context for a project.</dd>
  <dt>MCP server</dt><dd>A separate service that gives Claude Code extra tools or data. MCP stands for Model Context Protocol.</dd>
  <dt>Median</dt><dd>The middle value when the numbers are sorted. Cardo Flash uses medians because one very large session can pull an average far away.</dd>
  <dt>Not observed</dt><dd>The data did not arrive. It is not the same as zero. A missing PR count is &quot;not observed&quot;, not &quot;0%&quot;.</dd>
  <dt>OTel</dt><dd>OpenTelemetry, a standard format for counts and measurements. Claude Code can send cost, token, commit and PR numbers through it.</dd>
  <dt>Pull request</dt><dd>A proposed change to a repository that gets reviewed and merged. The page often calls it a PR.</dd>
  <dt>Recorded change</dt><dd>An edit to a skill, a rule file, a CLAUDE.md or the managed settings that someone wrote down on Artifacts, Rollouts and changes. Telemetry shows which file a session loaded, not what it said, and not which settings it ran under, so an edit exists in Cardo Flash only once it is recorded.</dd>
  <dt>Repository</dt><dd>A project folder tracked with Git. The Delivery page reads a repository's commits and pull requests, not its code.</dd>
  <dt>Rollout</dt><dd>A row on Artifacts, Rollouts and changes that records an artifact you shipped, its kind, since when, who decided and what should improve. It is the &quot;we shipped this&quot; list, not an inference from use.</dd>
  <dt>Rollup</dt><dd>A weekly summary built from raw events. Raw rows expire; weekly rollups stay.</dd>
  <dt>Server</dt><dd>The computer that runs Cardo Flash and keeps the database file. It can be a laptop for trying it out or a machine that stays on.</dd>
  <dt>Session</dt><dd>One run of Claude Code with a beginning and an end. It is the unit of work in most charts.</dd>
  <dt>Skill</dt><dd>A reusable instruction file that Claude Code can load for a task.</dd>
  <dt>Spend</dt><dd>The measured or estimated cost of Claude Code usage for the week. If a model has no known price, the page says &quot;unpriced models&quot; instead of showing zero.</dd>
  <dt>SQLite</dt><dd>The single-file database Cardo Flash uses. The database is the file <code>cardo-flash.db</code> in the data directory.</dd>
  <dt>Terminal</dt><dd>The text window where you paste commands. You do not need to write code to use the install or enroll command.</dd>
  <dt>TLS</dt><dd>The encryption that makes an <code>https</code> address private on the network. Put the server behind TLS before it leaves a trusted network.</dd>
  <dt>Token</dt><dd>A long password that appears in a link. The admin token opens the dashboard. A one-time invite lets one developer machine enroll. A personal token opens one private page.</dd>
  <dt>With and without</dt><dd>How an artifact's page answers &quot;Did it help?&quot;: the sessions of the people who use the artifact, with it against their other sessions in the same weeks. The same people in the same weeks, so an upgrade or a busy month falls on both sides. It needs at least five people.</dd>
  <dt>/me</dt><dd>The private page for one person. It uses its own link, shows that person's own numbers and is not visible in the admin screens.</dd>
</dl>
""",
    },
    {
        "slug": "reference",
        "nav": "Technical reference",
        "group": "Reference",
        "kicker": "Reference",
        "title": "Technical reference",
        "description": "A compact technical map for people who maintain Cardo Flash: files, commands, endpoints and benchmark results.",
        "lede": "For people who maintain the code. You do not need this page to install or use Cardo Flash.",
        "body": """
<div class="callout">
  <span class="label">Canonical sources</span>
  <p>The source Markdown remains the detailed reference. This page is a map for readers who already know the product. The <a href="../../README.md">README</a>, <a href="../../docs/ADMIN.md">admin guide</a> and <a href="../../docs/DEVELOPER.md">developer guide</a> are the short operational documents. The <a href="../../SPEC.md">spec</a>, <a href="../../ARCH.md">architecture</a>, <a href="../../ENTITIES.md">data model</a>, <a href="../../UI.md">screens and API</a> and <a href="../../BENCH.md">benchmark</a> hold the detail.</p>
</div>

<h2 id="map">Repository map</h2>
<pre><code>cmd/cardo-flash/            main, flags, wiring
internal/domain/            pure types and invariants; stdlib only
internal/app/               use cases; depends on ports, never on adapters
internal/port/              small interfaces, one per consumer
internal/adapter/http/      handlers, auth, templates
internal/adapter/sqlite/    sqlc code, repositories, schema
internal/adapter/claude/    settings merge, hook allowlist
internal/adapter/openrouter/ price client
internal/adapter/github/    commits and PRs from GitHub (optional)
internal/platform/          config, clock, ids
web/                        embedded assets
docs/                       guides, design record, this site
landing/                    standalone product page</code></pre>
<p>The dependency rule is simple: <code>internal/domain</code> and <code>internal/app</code> must not import <code>internal/adapter</code>. Generated sqlc code stays in <code>internal/adapter/sqlite</code>. The UI is server-rendered; there is no React or npm build for the product.</p>

<h2 id="commands">Commands</h2>
<pre><code>make check
make release VERSION=0.2.0 BASE_URL=https://releases.example.com/cardo-flash
node scripts/screenshots.mjs
node scripts/landing-shot.mjs
python3 scripts/build-docs.py</code></pre>
<p><code>make check</code> runs <code>go vet</code>, the full test suite and a gofmt check. <code>make release</code> writes static binaries for Linux and macOS, the tarballs, checksums, <code>install.sh</code> and <code>VERSION</code> into <code>dist/</code>. The server runs on Linux; the macOS builds are what a developer's Mac downloads to enroll. Playwright is a development-only dependency for screenshots.</p>

<h2 id="data">Data directory</h2>
<pre><code>config.json      bind, port, server ID, admin token, ingest token
salt             32 random bytes, used to hash every identity
cardo-flash.db   SQLite database
...-wal/-shm     write-ahead log while the service runs</code></pre>
<p>Keep the directory at <code>0700</code>. Back up the whole directory. A database restored without its salt loses the connection between old pseudonyms and their rows.</p>

<h2 id="endpoints">HTTP surface</h2>
<table>
  <thead><tr><th>Method and path</th><th>Purpose</th></tr></thead>
  <tbody>
    <tr><td><code>GET /</code></td><td>The dashboard. Requires the admin cookie.</td></tr>
    <tr><td><code>GET /login</code>, <code>POST /login</code></td><td>The login form; posting the admin token sets an HttpOnly cookie. A token in the address is not accepted.</td></tr>
    <tr><td><code>GET /healthz</code></td><td>Writes, reads and deletes a row before reporting <code>ok</code>.</td></tr>
    <tr><td><code>GET /install.sh</code></td><td>The embedded installer for installs and upgrades.</td></tr>
    <tr><td><code>GET /enroll.sh?i=...</code></td><td>The developer enrollment script (one-time invite).</td></tr>
    <tr><td><code>POST /v1/hooks</code></td><td>Claude Code hook ingest with an allowlist.</td></tr>
    <tr><td><code>POST /v1/logs</code></td><td>OTLP logs.</td></tr>
    <tr><td><code>POST /v1/metrics</code></td><td>OTLP metrics.</td></tr>
    <tr><td><code>POST /v1/enroll</code></td><td>Enrollment with a one-time invite; the email is hashed at receipt.</td></tr>
    <tr><td><code>GET /api/me</code></td><td>The private page data, with the personal bearer token.</td></tr>
  </tbody>
</table>

<h2 id="benchmark">Benchmark</h2>
<p>On a 1M-row dataset, <code>BENCH.md</code> records 147.75 MB after <code>ANALYZE</code>, a 4.042 s rollup rebuild, and page queries under 200 ms. The largest page query in the recorded run was the full before/after comparison at about 5.3 ms. The benchmark is a seed, not a production forecast; use it to check that a query plan is sane.</p>

<h2 id="quality">Quality gates</h2>
<ul>
  <li><code>gofmt</code>, <code>go vet</code> and the full test suite pass.</li>
  <li>No adapter imports in <code>internal/app</code> or <code>internal/domain</code>.</li>
  <li>The root <code>install.sh</code> and the embedded copy are byte-identical; <code>install_test.go</code> enforces it.</li>
  <li>The seed, screenshot and landing recipes are development tools, not product dependencies.</li>
</ul>

<h2 id="source-list">Source documents</h2>
<ul>
  <li><a href="../../README.md">README.md</a>: the product in one page.</li>
  <li><a href="../../docs/ADMIN.md">docs/ADMIN.md</a>: install, settings, operations, troubleshooting.</li>
  <li><a href="../../docs/DEVELOPER.md">docs/DEVELOPER.md</a>: enroll, verify, remove, switch.</li>
  <li><a href="../../SPEC.md">SPEC.md</a>: what it answers, what it refuses, acceptance.</li>
  <li><a href="../../ARCH.md">ARCH.md</a>: package map, dependency rule, ports.</li>
  <li><a href="../../ENTITIES.md">ENTITIES.md</a>: tables, rollups, retention.</li>
  <li><a href="../../UI.md">UI.md</a>: screens and API.</li>
  <li><a href="../../BENCH.md">BENCH.md</a>: the 1M-row benchmark.</li>
</ul>
""",
    },
]


def page_map() -> dict[str, dict]:
    return {page["slug"]: page for page in PAGES}


def page_url(slug: str) -> str:
    return "index.html" if slug == "index" else f"{slug}.html"


def toc_for(body: str) -> str:
    headings = re.findall(r'<h2 id="([^"]+)">(.*?)</h2>', body, re.S)
    if not headings:
        return ""
    links = []
    for anchor, title in headings:
        clean = html.unescape(re.sub(r"<[^>]+>", "", title)).strip()
        links.append(f'<a href="#{anchor}">{html.escape(clean)}</a>')
    return (
        '<aside class="toc" aria-label="On this page">'
        '<h2>On this page</h2>'
        + "".join(links)
        + "</aside>"
    )


def sidebar(current: str) -> str:
    groups = []
    for label, slugs in GROUPS:
        links = []
        for slug in slugs:
            page = page_map()[slug]
            selected = ' aria-current="page"' if slug == current else ""
            links.append(
                f'<a href="{page_url(slug)}"{selected}>{html.escape(page["nav"])}</a>'
            )
        groups.append(
            f'<div class="side-group" data-group="{html.escape(label)}">'
            f'<h2>{html.escape(label)}</h2>'
            + "".join(links)
            + "</div>"
        )
    return (
        '<aside class="sidebar" id="sidebar" aria-label="Documentation">'
        '<button class="sidebar-close" id="side-close" type="button" aria-label="Close menu">×</button>'
        '<div class="side-search"><label for="filter">Filter pages</label>'
        '<input id="filter" type="search" placeholder="Type a topic" autocomplete="off"></div>'
        + "".join(groups)
        + '<div class="side-empty" id="side-empty">No page matches that word.</div>'
        + f'<div class="side-foot">cardo-flash {VERSION}<br>self-hosted documentation</div>'
        "</aside>"
    )


def pager(current: str) -> str:
    slugs = [page["slug"] for page in PAGES]
    index = slugs.index(current)
    previous = page_map()[slugs[index - 1]] if index > 0 else None
    following = page_map()[slugs[index + 1]] if index + 1 < len(slugs) else None
    parts = []
    if previous:
        parts.append(
            f'<a class="prev" href="{page_url(previous["slug"])}"><small>Previous</small>'
            f'<strong>{html.escape(previous["nav"])}</strong></a>'
        )
    else:
        parts.append("<span></span>")
    if following:
        parts.append(
            f'<a class="next" href="{page_url(following["slug"])}"><small>Next</small>'
            f'<strong>{html.escape(following["nav"])}</strong></a>'
        )
    return '<nav class="pager" aria-label="Page navigation">' + "".join(parts) + "</nav>"


def layout(page: dict) -> str:
    slug = page["slug"]
    body = page["body"].strip()
    title = f'{page["title"]} · Cardo Flash docs' if slug != "index" else f'{page["title"]}'
    active_docs = ' aria-current="page"' if slug == "index" else ""
    return f"""<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{html.escape(title)}</title>
<meta name="description" content="{html.escape(page["description"])}">
<meta property="og:title" content="{html.escape(page["title"])}">
<meta property="og:description" content="{html.escape(page["description"])}">
<meta property="og:image" content="assets/logo.svg">
<link rel="icon" href="assets/favicon.svg" type="image/svg+xml">
<link rel="icon" href="assets/favicon-32.png" sizes="32x32" type="image/png">
<link rel="apple-touch-icon" href="assets/apple-touch-icon.png">
<link rel="stylesheet" href="assets/docs.css">
</head>
<body>
<a class="skip" href="#content">Skip to content</a>
<header class="top">
  <div class="top-inner">
    <a class="brand" href="index.html" aria-label="Cardo Flash documentation home">
      <img src="assets/mark.svg" alt="">
      <span>cardo</span><b>flash</b>
      <span class="docs-tag">Docs</span>
    </a>
    <nav class="top-nav" aria-label="Top">
      <a href="../../landing/index.html">Product</a>
      <a href="../../README.md">README</a>
      <a href="index.html"{active_docs}>Documentation</a>
    </nav>
    <button class="menu" id="menu" type="button" aria-label="Open page menu" aria-expanded="false" aria-controls="sidebar"><span></span></button>
  </div>
</header>
<div class="overlay" id="overlay"></div>
<div class="shell">
  {sidebar(slug)}
  <main class="doc-main" id="content">
    <article class="doc">
      <div class="crumb"><a href="index.html">Docs</a> <span aria-hidden="true">/</span> {html.escape(page["group"])}</div>
      <div class="kicker">{html.escape(page["kicker"])}</div>
      <h1>{html.escape(page["title"])}</h1>
      <p class="lede">{html.escape(page["lede"])}</p>
      <div class="doc-body">
        {body}
      </div>
      {pager(slug)}
    </article>
    {toc_for(body)}
  </main>
</div>
<footer class="footer">
  <div class="footer-inner">
    <a href="index.html">cardo-flash docs</a>
    <span class="sep">·</span>
    <a href="../../landing/index.html">Product page</a>
    <span class="sep">·</span>
    <a href="../../docs/ADMIN.md">Admin source</a>
    <span class="sep">·</span>
    <a href="../../docs/DEVELOPER.md">Developer source</a>
    <span class="footer-note">Version {VERSION} · self-hosted · no per-person ranking</span>
  </div>
</footer>
<script src="assets/docs.js"></script>
</body>
</html>
"""


def main() -> None:
    OUT.mkdir(parents=True, exist_ok=True)
    for page in PAGES:
        target = OUT / page_url(page["slug"])
        target.write_text(layout(page), encoding="utf-8")
        print(f"wrote {target.relative_to(ROOT)}")
    print(f"{len(PAGES)} pages")


if __name__ == "__main__":
    main()
