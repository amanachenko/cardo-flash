package pricing

import (
	"math"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestResolveNormalizesBothSources(t *testing.T) {
	rows := []domain.ModelPrice{
		{ModelID: "claude-sonnet-4-5", Prompt: 0.000003, Completion: 0.000015, Source: "bundled"},
		{ModelID: "anthropic/claude-sonnet-4.5", Prompt: 0.000004, Completion: 0.000020, Source: "openrouter"},
	}
	for _, tc := range []struct {
		name      string
		preferred string
		model     string
		want      float64
	}{
		{"bundled row wins for the bundled source", "bundled", "claude-sonnet-4-5", 0.000003},
		{"openrouter row wins for the openrouter source", "openrouter", "claude-sonnet-4-5", 0.000004},
		{"date suffix resolves", "bundled", "claude-sonnet-4-5-20250929", 0.000003},
		{"vendor prefix resolves", "bundled", "anthropic/claude-sonnet-4.5", 0.000003},
		{"dots and dashes are one key", "bundled", "claude-sonnet-4.5", 0.000003},
		{"release suffix resolves", "bundled", "claude-sonnet-4-5:beta", 0.000003},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := NewTable(rows, tc.preferred).Resolve(tc.model)
			if !ok {
				t.Fatalf("Resolve(%q) refused", tc.model)
			}
			if math.Abs(p.Prompt-tc.want) > 1e-15 {
				t.Errorf("prompt = %v, want %v", p.Prompt, tc.want)
			}
		})
	}
}

func TestResolveRefusesToGuess(t *testing.T) {
	rows := []domain.ModelPrice{
		{ModelID: "vendor/claude-x-1", Prompt: 1, Source: "bundled"},
		{ModelID: "other/claude-x-1", Prompt: 2, Source: "bundled"},
	}
	if _, ok := NewTable(rows, "bundled").Resolve("claude-x-1"); ok {
		t.Error("two vendor ids match the bare key: resolution must refuse")
	}
	if _, ok := NewTable(rows, "bundled").Resolve("no-such-model"); ok {
		t.Error("an unknown model must not resolve")
	}
	if _, ok := NewTable(rows, "bundled").Resolve(""); ok {
		t.Error("an empty model must not resolve")
	}
	if _, ok := NewTable(rows, "bundled").Resolve("<synthetic>"); ok {
		t.Error("a synthetic placeholder must not resolve")
	}
}

func TestCostIsPerToken(t *testing.T) {
	p := Price{Prompt: 0.000003, Completion: 0.000015, CacheRead: 0.0000003, CacheWrite: 0.00000375}
	// 1000 in, 200 out, 500 cache read, 50 cache write.
	got := p.Cost(1000, 200, 500, 50)
	want := 0.000003*1000 + 0.000015*200 + 0.0000003*500 + 0.00000375*50
	if math.Abs(got-want) > 1e-12 {
		t.Errorf("Cost = %v, want %v (per-token rates, not per million)", got, want)
	}
	if got > 0.01 {
		t.Errorf("Cost = %v: a per-million reading would inflate this 1e6 times", got)
	}
}

func TestBundledTablePricesClaudeCodeModels(t *testing.T) {
	prices, err := Bundled()
	if err != nil {
		t.Fatal(err)
	}
	if len(prices) < 10 {
		t.Fatalf("bundled table has %d models, want the shipped list", len(prices))
	}
	if asOf := BundledAsOf(); asOf == "" {
		t.Error("pricing.json must carry its provenance date")
	}
	byID := map[string]domain.ModelPrice{}
	for _, p := range prices {
		if p.Source != "bundled" {
			t.Errorf("model %s: source = %q, want bundled", p.ModelID, p.Source)
		}
		if p.Prompt <= 0 || p.Completion <= 0 {
			t.Errorf("model %s: non-positive rate %v/%v", p.ModelID, p.Prompt, p.Completion)
		}
		if p.Prompt > 0.001 {
			t.Errorf("model %s: prompt %v reads per million, not per token", p.ModelID, p.Prompt)
		}
		byID[p.ModelID] = p
	}
	sonnet, ok := byID["claude-sonnet-4-5"]
	if !ok {
		t.Fatal("claude-sonnet-4-5 missing from the bundled table")
	}
	if math.Abs(sonnet.Prompt-0.000003) > 1e-15 || math.Abs(sonnet.Completion-0.000015) > 1e-15 {
		t.Errorf("claude-sonnet-4-5 = %v/%v, want 3/15 per million = 0.000003/0.000015 per token",
			sonnet.Prompt, sonnet.Completion)
	}
}
