// Package ingest is the privacy boundary of the collector path: everything Claude Code sends —
// hook HTTP POSTs and native OTLP — passes through here before anything is written down. A hook
// payload is not telemetry; it is the input Claude Code hands a local script and it carries
// content by design (prompts, tool input, model output, file paths). So the hook surface works by
// allowlist: every field kept below was chosen because a cardo-flash question needs it and it
// carries no content. Anything Claude Code adds in a future release is dropped until someone
// decides otherwise in a reviewed change.
//
// The field list is pinned (TestHookAllowlistIsPinned) — adding a field is a two-place change this
// package and its test — and a second lock (hookContentFields) names the fields that may never be
// on it. The list and the projection rules are ported from Cardo's deploy/collector/config.yaml
// (transform/hooks); field names were observed from Claude Code 2.1.281, not derived from
// documentation.
package ingest

import (
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// hookAllowlist is every hook field that may leave the payload. It is the keep_keys list of
// Cardo's deploy/collector/config.yaml, pinned here so that widening it is a visible change.
//
// Some facts are derived from content and then the content is dropped:
//
//	prompt_length       from prompt (UserPromptSubmit)   the text itself never leaves this file;
//	                                                     enroll does not register that event, but
//	                                                     a machine whose settings name it sends
//	                                                     it, and its text stops here
//	instructions_file   from file_path    CLAUDE.md | CLAUDE.local.md | AGENTS.md | rule | other
//	instructions_scope  from file_path    "managed" when it is the org's own managed file
//	instructions_name   from file_path    the file's own name, only if it is one of the org's
//
// A generic name (reason, trigger, source, prompt) is never on the list: its meaning depends on
// the event, and the projection below maps it onto a specific name for one named event instead.
var hookAllowlist = []string{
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

// hookContentFields may never be on the allowlist. Most carry content, paths or model output. The
// rest are generic names whose meaning depends on the event (reason, trigger, source, message,
// error): the allowlist is a union across events, so one of these is mapped onto a specific name
// for one event instead. This is a second lock: the pinned list above already excludes them, but
// a change that edits both this file and the pinning test would still have to get past
// TestHookContentFieldsAreNeverAllowed.
var hookContentFields = []string{
	"user_input", "prompt", "expanded_prompt", "command_args", "tool_input", "tool_response",
	"last_assistant_message", "cwd", "transcript_path", "scratchpad_dir", "agent_transcript_path",
	"file_path", "parent_file_path", "trigger_file_path", "globs", "permission_suggestions",
	"background_tasks", "session_crons", "custom_instructions", "compact_summary",
	"message", "reason", "error", "source", "trigger",
}

// hookEvents are the eight events enroll registers (internal/adapter/claude writes them into
// ~/.claude/settings.json). Each one stores something: see the mapHook comment for the table it
// lands in.
//
// Cardo's managed-settings bundle registers four more, and cardo-flash leaves them out.
// PermissionRequest is the one event whose hook answer Claude Code acts on as a decision: a reply
// may allow or deny the tool call, or change its input, on the person's behalf. This server only
// ever answers {"ok":true}, but a server someone had taken over could answer otherwise, so no
// cardo-flash hook can approve anything. Permission prompts are counted from the tool_decision
// telemetry instead (a source of user_* means a person answered one); the time spent waiting on
// them is not measured. UserPromptSubmit sends the prompt's whole text, and its answer is the
// hook answer that can add text to a prompt. SubagentStop and ConfigChange have no column.
// Ingest accepts all four anyway, so a machine whose settings still name them keeps working; its
// next enroll takes our entries for them out.
var hookEvents = []string{
	"SessionEnd",
	"UserPromptExpansion",
	"PermissionDenied",
	"PreCompact",
	"PostCompact",
	"InstructionsLoaded",
	"SubagentStart",
	"PostModelSwitch",
}

// HookEvents returns the eight event names enroll registers, for the settings writer. The slice
// is copied: the set is pinned by its own test.
func HookEvents() []string {
	out := make([]string, len(hookEvents))
	copy(out, hookEvents)
	return out
}

// hookAllowSet is hookAllowlist as a lookup: project walks the payload's own keys and keeps the
// ones the set names, which is the same list in the same file — the pinned slice above stays the
// one definition.
var hookAllowSet = func() map[string]bool {
	m := make(map[string]bool, len(hookAllowlist))
	for _, k := range hookAllowlist {
		m[k] = true
	}
	return m
}()

// enumField matches the values the generic rename fields may take. A generic name is kept only
// when its value is enum-shaped, so text cannot ride in under a short name (collector
// transform/hooks).
var enumField = regexp.MustCompile(`^[A-Za-z_-]{1,40}$`)

// modelField matches a model name, and ttlField a cache TTL ("1h", "300"). Both are kept only
// when their value has the type the name means, so text cannot ride in under a numeric name.
var (
	modelField = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,80}$`)
	ttlField   = regexp.MustCompile(`^[0-9A-Za-z]{1,12}$`)
)

// managedPaths is where the organization's own managed instructions live; a file under one of
// them is the org's regardless of its name (collector transform/hooks).
var managedPaths = regexp.MustCompile(`^(/Library/Application Support/ClaudeCode/|/etc/claude-code/|[A-Za-z]:[/\\]Program Files[/\\]ClaudeCode[/\\])`)

var (
	ruleFile      = regexp.MustCompile(`[/\\]\.claude[/\\]rules[/\\]`)
	claudeFile    = regexp.MustCompile(`(^|[/\\])CLAUDE\.md$`)
	claudeLocal   = regexp.MustCompile(`(^|[/\\])CLAUDE\.local\.md$`)
	agentsFile    = regexp.MustCompile(`(^|[/\\])AGENTS\.md$`)
	pathSeparator = regexp.MustCompile(`^.*[/\\]`)
)

// derivedNames are the allowlist fields this package computes from other fields. They are never
// copied from the payload: a derived fact is the projection's own, so a payload cannot shadow it
// with a value of its choosing (the collector's `set` statements have the same effect).
var derivedNames = map[string]bool{
	"session_end_reason": true, "compaction_reason": true, "config_source": true,
	"model_switch_source": true, "prompt_length": true, "effort_level": true,
	"instructions_file": true, "instructions_scope": true, "instructions_name": true,
}

// project applies the collector's transform/hooks rules to one decoded hook payload and returns
// the kept fields — the only part of the payload that may be read again. The input map is not
// modified. orgRe is the owner's org_artifacts setting compiled (nil names nothing).
//
// Everything a cardo-flash table has a column for is kept here; fields with no column still pass
// through (the list is the shipped bundle's contract) and die at row mapping. Content is never
// kept: prompt, tool_input, file_path and friends leave this function as lengths and names only.
func project(event string, payload map[string]any, orgRe *regexp.Regexp) map[string]any {
	keep := make(map[string]any, len(payload))

	// The pinned fields as sent, minus the derived names computed below. The payload's own keys
	// decide what is looked up: a short walk over what arrived beats a long walk over what could
	// have, and both sides see the same pinned set.
	for k, v := range payload {
		if derivedNames[k] {
			continue
		}
		if hookAllowSet[k] {
			keep[k] = v
		}
	}

	// Generic names carry their meaning only per event; a scoped name is what survives. The
	// event is checked first — these are the hot path of a million-event import and a string
	// compare is cheaper than the enum-shape scan that follows it.
	if event == "SessionEnd" {
		if s, ok := enumString(payload["reason"]); ok {
			keep["session_end_reason"] = s
		}
	}
	if event == "PreCompact" || event == "PostCompact" {
		if s, ok := enumString(payload["trigger"]); ok {
			keep["compaction_reason"] = s
		}
	}
	if event == "ConfigChange" {
		if s, ok := enumString(payload["source"]); ok {
			keep["config_source"] = s
		}
	}
	if event == "PreModelSwitch" || event == "PostModelSwitch" {
		if s, ok := enumString(payload["source"]); ok {
			keep["model_switch_source"] = s
		}
	}
	if event == "UserPromptSubmit" {
		if s, ok := payload["prompt"].(string); ok {
			keep["prompt_length"] = utf8.RuneCountInString(s)
		}
	}
	if s, ok := payload["user_input"].(string); ok {
		keep["prompt_length"] = utf8.RuneCountInString(s)
	}
	if eff, ok := payload["effort"].(map[string]any); ok {
		if lvl, ok := eff["level"].(string); ok {
			keep["effort_level"] = lvl
		}
	}

	// file_path is a path, and paths are never stored; what it means survives. The collector deletes
	// file_path for every event except InstructionsLoaded first, so the derived names exist for
	// that event alone: ConfigChange carries a file_path too, and it is a settings file, not
	// instructions.
	if event == "InstructionsLoaded" {
		if fp, ok := payload["file_path"].(string); ok {
			keep["instructions_file"] = instructionsFile(fp)
			if managedPaths.MatchString(fp) {
				keep["instructions_scope"] = "managed"
			}
			if orgRe != nil {
				if name := pathSeparator.ReplaceAllString(fp, ""); name != "" && matchOrg(name, orgRe) {
					keep["instructions_name"] = name
				}
			}
		}
	}

	// Type guards the collector applies: a value is kept only when it has the type its name means,
	// so text cannot ride in under a numeric name.
	guardNumber(keep, "context_tokens")
	guardNumber(keep, "estimated_cache_write_usd")
	guardNumber(keep, "current_context_tokens")
	guardNumber(keep, "target_tokens")
	guardNumber(keep, "tokens_before")
	guardNumber(keep, "tokens_after")
	guardBool(keep, "prompt_cache_warm")
	if v, ok := keep["cache_ttl"]; ok && !isNumber(v) {
		if s, ok := v.(string); !ok || !ttlField.MatchString(s) {
			delete(keep, "cache_ttl")
		}
	}
	if v, ok := keep["requested_model"].(string); !ok || v == "" {
		delete(keep, "requested_model")
	} else if !modelField.MatchString(v) {
		delete(keep, "requested_model")
	}
	// A subagent or command name in Claude Code never holds a space, so one that does is a
	// sentence in a name's place (asIdent refuses the same on the OTLP path).
	for _, k := range identFields {
		if s, ok := keep[k].(string); ok && strings.ContainsFunc(s, unicode.IsSpace) {
			delete(keep, k)
		}
	}
	// A kept string is a name, an id or a short label. One that is long or spans lines is not
	// one: it is text someone put in a name's place, and it is dropped rather than stored.
	for k, v := range keep {
		if s, ok := v.(string); ok && !nameShaped(s) {
			delete(keep, k)
		}
	}
	return keep
}

// identFields are the hook fields that name an artifact a person loaded: stored as artifact loads.
var identFields = []string{"agent_type", "command_name"}

// maxNameRunes is the longest string a kept field may carry. Tool names with an MCP server in
// them, model ids and session ids are all well under it.
const maxNameRunes = 200

// nameShaped is true for a string short enough to be a name, with no line breaks or other
// control characters.
func nameShaped(s string) bool {
	if utf8.RuneCountInString(s) > maxNameRunes {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// instructionsFile classifies what an instructions path is, as the collector does: the file's own
// kind first, then "other" for everything else.
func instructionsFile(fp string) string {
	switch {
	case ruleFile.MatchString(fp):
		return "rule"
	case claudeLocal.MatchString(fp):
		return "CLAUDE.local.md"
	case claudeFile.MatchString(fp):
		return "CLAUDE.md"
	case agentsFile.MatchString(fp):
		return "AGENTS.md"
	}
	return "other"
}

func enumString(v any) (string, bool) {
	s, ok := v.(string)
	if !ok || !enumField.MatchString(s) {
		return "", false
	}
	return s, true
}

// guardNumber keeps a field only when its value is numeric. A real model switch on 2026-09-24
// passed every guard: an integer, a number, a boolean, and "1h".
func guardNumber(m map[string]any, key string) {
	if v, ok := m[key]; ok && !isNumber(v) {
		delete(m, key)
	}
}

func guardBool(m map[string]any, key string) {
	if v, ok := m[key]; ok {
		if _, is := v.(bool); !is {
			delete(m, key)
		}
	}
}

func isNumber(v any) bool {
	switch v.(type) {
	case json.Number, float64, int, int64:
		return true
	}
	return false
}

// matchOrg reports whether a name is one of the organization's own artifacts. A nil pattern
// names nothing: an empty regex matches every string, so it is checked for first.
func matchOrg(name string, re *regexp.Regexp) bool {
	if re == nil {
		return false
	}
	return re.MatchString(name)
}
