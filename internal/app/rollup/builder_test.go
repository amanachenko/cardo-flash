package rollup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// fakeStore records what the builder drives. Rollup semantics are not under test here — the
// SQLite adapter's own tests cover them against real SQL.
type fakeStore struct {
	rebuilt [][]domain.Week
	trimmed []int64
	vacuums int
	lastVac int64
	span    [2]int64
	err     error
}

func (f *fakeStore) RebuildWeeks(_ context.Context, weeks []domain.Week) error {
	f.rebuilt = append(f.rebuilt, weeks)
	return f.err
}

func (f *fakeStore) TrimRaw(_ context.Context, before int64) (TrimReport, error) {
	f.trimmed = append(f.trimmed, before)
	return TrimReport{Rows: map[string]int64{"turns": 3}}, f.err
}

func (f *fakeStore) RawSpan(context.Context) (int64, int64, error) {
	return f.span[0], f.span[1], f.err
}

func (f *fakeStore) LastVacuum(context.Context) (int64, error) { return f.lastVac, nil }

func (f *fakeStore) NoteVacuum(_ context.Context, at int64) error {
	f.lastVac = at
	return nil
}

func (f *fakeStore) Vacuum(context.Context) error {
	f.vacuums++
	return nil
}

type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

type fakeSettings map[string]string

func (s fakeSettings) Get(_ context.Context, key string) (string, error) { return s[key], nil }
func (s fakeSettings) Set(_ context.Context, key, value, _ string) error {
	s[key] = value
	return nil
}

// a Monday so week arithmetic in the builder is predictable.
var testNow = time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC)

func TestRebuildTouchedRebuildsTheBatchWeeks(t *testing.T) {
	store := &fakeStore{}
	b := NewBuilder(store, fakeClock{testNow}, fakeSettings{})

	w45, _, _ := WeekRange("2026-W45")
	w46, _, _ := WeekRange("2026-W46")
	if err := b.RebuildTouched(context.Background(), w45+10, w46+10, w45+20); err != nil {
		t.Fatal(err)
	}
	if len(store.rebuilt) != 1 {
		t.Fatalf("rebuild passes = %d, want 1", len(store.rebuilt))
	}
	got := store.rebuilt[0]
	if len(got) != 2 || got[0] != "2026-W45" || got[1] != "2026-W46" {
		t.Errorf("weeks = %v, want W45 and W46 (deduplicated, sorted)", got)
	}

	if err := b.RebuildTouched(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.rebuilt) != 1 {
		t.Errorf("no timestamps must mean no rebuild, got %v", store.rebuilt)
	}
}

func TestTickTrimsWithTheRetentionCutOffAndVacuumsWeekly(t *testing.T) {
	store := &fakeStore{span: [2]int64{testNow.AddDate(0, 0, -20).Unix(), testNow.Unix()}}
	b := NewBuilder(store, fakeClock{testNow}, fakeSettings{})

	report, err := b.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Weeks != 4 { // W42..W45
		t.Errorf("weeks rebuilt = %d, want 4 (W42..W45)", report.Weeks)
	}
	wantBefore := testNow.AddDate(0, 0, -DefaultRetentionDays).Unix()
	if store.trimmed[0] != wantBefore {
		t.Errorf("trim before = %d, want %d (90 days back)", store.trimmed[0], wantBefore)
	}
	if report.Trimmed.Days != DefaultRetentionDays {
		t.Errorf("trim report days = %d, want %d", report.Trimmed.Days, DefaultRetentionDays)
	}
	if report.Trimmed.Rows["turns"] != 3 {
		t.Errorf("trim rows = %v", report.Trimmed.Rows)
	}
	if store.vacuums != 1 || !report.Vacuumed {
		t.Errorf("first tick must vacuum (vacuums = %d)", store.vacuums)
	}

	// The same-day second tick rebuilds and trims again (idempotent passes) but does not VACUUM.
	report, err = b.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if store.vacuums != 1 || report.Vacuumed {
		t.Errorf("second tick vacuumed (vacuums = %d, report %v)", store.vacuums, report.Vacuumed)
	}

	// A week later it vacuums again.
	store.lastVac = testNow.AddDate(0, 0, -8).Unix()
	if _, err := b.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.vacuums != 2 {
		t.Errorf("weekly vacuum missing (vacuums = %d)", store.vacuums)
	}
}

func TestRetentionSettingOverridesAndZeroKeepsEverything(t *testing.T) {
	store := &fakeStore{span: [2]int64{testNow.AddDate(0, 0, -5).Unix(), testNow.Unix()}}
	b := NewBuilder(store, fakeClock{testNow}, fakeSettings{"retention_days": "30"})
	if _, err := b.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.trimmed[0] != testNow.AddDate(0, 0, -30).Unix() {
		t.Errorf("trim before = %d, want 30 days back", store.trimmed[0])
	}

	store2 := &fakeStore{span: [2]int64{testNow.AddDate(0, 0, -5).Unix(), testNow.Unix()}}
	b2 := NewBuilder(store2, fakeClock{testNow}, fakeSettings{"retention_days": "0"})
	report, err := b2.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if store2.trimmed[0] != 0 {
		t.Errorf("retention 0 must keep everything, trim before = %d", store2.trimmed[0])
	}
	if report.Trimmed.Days != 0 {
		t.Errorf("days = %d, want 0 (keep everything)", report.Trimmed.Days)
	}

	// A broken setting falls back to the default instead of deleting the past.
	store3 := &fakeStore{span: [2]int64{testNow.AddDate(0, 0, -5).Unix(), testNow.Unix()}}
	b3 := NewBuilder(store3, fakeClock{testNow}, fakeSettings{"retention_days": "banana"})
	if _, err := b3.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store3.trimmed[0] != testNow.AddDate(0, 0, -DefaultRetentionDays).Unix() {
		t.Errorf("broken setting must fall back to %d days, got before=%d", DefaultRetentionDays, store3.trimmed[0])
	}
}

func TestTickSurfacesErrorsAndRunKeepsGoing(t *testing.T) {
	store := &fakeStore{err: errors.New("disk gone")}
	b := NewBuilder(store, fakeClock{testNow}, fakeSettings{})
	if _, err := b.Tick(context.Background()); err == nil {
		t.Fatal("Tick must surface the store error")
	}

	// Run reports the failure and retries on the next tick; the pass is idempotent.
	failures := make(chan error, 100)
	ctx, cancel := context.WithCancel(context.Background())
	go b.Run(ctx, time.Millisecond, func(err error) {
		select {
		case failures <- err:
		default:
		}
	})
	for i := 0; i < 2; i++ {
		select {
		case <-failures: // a failed tick is reported and the next one is attempted
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatalf("Run reported only %d failures, want at least 2", i)
		}
	}
	cancel()
}
