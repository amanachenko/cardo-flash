package backfill

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One session: a prompt, an assistant response streamed as two lines (same message id), a Bash
// git commit, an Edit that failed, an Agent call, a Skill call, a slash command, a compaction,
// a pr-link, and a sub-agent line on the same session. Every content-bearing value carries
// CONTENT-MARKER; none of it may reach the emitted telemetry.
const transcript = `{"type":"user","sessionId":"s1","timestamp":"2026-11-10T10:00:00Z","version":"2.1.300","message":{"role":"user","content":"CONTENT-MARKER fix the build"}}
{"type":"assistant","sessionId":"s1","timestamp":"2026-11-10T10:00:05Z","version":"2.1.300","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"text","text":"CONTENT-MARKER ok"}],"usage":{"input_tokens":10,"output_tokens":1}}}
{"type":"assistant","sessionId":"s1","timestamp":"2026-11-10T10:00:06Z","version":"2.1.300","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"git add -A && git commit -m 'CONTENT-MARKER'"}},{"type":"tool_use","id":"t2","name":"Edit","input":{"file_path":"/CONTENT-MARKER/a.go"}}],"usage":{"input_tokens":10,"output_tokens":50,"cache_read_input_tokens":900,"cache_creation_input_tokens":30}}}
{"type":"user","sessionId":"s1","timestamp":"2026-11-10T10:00:08Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"CONTENT-MARKER [main abc] done"},{"type":"tool_result","tool_use_id":"t2","is_error":true,"content":"CONTENT-MARKER not found"}]}}
{"type":"assistant","sessionId":"s1","timestamp":"2026-11-10T10:01:00Z","message":{"id":"m2","model":"claude-haiku-5-5","content":[{"type":"tool_use","id":"t3","name":"Agent","input":{"subagent_type":"Explore","prompt":"CONTENT-MARKER"}},{"type":"tool_use","id":"t4","name":"Skill","input":{"skill":"tdd"}}],"usage":{"input_tokens":5,"output_tokens":5}}}
{"type":"assistant","sessionId":"s1","isSidechain":true,"timestamp":"2026-11-10T10:01:10Z","message":{"id":"m3","model":"claude-haiku-5-5","content":[{"type":"text","text":"CONTENT-MARKER"}],"usage":{"input_tokens":7,"output_tokens":7}}}
{"type":"user","sessionId":"s1","timestamp":"2026-11-10T10:02:00Z","message":{"role":"user","content":"<command-name>/release-notes</command-name><command-args>CONTENT-MARKER</command-args>"}}
{"type":"user","sessionId":"s1","timestamp":"2026-11-10T10:02:30Z","message":{"role":"user","content":"<command-name>/clear</command-name>"}}
{"type":"user","sessionId":"s1","isMeta":true,"timestamp":"2026-11-10T10:02:31Z","message":{"role":"user","content":"CONTENT-MARKER meta"}}
{"type":"system","subtype":"compact_boundary","sessionId":"s1","timestamp":"2026-11-10T10:03:00Z","compactMetadata":{"trigger":"auto","preTokens":150000,"postTokens":20000}}
{"type":"pr-link","sessionId":"s1","timestamp":"2026-11-10T10:04:00Z","prNumber":7,"prUrl":"https://example.com/CONTENT-MARKER"}
{"type":"pr-link","sessionId":"s1","timestamp":"2026-11-10T10:05:00Z","prNumber":7,"prUrl":"https://example.com/CONTENT-MARKER"}
not json at all
{"type":"user","sessionId":"empty","timestamp":"2026-11-10T11:00:00Z","message":{"role":"user","content":"CONTENT-MARKER no reply"}}
`

