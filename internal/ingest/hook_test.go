package ingest

// The twelve hook shapes, driven by the real payloads Claude Code 2.1.x was observed to send
// (fixtures copied from Cardo's test/fixtures/hooks, one or more per event). Every fixture also
// feeds the marker sweep: the payloads carry CONTENT-MARKER in every content field and a real
// email address in the prompt, and none of it may reach a row.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const fixtureRoot = "../../test/fixtures/hooks"

// at is the standing receive time the fake clock answers; hook payloads carry no timestamp, so
// every hook-derived time is this one (pipeline.go: the receive clock).
const at = int64(1700000000)

func loadFixture(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureRoot, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("fixture %s: %v", rel, err)
	}
	return b
}

// newTestPipeline wires a pipeline on the fakes.
func newTestPipeline(t *testing.T, w *fakeWriter) *Pipeline {
	return New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
}

// postFixture runs one fixture through IngestHooks and returns the writer.
func postFixture(t *testing.T, rel string, orgPattern string) (*fakeWriter, error) {
	t.Helper()
	w := &fakeWriter{}
	settings := fakeSettings{}
	if orgPattern != "" {
		settings["org_artifacts"] = orgPattern
	}
	p := New(w, settings, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	return w, p.IngestHooks(context.Background(), loadFixture(t, rel))
}

func TestAllTwelveHookShapes(t *testing.T) {
	tests := []struct {
		event   string
		fixture string
		org     string
		check   func(t *testing.T, w *fakeWriter)
	}{
		{
			event:   "SessionEnd",
			fixture: "2.1.281/SessionEnd.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.sessions) != 1 || w.sessions[0].EndedAt != at {
					t.Errorf("sessions = %+v, want one session with ended_at %d", w.sessions, at)
				}
			},
		},
		{
			event:   "UserPromptSubmit",
			fixture: "2.1.281/UserPromptSubmit.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.sessions) != 1 {
					t.Errorf("sessions = %d, want the one session touch", len(w.sessions))
				}
				if len(w.turns)+len(w.toolCalls)+len(w.artifacts)+len(w.contextEvents)+len(w.policyEvents) != 0 {
					t.Errorf("UserPromptSubmit must contribute only its session touch, got turns=%d toolCalls=%d artifacts=%d context=%d policy=%d",
						len(w.turns), len(w.toolCalls), len(w.artifacts), len(w.contextEvents), len(w.policyEvents))
				}
			},
		},
		{
			event:   "UserPromptExpansion",
			fixture: "2.1.281/UserPromptExpansion.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.artifacts) != 1 {
					t.Fatalf("artifacts = %+v, want one command load", w.artifacts)
				}
				got := w.artifacts[0]
				if got.Kind != "command" || got.Name != "acme-release-notes" || got.FileKind != "project" || got.LoadReason != "slash_command" {
					t.Errorf("artifact = %+v, want the project command acme-release-notes", got)
				}
			},
		},
		{
			event:   "PermissionRequest",
			fixture: "2.1.281/PermissionRequest.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.policyEvents) != 1 {
					t.Fatalf("policyEvents = %+v, want one ask", w.policyEvents)
				}
				got := w.policyEvents[0]
				if got.Decision != "ask" || got.ToolName != "Edit" {
					t.Errorf("policy = %+v, want ask/Edit", got)
				}
			},
		},
		{
			event:   "PermissionDenied",
			fixture: "2.1.290/PermissionDenied.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.policyEvents) != 1 {
					t.Fatalf("policyEvents = %+v, want one deny", w.policyEvents)
				}
				got := w.policyEvents[0]
				if got.Decision != "deny" || got.ToolName != "Bash" {
					t.Errorf("policy = %+v, want deny/Bash", got)
				}
			},
		},
		{
			event:   "PreCompact",
			fixture: "2.1.281/PreCompact.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.contextEvents) != 1 || w.contextEvents[0].Kind != "compaction" {
					t.Errorf("contextEvents = %+v, want one compaction", w.contextEvents)
				}
			},
		},
		{
			event:   "PostCompact",
			fixture: "2.1.281/PostCompact.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.contextEvents) != 1 || w.contextEvents[0].Kind != "compaction" {
					t.Errorf("contextEvents = %+v, want one compaction", w.contextEvents)
				}
			},
		},
		{
			event:   "InstructionsLoaded",
			fixture: "2.1.281/InstructionsLoaded.user.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.artifacts) != 1 {
					t.Fatalf("artifacts = %+v, want one instructions load", w.artifacts)
				}
				got := w.artifacts[0]
				if got.Kind != "instructions" || got.FileKind != "user" || got.LoadReason != "session_start" {
					t.Errorf("artifact = %+v, want the user's CLAUDE.md as file_kind=user", got)
				}
				if got.IsOrg {
					t.Errorf("the developer's own file is not the org's: %+v", got)
				}
			},
		},
		{
			event:   "InstructionsLoaded (managed)",
			fixture: "2.1.281/InstructionsLoaded.managed-windows.json",
			check: func(t *testing.T, w *fakeWriter) {
				got := w.artifacts[0]
				if got.FileKind != "org" || !got.IsOrg {
					t.Errorf("artifact = %+v, want a managed file as the org's", got)
				}
			},
		},
		{
			event:   "InstructionsLoaded (org name)",
			fixture: "2.1.281/InstructionsLoaded.org-rule.json",
			org:     "acme-.*",
			check: func(t *testing.T, w *fakeWriter) {
				got := w.artifacts[0]
				if got.Name != "acme-security-v3.md" || !got.IsOrg {
					t.Errorf("artifact = %+v, want the org rule's own name kept", got)
				}
			},
		},
		{
			event:   "SubagentStart",
			fixture: "2.1.281/SubagentStart.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.artifacts) != 1 {
					t.Fatalf("artifacts = %+v, want one subagent load", w.artifacts)
				}
				got := w.artifacts[0]
				if got.Kind != "subagent" || got.Name != "Explore" || got.FileKind != "builtin" {
					t.Errorf("artifact = %+v, want the built-in Explore", got)
				}
			},
		},
		{
			event:   "SubagentStop",
			fixture: "2.1.281/SubagentStop.json",
			check: func(t *testing.T, w *fakeWriter) {
				// Stops alone over-count subagents (research 2026-09-24): the session touch is
				// the record that the event arrived.
				if len(w.artifacts) != 0 {
					t.Errorf("SubagentStop must not add an artifact load, got %+v", w.artifacts)
				}
				if len(w.sessions) != 1 {
					t.Errorf("sessions = %d, want the one session touch", len(w.sessions))
				}
			},
		},
		{
			event:   "PostModelSwitch",
			fixture: "2.1.289/PostModelSwitch.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.contextEvents) != 1 {
					t.Fatalf("contextEvents = %+v, want one model switch", w.contextEvents)
				}
				got := w.contextEvents[0]
				if got.Kind != "model_switch" || got.TokensBefore != 48213 || got.CostUSD != 0.05 {
					t.Errorf("context = %+v, want model_switch with the observed counts", got)
				}
			},
		},
		{
			event:   "ConfigChange",
			fixture: "2.1.281/ConfigChange.json",
			check: func(t *testing.T, w *fakeWriter) {
				if len(w.sessions) != 1 {
					t.Errorf("sessions = %d, want the one session touch", len(w.sessions))
				}
				if len(w.artifacts)+len(w.contextEvents)+len(w.policyEvents) != 0 {
					t.Errorf("ConfigChange carries no row facts, got %+v %+v %+v", w.artifacts, w.contextEvents, w.policyEvents)
				}
			},
		},
	}

	covered := map[string]bool{}
	for _, tc := range tests {
		t.Run(tc.event, func(t *testing.T) {
			w, err := postFixture(t, tc.fixture, tc.org)
			if err != nil {
				t.Fatalf("IngestHooks: %v", err)
			}
			tc.check(t, w)
			assertNoMarkers(t, w.storedValues())
			covered[tc.event] = true
		})
	}
	if len(covered) != len(tests) {
		t.Errorf("covered %d shapes, want %d", len(covered), len(tests))
	}
}

