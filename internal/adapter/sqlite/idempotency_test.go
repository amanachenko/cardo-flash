package sqlite

// The idempotency surface: an exporter retry re-sends the same datapoint or turn, and the store
// must not turn that into a second row or a second counter update. These run against real SQLite
// because the guarantee lives in the unique indexes, not in the in-memory batch.

import (
	"context"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestMetricPointRetryIsAppliedOnce(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.SaveSession(ctx, domain.Session{
		ID: "sess-metric", Pseudonym: "pseudo", Source: "otel", StartedAt: 100,
	}); err != nil {
		t.Fatal(err)
	}

	commit := domain.MetricPoint{
		SessionID: "sess-metric", Name: "claude_code.commit.count",
		TS: 100, Value: 2, Delta: true,
	}
	if err := s.SaveMetricPoint(ctx, commit); err != nil {
		t.Fatal(err)
	}
	// The same exporter batch again: same session, metric, timestamp, value and shape.
	if err := s.SaveMetricPoint(ctx, commit); err != nil {
		t.Fatal(err)
	}
	got := readSession(t, s, "sess-metric")
	if got.CommitsCount != 2 {
		t.Fatalf("commits_count after a retry = %d, want 2", got.CommitsCount)
	}

	// Two distinct delta datapoints in one interval both count, even at the same timestamp.
	second := commit
	second.Value = 3
	if err := s.SaveMetricPoint(ctx, second); err != nil {
		t.Fatal(err)
	}
	got = readSession(t, s, "sess-metric")
	if got.CommitsCount != 5 {
		t.Fatalf("commits_count after two deltas = %d, want 5", got.CommitsCount)
	}

	// A cumulative datapoint is a running total: the largest one wins, and the earlier small
	// value cannot lower it when a retry arrives.
	for _, p := range []domain.MetricPoint{
		{SessionID: "sess-metric", Name: "claude_code.pull_request.count", TS: 100, Value: 1},
		{SessionID: "sess-metric", Name: "claude_code.pull_request.count", TS: 160, Value: 4},
		{SessionID: "sess-metric", Name: "claude_code.pull_request.count", TS: 100, Value: 1},
	} {
		if err := s.SaveMetricPoint(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	got = readSession(t, s, "sess-metric")
	if got.PRsCount != 4 {
		t.Fatalf("prs_count after cumulative points = %d, want 4", got.PRsCount)
	}
}

func TestAppendOnlyRowsIgnoreTheSameRetry(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if err := s.SaveSession(ctx, domain.Session{
		ID: "sess-turn", Pseudonym: "pseudo", Source: "otel", StartedAt: 100,
	}); err != nil {
		t.Fatal(err)
	}
	turn := domain.Turn{
		SessionID: "sess-turn", TS: 100, PromptID: "prompt-1", Model: "model-1",
		InputTokens: 10, OutputTokens: 5, CostUSD: 0.01,
	}
	for i := 0; i < 2; i++ {
		if err := s.SaveTurns(ctx, []domain.Turn{turn}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM turns WHERE session_id = ?`, "sess-turn").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("turns after a retry = %d, want 1", n)
	}
}
