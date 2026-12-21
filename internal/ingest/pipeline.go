// The ingest pipeline: decode, project, tripwire, map to raw rows, write. One request is one
// batch and the tripwire runs before anything is written, so a refused request stores nothing,
// its clean records included, and the next clean request stores normally.
//
// How the hook events and the OTLP records map onto the raw tables (ENTITIES.md is the schema and
// it has no generic event table, so some events contribute only their session touch). Enroll
// registers eight; the four marked "not registered" arrive only from a machine whose settings
// still name them:
//
//	SessionEnd            sessions.ended_at
//	UserPromptSubmit      not registered; sessions only (turns.prompt_id recovers the prompt count)
//	UserPromptExpansion   artifact_loads kind=command (name only; the expansion text is dropped)
//	PermissionRequest     policy_events decision=ask, and the wait clock
//	PermissionDenied      policy_events decision=deny
//	PreCompact            context_events kind=compaction (current_context_tokens)
//	PostCompact           context_events kind=compaction (tokens_before/tokens_after)
//	InstructionsLoaded    artifact_loads kind=instructions (name only for the org's files)
//	SubagentStart         artifact_loads kind=subagent
//	SubagentStop          not registered; sessions only (Claude Code's own helpers fire it with no start; counting
//	                      subagents from stops over-counts)
//	PostModelSwitch       context_events kind=model_switch (context_tokens, estimated_cache_write_usd)
//	ConfigChange          not registered; sessions only (no raw column records it)
//
//	OTLP logs   api_request -> turns (one model call) + artifact_loads kind=skill when skill.name
//	            tool_result / tool_decision -> tool_calls (one row per tool_use_id, merged) and
//	            policy_events per decision; compaction -> context_events
//	OTLP metrics session.count -> sessions identity; commit.count / pull_request.count ->
//	            sessions.commits_count / prs_count as delta sums (delta temporality)
//
// Hook payloads carry no timestamp: every hook-derived time is the receive time and the rows say
// so through sessions.source ("hook"), which is the mark the schema allows — there is no per-row
// clock column. OTLP rows carry the laptop's clock, so a wait measured across both is 1-3 s long.
package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// maxPendingAsks bounds the permission-wait join. A PermissionRequest hook and the tool_decision
// that answers it arrive on different requests, so the wait is computed from in-memory state; a
// server restart loses it and the wait stays 0 ("not recorded").
const maxPendingAsks = 4096

// ErrBadPayload marks a request body that could not be decoded. The handler answers 400 for it
// (the sender's fault) and 500 for anything else (ours).
type ErrBadPayload struct {
	Surface string
	Err     error
}

func (e ErrBadPayload) Error() string {
	return fmt.Sprintf("decode %s payload: %v", e.Surface, e.Err)
}

func (e ErrBadPayload) Unwrap() error { return e.Err }

// Pipeline writes Claude Code telemetry to the raw tables. It is the only caller of the scrub and
// the only place identity is transformed. One Pipeline serves concurrent requests: the batch is
// per-request, and only the permission-wait clock below is shared, behind its mutex.
type Pipeline struct {
	w          port.SessionWriter
	settings   port.SettingsStore
	clock      port.Clock
	hasher     *pseudonym.Hasher
	estimator  CostEstimator
	afterWrite func(context.Context, []int64)

	askMu sync.Mutex
	asks  map[string]int64 // session|prompt|tool -> hook receive time (unix seconds)
}

// CostEstimator prices one model call's tokens when Claude Code's own cost metric is absent
// (SPEC: Costs). Declared by its consumer here; internal/adapter/pricing implements it. A missing
// model comes back unpriced with cost 0 — never a guess, never free.
type CostEstimator interface {
	Estimate(model string, input, output, cacheRead, cacheWrite int64) (cost float64, estimated, unpriced bool)
}

// New wires a Pipeline. The hasher is built once from the 0600 salt file (platform.Init) and
// never logged: its String prints the salt redacted.
func New(w port.SessionWriter, settings port.SettingsStore, clock port.Clock, hasher *pseudonym.Hasher) *Pipeline {
	return &Pipeline{w: w, settings: settings, clock: clock, hasher: hasher, asks: map[string]int64{}}
}

