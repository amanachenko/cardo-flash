package demo

import (
	"testing"
	"time"
)

// A fixed-window scenario ignores now, gives the same organization for the same seed, and
// never puts a session on a Claude Code version published after the session's date.
func TestFixedWindowUsesRealReleases(t *testing.T) {
	sc := &Scenario{
		Name: "fixed-window-test", Weeks: 4, Floor: 5,
		End: time.Date(2026, 4, 27, 0, 0, 0, 0, time.UTC),
		Teams: []TeamSpec{
			{Name: "core", Size: 6, Repos: []string{"core-api"}, Area: "Platform"},
			{Name: "ios", Size: 6, Repos: []string{"mobile-app"}, Area: "Mobile"},
		},
		UpdateEvery: map[string]int{"Platform": 2, "Mobile": 14},
		Plant:       func(*gen) {},
	}
	scenarios = append(scenarios, sc)
	t.Cleanup(func() { scenarios = scenarios[:len(scenarios)-1] })

	a, err := Generate(sc.Name, 7, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(sc.Name, 7, time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !a.Start.Equal(time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC)) || !a.Start.Equal(b.Start) {
		t.Fatalf("start = %v / %v, want Monday 30 March 2026 both times", a.Start, b.Start)
	}
	if len(a.Sessions) == 0 || len(a.Sessions) != len(b.Sessions) {
		t.Fatalf("sessions = %d / %d: the same seed must give the same organization", len(a.Sessions), len(b.Sessions))
	}
	released := map[string]time.Time{}
	for _, r := range Releases {
		released[r.Version] = r.Released
	}
	lagging := map[string]bool{}
	for i, s := range a.Sessions {
		if s.S.ID != b.Sessions[i].S.ID || s.S.AppVersion != b.Sessions[i].S.AppVersion {
			t.Fatalf("session %d differs between runs", i)
		}
		rel, ok := released[s.S.AppVersion]
		if !ok {
			t.Fatalf("session on %q, not a real release", s.S.AppVersion)
		}
		if rel.After(s.S.Start) {
			t.Fatalf("session on %s carries %s, published %s", s.S.Start.Format("2006-01-02"), s.S.AppVersion, rel.Format("2006-01-02"))
		}
		if s.Person.Area == "Mobile" && s.S.Start.After(time.Date(2026, 4, 11, 0, 0, 0, 0, time.UTC)) &&
			!ReleaseAtLeast(s.S.AppVersion, "2.1.101") {
			lagging[s.Person.Email] = true
		}
	}
	if len(lagging) == 0 {
		t.Error("a two-week cadence must leave some Mobile people behind 2.1.101 the day after it ships")
	}
}
