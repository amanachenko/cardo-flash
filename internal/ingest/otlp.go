// The OTLP surface: POST /v1/logs and /v1/metrics as OTLP/HTTP protobuf
// (go.opentelemetry.io/proto/otlp). Resource and record attributes are both read; every attribute
// value arrives as a string, so numbers are cast tolerantly and a value that is not a number
// reads as 0 rather than failing the request. Delta temporality is the expected metric shape: a
// counter's datapoints are deltas and add up to the real count.
package ingest

import (
	"strings"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

	colllogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func decodeLogs(body []byte) (*colllogspb.ExportLogsServiceRequest, error) {
	req := &colllogspb.ExportLogsServiceRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, err
	}
	return req, nil
}

func decodeMetrics(body []byte) (*collmetricspb.ExportMetricsServiceRequest, error) {
	req := &collmetricspb.ExportMetricsServiceRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, err
	}
	return req, nil
}

// attrsMap flattens OTLP key/values into a plain map. Nested values are kept as maps and slices
// so the tripwire can still walk them.
func attrsMap(kvs []*commonpb.KeyValue) map[string]any {
	m := make(map[string]any, len(kvs))
	for _, kv := range kvs {
		m[kv.GetKey()] = anyValue(kv.GetValue())
	}
	return m
}

func anyValue(v *commonpb.AnyValue) any {
	switch t := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return t.StringValue
	case *commonpb.AnyValue_BoolValue:
		return t.BoolValue
	case *commonpb.AnyValue_IntValue:
		return t.IntValue
	case *commonpb.AnyValue_DoubleValue:
		return t.DoubleValue
	case *commonpb.AnyValue_ArrayValue:
		out := make([]any, 0, len(t.ArrayValue.GetValues()))
		for _, e := range t.ArrayValue.GetValues() {
			out = append(out, anyValue(e))
		}
		return out
	case *commonpb.AnyValue_KvlistValue:
		return attrsMap(t.KvlistValue.GetValues())
	}
	return ""
}

// numberPoints returns a metric's numeric datapoints: gauges and sums. Histograms and summaries
// carry no per-call facts cardo-flash stores.
func numberPoints(m *metricspb.Metric) []*metricspb.NumberDataPoint {
	switch t := m.GetData().(type) {
	case *metricspb.Metric_Gauge:
		return t.Gauge.GetDataPoints()
	case *metricspb.Metric_Sum:
		return t.Sum.GetDataPoints()
	}
	return nil
}

// isDelta reports whether a sum's datapoints are deltas. Cumulative is accepted too: its value is
// the running total, so the caller takes the maximum instead of adding.
func isDelta(m *metricspb.Metric) bool {
	if s, ok := m.GetData().(*metricspb.Metric_Sum); ok {
		return s.Sum.GetAggregationTemporality() == metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
	}
	return true
}

// Attribute names the transcript importer (internal/app/backfill) sends beside Claude Code's own.
// Claude Code records which skill, plugin or MCP server a turn ran under in its transcript; these
// carry that attribution, names only.
const (
	AttrAttributedSkill    = "cardo.attributed.skill"
	AttrAttributedPlugin   = "cardo.attributed.plugin"
	AttrAttributedMCP      = "cardo.attributed.mcp"
	AttrAttributedSubagent = "cardo.attributed.subagent"
	AttrSkillNames         = "cardo.skill.names"
	AttrSurface            = "cardo.surface"
	AttrEffort             = "cardo.effort"
	AttrPromptSource       = "cardo.prompt_source"
	AttrPluginNames        = "cardo.plugin.names"
)