// WithEstimator plugs the price table into the ingest path: turns Claude Code did not cost are
// estimated from pricing_models (cost_estimated=1) or marked unpriced when the model is unknown.
// Without one, a costless turn is unpriced — the honest reading until a table exists.
func (p *Pipeline) WithEstimator(e CostEstimator) *Pipeline {
	p.estimator = e
	return p
}

// WithAfterWrite registers a post-commit callback for the weeks a batch touched. It runs after
// the raw transaction commits, so a rebuild never sees a half-written batch; cmd uses it to make
// a new session visible on the pages without waiting for the periodic pass.
func (p *Pipeline) WithAfterWrite(fn func(context.Context, []int64)) *Pipeline {
	p.afterWrite = fn
	return p
}

// Batch is one request's rows. Sessions merge across the request (one upsert per session), tool
// calls merge per tool_use_id (a call seen from both the decision and the result side is one
// row), and skill/mcp uses dedupe per prompt — Claude Code repeats the name on every model call
// of one prompt.
type Batch struct {
	Sessions      map[string]*domain.Session
	Metrics       []domain.MetricPoint
	Turns         []domain.Turn
	ToolCalls     []*domain.ToolCall
	ArtifactLoads []domain.ArtifactLoad
	ContextEvents []domain.ContextEvent
	PolicyEvents  []domain.PolicyEvent
	Signals       domain.Signals

	toolIndex map[string]*domain.ToolCall
	seenUse   map[string]bool

	// org is the owner's org_artifacts pattern for this request, compiled once: it decides which
	// names are the organization's own.
	org *regexp.Regexp
}

func newBatch() *Batch {
	return &Batch{
		Sessions:  map[string]*domain.Session{},
		toolIndex: map[string]*domain.ToolCall{},
		seenUse:   map[string]bool{},
	}
}

// session returns the request's upsert row for a session and merges one event's facts into it.
// source is "hook" (receive clock) or "otel" (the laptop's clock); the better-observed source
// wins, timestamps merge as the minimum of the observed non-zero values, and the counters add up
// (metric deltas).
func (b *Batch) session(id, source string, at int64) *domain.Session {
	s, ok := b.Sessions[id]
	if !ok {
		s = &domain.Session{ID: id, Source: source, StartedAt: at}
		b.Sessions[id] = s
		return s
	}
	if source == "otel" {
		s.Source = "otel"
	}
	if at != 0 && (s.StartedAt == 0 || at < s.StartedAt) {
		s.StartedAt = at
	}
	return s
}

// IngestHooks accepts one POST /v1/hooks body: a single hook payload or an array of them. Every
// field passes the allowlist before anything reads it, the tripwire runs over what survived, and
// only then does anything touch storage.
func (p *Pipeline) IngestHooks(ctx context.Context, body []byte) error {
	at := p.clock.Now().Unix()
	payloads, err := decodeHookBatch(body)
	if err != nil {
		return p.reject(ctx, "hook", at, ErrBadPayload{Surface: "hook", Err: err})
	}
	orgRe := p.orgPattern(ctx)

	// Phase 1: project and tripwire. Nothing is written and no wait clock is touched until every
	// event of the batch has passed. vals is one scratch buffer reused per event: a batch is a
	// thousand events and each kept map is small.
	projected := make([]map[string]any, 0, len(payloads))
	vals := make([]string, 0, 16)
	for _, payload := range payloads {
		event, _ := payload["hook_event_name"].(string)
		keep := project(event, payload, orgRe)
		vals = vals[:0]
		flatValues(keep, &vals)
		if err := tripwire("hook", vals); err != nil {
			return p.reject(ctx, "hook", at, err)
		}
		projected = append(projected, keep)
	}

	// Phase 2: map to rows and write.
	b := newBatch()
	b.org = orgRe
	for _, keep := range projected {
		event, _ := keep["hook_event_name"].(string)
		p.mapHook(event, keep, at, b)
	}
	return p.write(ctx, b, "hook", at)
}

