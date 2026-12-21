// Package rollup is the weekly-rollup use cases: rebuilding the rollups from raw, the floor the
// screens apply on top of them, and the before/after comparison. It is the layer between the
// screens and the storage side — it assembles domain read models from rollup rows and owns the
// semantics (week arithmetic, floor, windows), while SQL stays in the adapter.
//
// Two interfaces below are declared by their consumer, this package (ARCH.md: ports are small and
// declared by the consumer): Store is the rebuild side and Fetcher is the read side. The SQLite
// adapter implements both; cmd wires them.
package rollup

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// weekLabelFormat is the ISO label every rollup week carries: "2026-W45". Labels are zero padded
// so plain string comparison is chronological comparison.
const weekLabelFormat = "%04d-W%02d"

// WeekOf returns the ISO week label a moment belongs to. Week boundaries are Monday 00:00 UTC —
// one deterministic boundary for every rebuild and every screen, independent of the host's zone.
func WeekOf(t time.Time) domain.Week {
	year, week := t.UTC().ISOWeek()
	return domain.Week(fmt.Sprintf(weekLabelFormat, year, week))
}

// Monday returns the Monday 00:00 UTC that starts the week. Week arithmetic is done on Mondays,
// never on the label's digits (the YYYYWW shortcut slips a week at New Year).
func Monday(w domain.Week) (time.Time, error) {
	var year, week int
	if _, err := fmt.Sscanf(string(w), "%d-W%d", &year, &week); err != nil {
		return time.Time{}, fmt.Errorf("week label %q: %w", w, err)
	}
	if year < 1 || week < 1 || week > 53 {
		return time.Time{}, fmt.Errorf("week label %q: out of range", w)
	}
	// Jan 4 is always in ISO week 1; the Monday on or before it anchors the arithmetic.
	jan4 := time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC)
	_, jan4Week := jan4.ISOWeek()
	if jan4Week != 1 {
		return time.Time{}, fmt.Errorf("week label %q: not an ISO week", w)
	}
	week1Monday := jan4.AddDate(0, 0, -int((jan4.Weekday()+6)%7))
	monday := week1Monday.AddDate(0, 0, (week-1)*7)
	if got := WeekOf(monday); got != w {
		return time.Time{}, fmt.Errorf("week label %q: not an ISO week (%s starts it)", w, got)
	}
	return monday, nil
}

// AddWeeks moves a week label by n weeks on the Monday axis.
func AddWeeks(w domain.Week, n int) (domain.Week, error) {
	monday, err := Monday(w)
	if err != nil {
		return "", err
	}
	return WeekOf(monday.AddDate(0, 0, 7*n)), nil
}

// WeekRange returns the week's [start, end) in unix seconds — the range every rebuild statement
// filters raw rows on.
func WeekRange(w domain.Week) (start, end int64, err error) {
	monday, err := Monday(w)
	if err != nil {
		return 0, 0, err
	}
	return monday.Unix(), monday.AddDate(0, 0, 7).Unix(), nil
}

// WeeksOf maps moments onto their deduplicated week labels, sorted. It is the ingest trigger's
// input shape: the weeks a batch touched.
func WeeksOf(unixTimes ...int64) []domain.Week {
	seen := map[domain.Week]bool{}
	out := make([]domain.Week, 0, len(unixTimes))
	for _, ts := range unixTimes {
		w := WeekOf(time.Unix(ts, 0).UTC())
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	sortWeeks(out)
	return out
}

// OpenWeeks returns the weeks a rebuild pass covers: every week from firstRaw to the current week
// that is still open — whose Monday is at or after the retention cut-off. A week the cut-off has
// crossed is frozen: its raw rows are being trimmed and its rollups are the last complete answer
// (retention removes raw rows only; rollups stay).
func OpenWeeks(now time.Time, retentionDays int, firstRaw, lastRaw int64) []domain.Week {
	cutoff := time.Time{} // zero: nothing is frozen
	if retentionDays > 0 {
		cutoff = now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -retentionDays)
	}
	from := time.Unix(firstRaw, 0).UTC()
	if firstRaw == 0 || from.After(now) {
		from = now.UTC()
	}
	to := time.Unix(lastRaw, 0).UTC()
	if lastRaw == 0 || to.Before(from) {
		to = from
	}
	if to.After(now) {
		to = now.UTC()
	}
	weeks := []domain.Week{}
	for t := startOfWeek(from); !t.After(to); t = t.AddDate(0, 0, 7) {
		if t.Before(cutoff) {
			continue
		}
		weeks = append(weeks, WeekOf(t))
	}
	return weeks
}

// startOfWeek is Monday 00:00 UTC of the moment's week.
func startOfWeek(t time.Time) time.Time {
	t = t.UTC()
	days := (int(t.Weekday()) - int(time.Monday) + 7) % 7
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -days)
}

// sortWeeks sorts labels chronologically. Labels are zero padded, so string order is week order.
func sortWeeks(weeks []domain.Week) {
	for i := 1; i < len(weeks); i++ {
		for j := i; j > 0 && weeks[j] < weeks[j-1]; j-- {
			weeks[j], weeks[j-1] = weeks[j-1], weeks[j]
		}
	}
}

// SettingInt reads a numeric setting with a default: a missing or unparseable value falls back,
// which is what every SettingsStore.Get caller is contracted to do.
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
