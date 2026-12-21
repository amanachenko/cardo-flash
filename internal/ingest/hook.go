// The hook surface: POST /v1/hooks bodies decoded and mapped onto raw rows. Claude Code posts
// one hook payload per invocation and waits up to 1 s for the answer (the bundle's timeout), so
// everything here is a straight decode and a batch write — no network, no retries, no blocking.
package ingest

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// materializeKeys is everything the projection reads: the pinned allowlist plus the generic
// fields the derived names are computed from (allowlist.go project). decodeHookBatch decodes
// exactly these; every other value is skipped over its raw bytes without being copied or
// unescaped, so content a later stage drops never materializes at all — and the million-event
// import (import_test.go) pays only for what survives.
var materializeKeys = func() map[string]bool {
	m := make(map[string]bool, len(hookAllowlist)+7)
	for _, k := range hookAllowlist {
		m[k] = true
	}
	for _, k := range []string{"prompt", "user_input", "reason", "trigger", "source", "file_path", "effort"} {
		m[k] = true
	}
	return m
}()

// decodeHookBatch reads one request body: a single hook payload or an array of them. Numbers
// keep their literal text (json.Number), so an integer past 2^53 is not rounded through float64.
// Only materializeKeys values are decoded (see above); the raw maps in between are the shape the
// decoder gives cheaply and they die here.
func decodeHookBatch(body []byte) ([]map[string]any, error) {
	objs, err := decodeRawObjects(body)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(objs))
	for _, obj := range objs {
		m := make(map[string]any, len(obj))
		for k, raw := range obj {
			if !materializeKeys[k] {
				continue
			}
			v, err := decodeValue(raw)
			if err != nil {
				return nil, err
			}
			m[k] = v
		}
		out = append(out, m)
	}
	return out, nil
}

// decodeRawObjects reads the body's shape: one object or an array of objects, nothing else.
// Unmarshal validates every value while it copies the raw bytes, so what decodeValue sees is
// valid JSON.
func decodeRawObjects(body []byte) ([]map[string]json.RawMessage, error) {
	lead := bytes.TrimLeft(body, " 	\r\n")
	switch {
	case len(lead) == 0:
		return nil, errors.New("hook payload is empty")
	case lead[0] == '{':
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(body, &obj); err != nil {
			return nil, err
		}
		return []map[string]json.RawMessage{obj}, nil
	case lead[0] == '[':
		var arr []json.RawMessage
		if err := json.Unmarshal(body, &arr); err != nil {
			return nil, err
		}
		out := make([]map[string]json.RawMessage, 0, len(arr))
		for _, e := range arr {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(e, &obj); err != nil {
				return nil, errors.New("hook payload array holds a non-object")
			}
			out = append(out, obj)
		}
		return out, nil
	}
	return nil, errors.New("hook payload is not a JSON object")
}

// decodeValue decodes one already-validated raw value. The scalar cases are decoded by hand so
// the common shapes cost no decoder; only containers fall back to encoding/json.
func decodeValue(raw json.RawMessage) (any, error) {
	raw = bytes.TrimLeft(raw, " 	\r\n")
	if len(raw) == 0 {
		return nil, errors.New("hook payload holds an empty value")
	}
	switch raw[0] {
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		return s, nil
	case 't':
		return true, nil
	case 'f':
		return false, nil
	case 'n':
		return nil, nil
	case '{', '[':
		var v any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	}
	// A number: keep the literal text exactly as the old whole-body decoder did.
	return json.Number(raw), nil
}

