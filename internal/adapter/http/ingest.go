// The ingest HTTP surface: POST /v1/hooks (hook JSON), POST /v1/logs and /v1/metrics
// (OTLP/HTTP protobuf). Claude Code posts one hook payload per invocation and waits up to 1 s
// for the answer (the bundle's timeout), so a handler is a bounded read and one pipeline call —
// the pipeline is synchronous and answers before the second is due. The body limit is the
// shipped collector's max_request_body_size (16 MiB): a subagent's whole reply rides a hook
// payload, so the limit exists to bound memory, not to refuse content — content is dropped
// either way (Cardo's deploy/collector/config.yaml).
package httpd

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/amanachenko/cardo-flash/internal/ingest"
)

// Ingestor is the ingest pipeline (internal/ingest.Pipeline): one method per surface. Declared
// by its one consumer here rather than in internal/port because it is adapter wiring around the
// pipeline, not a use case capability (ARCH.md: a port grows when a use case needs it).
type Ingestor interface {
	IngestHooks(ctx context.Context, body []byte) error
	IngestLogs(ctx context.Context, body []byte) error
	IngestMetrics(ctx context.Context, body []byte) error
}

// maxIngestBody is 16 MiB — webhook_event's max_request_body_size in the shipped collector
// config. Over it: 413 and nothing is read or stored.
const maxIngestBody = 16 << 20

// hooks accepts one hook payload or an array of them. 200 on success — the empty object is what
// a hook script would answer; the body is ignored. A payload that cannot be decoded is the
// sender's fault (400); a tripwire refusal is a bug on this side and answers 503 so the operator
// sees it and the sender may retry (hooks are not resent by Claude Code, but the code matches the
// OTLP surface's contract).
func (s *Server) hooks(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readIngestBody(w, r)
	if !ok {
		return
	}
	s.answerIngest(w, "hook", s.ingest.IngestHooks(r.Context(), body))
}

// logs accepts one OTLP/HTTP protobuf ExportLogsServiceRequest.
func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readIngestBody(w, r)
	if !ok {
		return
	}
	s.answerIngest(w, "otlp", s.ingest.IngestLogs(r.Context(), body))
}

// metrics accepts one OTLP/HTTP protobuf ExportMetricsServiceRequest. Delta temporality is the
// expected shape; cumulative is accepted and folded (pipeline).
func (s *Server) metrics(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readIngestBody(w, r)
	if !ok {
		return
	}
	s.answerIngest(w, "otlp", s.ingest.IngestMetrics(r.Context(), body))
}

// readIngestBody reads at most maxIngestBody bytes. Over the limit: 413 and nothing is stored.
func (s *Server) readIngestBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if s.ingest == nil {
		http.Error(w, "ingest unavailable", http.StatusServiceUnavailable)
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxIngestBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "request body exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
			return nil, false
		}
		http.Error(w, "read request body", http.StatusBadRequest)
		return nil, false
	}
	return body, true
}

// answerIngest maps the pipeline's error kinds onto statuses. The error text is written when it
// is safe to show: the tripwire's refusal names the tripwire, never the address that tripped it.
func (s *Server) answerIngest(w http.ResponseWriter, surface string, err error) {
	if err == nil {
		if surface == "otlp" {
			// An empty body is a valid empty Export*ServiceResponse protobuf.
			w.Header().Set("Content-Type", "application/x-protobuf")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}
	var bad ingest.ErrBadPayload
	var leak ingest.ErrIdentityLeak
	switch {
	case errors.As(err, &bad):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.As(err, &leak):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	default:
		http.Error(w, "ingest failed", http.StatusInternalServerError)
	}
}
