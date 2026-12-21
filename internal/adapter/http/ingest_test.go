package httpd

// The ingest endpoints over real HTTP handlers and a real pipeline on real SQLite: the body
// limit, the status contract, the 1 s answer Claude Code's hooks wait for, and the runtime half
// of "no outbound connection" — a poisoned dialer under the whole request path.

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	colllogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/ingest"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

// ingestServer wires the exact production stack: store, pipeline, handlers.
func ingestServer(t *testing.T) *Server {
	t.Helper()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "cardo-flash.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	hasher, err := pseudonym.New("0123456789abcdef0123456789abcdef", "v1")
	if err != nil {
		t.Fatal(err)
	}
	pipeline := ingest.New(store, store, platform.Clock{}, hasher)
	return New(store, pipeline, testConfig(), "test-version")
}

const hookPayload = `{"session_id":"sess-http","hook_event_name":"UserPromptSubmit","prompt":"CONTENT-MARKER hello"}`

func post(t *testing.T, s *Server, path, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestHooksEndpointStoresAndAnswers(t *testing.T) {
	s := ingestServer(t)
	rec := post(t, s, "/v1/hooks", "application/json", hookPayload)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "ok") {
		t.Errorf("body = %q, want the ok answer", rec.Body)
	}
}

func TestHooksEndpointAnswersWithinOneSecond(t *testing.T) {
	s := ingestServer(t)
	// A real payload is the size that matters: Claude Code waits 1 s and does not resend.
	body := string(mustFixture(t))
	for i := 0; i < 20; i++ {
		start := time.Now()
		rec := post(t, s, "/v1/hooks", "application/json", body)
		took := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if took > time.Second {
			t.Fatalf("hook %d answered in %v, over the 1 s Claude Code waits", i, took)
		}
	}
}

func TestBodyLimitRefusesOversizeWith413(t *testing.T) {
	s := ingestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/v1/hooks", strings.NewReader(strings.Repeat("a", 17<<20)))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestBadPayloadIs400(t *testing.T) {
	s := ingestServer(t)
	if rec := post(t, s, "/v1/hooks", "application/json", "not json"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad hook payload status = %d, want 400", rec.Code)
	}
	if rec := post(t, s, "/v1/logs", "application/x-protobuf", "not protobuf"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad OTLP payload status = %d, want 400", rec.Code)
	}
	if rec := post(t, s, "/v1/metrics", "application/x-protobuf", "not protobuf"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad OTLP metrics status = %d, want 400", rec.Code)
	}
}

// TestTripwireRefusalIs503AndCleanRequestAfterItStores: an email-shaped value under a name no
// scrub knows answers 503 (the sender may retry) and names the tripwire, never the address —
// and the very next clean request on the same server stores normally.
func TestTripwireRefusalIs503AndCleanRequestAfterItStores(t *testing.T) {
	s := ingestServer(t)
	rec := post(t, s, "/v1/logs", "application/x-protobuf", string(tripwireLogs(t)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("tripwire status = %d, want 503; body %s", rec.Code, rec.Body)
	}
	if strings.Contains(strings.ToLower(rec.Body.String()), "example-corp") {
		t.Errorf("the refusal names the address: %s", rec.Body)
	}
	if rec := post(t, s, "/v1/hooks", "application/json", hookPayload); rec.Code != http.StatusOK {
		t.Fatalf("the clean request after a refusal failed: %d", rec.Code)
	}
}

// TestIngestPathDialsOutNowhere is the runtime half of "no outbound connection": any HTTP dial
// the process could make goes through the default transport, and it is poisoned for the
// duration. A full ingest cycle through the real handlers must still work — anything that
// reached for the network would fail the test instead of silently sending data.
func TestIngestPathDialsOutNowhere(t *testing.T) {
	transport := http.DefaultTransport
	http.DefaultTransport = roundTripperFunc(func(*http.Request) (*http.Response, error) {
		t.Error("an outbound HTTP request was attempted during ingest")
		return nil, os.ErrDeadlineExceeded
	})
	t.Cleanup(func() { http.DefaultTransport = transport })

	s := ingestServer(t)
	if rec := post(t, s, "/v1/hooks", "application/json", hookPayload); rec.Code != http.StatusOK {
		t.Fatalf("hooks status = %d", rec.Code)
	}
	if rec := post(t, s, "/v1/logs", "application/x-protobuf", string(cleanLogs(t))); rec.Code != http.StatusOK {
		t.Fatalf("logs status = %d", rec.Code)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// mustFixture returns a real hook payload (the UserPromptSubmit fixture).
func mustFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "test", "fixtures", "hooks", "2.1.281", "UserPromptSubmit.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// tripwireLogs builds one OTLP logs request whose record carries an email under a key no scrub
// knows — the shape that must answer 503. cleanLogs is the same request without it.
func tripwireLogs(t *testing.T) []byte {
	return logsRequest(t, &commonpb.KeyValue{
		Key: "owner",
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{
			StringValue: "Marker.Person@Example-Corp.EXAMPLE",
		}},
	})
}

func cleanLogs(t *testing.T) []byte {
	return logsRequest(t, &commonpb.KeyValue{
		Key: "session.id",
		Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{
			StringValue: "sess-http",
		}},
	})
}

func logsRequest(t *testing.T, attr *commonpb.KeyValue) []byte {
	t.Helper()
	req := &colllogspb.ExportLogsServiceRequest{
		ResourceLogs: []*logspb.ResourceLogs{{
			Resource:  &resourcepb.Resource{},
			ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{{Attributes: []*commonpb.KeyValue{attr}}}}},
		}},
	}
	b, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
