package ingest

// The OTLP surface against real protobuf: identity on resource, record and datapoint attributes,
// delta and cumulative metrics, the service label, and the tripwire's whole-batch refusal. The
// email markers here are mixed-case and padded on purpose — the pseudonym must be the same one
// for every casing, and the address must survive in no row.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	colllogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collmetricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

// ---- protobuf builders ----------------------------------------------------------------------

func strKV(key, value string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{
		Value: &commonpb.AnyValue_StringValue{StringValue: value},
	}}
}

func intKV(key string, value int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{
		Value: &commonpb.AnyValue_IntValue{IntValue: value},
	}}
}

func doubleKV(key string, value float64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{
		Value: &commonpb.AnyValue_DoubleValue{DoubleValue: value},
	}}
}

func logRecord(tsNano int64, kvs ...*commonpb.KeyValue) *logspb.LogRecord {
	return &logspb.LogRecord{
		TimeUnixNano: uint64(tsNano),
		Attributes:   kvs,
	}
}

func logsBytes(t *testing.T, resource []*commonpb.KeyValue, records ...*logspb.LogRecord) []byte {
	t.Helper()
	req := &colllogspb.ExportLogsServiceRequest{
		ResourceLogs: []*logspb.ResourceLogs{{
			Resource: &resourcepb.Resource{Attributes: resource},
			ScopeLogs: []*logspb.ScopeLogs{{
				LogRecords: records,
			}},
		}},
	}
	b, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func metricNumberPoint(tsNano int64, value int64, kvs ...*commonpb.KeyValue) *metricspb.NumberDataPoint {
	return &metricspb.NumberDataPoint{
		TimeUnixNano: uint64(tsNano),
		Attributes:   kvs,
		Value:        &metricspb.NumberDataPoint_AsInt{AsInt: value},
	}
}

func metricsBytes(t *testing.T, resource []*commonpb.KeyValue, metric *metricspb.Metric) []byte {
	t.Helper()
	req := &collmetricspb.ExportMetricsServiceRequest{
		ResourceMetrics: []*metricspb.ResourceMetrics{{
			Resource: &resourcepb.Resource{Attributes: resource},
			ScopeMetrics: []*metricspb.ScopeMetrics{{
				Metrics: []*metricspb.Metric{metric},
			}},
		}},
	}
	b, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sumMetric(name string, delta bool, points ...*metricspb.NumberDataPoint) *metricspb.Metric {
	temp := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
	if !delta {
		temp = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	}
	return &metricspb.Metric{
		Name: name,
		Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
			AggregationTemporality: temp,
			DataPoints:             points,
		}},
	}
}

func mustPseudo(t *testing.T, h *pseudonym.Hasher, email string) string {
	t.Helper()
	p, err := h.Hash(email)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// ---- the tests ------------------------------------------------------------------------------

// TestMixedCaseEmailOnResourceRecordDatapointNeverStored is the privacy invariant end to end:
// the address arrives in three places, in three casings, and the rows carry a pseudonym and
// nothing else.
func TestMixedCaseEmailOnResourceRecordDatapointNeverStored(t *testing.T) {
	const email = "  Marker.Person@Example-Corp.EXAMPLE "
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))

	// Logs: on the resource and on the record.
	body := logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", email)},
		logRecord(at*1e9,
			strKV("user.email", "marker.person@example-corp.example"),
			strKV("session.id", "sess-logs"),
			strKV("event.name", "api_request"),
			strKV("model", "claude-sonnet-5"),
			intKV("input_tokens", 10),
			intKV("output_tokens", 5),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatalf("IngestLogs: %v", err)
	}

	// Metrics: on the resource and on the datapoint.
	body = metricsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "MARKER.PERSON@EXAMPLE-CORP.EXAMPLE")},
		sumMetric("session.count", true,
			metricNumberPoint(at*1e9, 1,
				strKV("user.email", "marker.person@example-corp.example"),
				strKV("session.id", "sess-metrics"),
			),
		),
	)
	if err := p.IngestMetrics(context.Background(), body); err != nil {
		t.Fatalf("IngestMetrics: %v", err)
	}

	want := mustPseudo(t, testHasher(t), "marker.person@example-corp.example")
	for _, s := range w.sessions {
		if s.Pseudonym != want {
			t.Errorf("session %s pseudonym = %q, want %q (one person, any casing)", s.ID, s.Pseudonym, want)
		}
	}
	if len(w.sessions) != 2 {
		t.Fatalf("sessions = %+v, want the two observed", w.sessions)
	}
	for _, v := range w.storedValues() {
		lower := strings.ToLower(v)
		if strings.Contains(lower, "example-corp") || strings.Contains(lower, "marker.person") {
			t.Errorf("stored value %q carries the address", v)
		}
	}
}

