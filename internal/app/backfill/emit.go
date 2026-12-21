package backfill

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	colllogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/amanachenko/cardo-flash/internal/ingest"
)

// Hook is one hook payload and the time Claude Code would have posted it. The pipeline stamps
// hook rows with its clock, so the importer sets the clock to At before ingesting Body.
type Hook struct {
	At   time.Time
	Body []byte
}

// Telemetry is one session rendered as the three live surfaces.
type Telemetry struct {
	Logs    []byte // one OTLP ExportLogsServiceRequest
	Metrics []byte // one OTLP ExportMetricsServiceRequest
	Hooks   []Hook
}

// Emit renders one session as the telemetry Claude Code sends live. email is the person the
// transcripts belong to; the pipeline hashes it on receipt and drops it.
func Emit(s Session, email string) (Telemetry, error) {
	res := &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
		str("service.name", "claude-code"), str("service.version", s.AppVersion),
		str("cardo.source", "backfill"),
	}}

	// prompt.id groups a prompt with the model calls and tools that followed it.
	promptAt := func(at time.Time) string {
		id := 0
		for i, p := range s.Prompts {
			if !p.After(at) {
				id = i + 1
			}
		}
		return fmt.Sprintf("%s-p%d", s.ID, id)
	}
	rec := func(name string, at time.Time, kv ...*commonpb.KeyValue) *logspb.LogRecord {
		base := []*commonpb.KeyValue{str("event.name", name), str("session.id", s.ID),
			str("prompt.id", promptAt(at)), str(ingest.IdentityAttr, email), str("app.version", s.AppVersion)}
		return &logspb.LogRecord{TimeUnixNano: uint64(at.UnixNano()), EventName: "claude_code." + name,
			Attributes: append(base, kv...)}
	}

	var recs []*logspb.LogRecord
	for i, p := range s.Prompts {
		var kv []*commonpb.KeyValue
		if i < len(s.Sources) {
			kv = append(kv, str(ingest.AttrPromptSource, s.Sources[i].Name))
		}
		recs = append(recs, rec("user_prompt", p, kv...))
	}
	if s.Surface != "" || s.Effort != "" {
		recs = append(recs, rec("session_traits", s.Start, str(ingest.AttrSurface, s.Surface), str(ingest.AttrEffort, s.Effort)))
	}
	for _, e := range s.APIErrors {
		recs = append(recs, rec("api_error", e.At, str("status_code", e.Name)))
	}
	for _, r := range s.Requests {
		kv := []*commonpb.KeyValue{str("model", r.Model), num("input_tokens", r.Input),
			num("output_tokens", r.Output), num("cache_read_tokens", r.CacheRead),
			num("cache_creation_tokens", r.CacheWrite)}
		if r.Skill != "" {
			kv = append(kv, str("skill.name", r.Skill))
		}
		if r.AttrSkill != "" {
			kv = append(kv, str(ingest.AttrAttributedSkill, r.AttrSkill))
		}
		if r.AttrPlugin != "" {
			kv = append(kv, str(ingest.AttrAttributedPlugin, r.AttrPlugin))
		}
		if r.AttrMCP != "" {
			kv = append(kv, str(ingest.AttrAttributedMCP, r.AttrMCP))
		}
		if r.Subagent != "" {
			kv = append(kv, str(ingest.AttrAttributedSubagent, r.Subagent))
		}
		recs = append(recs, rec("api_request", r.At, kv...))
	}
	for _, t := range s.Tools {
		decision, source := "accept", "config"
		switch {
		case t.DenialKind == "user-rejected":
			decision, source = "reject", "user_reject"
		case t.DenialKind == "permission-rule":
			decision, source = "reject", "config"
		case strings.HasPrefix(t.DenialKind, "automode"):
			decision, source = "reject", "auto"
		case t.Prompted:
			source = "user_temporary"
		}
		recs = append(recs, rec("tool_decision", t.At, str("tool_name", t.Name),
			str("tool_use_id", t.ID), str("decision", decision), str("source", source)))
		if t.Done {
			recs = append(recs, rec("tool_result", t.At.Add(time.Duration(t.DurationMS)*time.Millisecond),
				str("tool_name", t.Name), str("tool_use_id", t.ID), boolean("success", t.Succeeded),
				num("duration_ms", t.DurationMS)))
		}
	}
	if len(s.Available) > 0 {
		names := make([]*commonpb.AnyValue, 0, len(s.Available))
		for _, n := range s.Available {
			names = append(names, &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: n.Name}})
		}
		recs = append(recs, rec("skills_available", s.Available[0].At, &commonpb.KeyValue{Key: ingest.AttrSkillNames,
			Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{Values: names}}}}))
	}
	if len(s.EnabledPlugins) > 0 {
		names := make([]*commonpb.AnyValue, 0, len(s.EnabledPlugins))
		for _, n := range s.EnabledPlugins {
			names = append(names, &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: n}})
		}
		recs = append(recs, rec("plugins_available", s.Start, &commonpb.KeyValue{Key: ingest.AttrPluginNames,
			Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{ArrayValue: &commonpb.ArrayValue{Values: names}}}}))
	}
	for _, h := range s.Hooks {
		recs = append(recs, rec("hook_run", h.At, str("hook.event", h.Event), str("hook.source", h.Source),
			num("duration_ms", h.DurationMS), boolean("timed_out", h.TimedOut), num("context_chars", h.ContextChars)))
	}
	for _, c := range s.Compacts {
		recs = append(recs, rec("compaction", c.At, num("pre_tokens", c.Pre), num("post_tokens", c.Post)))
	}
	logs, err := proto.Marshal(&colllogspb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource: res, ScopeLogs: []*logspb.ScopeLogs{{LogRecords: recs}}}}})
	if err != nil {
		return Telemetry{}, err
	}

	point := func(at time.Time, v int64) *metricspb.NumberDataPoint {
		return &metricspb.NumberDataPoint{TimeUnixNano: uint64(at.UnixNano()),
			Attributes: []*commonpb.KeyValue{str("session.id", s.ID), str(ingest.IdentityAttr, email)},
			Value:      &metricspb.NumberDataPoint_AsInt{AsInt: v}}
	}
	sum := func(name string, at []time.Time) *metricspb.Metric {
		pts := make([]*metricspb.NumberDataPoint, 0, len(at))
		for i, t := range at {
			// The datapoint timestamp is its identity in the store: two commits in the same
			// instant would collapse, so spread them by their index.
			pts = append(pts, point(t.Add(time.Duration(i)*time.Microsecond), 1))
		}
		return &metricspb.Metric{Name: name, Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
			IsMonotonic:            true, DataPoints: pts}}}
	}
	ms := []*metricspb.Metric{sum("claude_code.session.count", []time.Time{s.Start})}
	if len(s.Commits) > 0 {
		ms = append(ms, sum("claude_code.commit.count", s.Commits))
	}
	if len(s.PRs) > 0 {
		ms = append(ms, sum("claude_code.pull_request.count", s.PRs))
	}
	metrics, err := proto.Marshal(&collmetricspb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: res, ScopeMetrics: []*metricspb.ScopeMetrics{{Metrics: ms}}}}})
	if err != nil {
		return Telemetry{}, err
	}

	var hooks []Hook
	add := func(at time.Time, fields map[string]any) error {
		fields["session_id"] = s.ID
		fields["prompt_id"] = promptAt(at)
		b, err := json.Marshal(fields)
		if err != nil {
			return err
		}
		hooks = append(hooks, Hook{At: at, Body: b})
		return nil
	}
	for i, a := range s.Subagents {
		if err := add(a.At, map[string]any{"hook_event_name": "SubagentStart",
			"agent_type": a.Name, "agent_id": fmt.Sprintf("%s-a%d", s.ID, i)}); err != nil {
			return Telemetry{}, err
		}
	}
	for _, c := range s.Commands {
		if err := add(c.At, map[string]any{"hook_event_name": "UserPromptExpansion",
			"command_name": c.Name, "command_source": "userSettings", "expansion_type": "slash_command"}); err != nil {
			return Telemetry{}, err
		}
	}
	if err := add(s.End, map[string]any{"hook_event_name": "SessionEnd", "reason": "other"}); err != nil {
		return Telemetry{}, err
	}
	return Telemetry{Logs: logs, Metrics: metrics, Hooks: hooks}, nil
}

func str(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func num(k string, v int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v}}}
}

func boolean(k string, v bool) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: v}}}
}
