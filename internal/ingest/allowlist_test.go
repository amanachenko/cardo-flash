package ingest

// The allowlist is pinned here, field for field. Adding a field is a two-place change — the list
// in allowlist.go and this copy — so widening the surface never happens by editing one file. The
// second lock (hookContentFields) names what may never be on it.

import (
	"slices"
	"strings"
	"testing"
)

// pinnedAllowlist is a literal copy of hookAllowlist. Keep it in sync deliberately; the test
// fails when only one side changes.
var pinnedAllowlist = []string{
	"hook_event_name", "session_id", "prompt_id", "agent_id", "agent_type",
	"permission_mode", "effort_level",
	"session_start_reason", "model", "session_end_reason",
	"prompt_length",
	"command_name", "command_source", "expansion_type",
	"tool_name", "tool_use_id",
	"compaction_reason", "current_context_tokens", "target_tokens", "tokens_before", "tokens_after",
	"load_reason", "memory_type", "content_hash", "instructions_file", "instructions_scope",
	"instructions_name",
	"from_model", "to_model", "requested_model", "model_switch_source", "context_tokens",
	"prompt_cache_warm", "cache_ttl", "estimated_cache_write_usd",
	"config_source",
}

func TestHookAllowlistIsPinned(t *testing.T) {
	if !slices.Equal(hookAllowlist, pinnedAllowlist) {
		t.Errorf("the hook allowlist changed in one place only.\n"+
			"allowlist.go: %v\nthis test:     %v\n"+
			"if the change is meant, edit both and say why in the review.", hookAllowlist, pinnedAllowlist)
	}
}

func TestHookContentFieldsAreNeverAllowed(t *testing.T) {
	for _, f := range hookContentFields {
		if slices.Contains(hookAllowlist, f) {
			t.Errorf("content field %q is on the allowlist; it may never be", f)
		}
	}
	if len(hookContentFields) == 0 {
		t.Fatal("hookContentFields is empty; the second lock protects nothing")
	}
}

// TestHookEventsArePinned holds the registered set to the eight enroll writes. PermissionRequest
// stays off it: Claude Code acts on its answer as a decision. UserPromptSubmit, SubagentStop and
// ConfigChange stay off it too: the first sends the prompt's text and can add text to a prompt,
// and none of the three stores anything.
func TestHookEventsArePinned(t *testing.T) {
	want := []string{
		"SessionEnd", "UserPromptExpansion",
		"PermissionDenied",
		"PreCompact", "PostCompact",
		"InstructionsLoaded",
		"SubagentStart",
		"PostModelSwitch",
	}
	if !slices.Equal(hookEvents, want) {
		t.Errorf("hook events = %v, want the eight %v", hookEvents, want)
	}
	for _, dropped := range []string{"PermissionRequest", "UserPromptSubmit", "SubagentStop", "ConfigChange"} {
		if slices.Contains(hookEvents, dropped) {
			t.Errorf("%s is registered again; it stores nothing", dropped)
		}
	}
	if got := HookEvents(); !slices.Equal(got, hookEvents) {
		t.Errorf("HookEvents() = %v, want %v", got, hookEvents)
	}
}

// TestKeptFieldsMustBeNameShaped: a field on the allowlist is kept because it names something.
// Text sent in a name's place, too long or over several lines, is dropped, so the allowlist
// cannot be used to store a prompt under "tool_name".
func TestKeptFieldsMustBeNameShaped(t *testing.T) {
	payload := map[string]any{
		"session_id": "s-1",
		"tool_name":  "Bash",
		"model":      strings.Repeat("x", maxNameRunes+1),
		"agent_type": "reviewer\nrefactor the payroll export",
	}
	got := project("PermissionRequest", payload, nil)
	if got["tool_name"] != "Bash" || got["session_id"] != "s-1" {
		t.Errorf("a name was dropped: %v", got)
	}
	for _, k := range []string{"model", "agent_type"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s survived although it is not name-shaped", k)
		}
	}
}

// A subagent or command name in Claude Code never holds a space, so a short sentence in its
// place is dropped on the hook path, as asIdent drops it on the OTLP path. Without this, "fix the
// flaky login test" sent as agent_type would be stored as a subagent the person loaded.
func TestHookNamesHoldNoSentence(t *testing.T) {
	for _, c := range []struct{ event, field, name string }{
		{"SubagentStart", "agent_type", "general-purpose"},
		{"SubagentStart", "agent_type", "acme:reviewer"},
		{"UserPromptExpansion", "command_name", "deploy-check"},
		{"UserPromptExpansion", "command_name", "/acme:release"},
	} {
		if got := project(c.event, map[string]any{c.field: c.name}, nil); got[c.field] != c.name {
			t.Errorf("%s %s %q was dropped: %v", c.event, c.field, c.name, got)
		}
	}
	for _, c := range []struct{ event, field string }{
		{"SubagentStart", "agent_type"},
		{"UserPromptExpansion", "command_name"},
	} {
		for _, text := range []string{"fix the flaky login test", "review\tthis", "a b"} {
			if got := project(c.event, map[string]any{c.field: text}, nil); got[c.field] != nil {
				t.Errorf("%s %s %q survived: %v", c.event, c.field, text, got)
			}
		}
	}
}