// TestEveryFixtureStoresNoMarkers sweeps every shipped fixture — not one per event — through the
// pipeline and checks that no content, path or address marker survives into any row.
func TestEveryFixtureStoresNoMarkers(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(fixtureRoot, "*", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures under %s (%v)", fixtureRoot, err)
	}
	w := &fakeWriter{}
	p := New(w, fakeSettings{"org_artifacts": "acme-.*"}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.IngestHooks(context.Background(), body); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if len(w.sessions) == 0 {
		t.Fatal("no rows at all; the sweep would be vacuous")
	}
	assertNoMarkers(t, w.storedValues())
	// The sweep must not be vacuous: an allowed artifact name is expected to survive.
	found := false
	for _, v := range w.storedValues() {
		if v == "acme-release-notes" {
			found = true
		}
	}
	if !found {
		t.Error("the artifact name acme-release-notes is missing; the marker sweep checked nothing")
	}
}

// assertNoMarkers fails when any content, path or identity marker reached a row. The markers are
// the fixtures' own: CONTENT-MARKER in every content field, marker-user in every path, the
// example-corp address in the prompt.
func assertNoMarkers(t *testing.T, values []string) {
	t.Helper()
	markers := []string{
		"CONTENT-MARKER", "marker-user", "example-corp", "marker.person",
		"payments-service", "scratchpad", "transcript", ".claude", ".jsonl",
		"C:\\", "/Users/", "payroll", "credentials",
	}
	for _, v := range values {
		for _, m := range markers {
			if strings.Contains(v, m) {
				t.Errorf("stored value %q contains the marker %q", v, m)
			}
		}
	}
}

// TestProjectDerivedFields pins the projection rules: generic names scoped per event, content
// reduced to lengths and classes, type guards, and the org-name rule.
func TestProjectDerivedFields(t *testing.T) {
	org := regexpMustCompile(t, "acme-.*")

	t.Run("prompt length is a length, never the text", func(t *testing.T) {
		keep := project("UserPromptSubmit", map[string]any{
			"hook_event_name": "UserPromptSubmit",
			"prompt":          "héllo wörld CONTENT-MARKER",
		}, nil)
		if keep["prompt_length"] != 11+len(" CONTENT-MARKER") { // runes, not bytes
			t.Errorf("prompt_length = %v, want the rune count", keep["prompt_length"])
		}
		if _, ok := keep["prompt"]; ok {
			t.Error("the prompt text survived projection")
		}
	})

	t.Run("generic names are scoped to their event", func(t *testing.T) {
		keep := project("SessionEnd", map[string]any{"reason": "prompt_input_exit"}, nil)
		if keep["session_end_reason"] != "prompt_input_exit" {
			t.Errorf("session_end_reason = %v", keep["session_end_reason"])
		}
		keep = project("ConfigChange", map[string]any{"source": "local_settings"}, nil)
		if keep["config_source"] != "local_settings" {
			t.Errorf("config_source = %v", keep["config_source"])
		}
		if _, ok := keep["session_end_reason"]; ok {
			t.Error("reason leaked onto a non-SessionEnd event")
		}
		keep = project("PostModelSwitch", map[string]any{"source": "picker"}, nil)
		if keep["model_switch_source"] != "picker" {
			t.Errorf("model_switch_source = %v", keep["model_switch_source"])
		}
		keep = project("PreCompact", map[string]any{"trigger": "manual"}, nil)
		if keep["compaction_reason"] != "manual" {
			t.Errorf("compaction_reason = %v", keep["compaction_reason"])
		}
	})

	t.Run("a prose reason is dropped, not kept as text", func(t *testing.T) {
		keep := project("SessionEnd", map[string]any{"reason": "the user closed the window after a long day"}, nil)
		if _, ok := keep["session_end_reason"]; ok {
			t.Errorf("a prose reason survived as %v", keep["session_end_reason"])
		}
	})

	t.Run("file_path derives only for InstructionsLoaded", func(t *testing.T) {
		keep := project("ConfigChange", map[string]any{"file_path": `C:\x\.claude\settings.local.json`}, nil)
		if _, ok := keep["instructions_file"]; ok {
			t.Error("a settings file was classified as instructions")
		}
		if _, ok := keep["instructions_scope"]; ok {
			t.Error("a settings file derived an instructions scope")
		}
		cases := map[string]string{
			`/home/dev/.claude/rules/x.md`:           "rule",
			`/home/dev/project/CLAUDE.md`:            "CLAUDE.md",
			`C:\dev\project\CLAUDE.local.md`:         "CLAUDE.local.md",
			`/home/dev/project/AGENTS.md`:            "AGENTS.md",
			`/home/dev/project/docs/standards-v7.md`: "other",
		}
		for fp, want := range cases {
			keep := project("InstructionsLoaded", map[string]any{"file_path": fp}, nil)
			if got := keep["instructions_file"]; got != want {
				t.Errorf("instructions_file(%q) = %v, want %v", fp, got, want)
			}
		}
		managed := project("InstructionsLoaded", map[string]any{
			"file_path": "/Library/Application Support/ClaudeCode/CLAUDE.md",
		}, nil)
		if managed["instructions_scope"] != "managed" {
			t.Errorf("instructions_scope = %v, want managed", managed["instructions_scope"])
		}
	})

	t.Run("the file's own name only for the org's artifacts", func(t *testing.T) {
		keep := project("InstructionsLoaded", map[string]any{"file_path": "/p/acme-standards-v7.md"}, org)
		if keep["instructions_name"] != "acme-standards-v7.md" {
			t.Errorf("instructions_name = %v, want the org file's name", keep["instructions_name"])
		}
		keep = project("InstructionsLoaded", map[string]any{"file_path": "/p/private-notes.md"}, org)
		if _, ok := keep["instructions_name"]; ok {
			t.Errorf("a private file name survived: %v", keep["instructions_name"])
		}
	})

	t.Run("type guards drop a value that is not the type its name means", func(t *testing.T) {
		keep := project("PostModelSwitch", map[string]any{
			"context_tokens":            "lots and lots of CONTENT-MARKER",
			"estimated_cache_write_usd": "free, says CONTENT-MARKER",
			"prompt_cache_warm":         "yes CONTENT-MARKER",
			"cache_ttl":                 "forever CONTENT-MARKER",
			"requested_model":           "the model with CONTENT-MARKER inside",
			"model_switch_source":       "a source with spaces and CONTENT-MARKER",
		}, nil)
		for _, k := range []string{"context_tokens", "estimated_cache_write_usd", "prompt_cache_warm",
			"cache_ttl", "requested_model", "model_switch_source"} {
			if _, ok := keep[k]; ok {
				t.Errorf("%s survived the type guard as %v", k, keep[k])
			}
		}
	})

	t.Run("content fields never survive projection", func(t *testing.T) {
		payload := map[string]any{"hook_event_name": "UserPromptSubmit"}
		for _, f := range hookContentFields {
			payload[f] = "CONTENT-MARKER " + f
		}
		keep := project("UserPromptSubmit", payload, org)
		for k, v := range keep {
			if s, ok := v.(string); ok && strings.Contains(s, "CONTENT-MARKER") {
				t.Errorf("field %q kept marker content: %q", k, s)
			}
		}
		for _, f := range hookContentFields {
			if _, ok := keep[f]; ok {
				t.Errorf("content field %q survived projection", f)
			}
		}
	})
}

// TestHookReceiveTimeIsTheEventTime: hook payloads carry no timestamp, so the rows carry the
// receive time and the session says the source is the hook path.
func TestHookReceiveTimeIsTheEventTime(t *testing.T) {
	w, err := postFixture(t, "2.1.281/SessionEnd.json", "")
	if err != nil {
		t.Fatal(err)
	}
	if w.sessions[0].StartedAt != at {
		t.Errorf("started_at = %d, want the receive time %d", w.sessions[0].StartedAt, at)
	}
	if w.sessions[0].Source != "hook" {
		t.Errorf("source = %q, want hook (the receive-clock mark)", w.sessions[0].Source)
	}
}

// TestNonJSONHookBodyIsRefused: a body that is not JSON must be refused, not stored raw.
func TestNonJSONHookBodyIsRefused(t *testing.T) {
	w := &fakeWriter{}
	p := newTestPipeline(t, w)
	err := p.IngestHooks(context.Background(), []byte("CONTENT-MARKER this is not json"))
	if err == nil {
		t.Fatal("a non-JSON body was accepted")
	}
	if _, ok := err.(ErrBadPayload); !ok {
		t.Errorf("error = %v (%T), want ErrBadPayload", err, err)
	}
	if len(w.sessions)+len(w.turns)+len(w.artifacts) != 0 {
		t.Errorf("a refused body stored rows: %+v", w.storedValues())
	}
}

func regexpMustCompile(t *testing.T, pattern string) *regexp.Regexp {
	t.Helper()
	re, err := regexp.Compile(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return re
}
