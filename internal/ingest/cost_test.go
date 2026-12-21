package ingest

// The cost seam: a turn Claude Code did not cost is priced from the table (cost_estimated),
// or marked unpriced with cost 0 when the model is unknown. A cost Claude Code counted always
// wins and is never re-priced.

import (
	"context"
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

type fakeEstimator struct {
	priced map[string]float64
	calls  int
}

func (f *fakeEstimator) Estimate(model string, input, output, cacheRead, cacheWrite int64) (float64, bool, bool) {
	f.calls++
	cost, ok := f.priced[model]
	if !ok {
		return 0, false, true
	}
	return cost * float64(input+output+cacheRead+cacheWrite), true, false
}

func TestTurnsAreEstimatedWhenClaudeCodeCountsNoCost(t *testing.T) {
	w := &fakeWriter{}
	est := &fakeEstimator{priced: map[string]float64{"claude-sonnet-4-5": 0.000001}}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t)).WithEstimator(est)
	res := []*commonpb.KeyValue{strKV("user.email", "marker.person@example-corp.example")}

	body := logsBytes(t, res,
		logRecord(at*1e9,
			strKV("session.id", "sess-est"),
			strKV("event.name", "api_request"),
			strKV("model", "claude-sonnet-4-5"),
			intKV("input_tokens", 1000),
		),
		logRecord(at*1e9,
			strKV("session.id", "sess-est"),
			strKV("event.name", "api_request"),
			strKV("model", "no-such-model"),
			intKV("input_tokens", 500),
		),
		logRecord(at*1e9,
			strKV("session.id", "sess-est"),
			strKV("event.name", "api_request"),
			strKV("model", "claude-sonnet-4-5"),
			intKV("input_tokens", 100),
			strKV("cost_usd", "0.42"),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if len(w.turns) != 3 {
		t.Fatalf("turns = %d, want 3", len(w.turns))
	}
	var estimated, unpriced, counted domain.Turn
	for _, turn := range w.turns {
		switch {
		case turn.CostEstimated:
			estimated = turn
		case turn.Unpriced:
			unpriced = turn
		default:
			counted = turn
		}
	}
	if estimated.CostUSD != 0.000001*1000 || estimated.Unpriced {
		t.Errorf("estimated turn = %+v, want table-priced cost and unpriced=0", estimated)
	}
	if unpriced.CostUSD != 0 || !unpriced.Unpriced || unpriced.CostEstimated {
		t.Errorf("unknown model = %+v, want unpriced=1 and cost 0", unpriced)
	}
	if counted.CostUSD != 0.42 || counted.CostEstimated || counted.Unpriced {
		t.Errorf("counted turn = %+v, want Claude Code's own cost untouched", counted)
	}
	if est.calls != 2 {
		t.Errorf("estimator calls = %d, want 2 (the counted turn is never re-priced)", est.calls)
	}
}

func TestWithoutEstimatorACostlessTurnStaysUnpriced(t *testing.T) {
	w := &fakeWriter{}
	p := New(w, fakeSettings{}, &fakeClock{t: time.Unix(at, 0)}, testHasher(t))
	body := logsBytes(t,
		[]*commonpb.KeyValue{strKV("user.email", "marker.person@example-corp.example")},
		logRecord(at*1e9,
			strKV("session.id", "sess-noest"),
			strKV("event.name", "api_request"),
			strKV("model", "claude-sonnet-4-5"),
			intKV("input_tokens", 10),
		),
	)
	if err := p.IngestLogs(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if len(w.turns) != 1 || !w.turns[0].Unpriced || w.turns[0].CostEstimated {
		t.Errorf("turn = %+v, want unpriced without a table", w.turns[0])
	}
}
