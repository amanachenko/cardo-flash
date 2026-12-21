// Package demo invents an organization's Claude Code history for demo mode: people in teams,
// weeks of sessions, and a handful of planted stories each scenario must show on its screens.
//
// It produces sessions in the importer's shape (internal/app/backfill.Session) plus the few hook
// payloads the importer does not render. `cardo-flash demo seed` feeds them through the real
// ingest pipeline into a demo database, so the allowlist, the tripwire, the pseudonyms, the code
// names and the weekly rollups all run on the invented data exactly as on live traffic. Invented
// time never crosses the network: the pipeline's clock is set in-process, and the HTTP ingest
// keeps stamping hook events on arrival.
//
// Nothing seen in a demo dataset is a finding. It shows that a screen tells the story put into
// it, and says nothing about real engineers or organizations. Every address is at example.com,
// and no name, repository or figure comes from a real organization.
package demo

import (
	"fmt"
	"math/rand"
	"sort"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/backfill"
)

// Dataset is one generated organization: who is in it, what they did, and what was planted.
type Dataset struct {
	Scenario *Scenario
	Seed     int64
	// Start is the Monday of the first week; the history covers Weeks weeks and ends with the last
	// full week before the generation time.
	Start    time.Time
	Weeks    int
	People   []*Person
	Sessions []Session // in start order
	Rollouts []Rollout
	// Timeline is the hand entries the seed types in: changes the data cannot see.
	Timeline []TimelineNote
	// Settings are applied to the demo database in time order while the sessions load: a zero At
	// applies before the first session (the org pattern, the floor).
	Settings []Setting
	Key      Key
}

// Person is one invented engineer. Email is at example.com and is hashed on ingest; the database
// only ever holds the pseudonym.
type Person struct {
	N     int
	Email string
	Team  string
	Area  string // the team's area ("" in scenarios without areas)
	Style *Style
	// From and To are the first and last week (0-based) the person works; Off is a week off (-1 none).
	From, To, Off int
	// Model is the person's default main model.
	Model string
	// Effort and Surface are the person's usual settings.
	Effort, Surface string
	// AppLag is how many weeks the person's Claude Code version trails the release (scenarios
	// without a fixed window: invented versions picked by week).
	AppLag int
	// UpdateEvery and UpdatePhase are the person's update cadence in days on a fixed-window
	// scenario: they install the newest real release every UpdateEvery days, offset by the phase.
	UpdateEvery, UpdatePhase int
	// Repo is where the person's commits land.
	Repo string
	rng  *rand.Rand
}

// Session is one invented session: the importer-shaped session and the hook payloads it adds,
// ingested before the session's logs (a permission prompt must be seen before the decision that
// answers it).
type Session struct {
	Person *Person
	S      backfill.Session
	Hooks  []backfill.Hook
	// PRs are the session's pull requests as a git provider reports them: merged or closed, and
	// reverted. A transcript shows only that a pull request was opened, so the demo stands in for
	// the git adapter here.
	PRs []PR
}

// PR is one pull request as a git provider reports it. A zero time means it has not happened.
type PR struct {
	Number         int64
	Repo           string
	Opened, Merged time.Time
	Closed         time.Time
	Reverted       bool
}

// Rollout is one row of the rollout list (Artifacts › Rollouts and changes): what the org shipped, when, how.
type Rollout struct {
	Artifact, Kind string
	Week           int
	Mode           string // "org" | "chosen"
	Note           string
	// Goal is what the rollout is for, as "Did it help?" reads it (a measure key, "unseen" for
	// something Cardo Flash does not see, or "" for the default by kind).
	Goal string
}

// TimelineNote is one hand entry on the timeline: a day, a title and a note. With a Target it is
// a recorded change: an edit to something that already exists, which no telemetry shows (a
// CLAUDE.md, a rule or a command keeps its name when its text changes), so a person records it.
type TimelineNote struct {
	Day         time.Time
	Title, Note string
	// Target is what changed, in the registry's form: "artifact:<kind>/<name>", "claude-md:org" or
	// "claude-md:repo:<repo>". Empty for a plain hand entry.
	Target string
	// Goal is what the change should improve (a measure key, "unseen", or "" for the usual).
	Goal string
}

// Setting is one settings change at a point in the history.
type Setting struct {
	At         time.Time
	Key, Value string
}

// Generate builds the named scenario's dataset. The same scenario and seed give the same
// organization; now only moves the dates (the history ends with the last full week before now),
// unless the scenario fixes its window (Scenario.End), and then now changes nothing.
func Generate(name string, seed int64, now time.Time) (*Dataset, error) {
	sc := Lookup(name)
	if sc == nil {
		return nil, fmt.Errorf("unknown scenario %q (have %v)", name, Names())
	}
	end := mondayOf(now.UTC())
	if !sc.End.IsZero() {
		end = mondayOf(sc.End.UTC()) // a fixed window: now does not move it
	}
	start := end.AddDate(0, 0, -7*sc.Weeks)
	g := &gen{
		ds:  &Dataset{Scenario: sc, Seed: seed, Start: start, Weeks: sc.Weeks},
		rng: rand.New(rand.NewSource(seed)),
		use: map[useKey]map[int]bool{},
	}
	g.people()
	sc.Plant(g)
	g.sessions()
	g.ds.Key = g.key()
	sort.SliceStable(g.ds.Sessions, func(i, j int) bool {
		return g.ds.Sessions[i].S.Start.Before(g.ds.Sessions[j].S.Start)
	})
	sort.SliceStable(g.ds.Settings, func(i, j int) bool { return g.ds.Settings[i].At.Before(g.ds.Settings[j].At) })
	return g.ds, nil
}

// WeekStart is the Monday of week w (0-based).
func (d *Dataset) WeekStart(w int) time.Time { return d.Start.AddDate(0, 0, 7*w) }

// mondayOf is 00:00 UTC on the Monday of t's week.
func mondayOf(t time.Time) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	off := (int(d.Weekday()) + 6) % 7
	return d.AddDate(0, 0, -off)
}

func pick(rng *rand.Rand, ws []weighted) string {
	total := 0.0
	for _, w := range ws {
		total += w.Weight
	}
	x := rng.Float64() * total
	for _, w := range ws {
		if x < w.Weight {
			return w.Value
		}
		x -= w.Weight
	}
	return ws[len(ws)-1].Value
}

func between(rng *rand.Rand, r [2]int) int {
	if r[1] <= r[0] {
		return r[0]
	}
	return r[0] + rng.Intn(r[1]-r[0]+1)
}

// around draws a value near median m: log-normal-ish, between m/2 and 2m most of the time.
func around(rng *rand.Rand, m float64) float64 {
	return m * (0.5 + rng.Float64()*1.5) * (0.8 + rng.NormFloat64()*0.1)
}
