package rollup

import (
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

func TestWeekOfIsISOLabel(t *testing.T) {
	cases := []struct {
		moment time.Time
		week   domain.Week
	}{
		{time.Date(2026, 11, 7, 13, 45, 0, 0, time.UTC), "2026-W45"},                      // Saturday
		{time.Date(2026, 11, 9, 0, 0, 1, 0, time.UTC), "2026-W46"},                        // Monday 00:00:01
		{time.Date(2026, 11, 8, 23, 59, 59, 0, time.UTC), "2026-W45"},                     // Sunday end
		{time.Date(2020, 12, 28, 12, 0, 0, 0, time.UTC), "2020-W53"},                      // long year
		{time.Date(2021, 1, 4, 12, 0, 0, 0, time.UTC), "2021-W01"},                        // Jan 4 anchors W01
		{time.Date(2026, 11, 7, 13, 45, 0, 0, time.FixedZone("EET", 3*3600)), "2026-W45"}, // zones do not move the week
	}
	for _, c := range cases {
		if got := WeekOf(c.moment); got != c.week {
			t.Errorf("WeekOf(%v) = %s, want %s", c.moment, got, c.week)
		}
	}
}

func TestMondayRoundTripsEveryLabel(t *testing.T) {
	for _, w := range []domain.Week{"2020-W53", "2021-W01", "2026-W45", "2026-W52"} {
		monday, err := Monday(w)
		if err != nil {
			t.Fatalf("Monday(%s): %v", w, err)
		}
		if got := WeekOf(monday); got != w {
			t.Errorf("WeekOf(Monday(%s)) = %s", w, got)
		}
		if monday.Weekday() != time.Monday {
			t.Errorf("Monday(%s) is a %s", w, monday.Weekday())
		}
	}
}

func TestMondayRejectsNonWeeks(t *testing.T) {
	for _, bad := range []domain.Week{"", "2026-45", "2026-W00", "2026-W54", "0000-W01", "2021-W53"} {
		if _, err := Monday(bad); err == nil {
			t.Errorf("Monday(%q) accepted, want error", bad)
		}
	}
}

func TestAddWeeksCrossesYearBoundary(t *testing.T) {
	// The YYYYWW shortcut slips a week here; the Monday axis must not.
	got, err := AddWeeks("2020-W53", 1)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2021-W01" {
		t.Errorf("AddWeeks(2020-W53, 1) = %s, want 2021-W01", got)
	}
	got, err = AddWeeks("2021-W01", -1)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2020-W53" {
		t.Errorf("AddWeeks(2021-W01, -1) = %s, want 2020-W53", got)
	}
	got, err = AddWeeks("2026-W45", -4)
	if err != nil {
		t.Fatal(err)
	}
	if got != "2026-W41" {
		t.Errorf("AddWeeks(2026-W45, -4) = %s, want 2026-W41", got)
	}
}

func TestWeekRangeIsHalfOpenOnMonday(t *testing.T) {
	start, end, err := WeekRange("2026-W45")
	if err != nil {
		t.Fatal(err)
	}
	if got := WeekOf(time.Unix(start, 0).UTC()); got != "2026-W45" {
		t.Errorf("range start lands in %s", got)
	}
	if got := WeekOf(time.Unix(end-1, 0).UTC()); got != "2026-W45" {
		t.Errorf("range end-1 lands in %s", got)
	}
	if got := WeekOf(time.Unix(end, 0).UTC()); got != "2026-W46" {
		t.Errorf("range end lands in %s, want the next week", got)
	}
	if end-start != 7*24*3600 {
		t.Errorf("range length = %d, want 7 days", end-start)
	}
}

func TestWeeksOfDeduplicatesAndSorts(t *testing.T) {
	w45, _, _ := WeekRange("2026-W45")
	w46, _, _ := WeekRange("2026-W46")
	got := WeeksOf(w46+3600, w45+3600, w45+7200)
	want := []domain.Week{"2026-W45", "2026-W46"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("WeeksOf = %v, want %v", got, want)
	}
	if got := WeeksOf(); len(got) != 0 {
		t.Errorf("WeeksOf() = %v, want empty", got)
	}
}

func TestOpenWeeksSkipsFrozenWeeks(t *testing.T) {
	now := time.Date(2026, 11, 7, 15, 0, 0, 0, time.UTC) // Saturday, 2026-W45
	first := now.AddDate(0, 0, -70).Unix()               // ten weeks back
	last := now.Unix()

	weeks := OpenWeeks(now, 90, first, last)
	if len(weeks) != 11 { // W36..W45 is ten back plus the current week... ten back = W35
		t.Fatalf("OpenWeeks(90d) = %d weeks %v, want all 11", len(weeks), weeks)
	}
	if weeks[0] != "2026-W35" || weeks[len(weeks)-1] != "2026-W45" {
		t.Errorf("OpenWeeks span = %s..%s", weeks[0], weeks[len(weeks)-1])
	}

	// A retention of 28 days freezes the weeks older than the cut-off.
	weeks = OpenWeeks(now, 28, first, last)
	for _, w := range weeks {
		monday, _ := Monday(w)
		if monday.Before(now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -28)) {
			t.Errorf("OpenWeeks kept frozen week %s", w)
		}
	}
	if len(weeks) == 0 || weeks[len(weeks)-1] != "2026-W45" {
		t.Errorf("OpenWeeks(28d) = %v, want the current week included", weeks)
	}

	// retentionDays 0 = nothing frozen.
	weeks = OpenWeeks(now, 0, first, last)
	if len(weeks) != 11 {
		t.Errorf("OpenWeeks(0d) = %d weeks, want all 11", len(weeks))
	}
}

func TestOpenWeeksEmptyStorage(t *testing.T) {
	now := time.Date(2026, 11, 7, 15, 0, 0, 0, time.UTC)
	weeks := OpenWeeks(now, 90, 0, 0)
	if len(weeks) != 1 {
		t.Errorf("OpenWeeks(0,0) = %v, want just the current week", weeks)
	}
}

func TestSettingIntFallsBack(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"", 5}, {"90", 90}, {" 12 ", 12}, {"-1", 5}, {"abc", 5}, {"3.5", 5},
	}
	for _, c := range cases {
		if got := SettingInt(c.in, 5); got != c.want {
			t.Errorf("SettingInt(%q, 5) = %d, want %d", c.in, got, c.want)
		}
	}
}
