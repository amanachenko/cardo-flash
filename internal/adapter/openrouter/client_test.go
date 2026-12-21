package openrouter

// The catalog parser against the real response shape: prices arrive as STRINGS and are PER TOKEN
// ("0.00000008" is 0.08 per million), and cache rates come and go per model.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// catalog is the observed shape of GET https://openrouter.ai/api/v1/models (2026-11-07): string
// prices per token, optional input_cache_read / input_cache_write.
const catalog = `{"data":[
  {"id":"anthropic/claude-sonnet-4.5","pricing":{"prompt":"0.000003","completion":"0.000015","input_cache_read":"0.0000003","input_cache_write":"0.00000375"}},
  {"id":"liquid/lfm-3-1.7b","pricing":{"prompt":"0.00000008","completion":"0.0000002","input_cache_read":"0.00000002"}},
  {"id":"free/model","pricing":{"prompt":"0","completion":"0"}},
  {"id":"broken/model","pricing":{"prompt":"not-a-number","completion":"0.1"}},
  {"id":"no/pricing"}
]}`

func TestPriceListParsesStringsPerToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(catalog))
	}))
	defer srv.Close()

	prices, err := New(srv.URL, srv.Client()).PriceList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]struct {
		prompt, completion, cacheRead, cacheWrite float64
	}{}
	for _, p := range prices {
		if p.Source != "openrouter" {
			t.Errorf("%s: source = %q", p.ModelID, p.Source)
		}
		byID[p.ModelID] = struct {
			prompt, completion, cacheRead, cacheWrite float64
		}{p.Prompt, p.Completion, p.CacheRead, p.CacheWrite}
	}

	sonnet, ok := byID["anthropic/claude-sonnet-4.5"]
	if !ok {
		t.Fatalf("sonnet row missing: %v", prices)
	}
	// The strings are PER TOKEN: 0.000003, not 3.0 — a per-million reading is a 1e6x bug.
	if sonnet.prompt != 0.000003 || sonnet.completion != 0.000015 {
		t.Errorf("sonnet = %v/%v, want 0.000003/0.000015 per token", sonnet.prompt, sonnet.completion)
	}
	if sonnet.cacheRead != 0.0000003 || sonnet.cacheWrite != 0.00000375 {
		t.Errorf("sonnet cache = %v/%v, want the present cache rates", sonnet.cacheRead, sonnet.cacheWrite)
	}

	liquid, ok := byID["liquid/lfm-3-1.7b"]
	if !ok {
		t.Fatal("liquid row missing")
	}
	if liquid.cacheRead != 0.00000002 || liquid.cacheWrite != 0 {
		t.Errorf("liquid cache = %v/%v: cache read kept when present, cache write 0 when absent",
			liquid.cacheRead, liquid.cacheWrite)
	}

	if _, ok := byID["broken/model"]; ok {
		t.Error("a row with an unparsable price must be skipped, not guessed")
	}
	if _, ok := byID["no/pricing"]; ok {
		t.Error("a row without pricing must be skipped")
	}
}

func TestPriceListReportsStatusWithoutBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"internal secret detail"}`, http.StatusInternalServerError)
	}))
	defer srv.Close()

	_, err := New(srv.URL, srv.Client()).PriceList(context.Background())
	if err == nil {
		t.Fatal("a failed fetch must fail the sync")
	}
	if !strings.Contains(err.Error(), "status 500") {
		t.Errorf("error = %q, want the status named", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %q: a response body never enters the error", err)
	}
}

func TestDefaultURLIsThePublicCatalog(t *testing.T) {
	if DefaultURL != "https://openrouter.ai/api/v1/models" {
		t.Errorf("DefaultURL = %q", DefaultURL)
	}
	c := New("", nil)
	if c.url != DefaultURL {
		t.Errorf("empty url must default to the public catalog, got %q", c.url)
	}
}