// mapLog turns one OTLP log record into rows. Identity was already hashed and dropped; what is
// left is names, counts and times. The event name is Claude Code's `event.name` attribute (or the
// record's own event_name), optionally prefixed with `claude_code.`.
func (p *Pipeline) mapLog(resource, attrs map[string]any, resPseudo, recPseudo string, rec *logspb.LogRecord, b *Batch, at int64) {
	ts := int64(rec.GetTimeUnixNano() / 1e9)
	if ts == 0 {
		ts = at
	}
	sessionID := asName(attrs["session.id"])
	if sessionID == "" {
		sessionID = asName(resource["session.id"])
	}
	if sessionID == "" {
		return
	}
	p.sessionFacts(b, sessionID, ts, resource, attrs, recPseudo, resPseudo)

	name := strings.TrimPrefix(rec.GetEventName(), "claude_code.")
	if name == "" {
		name = strings.TrimPrefix(asName(attrs["event.name"]), "claude_code.")
	}
	promptID := asName(attrs["prompt.id"])
	event := func(ts int64, kind, label string, value int64) {
		if label == "" {
			return
		}
		b.Signals.Events = append(b.Signals.Events, domain.SessionEvent{SessionID: sessionID, TS: ts, Kind: kind, Label: label, Value: value})
	}
	// The surface a session runs in (vscode, an IDE, a terminal): Claude Code's terminal.type on
	// every record, or the importer's entrypoint. A trait: once per session (TS 0).
	if surface := firstNonEmpty(asName(attrs[AttrSurface]), surfaceOf(asName(attrs["terminal.type"]))); surface != "" {
		event(0, "surface", surface, 1)
	}

	switch name {
	case "session_traits":
		event(0, "effort", asName(attrs[AttrEffort]), 1)

	case "turn_wait":
		if ms := asInt(attrs["duration_ms"]); ms > 0 {
			event(ts, "wait", "prompt", ms)
		}

	case "api_error":
		status := asName(attrs["status_code"])
		if status == "" {
			status = "unknown"
		}
		event(ts, "api_error", status, 1)

	case "user_prompt":
		event(ts, "prompt", asName(attrs[AttrPromptSource]), 1)

	case "api_request":
		_, costPresent := attrs["cost_usd"]
		turn := p.turnRow(sessionID, ts, promptID, attrs, costPresent)
		b.Turns = append(b.Turns, turn) // one model call
		if skill := asIdent(attrs["skill.name"]); skill != "" {
			b.useArtifact("skill", sessionID, promptID, skill, ts, "", "", matchOrg(skill, b.org))
		}
		// Spend attributed to the artifact the turn ran under (a skill's instructions, a plugin, an
		// MCP server's tool). One turn can carry several attributions; each gets the turn's cost.
		attribute := func(kind, name string) {
			if name == "" || turn.Unpriced && turn.CostUSD == 0 {
				return
			}
			b.Signals.Costs = append(b.Signals.Costs, domain.ArtifactCost{SessionID: sessionID, TS: ts,
				PromptID: promptID, Model: turn.Model, Kind: kind, Name: name,
				CostUSD: turn.CostUSD, Estimated: turn.CostEstimated})
		}
		attribute("skill", firstNonEmpty(asIdent(attrs[AttrAttributedSkill]), asIdent(attrs["skill.name"])))
		if plugin := asIdent(attrs[AttrAttributedPlugin]); plugin != "" {
			attribute("plugin", plugin)
			// A turn that ran under a plugin is a use of it (once per prompt, like any artifact).
			b.useArtifact("plugin", sessionID, promptID, plugin, ts, "plugin", "", matchOrg(plugin, b.org))
		}
		attribute("subagent", asIdent(attrs[AttrAttributedSubagent]))
		if mcp := asName(attrs[AttrAttributedMCP]); mcp != "" {
			attribute("mcp", mcpServerOf("mcp__"+mcp+"__"))
		}

	case "skills_available", "plugins_available":
		// The skills (or enabled plugins) present in the session, used or not: adoption's denominator.
		kind, key := "skill", AttrSkillNames
		if name == "plugins_available" {
			kind, key = "plugin", AttrPluginNames
		}
		if list, ok := attrs[key].([]any); ok {
			for _, v := range list {
				if n := asIdent(v); n != "" {
					b.Signals.Available = append(b.Signals.Available, domain.ArtifactAvailable{
						SessionID: sessionID, TS: ts, Kind: kind, Name: n})
				}
			}
		}

	case "hook_run":
		b.Signals.Hooks = append(b.Signals.Hooks, domain.HookRun{SessionID: sessionID, TS: ts,
			Event: asName(attrs["hook.event"]), Source: firstNonEmpty(asName(attrs["hook.source"]), "settings"),
			DurationMS: asInt(attrs["duration_ms"]), TimedOut: asBool(attrs["timed_out"]),
			ContextChars: asInt(attrs["context_chars"])})

	case "tool_decision":
		tool := asName(attrs["tool_name"])
		useID := asName(attrs["tool_use_id"])
		waitMS := int64(0)
		if askTS, ok := p.takeAsk(sessionID, promptID, tool); ok && ts > askTS {
			waitMS = (ts - askTS) * 1000
		}
		if useID != "" {
			c := b.tool(sessionID, useID)
			if c.ToolName == "" {
				c.ToolName = tool
			}
			if c.TS == 0 || ts < c.TS {
				c.TS = ts
			}
			if decisionIsDeny(asName(attrs["decision"])) {
				c.Denied = true
			}
			if waitMS > c.PermissionWaitMS {
				c.PermissionWaitMS = waitMS
			}
		}
		b.PolicyEvents = append(b.PolicyEvents, domain.PolicyEvent{
			SessionID: sessionID, TS: ts, ToolName: tool,
			Decision: mapDecision(asName(attrs["decision"])),
			Source:   mapSource(asName(attrs["source"])),
			WaitMS:   waitMS,
		})
		b.useMCP(sessionID, promptID, tool, ts)

	case "tool_result":
		tool := asName(attrs["tool_name"])
		if useID := asName(attrs["tool_use_id"]); useID != "" {
			c := b.tool(sessionID, useID)
			if c.ToolName == "" {
				c.ToolName = tool
			}
			if c.TS == 0 || ts < c.TS {
				c.TS = ts
			}
			c.Succeeded = asBool(attrs["success"])
			c.DurationMS = asInt(attrs["duration_ms"])
			c.IsEdit = isEditTool(tool)
		}

	case "compaction":
		b.ContextEvents = append(b.ContextEvents, domain.ContextEvent{
			SessionID: sessionID, TS: ts, Kind: "compaction",
			TokensBefore: asInt(attrs["pre_tokens"]),
			TokensAfter:  asInt(attrs["post_tokens"]),
		})
	}
	// Every other event (user_prompt, assistant_response, subagent_completed, hook_*, ...) lands
	// on the session touch above: its facts either duplicate what the hooks record (subagents)
	// or have no raw column (response lengths), and the schema is the contract.
}