// IngestLogs accepts one OTLP/HTTP protobuf ExportLogsServiceRequest. Identity is hashed and
// dropped before anything is read again; the tripwire then refuses the whole request if an
// email-shaped value survived anywhere.
func (p *Pipeline) IngestLogs(ctx context.Context, body []byte) error {
	at := p.clock.Now().Unix()
	req, err := decodeLogs(body)
	if err != nil {
		return p.reject(ctx, "logs", at, ErrBadPayload{Surface: "logs", Err: err})
	}
	orgRe := p.orgPattern(ctx)
	b := newBatch()
	b.org = orgRe
	recv := p.clock.Now().Unix()
	for _, rl := range req.GetResourceLogs() {
		resource := attrsMap(rl.GetResource().GetAttributes())
		resPseudo := dropIdentity(resource)
		if err := tripwire("logs", values(resource)); err != nil {
			return p.reject(ctx, "logs", recv, err)
		}
		for _, sl := range rl.GetScopeLogs() {
			for _, rec := range sl.GetLogRecords() {
				attrs := attrsMap(rec.GetAttributes())
				recPseudo := dropIdentity(attrs)
				if err := tripwire("logs", values(attrs)); err != nil {
					return p.reject(ctx, "logs", recv, err)
				}
				p.mapLog(resource, attrs, resPseudo, recPseudo, rec, b, at)
			}
		}
	}
	return p.write(ctx, b, "logs", recv)
}

// IngestMetrics accepts one OTLP/HTTP protobuf ExportMetricsServiceRequest. Delta temporality is
// the expected shape: a counter's datapoints are deltas and sum to the real count.
func (p *Pipeline) IngestMetrics(ctx context.Context, body []byte) error {
	at := p.clock.Now().Unix()
	req, err := decodeMetrics(body)
	if err != nil {
		return p.reject(ctx, "metrics", at, ErrBadPayload{Surface: "metrics", Err: err})
	}
	b := newBatch()
	recv := p.clock.Now().Unix()
	for _, rm := range req.GetResourceMetrics() {
		resource := attrsMap(rm.GetResource().GetAttributes())
		resPseudo := dropIdentity(resource)
		if err := tripwire("metrics", values(resource)); err != nil {
			return p.reject(ctx, "metrics", recv, err)
		}
		for _, sm := range rm.GetScopeMetrics() {
			for _, metric := range sm.GetMetrics() {
				delta := isDelta(metric)
				for _, dp := range numberPoints(metric) {
					attrs := attrsMap(dp.GetAttributes())
					dpPseudo := dropIdentity(attrs)
					if err := tripwire("metrics", values(attrs)); err != nil {
						return p.reject(ctx, "metrics", recv, err)
					}
					p.mapPoint(metric.GetName(), attrs, resource, resPseudo, dpPseudo, dp, delta, b, at)
				}
			}
		}
	}
	return p.write(ctx, b, "metrics", recv)
}

// reject records the refusal in the health line and answers the sender with the tripwire's
// error: the batch is refused whole, and the operator has to hear about it. The error text never
// carries the address that caused it.
func (p *Pipeline) reject(ctx context.Context, surface string, at int64, cause error) error {
	_ = p.w.NoteBatch(ctx, surface, at, 0, true)
	return cause
}