func TestParseCountsWhatTheSessionDid(t *testing.T) {
	p := NewParser()
	if err := p.Parse(strings.NewReader(transcript)); err != nil {
		t.Fatal(err)
	}
	ss := p.Sessions()
	if len(ss) != 1 {
		t.Fatalf("sessions = %d, want 1 (a session without a model call is dropped)", len(ss))
	}
	s := ss[0]
	if len(s.Requests) != 3 {
		t.Fatalf("requests = %d, want 3 (m1 streamed twice counts once)", len(s.Requests))
	}
	if r := s.Requests[0]; r.Output != 50 || r.CacheRead != 900 || r.CacheWrite != 30 {
		t.Errorf("m1 usage = %+v, want the last streamed usage", r)
	}
	if len(s.Prompts) != 1 {
		t.Errorf("prompts = %d, want 1 (tool results, meta and commands are not prompts)", len(s.Prompts))
	}
	if len(s.Tools) != 4 || !s.Tools[0].Succeeded || s.Tools[1].Succeeded {
		t.Errorf("tools = %+v", s.Tools)
	}
	if s.Tools[0].DurationMS != 2000 {
		t.Errorf("bash duration = %d ms, want 2000", s.Tools[0].DurationMS)
	}
	if len(s.Commits) != 1 || len(s.PRs) != 1 {
		t.Errorf("commits = %d, prs = %d, want 1 and 1 (a repeated pr-link is one PR)", len(s.Commits), len(s.PRs))
	}
	if len(s.Subagents) != 1 || s.Subagents[0].Name != "Explore" || len(s.Skills) != 1 || s.Requests[1].Skill != "tdd" {
		t.Errorf("subagents = %+v skills = %+v", s.Subagents, s.Skills)
	}
	if len(s.Commands) != 1 || s.Commands[0].Name != "release-notes" {
		t.Errorf("commands = %+v, want release-notes only (built-ins skipped)", s.Commands)
	}
	if len(s.Compacts) != 1 || s.Compacts[0].Pre != 150000 {
		t.Errorf("compacts = %+v", s.Compacts)
	}
	if s.AppVersion != "2.1.300" {
		t.Errorf("version = %q", s.AppVersion)
	}
}

func TestEmitCarriesNoContent(t *testing.T) {
	p := NewParser()
	if err := p.Parse(strings.NewReader(transcript)); err != nil {
		t.Fatal(err)
	}
	tel, err := Emit(p.Sessions()[0], "dev@example.org")
	if err != nil {
		t.Fatal(err)
	}
	all := [][]byte{tel.Logs, tel.Metrics}
	for _, h := range tel.Hooks {
		all = append(all, h.Body)
	}
	for _, b := range all {
		if bytes.Contains(b, []byte("CONTENT-MARKER")) {
			t.Fatalf("content reached the telemetry: %q", b)
		}
	}
	if len(tel.Hooks) != 3 { // SubagentStart, UserPromptExpansion, SessionEnd
		t.Errorf("hooks = %d, want 3", len(tel.Hooks))
	}
}

func TestGitCommitDetection(t *testing.T) {
	for cmd, want := range map[string]bool{
		"git commit -m x":                    true,
		"cd repo && git -C x commit --amend": true,
		"git add . && git commit -qF -":      true,
		"git log --oneline":                  false,
		"echo git commit":                    true, // a string in a command: accepted noise
		"git commit-tree abc":                false,
		"gitcommit":                          false,
	} {
		if got := gitCommit.MatchString(cmd); got != want {
			t.Errorf("%q: got %v want %v", cmd, got, want)
		}
	}
}

const signalsTranscript = `{"type":"assistant","sessionId":"s2","timestamp":"2026-11-10T10:00:05Z","attributionSkill":"tdd","attributionPlugin":"acme-tools","attributionMcpServer":"plugin:ctx-helper:ctx-helper","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"rm -rf CONTENT-MARKER"}}],"usage":{"input_tokens":10,"output_tokens":1}}}
{"type":"user","sessionId":"s2","timestamp":"2026-11-10T10:00:06Z","toolDenialKind":"permission-rule","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"CONTENT-MARKER denied"}]}}
{"type":"attachment","sessionId":"s2","timestamp":"2026-11-10T10:00:01Z","attachment":{"type":"skill_listing","names":["tdd","plan-check","tdd"],"content":"CONTENT-MARKER"}}
{"type":"attachment","sessionId":"s2","timestamp":"2026-11-10T10:00:02Z","attachment":{"type":"hook_success","hookEvent":"PreToolUse","hookName":"PreToolUse:Bash","command":"node \"${CLAUDE_PLUGIN_ROOT}/hooks/CONTENT-MARKER/guard-activate.js\"","durationMs":120,"stdout":"CONTENT-MARKER"}}
{"type":"attachment","sessionId":"s2","timestamp":"2026-11-10T10:00:02Z","attachment":{"type":"hook_additional_context","hookEvent":"PreToolUse","hookName":"PreToolUse:Bash","content":["CONTENT-MARKER 1234567890"]}}
{"type":"attachment","sessionId":"s2","timestamp":"2026-11-10T10:00:03Z","attachment":{"type":"hook_cancelled","hookEvent":"UserPromptSubmit","command":"~/bin/slow.sh","durationMs":1000,"timedOut":true}}
`

