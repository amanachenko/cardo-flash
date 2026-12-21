package ingest

// The import benchmark the acceptance asks for: CARDO_FLASH_TEST_IMPORT=<n> feeds n synthetic
// hook events through the real pipeline into a real SQLite file and holds the line — n events in
// ≤ 10 s and the database ≤ 200 MB for n = 1_000_000. It is opt-in because a million rows is
// not unit-test business; the shape assertions are not: every event kind is exercised and the
// row counts must match the mapping exactly, or the benchmark measures a pipeline that drops
// events.
//
// The synthetic events are the shipped fixtures with an identity of their own (session_id,
// prompt_id, and a plain tool name on the permission events), cycled through the twelve shapes.
// Each session carries 100 events — a real session emits dozens — and each batch is one
// /v1/hooks array body of 1000 events, the bulk shape the endpoint accepts. The bodies arrive
// the way a load like this really arrives: many senders at once, so the import clock is the wall
// time of GOMAXPROCS workers draining the queue through one Pipeline, exactly the server's
// concurrent shape. The clock covers ingest only; generating the fixture bodies is fixture work
// and stays off the clock.
//
// Run: CARDO_FLASH_TEST_IMPORT=1000000 go test ./internal/ingest -run TestImport -count=1 -v

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
)

// importShape is one synthetic event kind: the accepted event name and the fixture whose shape
// the synthetic payload carries: the eight enroll registers (ingest.HookEvents) and the four a
// machine enrolled earlier may still send.
var importShape = []struct{ event, fixture string }{
	{"SessionEnd", "2.1.281/SessionEnd.json"},
	{"UserPromptSubmit", "2.1.281/UserPromptSubmit.json"},
	{"UserPromptExpansion", "2.1.281/UserPromptExpansion.json"},
	{"PermissionRequest", "2.1.281/PermissionRequest.json"},
	{"PermissionDenied", "2.1.290/PermissionDenied.json"},
	{"PreCompact", "2.1.281/PreCompact.json"},
	{"PostCompact", "2.1.281/PostCompact.json"},
	{"InstructionsLoaded", "2.1.281/InstructionsLoaded.user.json"},
	{"SubagentStart", "2.1.281/SubagentStart.json"},
	{"SubagentStop", "2.1.281/SubagentStop.json"},
	{"PostModelSwitch", "2.1.289/PostModelSwitch.json"},
	{"ConfigChange", "2.1.281/ConfigChange.json"},
}

const (
	importEventsPerSession = 100
	importEventsPerBody    = 1000
	importBodiesPerWave    = 100
	importBudget           = 10 * time.Second
	importMaxDBBytes       = 200 << 20
)

// drain hands one wave of bodies to the workers and waits for every one of them to be ingested
// before returning; the wave's wall time joins the import clock. done ticks once per body the
// workers have finished, failure or not.
func drain(wave [][]byte, queue chan<- []byte, done <-chan struct{}, ingest *time.Duration) {
	start := time.Now()
	for _, b := range wave {
		queue <- b
	}
	for range wave {
		<-done
	}
	*ingest += time.Since(start)
}

