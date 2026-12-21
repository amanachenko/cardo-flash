// Package pricing is the price table: the bundled list shipped in the binary (the default), the
// estimator that turns a turn's tokens into money when Claude Code did not count the cost, and the
// sync that keeps pricing_models fresh from the opt-in outbound source (OpenRouter). USD per
// token everywhere — a price is never per million here, and a model absent from the table is
// unpriced, never free.
//
// The bundled prices were taken from Anthropic's published pricing page on 2026-10-25
// (platform.claude.com/docs/en/about-claude/pricing), ported from Cardo's internal/pricing
// unchanged except for the two adaptations SPEC.md asks for: the table resolves OpenRouter-style
// ids too (vendor prefix, dots) and rows carry an estimated/unpriced story instead of a
// contract-priced one.
package pricing

import (
	"strings"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Price is one model's per-token price, USD. The four rates map onto domain.ModelPrice one to one.
type Price struct {
	Prompt     float64
	Completion float64
	CacheRead  float64
	CacheWrite float64
}

// Cost bills tokens: prompt, completion, cache reads and cache writes.
func (p Price) Cost(in, out, cacheRead, cacheWrite int64) float64 {
	return float64(in)*p.Prompt + float64(out)*p.Completion +
		float64(cacheRead)*p.CacheRead + float64(cacheWrite)*p.CacheWrite
}

// Table resolves model names against the rows in pricing_models. Rows from both sources may be
// present at once (the table accumulates; a failed sync keeps the old rows), so resolution prefers
// the active source's row and refuses to guess when several different models match.
type Table struct {
	preferred string
	rows      map[string][]domain.ModelPrice // normalized key -> rows (one per source at most)
}

// NewTable indexes rows for resolution. preferred is the active pricing_source ("bundled" or
// "openrouter"): its row wins when two sources price the same model.
func NewTable(rows []domain.ModelPrice, preferred string) *Table {
	t := &Table{preferred: preferred, rows: map[string][]domain.ModelPrice{}}
	for _, r := range rows {
		if key := normalize(r.ModelID); key != "" {
			t.rows[key] = append(t.rows[key], r)
		}
	}
	return t
}

// Resolve finds a price for a model name as Claude Code reports it ("claude-haiku-4-5-20251001")
// or as OpenRouter reports it ("anthropic/claude-haiku-4.5"): the normalized key first, then one
// unambiguous vendor-suffixed id. It refuses to guess when several different models match.
func (t *Table) Resolve(model string) (Price, bool) {
	key := normalize(model)
	if key == "" {
		return Price{}, false
	}
	if rows, ok := t.rows[key]; ok {
		return pick(rows, t.preferred)
	}
	// One vendor-prefixed id ending in -<key> ("openrouter/anthropic-claude-x" style catalogs).
	var matches [][]domain.ModelPrice
	for k, rows := range t.rows {
		if strings.HasSuffix(k, "-"+key) {
			matches = append(matches, rows)
		}
	}
	if len(matches) == 1 {
		return pick(matches[0], t.preferred)
	}
	return Price{}, false
}

// pick chooses the row for one normalized key. The preferred source decides when exactly one of
// its rows is there; two rows of one source that collide on the key are two different models and
// an ambiguity (unpriced), and non-preferred rows only resolve when they are alone or agree.
func pick(rows []domain.ModelPrice, preferred string) (Price, bool) {
	var preferredRows []domain.ModelPrice
	for _, r := range rows {
		if r.Source == preferred {
			preferredRows = append(preferredRows, r)
		}
	}
	switch {
	case len(preferredRows) == 1:
		return priceOf(&preferredRows[0]), true
	case len(preferredRows) > 1:
		return Price{}, false // one source, one key, two models: refuse to guess
	case len(rows) == 1:
		return priceOf(&rows[0]), true
	}
	for i := 1; i < len(rows); i++ {
		if rows[i].Prompt != rows[0].Prompt || rows[i].Completion != rows[0].Completion {
			return Price{}, false
		}
	}
	return priceOf(&rows[0]), true
}

func priceOf(r *domain.ModelPrice) Price {
	return Price{
		Prompt:     r.Prompt,
		Completion: r.Completion,
		CacheRead:  r.CacheRead,
		CacheWrite: r.CacheWrite,
	}
}

// normalize turns a model name into a key: lower case, without a vendor prefix ("anthropic/..."),
// without a release suffix (":beta"), without the eight-digit date suffix Anthropic puts on a
// released model ("claude-haiku-4-5-20251001"), and with dots folded to dashes so OpenRouter's
// "claude-haiku-4.5" and Claude Code's "claude-haiku-4-5" are one key.
func normalize(model string) string {
	key := strings.ToLower(strings.TrimSpace(model))
	if key == "" || strings.HasPrefix(key, "<") {
		return ""
	}
	if i := strings.LastIndex(key, "/"); i >= 0 {
		key = key[i+1:]
	}
	if i := strings.LastIndex(key, ":"); i > 0 {
		key = key[:i]
	}
	// A date suffix is eight digits after the last dash: 20251001.
	if i := strings.LastIndex(key, "-"); i > 0 {
		if tail := key[i+1:]; len(tail) == 8 && isDigits(tail) {
			key = key[:i]
		}
	}
	return strings.ReplaceAll(key, ".", "-")
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}