// mapHook turns one projected hook event into rows. The event-specific facts land in the table
// that has a home for them (the table in this package's doc comment); every event at least
// touches its session row, so a hooked event is never silently dropped.
func (p *Pipeline) mapHook(event string, keep map[string]any, at int64, b *Batch) {
	sessionID := asString(keep["session_id"])
	if sessionID == "" {
		return // nowhere to hang the rows; the tripwire has already passed
	}
	s := b.session(sessionID, "hook", at)

	switch event {
	case "SessionEnd":
		if at > s.EndedAt {
			s.EndedAt = at
		}

	case "UserPromptExpansion":
		if name := asString(keep["command_name"]); name != "" {
			b.ArtifactLoads = append(b.ArtifactLoads, domain.ArtifactLoad{
				SessionID: sessionID, TS: at, Kind: "command", Name: name,
				FileKind:   commandFileKind(asString(keep["command_source"])),
				LoadReason: asString(keep["expansion_type"]),
				IsOrg:      matchOrg(name, b.org),
			})
		}

	case "PermissionRequest":
		tool := asString(keep["tool_name"])
		b.PolicyEvents = append(b.PolicyEvents, domain.PolicyEvent{
			SessionID: sessionID, TS: at, ToolName: tool, Decision: "ask",
		})
		p.askAt(sessionID, asString(keep["prompt_id"]), tool, at)
		b.useMCP(sessionID, asString(keep["prompt_id"]), tool, at)

	case "PermissionDenied":
		b.PolicyEvents = append(b.PolicyEvents, domain.PolicyEvent{
			SessionID: sessionID, TS: at, ToolName: asString(keep["tool_name"]), Decision: "deny",
		})

	case "PreCompact":
		b.ContextEvents = append(b.ContextEvents, domain.ContextEvent{
			SessionID: sessionID, TS: at, Kind: "compaction",
			TokensBefore: asInt(keep["current_context_tokens"]),
		})

	case "PostCompact":
		b.ContextEvents = append(b.ContextEvents, domain.ContextEvent{
			SessionID: sessionID, TS: at, Kind: "compaction",
			TokensBefore: asInt(keep["tokens_before"]),
			TokensAfter:  asInt(keep["tokens_after"]),
		})

	case "InstructionsLoaded":
		// The name survives projection only for the organization's own files (as in Cardo's
		// collector: a file name is part of a path), so a name at all means the org's.
		name := asString(keep["instructions_name"])
		b.ArtifactLoads = append(b.ArtifactLoads, domain.ArtifactLoad{
			SessionID: sessionID, TS: at, Kind: "instructions", Name: name,
			FileKind:   instructionsFileKind(asString(keep["instructions_file"]), asString(keep["instructions_scope"]), asString(keep["memory_type"])),
			LoadReason: asString(keep["load_reason"]),
			IsOrg:      name != "" || asString(keep["instructions_scope"]) == "managed",
		})

	case "SubagentStart":
		if name := asString(keep["agent_type"]); name != "" {
			b.ArtifactLoads = append(b.ArtifactLoads, domain.ArtifactLoad{
				SessionID: sessionID, TS: at, Kind: "subagent", Name: name,
				FileKind: subagentFileKind(name),
				IsOrg:    matchOrg(name, b.org),
			})
		}

	case "PreModelSwitch", "PostModelSwitch":
		b.ContextEvents = append(b.ContextEvents, domain.ContextEvent{
			SessionID: sessionID, TS: at, Kind: "model_switch",
			TokensBefore: asInt(keep["context_tokens"]),
			CostUSD:      asFloat(keep["estimated_cache_write_usd"]),
		})
	}
	// UserPromptSubmit, SubagentStop and ConfigChange land here when a machine's settings still
	// name them: their facts have no raw column, and the session touch
	// above is the record that the event arrived.
}

// commandFileKind maps the source of a slash command onto the file_kind vocabulary
// (ENTITIES.md: 'org' | 'project' | 'user' | 'builtin'). What Claude Code calls projectSettings
// is the project's; a personal or user setting is the developer's own.
func commandFileKind(source string) string {
	switch source {
	case "builtin":
		return "builtin"
	case "projectSettings":
		return "project"
	case "userSettings", "user", "personal":
		return "user"
	}
	return "project"
}

// instructionsFileKind maps the derived instructions facts onto file_kind (ENTITIES.md: 'org' |
// 'project' | 'user' | 'builtin'). memory_type is the signal Claude Code sends and the one the
// real payloads were observed with ("User", "Project"); the file kind and the managed scope are
// the fallbacks for a payload that carries none.
func instructionsFileKind(file, scope, memoryType string) string {
	if scope == "managed" {
		return "org"
	}
	switch memoryType {
	case "User":
		return "user"
	case "Project":
		return "project"
	}
	if file == "CLAUDE.local.md" {
		return "user"
	}
	return "project"
}

// builtinSubagents is Claude Code's own subagent set — the same list the collector's strict mode
// exempts. They identify nobody and are always named, so they are marked builtin.
var builtinSubagents = map[string]bool{
	"general-purpose": true, "Explore": true, "Plan": true,
	"statusline-setup": true, "claude-code-guide": true,
}

func subagentFileKind(name string) string {
	if builtinSubagents[name] {
		return "builtin"
	}
	return "project"
}