// TestImportSyntheticEvents is the acceptance benchmark. Off unless CARDO_FLASH_TEST_IMPORT
// names an event count.
func TestImportSyntheticEvents(t *testing.T) {
	n := 0
	if v := os.Getenv("CARDO_FLASH_TEST_IMPORT"); v != "" {
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil || n <= 0 {
			t.Fatalf("CARDO_FLASH_TEST_IMPORT = %q, want a positive event count", v)
		}
	}
	if n == 0 {
		t.Skip("set CARDO_FLASH_TEST_IMPORT=<events> to run the import benchmark")
	}

	// The fixture shapes, decoded once and reused: the synthetic identity is stamped per event.
	templates := make([]map[string]any, len(importShape))
	for i, s := range importShape {
		var m map[string]any
		if err := json.Unmarshal(loadFixture(t, s.fixture), &m); err != nil {
			t.Fatalf("%s: %v", s.fixture, err)
		}
		templates[i] = m
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "cardo-flash.db")
	store, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p := New(store, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	ctx := context.Background()

	// Expected row counts, counted by the same rule the mapping applies (hook.go mapHook):
	// the four session-touch events contribute no event rows, the others one each, and a plain
	// tool name keeps the permission events from claiming an MCP artifact use.
	want := struct{ artifacts, policy, context, sessions int }{}
	sessions := (n + importEventsPerSession - 1) / importEventsPerSession
	want.sessions = sessions

	// The bodies are generated in waves and handed to the workers the way they arrive over
	// HTTP: never more than one wave's bytes in memory, so a machine under memory pressure
	// measures the import and not the fixture set. Body generation is fixture work and stays
	// outside the import clock; the events' expected rows are counted in the same pass that
	// builds them. Each wave is one batch of request bodies drained by GOMAXPROCS workers
	// through one Pipeline — the server's concurrent shape — and the clock is the sum of the
	// waves' wall times.
	workers := runtime.GOMAXPROCS(0)
	if v := os.Getenv("CARDO_FLASH_TEST_IMPORT_WORKERS"); v != "" {
		if _, err := fmt.Sscanf(v, "%d", &workers); err != nil || workers < 1 {
			t.Fatalf("CARDO_FLASH_TEST_IMPORT_WORKERS = %q, want a positive worker count", v)
		}
	}
	queue := make(chan []byte)
	done := make(chan struct{}, importBodiesPerWave) // buffered: a worker must never block on the tick
	var wg sync.WaitGroup
	var failed atomic.Bool
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range queue {
				if !failed.Load() {
					if err := p.IngestHooks(ctx, b); err != nil {
						t.Error(fmt.Errorf("ingest batch of %d bytes: %w", len(b), err))
						failed.Store(true)
					}
				}
				done <- struct{}{} // drained even on failure so the producer cannot block
			}
		}()
	}

	var ingest time.Duration
	body := make([]map[string]any, 0, importEventsPerBody)
	wave := make([][]byte, 0, importBodiesPerWave)
	flush := func() {
		if len(body) == 0 {
			return
		}
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		wave = append(wave, b)
		body = body[:0]
		if len(wave) == importBodiesPerWave {
			drain(wave, queue, done, &ingest)
			wave = wave[:0]
		}
	}
	for i := 0; i < n; i++ {
		shape := importShape[i%len(importShape)]
		payload := map[string]any{}
		for k, v := range templates[i%len(importShape)] {
			payload[k] = v
		}
		payload["hook_event_name"] = shape.event
		payload["session_id"] = fmt.Sprintf("import-sess-%07d", i/importEventsPerSession)
		payload["prompt_id"] = fmt.Sprintf("import-prompt-%08d", i)
		switch shape.event {
		case "PermissionRequest", "PermissionDenied":
			payload["tool_name"] = "Bash"
			want.policy++
		case "PreCompact", "PostCompact", "PreModelSwitch", "PostModelSwitch":
			want.context++
		case "UserPromptExpansion", "InstructionsLoaded", "SubagentStart":
			want.artifacts++
		}
		body = append(body, payload)
		if len(body) == importEventsPerBody {
			flush()
		}
	}
	flush()
	if len(wave) > 0 {
		drain(wave, queue, done, &ingest)
	}
	close(queue)
	wg.Wait()
	took := ingest
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	var dbBytes int64
	files, _ := filepath.Glob(path + "*")
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			dbBytes += fi.Size()
		}
	}

	got := countRows(t, path)
	t.Logf("imported %d events in %v with %d workers (%.0f events/s), database %d bytes",
		n, took, workers, float64(n)/took.Seconds(), dbBytes)

	if took > importBudget {
		t.Errorf("%d events imported in %v, over the %v budget", n, took, importBudget)
	}
	if dbBytes > importMaxDBBytes {
		t.Errorf("database is %d bytes, over the %d byte budget", dbBytes, int64(importMaxDBBytes))
	}
	if got["sessions"] != want.sessions {
		t.Errorf("sessions = %d, want %d", got["sessions"], want.sessions)
	}
	if got["artifact_loads"] != want.artifacts {
		t.Errorf("artifact_loads = %d, want %d", got["artifact_loads"], want.artifacts)
	}
	if got["policy_events"] != want.policy {
		t.Errorf("policy_events = %d, want %d", got["policy_events"], want.policy)
	}
	if got["context_events"] != want.context {
		t.Errorf("context_events = %d, want %d", got["context_events"], want.context)
	}
}

// countRows reads the row counts back from the closed database's own file.
func countRows(t *testing.T, path string) map[string]int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	out := map[string]int{}
	for _, table := range []string{"sessions", "turns", "tool_calls", "artifact_loads", "context_events", "policy_events"} {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		out[table] = n
	}
	return out
}
