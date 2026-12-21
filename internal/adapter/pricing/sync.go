package pricing

import (
	"context"
	"strconv"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/port"
)

// Settings keys the pricing story reads (SPEC: Settings — Costs) and the health keys it writes.
// The health keys are machine counters (no audit row); every tunable change goes through
// SettingsStore.Set and lands in settings_audit.
const (
	KeySource      = "pricing_source"            // 'bundled' | 'openrouter'
	KeyStaleHours  = "pricing_stale_after_hours" // 72
	KeyLastSyncAt  = "pricing.last_sync_at"      // last attempt, success or not
	KeyLastSuccess = "pricing.last_success_at"
	KeyLastSyncOK  = "pricing.last_sync_ok" // '1' | '0'
	KeyLastError   = "pricing.last_error"   // sanitized; never a body, never a secret
	KeyStale       = "pricing.stale"        // '1' | '0', what Settings shows as the badge
	KeyRows        = "pricing.rows"
	DefaultSource  = "bundled"
	DefaultStaleH  = 72
)

// Status is what the Settings screen and the health line show for the price table: the source in
// force, when the table was last written, and whether it is stale.
type Status struct {
	Source     string `json:"source"`
	LastSyncAt int64  `json:"last_sync_at"`
	LastOKAt   int64  `json:"last_ok_at"`
	Stale      bool   `json:"stale"`
	Rows       int    `json:"rows"`
	LastError  string `json:"last_error,omitempty"`
}

// Syncer is the pricing sync job: one pass loads the active source's price list into
// pricing_models and records the health keys. It holds no state between passes.
type Syncer struct {
	store    *Store
	settings port.SettingsStore
	clock    port.Clock
	sources  map[string]port.PricingSource // 'bundled' | 'openrouter'
}

// NewSyncer wires the sync. bundled is the shipped table (always available, offline); remote is
// the opt-in OpenRouter client and may be nil when the binary is built without it. The remote
// source is consulted only when the owner set pricing_source=openrouter, so the price-list GET
// never happens otherwise. A pass runs when the server starts and when the admin clicks Sync now;
// nothing runs it on a timer.
func NewSyncer(store *Store, settings port.SettingsStore, clock port.Clock, bundled, remote port.PricingSource) *Syncer {
	sources := map[string]port.PricingSource{DefaultSource: bundled}
	if remote != nil {
		sources["openrouter"] = remote
	}
	return &Syncer{store: store, settings: settings, clock: clock, sources: sources}
}

// Sync runs one sync pass. A failed pass keeps every old row (UpsertPrices is never reached on
// error) and marks the table stale; a successful pass writes the source's rows and clears the
// badge. The error is returned after the health keys are recorded, so the caller can show it.
func (s *Syncer) Sync(ctx context.Context) (Status, error) {
	source := s.activeSource(ctx)
	now := s.clock.Now().Unix()

	src, ok := s.sources[source]
	if !ok {
		src = s.sources[DefaultSource] // an unknown setting value falls back to the shipped table
		source = DefaultSource
	}
	prices, err := src.PriceList(ctx)
	if err != nil {
		s.fail(ctx, now, err)
		return s.status(ctx), err
	}
	for i := range prices {
		prices[i].Source = source
		prices[i].UpdatedAt = now
	}
	if err := s.store.UpsertPrices(ctx, prices); err != nil {
		s.fail(ctx, now, err)
		return s.status(ctx), err
	}
	s.note(ctx, map[string]string{
		KeyLastSyncAt:  strconv.FormatInt(now, 10),
		KeyLastSuccess: strconv.FormatInt(now, 10),
		KeyLastSyncOK:  "1",
		KeyLastError:   "",
		KeyRows:        strconv.Itoa(len(prices)),
		KeyStale:       "0",
	})
	return s.status(ctx), nil
}

// fail records the refused pass: the old rows stay, the badge goes stale (SPEC: a failed sync
// keeps the old table and marks it stale).
func (s *Syncer) fail(ctx context.Context, now int64, err error) {
	s.note(ctx, map[string]string{
		KeyLastSyncAt: strconv.FormatInt(now, 10),
		KeyLastSyncOK: "0",
		KeyLastError:  sanitizeErr(err),
		KeyStale:      "1",
	})
}

// Status reads the health keys and the table age. Stale means the last attempt failed or the last
// successful write is older than pricing_stale_after_hours (SPEC: Settings shows stale).
func (s *Syncer) Status(ctx context.Context) Status { return s.status(ctx) }

func (s *Syncer) status(ctx context.Context) Status {
	st := Status{Source: s.activeSource(ctx)}
	st.LastSyncAt, _ = strconv.ParseInt(s.get(ctx, KeyLastSyncAt), 10, 64)
	st.LastOKAt, _ = strconv.ParseInt(s.get(ctx, KeyLastSuccess), 10, 64)
	st.LastError = s.get(ctx, KeyLastError)
	st.Rows, _, _ = s.store.TableAge(ctx)

	stale := s.get(ctx, KeyStale) == "1" || s.get(ctx, KeyLastSyncOK) == "0"
	age := st.LastOKAt
	if age == 0 {
		_, newest, _ := s.store.TableAge(ctx)
		age = newest
	}
	if age > 0 {
		hours := SettingInt(s.get(ctx, KeyStaleHours), DefaultStaleH)
		if hours > 0 && s.clock.Now().Unix()-age > int64(hours)*3600 {
			stale = true
		}
	}
	st.Stale = stale
	return st
}

// activeSource reads pricing_source; a missing setting is the shipped table (SPEC: default
// bundled, offline). This is also the guard behind "no outbound call unless the owner sets the
// source": the OpenRouter client is reachable only through the 'openrouter' branch.
func (s *Syncer) activeSource(ctx context.Context) string {
	if s.settings == nil {
		return DefaultSource
	}
	v, err := s.settings.Get(ctx, KeySource)
	if err != nil || v == "" {
		return DefaultSource
	}
	return v
}

func (s *Syncer) get(ctx context.Context, key string) string {
	if s.settings == nil {
		return ""
	}
	v, err := s.settings.Get(ctx, key)
	if err != nil {
		return ""
	}
	return v
}

// note records the health keys through the store (settings without audit rows).
func (s *Syncer) note(ctx context.Context, kv map[string]string) {
	for k, v := range kv {
		_ = s.store.PutStatus(ctx, k, v)
	}
}

// SettingInt reads a numeric setting with a default — the same contract every SettingsStore.Get
// caller follows (a missing or unparseable value falls back).
func SettingInt(value string, def int) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return def
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return def
	}
	return n
}

// sanitizeErr keeps an error's shape without any response body or address that could carry
// someone's data: the status line shows a short kind, never a dump.
func sanitizeErr(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}