func TestParseSignals(t *testing.T) {
	p := NewParser()
	if err := p.Parse(strings.NewReader(signalsTranscript)); err != nil {
		t.Fatal(err)
	}
	s := p.Sessions()[0]
	r := s.Requests[0]
	if r.AttrSkill != "tdd" || r.AttrPlugin != "acme-tools" || r.AttrMCP != "plugin_ctx-helper_ctx-helper" {
		t.Errorf("attribution = %+v", r)
	}
	if s.Tools[0].DenialKind != "permission-rule" {
		t.Errorf("denial = %q", s.Tools[0].DenialKind)
	}
	if len(s.Available) != 2 {
		t.Errorf("available = %+v, want tdd and plan-check once", s.Available)
	}
	if len(s.Hooks) != 2 {
		t.Fatalf("hooks = %+v", s.Hooks)
	}
	if h := s.Hooks[0]; h.Event != "PreToolUse" || h.Source != "plugin:guard-activate" || h.DurationMS != 120 || h.ContextChars == 0 {
		t.Errorf("plugin hook = %+v", h)
	}
	if h := s.Hooks[1]; h.Source != "settings:slow" || !h.TimedOut {
		t.Errorf("settings hook = %+v", h)
	}
	tel, err := Emit(s, "dev@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(tel.Logs, []byte("CONTENT-MARKER")) {
		t.Fatal("content reached the logs")
	}
}

func TestParseReposAndSubagents(t *testing.T) {
	dir := t.TempDir()
	sess := `{"type":"user","sessionId":"s3","cwd":"/home/CONTENT-MARKER/work/payments","timestamp":"2026-11-10T10:00:00Z","message":{"role":"user","content":"go"}}
{"type":"assistant","sessionId":"s3","cwd":"/home/CONTENT-MARKER/work/payments","timestamp":"2026-11-10T10:00:05Z","message":{"id":"m1","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"git commit -m x"}},{"type":"tool_use","id":"t2","name":"Agent","input":{"subagent_type":"Explore"}}],"usage":{"input_tokens":1,"output_tokens":1}}}
{"type":"user","sessionId":"s3","timestamp":"2026-11-10T10:00:06Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"[main 1a2b3c4] CONTENT-MARKER message\n 1 file changed"}]}]}}
{"type":"pr-link","sessionId":"s3","timestamp":"2026-11-10T10:01:00Z","prNumber":12,"prRepository":"acme/payments","prUrl":"https://x/CONTENT-MARKER"}
`
	sub := `{"type":"assistant","sessionId":"s3","isSidechain":true,"agentId":"abc123","timestamp":"2026-11-10T10:00:30Z","message":{"id":"m9","model":"claude-haiku-5-5","content":[{"type":"text","text":"CONTENT-MARKER"}],"usage":{"input_tokens":5,"output_tokens":5}}}
`
	must := func(p, body string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must(filepath.Join(dir, "proj", "s3.jsonl"), sess)
	must(filepath.Join(dir, "proj", "s3", "subagents", "agent-abc123.jsonl"), sub)
	must(filepath.Join(dir, "proj", "s3", "subagents", "agent-abc123.meta.json"), `{"agentType":"Explore","toolUseId":"t2"}`)

	files, err := Files([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	p := NewParser()
	for _, f := range files {
		if err := p.ParseFile(f); err != nil {
			t.Fatal(err)
		}
	}
	s := p.Sessions()[0]
	if len(s.CommitRecs) != 1 || s.CommitRecs[0].SHA != "1a2b3c4" || s.CommitRecs[0].Repo != "acme/payments" {
		t.Errorf("commit = %+v, want sha 1a2b3c4 in acme/payments (directory mapped by the pr-link)", s.CommitRecs)
	}
	if len(s.PRRecs) != 1 || s.PRRecs[0].Number != 12 {
		t.Errorf("prs = %+v", s.PRRecs)
	}
	var sub9 *Request
	for i := range s.Requests {
		if s.Requests[i].AgentID != "" {
			sub9 = &s.Requests[i]
		}
	}
	if sub9 == nil || sub9.Subagent != "Explore" {
		t.Errorf("sidechain request = %+v, want Subagent Explore", sub9)
	}
	tel, err := Emit(s, "dev@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(tel.Logs, []byte("CONTENT-MARKER")) {
		t.Fatal("content reached the logs")
	}
}
