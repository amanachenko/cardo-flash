package demo

import (
	"encoding/json"
	"os"
	"sort"
)

// Key is the answer key: what was planted, and the figures of what was actually sent. A check
// compares the screens with it. Figures are counted from the generated sessions, not from the
// stories' intent, so a story the draw weakened shows as weakened in the key too.
type Key struct {
	Scenario string     `json:"scenario"`
	Seed     int64      `json:"seed"`
	Start    string     `json:"start"` // Monday of week 1
	Weeks    int        `json:"weeks"`
	People   int        `json:"people"`
	Floor    int        `json:"floor"`
	Teams    []TeamKey  `json:"teams"`
	Stories  []StoryKey `json:"stories"`
	// Reach is people per week for every artifact a story tracks: kind/name -> week (1-based) -> n.
	Reach map[string]map[int]int `json:"reach"`
}

// TeamKey is one team's size and whether the floor lets a screen name it.
type TeamKey struct {
	Name  string `json:"name"`
	Size  int    `json:"size"`
	Named bool   `json:"named"`
}

// StoryKey is one planted story: where it shows, what the screen should show and who decides.
type StoryKey struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Week    int    `json:"week"` // the week it starts, 1-based
	Screen  string `json:"screen"`
	Expect  string `json:"expect"`
	Decides string `json:"decides"`
	// Gap is set when no screen shows the story yet; the check lists it instead of failing.
	Gap     string             `json:"gap,omitempty"`
	Figures map[string]float64 `json:"figures,omitempty"`
	// Tracks lists the kind/name pairs whose weekly reach goes into Key.Reach.
	Tracks []string `json:"tracks,omitempty"`
	// Shows is what the screens must say for the story (or must never say): the check renders
	// each screen for the week and looks for the text.
	Shows []ScreenFact `json:"shows,omitempty"`

	figures func(k *keyer) map[string]float64
}

// ScreenFact is one thing a screen must show (or must never show) in a week of the history.
type ScreenFact struct {
	// Screen is the part of a page the fact is read from: one of the Screen constants.
	Screen string `json:"screen"`
	// Week is 1-based; 0 means every week of the history.
	Week     int    `json:"week"`
	Contains string `json:"contains"`
	// Absent turns the fact around: the text must not appear (a name the floor hides).
	Absent bool `json:"absent,omitempty"`
	// Target names what a per-thing screen is about: "kind/name" for an artifact's page, a
	// person's email for the private page. Empty on every other screen.
	Target string `json:"target,omitempty"`
}

// Screens the check can read. A screen the demo opens and the check cannot read yet is
// not listed: add it here and in screenText (cmd/cardo-flash/demo_test.go) together.
const (
	ScreenFeed = "overview-feed"
	// ScreenOverview is every widget the Overview can show, each at its largest size: titles,
	// lines, chart labels and notes. A name the floor hides must be absent from all of them.
	ScreenOverview = "overview-all"
	// ScreenSpendTeams is Spend's breakdown by area and team: each row's name, the facts on hover
	// (people, the model behind the spend), then each column with its heading.
	ScreenSpendTeams = "spend-teams"
	// ScreenWorkflowFriction is Workflow's permission friction: the line, then the stopped calls
	// by tool. Workflow names no team.
	ScreenWorkflowFriction = "workflow-friction"
	// ScreenWorkflowHooks is Workflow's hook time by plugin.
	ScreenWorkflowHooks = "workflow-hooks"
	// ScreenWorkflowSteps is the repeated-failures panel: the line, then the loops by tool and
	// repository.
	ScreenWorkflowSteps = "workflow-steps"
	// ScreenArtifacts is the Artifacts table: one line per row, name, scope, people, uses.
	ScreenArtifacts = "artifacts"
	// ScreenArtifact is one artifact's page (Target "kind/name"): the numbers at the top, the
	// take-up by area, which version each area loads, the "Did it help?" panel, and the links to
	// its recorded changes ("[change] Did the change of 24 Mar help?").
	ScreenArtifact = "artifact"
	// ScreenChange is a recorded change's page (Target: the change's title): the numbers at the
	// top, the two-changes warning, and each measure of "Did the change help?" with its check.
	ScreenChange = "change"
	// ScreenSpendVersions is Spend's cache-by-version panel: the line naming the versions that
	// read less from cache, then this week's versions as table rows.
	ScreenSpendVersions = "spend-versions"
	// ScreenSpendStart is Spend's "Tokens every session starts with" section: the line comparing
	// this week with the window's first, then this week's sets of MCP servers as table rows.
	ScreenSpendStart = "spend-start"
	// ScreenTimeline is /timeline: each rollout and hand entry's title, note, judgement and
	// warning, then each week a different Claude Code version led ("[Claude Code] W15 …").
	ScreenTimeline = "timeline"
	// ScreenSponsor is the Overview's Sponsor layout: every widget's lines.
	ScreenSponsor = "sponsor"
	// ScreenMe is a person's private page (Target: their email): metrics and the suggestion.
	ScreenMe = "me"
)

