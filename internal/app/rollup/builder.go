package rollup

import (
	"context"
	"sync"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// Store is the storage side the builder drives: rebuilding the weekly rollups from raw and
// trimming raw past retention. It is declared by its one consumer here (ARCH.md: ports are small
// and declared by the consumer); the SQLite adapter implements it and cmd wires it.
type Store interface {
	// RebuildWeeks rebuilds the core rollups for the given weeks: delete + insert one week at a
	// time, one transaction per pass. Idempotent — running it twice over the same raw rows
	// leaves the same rollups.
	RebuildWeeks(ctx context.Context, weeks []domain.Week) error
	// TrimRaw deletes raw rows older than before (unix seconds) and reports per table. before=0
	// keeps everything and says so. Rollups are never trimmed.
	TrimRaw(ctx context.Context, before int64) (TrimReport, error)
	// RawSpan reports the earliest and latest raw event times, 0/0 on empty storage. The
	// rebuild pass covers the weeks between them; it reads the span through an index, never a
	// full scan.
	RawSpan(ctx context.Context) (first, last int64, err error)
	// LastVacuum returns the unix seconds of the last VACUUM, 0 when never.
	LastVacuum(ctx context.Context) (int64, error)
	// NoteVacuum records a VACUUM run as a machine counter (settings, no audit row — it is not
	// a tunable).
	NoteVacuum(ctx context.Context, at int64) error
	// Vacuum reclaims the pages the trim freed. Optional and slow; the builder runs it weekly.
	Vacuum(ctx context.Context) error
}

// WeekRebuilder rebuilds one extra rollup table for one week. It is the seam the delivery rollup
// (delivery_week) plugs into: the core rebuild owns its five tables, a delivery rebuild
// registers here and runs beside them per week, without either side editing the other's code.
type WeekRebuilder interface {
	RebuildWeek(ctx context.Context, week domain.Week) error
}

// TrimReport is what one retention pass removed. Rows is per raw table; Days is the retention in
// force (0 = keep everything). The rollups are untouched by construction and are not reported.
type TrimReport struct {
	Days int
	Rows map[string]int64
}

// Builder is the weekly-rollup use case: rebuild on ingest, rebuild every 10 minutes, trim raw
// past retention, VACUUM weekly. It holds no state that outlives a call except the collaborators;
// every pass is idempotent, so a missed or repeated pass changes nothing.
type Builder struct {
	store    Store
	clock    port.Clock
	settings port.SettingsStore
	extra    []WeekRebuilder
	mu       sync.Mutex
}

// NewBuilder wires the builder. extra is the delivery-rebuild seam (see WeekRebuilder); pass nil
// when there is none.
func NewBuilder(store Store, clock port.Clock, settings port.SettingsStore, extra ...WeekRebuilder) *Builder {
	return &Builder{store: store, clock: clock, settings: settings, extra: extra}
}

// DefaultRetentionDays is the retention the settings fall back to (SPEC: Settings,
// retention_days).
const DefaultRetentionDays = 90

// RebuildTouched is the ingest trigger: the weeks a batch's sessions started in are rebuilt at
// once, so a session is on the page within seconds of arriving. The 10-minute tick is the
// backstop for anything the trigger misses.
func (b *Builder) RebuildTouched(ctx context.Context, unixTimes ...int64) error {
	weeks := WeeksOf(unixTimes...)
	if len(weeks) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rebuild(ctx, weeks)
}

// RebuildAll rebuilds every open week: the weeks between the first and last raw event that the
// retention cut-off has not crossed. A week the cut-off crossed is frozen — its raw rows are
// being trimmed and its rollups are the last complete answer (retention removes raw rows only).
func (b *Builder) RebuildAll(ctx context.Context) (int, error) {
	days, err := b.retentionDays(ctx)
	if err != nil {
		return 0, err
	}
	first, last, err := b.store.RawSpan(ctx)
	if err != nil {
		return 0, err
	}
	weeks := OpenWeeks(b.clock.Now(), days, first, last)
	if len(weeks) == 0 {
		return 0, nil
	}
	return len(weeks), b.rebuild(ctx, weeks)
}

func (b *Builder) rebuild(ctx context.Context, weeks []domain.Week) error {
	if err := b.store.RebuildWeeks(ctx, weeks); err != nil {
		return err
	}
	for _, r := range b.extra {
		for _, w := range weeks {
			if err := r.RebuildWeek(ctx, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// TickReport is one periodic pass: what was rebuilt, trimmed and vacuumed.
type TickReport struct {
	Weeks    int
	Trimmed  TrimReport
	Vacuumed bool
}

// VacuumInterval is how often the optional VACUUM runs (SPEC: weekly).
const VacuumInterval = 7 * 24 * time.Hour

// Tick is one periodic pass: rebuild every open week, trim raw past retention, VACUUM when the
// last one is older than a week.
func (b *Builder) Tick(ctx context.Context) (TickReport, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var report TickReport
	weeks, err := b.RebuildAll(ctx)
	report.Weeks = weeks
	if err != nil {
		return report, err
	}

	days, err := b.retentionDays(ctx)
	if err != nil {
		return report, err
	}
	var before int64
	if days > 0 {
		before = b.clock.Now().AddDate(0, 0, -days).Unix()
	}
	trimmed, err := b.store.TrimRaw(ctx, before)
	trimmed.Days = days // the retention in force; the store sees only the cut-off
	report.Trimmed = trimmed
	if err != nil {
		return report, err
	}

	now := b.clock.Now().Unix()
	last, err := b.store.LastVacuum(ctx)
	if err != nil {
		return report, err
	}
	if last == 0 || time.Duration(now-last)*time.Second >= VacuumInterval {
		if err := b.store.Vacuum(ctx); err != nil {
			return report, err
		}
		if err := b.store.NoteVacuum(ctx, now); err != nil {
			return report, err
		}
		report.Vacuumed = true
	}
	return report, nil
}

// Run drives the periodic pass: one tick now, then one every `every` until ctx is done. A failed
// tick is reported to onError and retried on the next one — the pass is idempotent, so a missed
// tick loses nothing.
func (b *Builder) Run(ctx context.Context, every time.Duration, onError func(error)) {
	tick := func() {
		if _, err := b.Tick(ctx); err != nil && onError != nil {
			onError(err)
		}
	}
	tick()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick()
		}
	}
}

// retentionDays reads settings.retention_days (default 90; 0 keeps everything and says so).
func (b *Builder) retentionDays(ctx context.Context) (int, error) {
	value, err := b.settings.Get(ctx, "retention_days")
	if err != nil {
		return 0, err
	}
	return SettingInt(value, DefaultRetentionDays), nil
}