// sessionFacts merges one record's session-level facts into the request's upsert row. The
// pseudonym is the deepest one seen (a record over the resource), and a service run labels itself
// with cardo.actor=service — user_actor and api_actor are both people and read as person.
func (p *Pipeline) sessionFacts(b *Batch, sessionID string, ts int64, resource, attrs map[string]any, recPseudo, resPseudo string) *domain.Session {
	s := b.session(sessionID, "otel", ts)
	if s.Pseudonym == "" && p.hasher != nil {
		if raw := firstNonEmpty(recPseudo, resPseudo); raw != "" {
			if pseudo, err := p.hasher.Hash(raw); err == nil {
				s.Pseudonym = pseudo
			}
		}
	}
	if s.AppVersion == "" {
		s.AppVersion = firstNonEmpty(asName(attrs["app.version"]), asName(resource["service.version"]))
	}
	if asName(resource["cardo.actor"]) == "service" {
		s.ActorKind = "service"
	} else if s.ActorKind == "" {
		s.ActorKind = "person" // user_actor and api_actor are both people (SPEC: metrics)
	}
	if s.Workflow == "" {
		s.Workflow = asName(resource["cardo.workflow"])
	}
	return s
}

// mapPoint turns one metric datapoint into session facts. session.count carries identity (and its
// interval timestamp is the only time a metric ever contributes); commit.count and
// pull_request.count become deduplicated datapoints applied by the store only once.
func (p *Pipeline) mapPoint(name string, attrs, resource map[string]any, resPseudo, dpPseudo string, dp *metricspb.NumberDataPoint, delta bool, b *Batch, at int64) {
	ts := int64(dp.GetTimeUnixNano() / 1e9)
	if ts == 0 {
		ts = at
	}
	sessionID := asName(attrs["session.id"])
	if sessionID == "" {
		sessionID = asName(resource["session.id"])
	}
	if sessionID == "" {
		return
	}
	p.sessionFacts(b, sessionID, ts, resource, attrs, dpPseudo, resPseudo)
	value := int(asInt(numberValue(dp)))

	// Delta is the expected shape: the datapoints add up to the real count. A cumulative
	// datapoint is the running total instead, so the store keeps the largest value seen. The
	// timestamp is the identity, so an exporter retry applies nothing a second time.
	switch name {
	case "claude_code.commit.count", "claude_code.pull_request.count":
		b.Metrics = append(b.Metrics, domain.MetricPoint{
			SessionID: sessionID,
			Name:      name,
			TS:        ts,
			Value:     int64(value),
			Delta:     delta,
		})
	}
}