// write lands one batch: session upserts first (they carry the pseudonym), then the row batches,
// then the health line, all in one transaction so the request commits whole or not at all. The
// tripwire has already run — this method is reached only by a clean batch.
func (p *Pipeline) write(ctx context.Context, b *Batch, surface string, at int64) error {
	err := p.w.InTx(ctx, func(w port.SessionWriter) error {
		ids := make([]string, 0, len(b.Sessions))
		for id := range b.Sessions {
			ids = append(ids, id)
		}
		sort.Strings(ids) // deterministic order, so a failure names the same row twice in a row
		for _, id := range ids {
			if err := w.SaveSession(ctx, *b.Sessions[id]); err != nil {
				return fmt.Errorf("save session: %w", err)
			}
		}
		for _, point := range b.Metrics {
			if err := w.SaveMetricPoint(ctx, point); err != nil {
				return fmt.Errorf("save metric point: %w", err)
			}
		}
		if len(b.Turns) > 0 {
			if err := w.SaveTurns(ctx, b.Turns); err != nil {
				return fmt.Errorf("save turns: %w", err)
			}
		}
		if len(b.ToolCalls) > 0 {
			calls := make([]domain.ToolCall, 0, len(b.ToolCalls))
			for _, c := range b.ToolCalls {
				calls = append(calls, *c)
			}
			if err := w.SaveToolCalls(ctx, calls); err != nil {
				return fmt.Errorf("save tool calls: %w", err)
			}
		}
		if len(b.ArtifactLoads) > 0 {
			if err := w.SaveArtifactLoads(ctx, b.ArtifactLoads); err != nil {
				return fmt.Errorf("save artifact loads: %w", err)
			}
		}
		if len(b.ContextEvents) > 0 {
			if err := w.SaveContextEvents(ctx, b.ContextEvents); err != nil {
				return fmt.Errorf("save context events: %w", err)
			}
		}
		if len(b.PolicyEvents) > 0 {
			if err := w.SavePolicyEvents(ctx, b.PolicyEvents); err != nil {
				return fmt.Errorf("save policy events: %w", err)
			}
		}
		if !b.Signals.Empty() {
			if err := w.SaveSignals(ctx, b.Signals); err != nil {
				return fmt.Errorf("save signals: %w", err)
			}
		}
		return w.NoteBatch(ctx, surface, at, len(b.Turns)+len(b.ToolCalls)+len(b.ArtifactLoads)+len(b.ContextEvents)+len(b.PolicyEvents)+
			len(b.Signals.Costs)+len(b.Signals.Available)+len(b.Signals.Hooks), false)
	})
	if err != nil {
		return err
	}
	if p.afterWrite != nil && len(b.Sessions) > 0 {
		times := make([]int64, 0, len(b.Sessions))
		for _, s := range b.Sessions {
			if s.StartedAt > 0 {
				times = append(times, s.StartedAt)
			}
		}
		if len(times) > 0 {
			p.afterWrite(ctx, times)
		}
	}
	return nil
}

// orgPattern reads the owner's org_artifacts setting. An empty or broken pattern names nothing.
func (p *Pipeline) orgPattern(ctx context.Context) *regexp.Regexp {
	if p.settings == nil {
		return nil
	}
	pattern, err := p.settings.Get(ctx, "org_artifacts")
	if err != nil || pattern == "" {
		return nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil
	}
	return re
}

// tool merges one side of a tool call into the request's one row per tool_use_id. A rejected call
// has a decision and no result; a call that ran carries the result's success and duration.
func (b *Batch) tool(sessionID, toolUseID string) *domain.ToolCall {
	key := sessionID + "\x00" + toolUseID
	if c, ok := b.toolIndex[key]; ok {
		return c
	}
	c := &domain.ToolCall{SessionID: sessionID, ToolUseID: toolUseID}
	b.toolIndex[key] = c
	b.ToolCalls = append(b.ToolCalls, c)
	return c
}

// useArtifact records one artifact use per prompt and name. Claude Code repeats skill.name on
// every model call of one prompt and the MCP server on every call to it, so rows dedupe per
// (kind, session, prompt, name) inside the request — the raw table records uses, not repeats.
func (b *Batch) useArtifact(kind, sessionID, promptID, name string, ts int64, fileKind, loadReason string, isOrg bool) {
	key := kind + "\x00" + sessionID + "\x00" + promptID + "\x00" + name
	if b.seenUse[key] {
		return
	}
	b.seenUse[key] = true
	b.ArtifactLoads = append(b.ArtifactLoads, domain.ArtifactLoad{
		SessionID: sessionID, TS: ts, Kind: kind, Name: name,
		FileKind: fileKind, LoadReason: loadReason, IsOrg: isOrg,
	})
}

// useMCP records the MCP server behind a tool name (mcp__<server>__<tool>) as an artifact use.
// The pattern is tried on the server's name and on 'mcp__<server>__', since the org pattern may
// name either.
func (b *Batch) useMCP(sessionID, promptID, tool string, ts int64) {
	server := mcpServerOf(tool)
	if server == "" {
		return
	}
	isOrg := matchOrg(server, b.org) || matchOrg("mcp__"+server+"__", b.org)
	kind := "project"
	if builtinMCP(server) {
		kind = "builtin"
	}
	b.useArtifact("mcp", sessionID, promptID, server, ts, kind, "", isOrg)
}