// keyer answers questions about what was generated, for the stories' figures.
type keyer struct{ g *gen }

// People is how many distinct people used kind/name in week w (0-based).
func (k *keyer) People(kind, name string, w int) int { return len(k.g.use[useKey{kind, name, w}]) }

// PeopleIn is how many distinct people used kind/name in any of weeks from..to (0-based, inclusive).
func (k *keyer) PeopleIn(kind, name string, from, to int) int {
	seen := map[int]bool{}
	for w := from; w <= to; w++ {
		for n := range k.g.use[useKey{kind, name, w}] {
			seen[n] = true
		}
	}
	return len(seen)
}

// FailPer100 is the pooled failed calls per 100 tool calls of people ns over weeks from..to.
func (k *keyer) FailPer100(ns []int, from, to int) (rate float64, calls int64) {
	var failed int64
	for _, n := range ns {
		for w := from; w <= to; w++ {
			if s := k.g.stats[[2]int{n, w}]; s != nil {
				calls += s.Calls
				failed += s.Failed
			}
		}
	}
	if calls == 0 {
		return 0, 0
	}
	return 100 * float64(failed) / float64(calls), calls
}

// HookMinutes is the total hook time of one source in week w, in minutes.
func (k *keyer) HookMinutes(source string, w int) float64 {
	return float64(k.g.hookMS[useKey{"hook", source, w}]) / 60000
}

func (g *gen) key() Key {
	sc := g.ds.Scenario
	k := Key{Scenario: sc.Name, Seed: g.ds.Seed, Start: g.ds.Start.Format("2006-01-02"), Weeks: sc.Weeks,
		People: len(g.ds.People), Floor: sc.Floor, Reach: map[string]map[int]int{}}
	for _, t := range sc.Teams {
		k.Teams = append(k.Teams, TeamKey{Name: t.Name, Size: t.Size, Named: t.Size >= sc.Floor})
	}
	ky := &keyer{g}
	for _, s := range g.stories {
		if s.figures != nil {
			s.Figures = s.figures(ky)
		}
		for _, tr := range s.Tracks {
			kind, name := splitTrack(tr)
			m := map[int]int{}
			for w := 0; w < sc.Weeks; w++ {
				m[w+1] = ky.People(kind, name, w)
			}
			k.Reach[tr] = m
		}
		k.Stories = append(k.Stories, s)
	}
	sort.SliceStable(k.Stories, func(i, j int) bool { return k.Stories[i].Week < k.Stories[j].Week })
	return k
}

func splitTrack(s string) (kind, name string) {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			return s[:i], s[i+1:]
		}
	}
	return "", s
}

// WriteFile writes the key as indented JSON.
func (k Key) WriteFile(path string) error {
	b, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
