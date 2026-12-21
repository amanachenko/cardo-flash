package ingest

// The privacy invariant, behavioural: real fixtures and real OTLP go into a real SQLite file,
// and then the file's own bytes are searched for the markers. A test that checks the code's
// intent is not enough here — this is the one that fails when a write path exists.

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"go/parser"
	"go/token"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
)

// TestDBFileBytesCarryNoEmailNoPromptNoPath feeds the fixture fleet (every payload carries
// CONTENT-MARKER, a real address and real paths) plus OTLP with mixed-case addresses on the
// resource, the record and the datapoint into a real database, then searches the database
// files' raw bytes for every marker.
func TestDBFileBytesCarryNoEmailNoPromptNoPath(t *testing.T) {
	dir := t.TempDir()
	store, err := sqlite.Open(filepath.Join(dir, "cardo-flash.db"))
	if err != nil {
		t.Fatal(err)
	}
	hasher := testHasher(t)
	p := New(store, fakeSettings{"org_artifacts": "acme-.*"}, &fakeClock{t: time.Unix(at, 0)}, hasher)
	ctx := context.Background()

	// Every shipped hook fixture, one request per file.
	files, err := filepath.Glob(filepath.Join(fixtureRoot, "*", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.IngestHooks(ctx, body); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}

	// OTLP logs and metrics carrying mixed-case addresses and content-keyed markers.
	logs := logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "  Leak.Marker@Example-Corp.EXAMPLE ")},
		logRecord(at*1e9,
			strKV("user.email", "leak.marker@example-corp.example"),
			strKV("session.id", "sess-privacy"),
			strKV("event.name", "api_request"),
			strKV("model", "claude-sonnet-5"),
			strKV("prompt", "CONTENT-MARKER the prompt text"),
			strKV("tool_input", "CONTENT-MARKER the tool input"),
			intKV("input_tokens", 10),
		),
	)
	if err := p.IngestLogs(ctx, logs); err != nil {
		t.Fatal(err)
	}
	metrics := metricsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "LEAK.MARKER@EXAMPLE-CORP.EXAMPLE")},
		sumMetric("session.count", true, metricNumberPoint(at*1e9, 1, strKV("session.id", "sess-privacy"))),
	)
	if err := p.IngestMetrics(ctx, metrics); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// The pseudonym must be there — the sweep must not pass by storing nothing.
	wantPseudo, err := hasher.Hash("leak.marker@example-corp.example")
	if err != nil {
		t.Fatal(err)
	}

	filesOnDisk, err := filepath.Glob(filepath.Join(dir, "cardo-flash.db*"))
	if err != nil || len(filesOnDisk) == 0 {
		t.Fatalf("no database files in %s", dir)
	}
	var all []byte
	for _, f := range filesOnDisk {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
	}
	if !bytes.Contains(all, []byte(wantPseudo)) {
		t.Error("the pseudonym is missing from the database; the sweep would be vacuous")
	}

	lower := strings.ToLower(string(all))
	markers := []string{
		"example-corp", "leak.marker", "marker.person", "marker-user",
		"content-marker", "payments-service", "scratchpad",
		"transcript", ".jsonl", "acme-security-reviewer",
	}
	for _, m := range markers {
		if strings.Contains(lower, strings.ToLower(m)) {
			t.Errorf("the database file bytes carry the marker %q", m)
		}
	}
}

// TestUserEmailHasNoWritePath pins the grep contract: `grep -R "user.email" internal/` must find
// the name only where it is read, hashed and deleted — never in a write path. The literal is
// allowed in exactly one non-test file (scrub.go, once) and in the test files that exercise it.
func TestUserEmailHasNoWritePath(t *testing.T) {
	root := "../../internal"
	fset := token.NewFileSet()
	var offenders []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(src, []byte("user.email")) {
			return nil
		}
		if filepath.Base(path) != "scrub.go" || bytes.Count(src, []byte("user.email")) != 1 {
			offenders = append(offenders, path)
			return nil
		}
		if _, err := parser.ParseFile(fset, path, src, 0); err != nil {
			t.Errorf("%s does not parse: %v", path, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range offenders {
		t.Errorf("the name user.email appears outside the scrub: %s", o)
	}
}

// TestIngestPathCannotDialOut is the static half of "no outbound connection": the ingest and
// storage packages must not import a networking package at all. The runtime half lives in the
// httpd tests (a poisoned dialer) and in the acceptance run (lsof on the live binary).
func TestIngestPathCannotDialOut(t *testing.T) {
	forbidden := map[string]bool{
		"net": true, "net/http": true, "net/url": true, "net/rpc": true, "net/rpc/jsonrpc": true,
	}
	dirs := []string{
		".", "../adapter/sqlite", "../platform/pseudonym", "../domain", "../port",
	}
	for _, dir := range dirs {
		fset := token.NewFileSet()
		pkgs, err := parser.ParseDir(fset, dir, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, pkg := range pkgs {
			for name, file := range pkg.Files {
				if strings.HasSuffix(name, "_test.go") {
					continue
				}
				for _, imp := range file.Imports {
					path := strings.Trim(imp.Path.Value, `"`)
					if forbidden[path] {
						t.Errorf("%s imports %s; the ingest path must not dial out", name, path)
					}
				}
			}
		}
	}
}
