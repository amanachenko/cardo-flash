// Package httpd is the HTTP surface of the server: handlers, auth and templates (ARCH.md): /healthz,
// the ingest endpoints and the screens.
package httpd

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/amanachenko/cardo-flash/internal/platform"
)

// Prober proves the storage path works: one real SQLite write, one read, one delete. It is
// declared by its one consumer here rather than in internal/port because it is adapter wiring,
// not a use case capability (ARCH.md: a port grows when a use case needs it).
type Prober interface {
	ProbeWriteRead(ctx context.Context) error
}

// Server is the handler set. It holds the config because the later routes (enroll validation,
// /me) read the same values /healthz does.
type Server struct {
	cfg    platform.Config
	prober Prober
	// healthMu lets one /healthz probe run at a time, and healthOK is when the last one passed.
	// Anyone can call /healthz, and each probe is a database write, so a flood of calls would
	// otherwise compete with the hooks for SQLite's one writer.
	healthMu sync.Mutex
	healthOK time.Time
	ingest   Ingestor
	version  string
	mux      *http.ServeMux
}

// New wires the routes. prober must be a real store: /healthz answers ok only after a write/read
// round-trip succeeded, never for an open port alone. ingest may be nil in tests that do not
// exercise the ingest endpoints; the endpoints answer 503 without it.
func New(prober Prober, ing Ingestor, cfg platform.Config, version string) *Server {
	s := &Server{cfg: cfg, prober: prober, ingest: ing, version: version}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /install.sh", s.installSh)
	mux.HandleFunc("POST /v1/hooks", s.requireIngest(s.hooks))
	mux.HandleFunc("POST /v1/logs", s.requireIngest(s.logs))
	mux.HandleFunc("POST /v1/metrics", s.requireIngest(s.metrics))
	s.mux = mux
	return s
}

// requireIngest protects the telemetry surfaces with the per-server ingest token. Claude Code
// sends it as `Authorization: Bearer ...` for OTLP and as ?k= on the hook URL; the token is
// generated at init and written into the developer's settings by enroll.sh. Only /v1/hooks
// reads it from the URL, since a proxy's access log keeps URLs: OTLP always has the header. A
// config without an ingest token stays open until init writes one, so telemetry never stops
// silently.
func (s *Server) requireIngest(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		want := strings.TrimSpace(s.cfg.IngestToken)
		if want == "" {
			next(w, r)
			return
		}
		got := bearer(r)
		if got == "" && r.URL.Path == "/v1/hooks" {
			got = r.URL.Query().Get("k")
		}
		if got == "" {
			http.Error(w, "ingest token required", http.StatusUnauthorized)
			return
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			http.Error(w, "invalid ingest token", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

// contentSecurityPolicy lets a page load scripts, styles, images and data only from this server.
// Markup that reached a page some other way can then neither run script nor send anything to
// another host. Inline styles stay allowed: the charts are drawn with them.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; " +
	"form-action 'self'; frame-ancestors 'none'"

// BrowserGuard wraps everything the server answers, live and demo routes alike, in two browser
// protections. Every response carries the Content-Security-Policy above, nosniff and no referrer.
// A browser's cross-site POST, PUT or DELETE is refused whatever cookie it carries
// (http.CrossOriginProtection); Claude Code, curl and other callers that are not browsers send
// neither Origin nor Sec-Fetch-Site and pass.
func BrowserGuard(next http.Handler) http.Handler {
	guarded := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		guarded.ServeHTTP(w, r)
	})
}

// Handler is what cmd passes to net/http, inside BrowserGuard.
func (s *Server) Handler() http.Handler { return s.mux }

// Mux exposes the route table so cmd can mount the optional route sets (RegisterDelivery,
// RegisterEnroll) on the same port. The handlers themselves live beside their own reasons to
// change; this is wiring, not routing.
func (s *Server) Mux() *http.ServeMux { return s.mux }

type healthResponse struct {
	OK       bool   `json:"ok"`
	DB       string `json:"db,omitempty"`
	ServerID string `json:"server_id,omitempty"`
	Version  string `json:"version,omitempty"`
	Error    string `json:"error,omitempty"`
	// SaltVersion proves the salt is in place (the enrollment health gate refuses a server
	// without one). It is a label for the salt in use, never the salt.
	SaltVersion string `json:"salt_version,omitempty"`
}

// probe runs the write-read probe, at most once a second: a probe that passed less than a
// second ago answers for the calls that come after it. A failure is never reused.
func (s *Server) probe(r *http.Request) error {
	s.healthMu.Lock()
	defer s.healthMu.Unlock()
	if !s.healthOK.IsZero() && time.Since(s.healthOK) < time.Second {
		return nil
	}
	if err := s.prober.ProbeWriteRead(r.Context()); err != nil {
		return err
	}
	s.healthOK = time.Now()
	return nil
}

// healthz runs the probe and answers the machine-readable truth: {"ok":true,...} only when a row
// was written, read back and removed. A failing probe answers 500 {"ok":false,"error":...}, so
// install.sh can tell "listening but broken" from "not up yet".
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := s.probe(r); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(healthResponse{OK: false, Error: err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(healthResponse{OK: true, DB: "rw", ServerID: s.cfg.ServerID, Version: s.version, SaltVersion: s.cfg.SaltVersion})
}

// The screens own the root and every
// other page route, registered by RegisterUI on the same mux.