func numberValue(dp *metricspb.NumberDataPoint) any {
	switch t := dp.GetValue().(type) {
	case *metricspb.NumberDataPoint_AsInt:
		return t.AsInt
	case *metricspb.NumberDataPoint_AsDouble:
		return t.AsDouble
	}
	return int64(0)
}

// turnRow maps one api_request onto a turn. A cost Claude Code counted is stored as counted:
// cost_estimated is 1 only when the figure is priced from the price table (ENTITIES.md). When
// Claude Code's own cost is absent the estimator prices the turn (estimated) or marks the model
// unpriced with cost 0 — a model missing from every source is never free (SPEC: Costs).
func (p *Pipeline) turnRow(sessionID string, ts int64, promptID string, attrs map[string]any, costPresent bool) domain.Turn {
	t := domain.Turn{
		SessionID:        sessionID,
		TS:               ts,
		PromptID:         promptID,
		Model:            asName(attrs["model"]),
		InputTokens:      asInt(attrs["input_tokens"]),
		OutputTokens:     asInt(attrs["output_tokens"]),
		CacheReadTokens:  asInt(attrs["cache_read_tokens"]),
		CacheWriteTokens: asInt(attrs["cache_creation_tokens"]),
		CostUSD:          asFloat(attrs["cost_usd"]),
		CostEstimated:    false,
		Unpriced:         !costPresent,
		DurationMS:       asInt(attrs["duration_ms"]),
	}
	if costPresent || p.estimator == nil {
		return t
	}
	cost, estimated, unpriced := p.estimator.Estimate(t.Model, t.InputTokens, t.OutputTokens, t.CacheReadTokens, t.CacheWriteTokens)
	t.CostUSD = cost
	t.CostEstimated = estimated
	t.Unpriced = unpriced
	return t
}

// surfaceOf maps Claude Code's terminal.type onto a short surface name: the IDE when it is one,
// otherwise "terminal".
func surfaceOf(t string) string {
	l := strings.ToLower(t)
	switch {
	case l == "":
		return ""
	case strings.Contains(l, "vscode"), strings.Contains(l, "cursor"), strings.Contains(l, "windsurf"):
		return "vscode"
	case strings.Contains(l, "jetbrains"), strings.Contains(l, "idea"), strings.Contains(l, "pycharm"), strings.Contains(l, "phpstorm"), strings.Contains(l, "goland"), strings.Contains(l, "webstorm"):
		return "jetbrains"
	case strings.Contains(l, "desktop"):
		return "desktop"
	}
	return "terminal"
}

// decisionIsDeny and mapDecision read Claude Code's tool_decision decision. The observed value
// set is not closed (the collector recorded only the source values), so a denial is anything that
// names one and the default is the tool having been allowed to run.
func decisionIsDeny(v string) bool {
	d := strings.ToLower(v)
	return strings.Contains(d, "deny") || strings.Contains(d, "reject")
}

func mapDecision(v string) string {
	d := strings.ToLower(v)
	switch {
	case strings.Contains(d, "deny"), strings.Contains(d, "reject"):
		return "deny"
	case strings.HasPrefix(d, "ask"):
		return "ask"
	}
	return "allow"
}

// mapSource maps the observed decision sources (config, user_temporary, user_permanent,
// user_reject) onto the schema's 'user' | 'config' | 'auto'.
func mapSource(v string) string {
	s := strings.ToLower(v)
	switch {
	case strings.HasPrefix(s, "user"):
		return "user"
	case s == "config":
		return "config"
	case strings.Contains(s, "auto"):
		return "auto"
	}
	return ""
}

func isEditTool(name string) bool {
	switch name {
	case "Edit", "MultiEdit", "Write", "NotebookEdit":
		return true
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