// TestTripwireRefusesWholeBatchAndNextCleanRequestStores: one email-shaped value refuses the
// request — its clean records included — and the very next clean request stores normally.
func TestTripwireRefusesWholeBatchAndNextCleanRequestStores(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))

	// Two records: one clean, one carrying an address under a name no scrub knows.
	body := logsBytes(t,
		[]*commonpb.KeyValue{strKV("service.name", "claude-code")},
		logRecord(at*1e9,
			strKV("session.id", "sess-clean"),
			strKV("event.name", "api_request"),
			intKV("input_tokens", 1),
		),
		logRecord(at*1e9,
			strKV("session.id", "sess-dirty"),
			strKV("event.name", "api_request"),
			strKV("owner", "Marker.Person@Example-Corp.EXAMPLE"),
		),
	)
	err := p.IngestLogs(context.Background(), body)
	if err == nil {
		t.Fatal("the tripwire let a batch with an email-shaped value through")
	}
	if !strings.Contains(err.Error(), "email tripwire") {
		t.Errorf("error = %q, want the tripwire named", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "example-corp") {
		t.Errorf("the refusal names the address: %q", err)
	}
	if len(w.sessions)+len(w.turns)+len(w.artifacts)+len(w.toolCalls)+len(w.contextEvents)+len(w.policyEvents) != 0 {
		t.Errorf("a refused batch stored rows (its clean record included): %+v", w.storedValues())
	}

	// The clean request after the refused one stores normally.
	body = logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "marker.person@example-corp.example")},
		logRecord(at*1e9,
			strKV("session.id", "sess-after"),
			strKV("event.name", "api_request"),
			intKV("input_tokens", 7),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatalf("the clean request after a refusal failed: %v", err)
	}
	if len(w.turns) != 1 || w.turns[0].InputTokens != 7 {
		t.Errorf("turns = %+v, want the one clean turn stored", w.turns)
	}
}

// TestMetricsDeltaAddsUpAndCumulativeTakesMax: delta is the expected shape and sums to the real
// count; a cumulative datapoint is a running total and the largest one wins. The cross-request
// accumulation is the store's upsert (store_test.go) — this is one batch.
func TestMetricsDeltaAddsUpAndCumulativeTakesMax(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	res := []*commonpb.KeyValue{strKV("user.email", "marker.person@example-corp.example")}

	body := metricsBytes(t, res, sumMetric("claude_code.commit.count", true,
		metricNumberPoint(at*1e9, 2, strKV("session.id", "sess-c")),
		metricNumberPoint(at*1e9, 3, strKV("session.id", "sess-c")),
	))
	if err := p.IngestMetrics(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	body = metricsBytes(t, res, sumMetric("claude_code.pull_request.count", false,
		metricNumberPoint(at*1e9, 1, strKV("session.id", "sess-c")),
		metricNumberPoint((at+60)*1e9, 4, strKV("session.id", "sess-c")),
	))
	if err := p.IngestMetrics(context.Background(), body); err != nil {
		t.Fatal(err)
	}

	var commits, prs int
	for _, s := range w.sessions {
		commits += s.CommitsCount
		prs += s.PRsCount
	}
	if commits != 5 {
		t.Errorf("commits_count = %d, want the delta sum 5", commits)
	}
	if prs != 4 {
		t.Errorf("prs_count = %d, want the cumulative maximum 4", prs)
	}
}

// TestServiceLabelComesFromCardoActor: user_actor and api_actor are both people; only
// cardo.actor=service makes a service run.
func TestServiceLabelComesFromCardoActor(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))

	body := logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "bot@example-corp.example"), strKV("cardo.actor", "service"), strKV("cardo.workflow", "nightly")},
		logRecord(at*1e9, strKV("session.id", "sess-svc"), strKV("event.name", "api_request"), intKV("input_tokens", 1)),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	body = logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "person@example-corp.example"), strKV("cardo.actor", "api_actor")},
		logRecord(at*1e9, strKV("session.id", "sess-person"), strKV("event.name", "api_request"), intKV("input_tokens", 1)),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatal(err)
	}

	byID := map[string]bool{}
	for _, s := range w.sessions {
		byID[s.ID+"="+s.ActorKind] = true
		if s.ID == "sess-svc" && (s.ActorKind != "service" || s.Workflow != "nightly") {
			t.Errorf("service session = %+v, want actor_kind=service and the workflow", s)
		}
		if s.ID == "sess-person" && s.ActorKind != "person" {
			t.Errorf("api_actor session = %+v, want person", s)
		}
	}
}

