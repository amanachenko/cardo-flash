package pricing

import (
	"embed"
	"encoding/json"
	"fmt"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

//go:embed pricing.json
var bundledFS embed.FS

// Bundled returns the price list shipped with the binary (SPEC: Costs — default
// pricing_source=bundled, a small pricing.json updated at release). It reads the embedded file
// and touches no network and no disk: `pricing_source=bundled` works offline by construction.
//
// pricing.json carries USD PER TOKEN (never per million) and its as_of date is the provenance of
// the figures — Anthropic's published pricing page on 2026-10-25, ported from Cardo.
func Bundled() ([]domain.ModelPrice, error) {
	raw, err := bundledFS.ReadFile("pricing.json")
	if err != nil {
		return nil, fmt.Errorf("read bundled pricing.json: %w", err)
	}
	var doc struct {
		AsOf   string `json:"as_of"`
		Models []struct {
			ID                 string  `json:"id"`
			PromptPerToken     float64 `json:"prompt_per_token"`
			CompletionPerToken float64 `json:"completion_per_token"`
			CacheReadPerToken  float64 `json:"cache_read_per_token"`
			CacheWritePerToken float64 `json:"cache_write_per_token"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse bundled pricing.json: %w", err)
	}
	if len(doc.Models) == 0 {
		return nil, fmt.Errorf("bundled pricing.json: no models")
	}
	prices := make([]domain.ModelPrice, 0, len(doc.Models))
	for _, m := range doc.Models {
		if m.ID == "" || m.PromptPerToken < 0 || m.CompletionPerToken < 0 {
			return nil, fmt.Errorf("bundled pricing.json: model %q has no id or a negative price", m.ID)
		}
		prices = append(prices, domain.ModelPrice{
			ModelID:    m.ID,
			Prompt:     m.PromptPerToken,
			Completion: m.CompletionPerToken,
			CacheRead:  m.CacheReadPerToken,
			CacheWrite: m.CacheWritePerToken,
			Source:     "bundled",
		})
	}
	return prices, nil
}

// BundledAsOf is the provenance date stamped in pricing.json ("2026-10-25"): the day the bundled
// figures were taken from the published price list. A release that updates the table moves it.
func BundledAsOf() string {
	var doc struct {
		AsOf string `json:"as_of"`
	}
	raw, err := bundledFS.ReadFile("pricing.json")
	if err != nil {
		return ""
	}
	_ = json.Unmarshal(raw, &doc)
	return doc.AsOf
}