// connectorID is a claude.ai connector's server name: a bare UUID that names nothing on its own.
var connectorID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// builtinMCP reports MCP servers that ship with Claude itself (the desktop app's own servers, the
// browser and IDE bridges, claude.ai connectors): nobody on the team wrote or rolled them out.
func builtinMCP(server string) bool {
	if strings.HasPrefix(server, "ccd_") || strings.HasPrefix(server, "Claude_") || server == connectorName {
		return true
	}
	switch server {
	case "claude-in-chrome", "claude-vscode", "visualize", "mcp-registry", "scheduled-tasks", "terminal":
		return true
	}
	return false
}

// connectorName is the one name every claude.ai connector is stored under.
const connectorName = "claude.ai connector"

// mcpServerOf returns the server part of an MCP tool name, or "" for any other tool.
func mcpServerOf(tool string) string {
	if !strings.HasPrefix(tool, "mcp__") {
		return ""
	}
	parts := strings.SplitN(tool, "__", 3)
	if len(parts) < 2 || parts[1] == "" {
		return ""
	}
	server := parts[1]
	// A plugin-provided server is named plugin_<plugin>_<server>; the same server configured by
	// hand is <server>. One server, one name.
	if rest, ok := strings.CutPrefix(server, "plugin_"); ok {
		if i := strings.IndexByte(rest, '_'); i > 0 && i < len(rest)-1 {
			server = rest[i+1:]
		}
	}
	if connectorID.MatchString(server) {
		server = connectorName
	}
	return server
}

// askAt registers a permission prompt on the receive clock, so the decision that answers it can
// carry a wait. The map is bounded: an unanswered prompt is evicted long before it could grow.
func (p *Pipeline) askAt(sessionID, promptID, toolName string, at int64) {
	p.askMu.Lock()
	defer p.askMu.Unlock()
	if len(p.asks) >= maxPendingAsks {
		for k, ts := range p.asks {
			if at-ts > 3600 {
				delete(p.asks, k)
			}
		}
		if len(p.asks) >= maxPendingAsks {
			p.asks = map[string]int64{}
		}
	}
	p.asks[sessionID+"\x00"+promptID+"\x00"+toolName] = at
}

// takeAsk returns the receive time of the matching prompt, if one is still pending.
func (p *Pipeline) takeAsk(sessionID, promptID, toolName string) (int64, bool) {
	key := sessionID + "\x00" + promptID + "\x00" + toolName
	p.askMu.Lock()
	defer p.askMu.Unlock()
	ts, ok := p.asks[key]
	if ok {
		delete(p.asks, key)
	}
	return ts, ok
}

// ---- value helpers: hook JSON numbers and OTLP attributes are both read through these --------

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	}
	return ""
}

// asName is asString for a value kept as a name, an id or a short label: the OTLP path's
// counterpart of the hook allowlist's check. A value that is long or spans lines is not a name;
// it is text someone put in a name's place, and it reads as missing rather than being stored.
func asName(v any) string {
	s := asString(v)
	if !nameShaped(s) {
		return ""
	}
	return s
}

// asIdent is asName for the name of a skill, a plugin or a subagent. Claude Code names those with
// lowercase letters, digits and hyphens (a plugin's skill as plugin:skill), never with a space, so
// a value with whitespace in it is a sentence put in a name's place, short as it may be ("fix
// the flaky login test"), and it reads as missing. MCP server names and the other fields keep
// asName: their shape is not pinned.
func asIdent(v any) string {
	s := asName(v)
	if strings.ContainsFunc(s, unicode.IsSpace) {
		return ""
	}
	return s
}

func asInt(v any) int64 {
	switch t := v.(type) {
	case json.Number:
		if n, err := strconv.ParseInt(t.String(), 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(t.String(), 64); err == nil {
			return int64(f)
		}
	case float64:
		return int64(t)
	case int64:
		return t
	case int:
		return int64(t)
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return int64(f)
		}
	}
	return 0
}

func asFloat(v any) float64 {
	switch t := v.(type) {
	case json.Number:
		if f, err := strconv.ParseFloat(t.String(), 64); err == nil {
			return f
		}
	case float64:
		return t
	case int64:
		return float64(t)
	case int:
		return float64(t)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f
		}
	}
	return 0
}

func asBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(t, "true")
	case json.Number:
		return t.String() == "1"
	}
	return false
}