// TestPermissionWaitJoinsHookAskToDecision: the hook says a person was asked; the tool_decision
// that answers it arrives later on the OTLP surface and the wait is measured across both.
func TestPermissionWaitJoinsHookAskToDecision(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))

	hook := loadFixture(t, "2.1.281/PermissionRequest.json")
	hook = replaceSession(t, hook, "sess-wait", "Edit")
	if err := p.IngestHooks(context.Background(), hook); err != nil {
		t.Fatal(err)
	}

	body := logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "marker.person@example-corp.example")},
		logRecord((at+5)*1e9,
			strKV("session.id", "sess-wait"),
			strKV("prompt.id", "5f0c1a3e-0000-4000-8000-000000000001"),
			strKV("event.name", "tool_decision"),
			strKV("tool_name", "Edit"),
			strKV("tool_use_id", "toolu_wait1"),
			strKV("decision", "deny"),
			strKV("source", "user_reject"),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatal(err)
	}

	var policy, toolFound bool
	for _, e := range w.policyEvents {
		if e.WaitMS == 5000 {
			policy = true
		}
	}
	for _, c := range w.toolCalls {
		if c.ToolUseID == "toolu_wait1" && c.PermissionWaitMS == 5000 && c.Denied {
			toolFound = true
		}
	}
	if !policy {
		t.Errorf("policyEvents = %+v, want one with wait_ms 5000", w.policyEvents)
	}
	if !toolFound {
		t.Errorf("toolCalls = %+v, want the denied call carrying the wait", w.toolCalls)
	}
}

// TestTurnRowReadsTokenCounts: one api_request is one turn with its counts and its counted cost.
func TestTurnRowReadsTokenCounts(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	body := logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "marker.person@example-corp.example")},
		logRecord(at*1e9,
			strKV("session.id", "sess-turn"),
			strKV("event.name", "api_request"),
			strKV("prompt.id", "p1"),
			strKV("model", "claude-sonnet-5"),
			intKV("input_tokens", 100),
			intKV("output_tokens", 50),
			intKV("cache_read_tokens", 1000),
			intKV("cache_creation_tokens", 200),
			doubleKV("cost_usd", 0.0123),
			intKV("duration_ms", 900),
			strKV("skill.name", "cardo-hello"),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if len(w.turns) != 1 {
		t.Fatalf("turns = %+v, want one", w.turns)
	}
	got := w.turns[0]
	if got.InputTokens != 100 || got.OutputTokens != 50 || got.CacheReadTokens != 1000 ||
		got.CacheWriteTokens != 200 || got.CostUSD != 0.0123 || got.DurationMS != 900 {
		t.Errorf("turn = %+v, want the observed counts", got)
	}
	if got.Unpriced || got.CostEstimated {
		t.Errorf("turn = %+v, a counted cost is neither unpriced nor estimated", got)
	}
	if len(w.artifacts) != 1 || w.artifacts[0].Kind != "skill" || w.artifacts[0].Name != "cardo-hello" {
		t.Errorf("artifacts = %+v, want the skill use", w.artifacts)
	}
}

// replaceSession rewrites a fixture's session_id (and tool_name when asked) so two fixtures can
// share one session in a test.
func replaceSession(t *testing.T, body []byte, sessionID, toolName string) []byte {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	payload["session_id"] = sessionID
	if toolName != "" {
		payload["tool_name"] = toolName
	}
	out, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
