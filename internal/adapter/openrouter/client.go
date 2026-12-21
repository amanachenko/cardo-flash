// Package openrouter is the opt-in price-list GET to OpenRouter (SPEC: Costs); the GitHub sync
// is the server's only other outbound call. It carries no organization data and no key — the request is a plain
// anonymous GET — and it runs only when the owner set pricing_source=openrouter. The response is
// parsed into per-token USD rows; OpenRouter states its prices PER TOKEN as STRINGS ("3e-06"),
// which is not per million and not a JSON number.
package openrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// DefaultURL is the public model catalog with prices: the price-list GET, opt-in and carrying
// no organization data (SPEC: outbound calls).
const DefaultURL = "https://openrouter.ai/api/v1/models"

// Client is a port.PricingSource over the OpenRouter catalog.
type Client struct {
	url string
	hc  *http.Client
}

// New wires the OpenRouter client. url may be empty (DefaultURL); the server always passes empty,
// and tests pass a local server. The http client may be nil (an HTTP client with a 30 s timeout
// is built). Nothing here ever sends a token.
func New(url string, hc *http.Client) *Client {
	if url == "" {
		url = DefaultURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{url: url, hc: hc}
}

// modelRow is the part of one catalog entry cardo-flash keeps. Every pricing value arrives as a
// JSON string holding a per-token USD figure; cache rates are present only on some models.
type modelRow struct {
	ID      string          `json:"id"`
	Pricing json.RawMessage `json:"pricing"`
}

type pricingRow struct {
	Prompt     *flexNumber `json:"prompt"`
	Completion *flexNumber `json:"completion"`
	CacheRead  *flexNumber `json:"input_cache_read"`
	CacheWrite *flexNumber `json:"input_cache_write"`
}

// flexNumber accepts the catalog's string-encoded numbers ("0.000003") and plain JSON numbers,
// so a schema drift degrades to parsing, never to a wrong price.
type flexNumber float64

func (f *flexNumber) UnmarshalJSON(b []byte) error {
	s := string(b)
	if len(s) > 0 && s[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		s = str
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("price %q: %w", s, err)
	}
	*f = flexNumber(v)
	return nil
}

// PriceList fetches the catalog and returns per-token rows (source 'openrouter'). A row without a
// usable prompt or completion price is skipped rather than guessed; cache read/write prices are
// kept when present and 0 when not (ENTITIES: nullable cache rates).
func (c *Client) PriceList(ctx context.Context) ([]domain.ModelPrice, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil, fmt.Errorf("openrouter price list: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("openrouter price list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// The body is not read into the error: a status and the endpoint are all the operator
		// needs, and no response text is ever stored or logged.
		return nil, fmt.Errorf("openrouter price list: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("openrouter price list: %w", err)
	}
	var catalog struct {
		Data []modelRow `json:"data"`
	}
	if err := json.Unmarshal(body, &catalog); err != nil {
		return nil, fmt.Errorf("openrouter price list: parse: %w", err)
	}

	prices := make([]domain.ModelPrice, 0, len(catalog.Data))
	for _, m := range catalog.Data {
		if m.ID == "" || len(m.Pricing) == 0 {
			continue
		}
		var p pricingRow
		if err := json.Unmarshal(m.Pricing, &p); err != nil || p.Prompt == nil || p.Completion == nil {
			continue // a model without both rates is not a price we can stand behind
		}
		prices = append(prices, domain.ModelPrice{
			ModelID:    m.ID,
			Prompt:     float64(*p.Prompt),
			Completion: float64(*p.Completion),
			CacheRead:  numOrZero(p.CacheRead),
			CacheWrite: numOrZero(p.CacheWrite),
			Source:     "openrouter",
		})
	}
	if len(prices) == 0 && len(catalog.Data) > 0 {
		return nil, fmt.Errorf("openrouter price list: no parseable prices in %d entries", len(catalog.Data))
	}
	return prices, nil
}

func numOrZero(f *flexNumber) float64 {
	if f == nil {
		return 0
	}
	return float64(*f)
}
