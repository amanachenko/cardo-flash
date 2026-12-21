package demo

import (
	"hash/fnv"
	"time"
)

// Every figure in this file is a rounded placeholder: a plausible default, not a measurement. It
// sets how the invented people spread, so that a chart shows an organization's unevenness. Nothing
// seen in a demo dataset is evidence about Claude Code, engineers or organizations. Better defaults
// change here, and only here. The styles follow Cardo's made-up organization
// (Cardo's internal/madeup/calibration.go), scaled down so a dataset loads in seconds.

// Style is one way of working with Claude Code. People are a mix of styles rather than one average
// engineer with noise: session counts and session length do not move together.
type Style struct {
	Name string
	// Share is how many of every 20 people work this way.
	Share int
	// Sessions is the range of sessions on an active day; Prompts the range of prompts in one.
	Sessions [2]int
	Prompts  [2]int
	// Requests is the range of model calls one prompt makes; Tools the tool calls one call ends in.
	Requests [2]int
	Tools    [2]int
	// ActiveDay is the chance of working with Claude Code on a working day; Weekend on a weekend day.
	ActiveDay, Weekend float64
	// Context is the median context size (input tokens) of one model call; Output its output.
	Context, Output int64
	// Think is the median time between one prompt's answer and the next prompt.
	Think time.Duration
	// Subagents is the chance a prompt starts a subagent.
	Subagents float64
	// Surfaces are the surfaces people of this style work in.
	Surfaces []string
	// Scripted sessions are started by a script: one prompt each, no permission prompt.
	Scripted bool
}

// Styles, in the order people are assigned to them.
var Styles = []*Style{
	{Name: "steady", Share: 8, Sessions: [2]int{1, 4}, Prompts: [2]int{2, 10}, Requests: [2]int{1, 5}, Tools: [2]int{0, 2},
		ActiveDay: 0.85, Weekend: 0.05, Context: 45000, Output: 450, Think: 90 * time.Second, Subagents: 0.08,
		Surfaces: []string{"vscode", "vscode", "terminal", "jetbrains"}},
	{Name: "long-runs", Share: 3, Sessions: [2]int{1, 2}, Prompts: [2]int{4, 18}, Requests: [2]int{3, 9}, Tools: [2]int{1, 3},
		ActiveDay: 0.8, Weekend: 0.15, Context: 90000, Output: 900, Think: 4 * time.Minute, Subagents: 0.15,
		Surfaces: []string{"terminal", "terminal", "vscode"}},
	{Name: "many-short", Share: 2, Sessions: [2]int{4, 10}, Prompts: [2]int{1, 3}, Requests: [2]int{1, 3}, Tools: [2]int{0, 2},
		ActiveDay: 0.9, Weekend: 0.1, Context: 30000, Output: 300, Think: 40 * time.Second, Subagents: 0.03,
		Surfaces: []string{"terminal", "vscode", "jetbrains"}},
	{Name: "parallel", Share: 2, Sessions: [2]int{3, 7}, Prompts: [2]int{2, 8}, Requests: [2]int{2, 6}, Tools: [2]int{1, 2},
		ActiveDay: 0.85, Weekend: 0.15, Context: 70000, Output: 700, Think: 3 * time.Minute, Subagents: 0.12,
		Surfaces: []string{"terminal", "desktop"}},
	{Name: "subagent-heavy", Share: 2, Sessions: [2]int{1, 4}, Prompts: [2]int{2, 10}, Requests: [2]int{2, 5}, Tools: [2]int{1, 2},
		ActiveDay: 0.85, Weekend: 0.08, Context: 60000, Output: 600, Think: 2 * time.Minute, Subagents: 0.5,
		Surfaces: []string{"vscode", "terminal", "desktop"}},
	{Name: "occasional", Share: 3, Sessions: [2]int{1, 2}, Prompts: [2]int{1, 6}, Requests: [2]int{1, 4}, Tools: [2]int{0, 2},
		ActiveDay: 0.3, Weekend: 0.02, Context: 35000, Output: 350, Think: 2 * time.Minute, Subagents: 0.05,
		Surfaces: []string{"vscode", "jetbrains", "desktop"}},
}

// Scripted is the style of a person who runs Claude Code from a script. Scenarios assign it by
// hand; it is never drawn.
var Scripted = &Style{Name: "scripted", Sessions: [2]int{20, 40}, Prompts: [2]int{1, 1}, Requests: [2]int{1, 3},
	Tools: [2]int{1, 2}, ActiveDay: 0.9, Weekend: 0.3, Context: 25000, Output: 400, Think: 10 * time.Second,
	Surfaces: []string{"automation"}, Scripted: true}

// The models people work on by default, with weights. Subagents that only read run on Haiku.
const (
	ModelTop    = "claude-fable-5-1"
	ModelOpus   = "claude-opus-5-5"
	ModelSonnet = "claude-sonnet-5-5"
	ModelHaiku  = "claude-haiku-5-5"
)

var mainModels = []weighted{{ModelSonnet, 0.6}, {ModelOpus, 0.4}}

// CacheHealthy is the range of a session's share of context read from the prompt cache when the
// cache works, and CacheBroken the range on a release that misses it. Each session draws its own
// share from a random source of its own, so a cache chart moves the way a real one does without
// shifting anything else the generator draws.
var (
	CacheHealthy = [2]float64{0.72, 0.90}
	CacheBroken  = [2]float64{0.20, 0.40}
)

// cacheSeed seeds the cache shares' random source; a session's source is cacheSeed plus its
// number.
const cacheSeed = 0x0cac4e

// A pull request a demo session opens is merged MergeShare of the time, MergeHours later (the
// median of a spread that runs from under an hour to a few days); ClosedShare of the time it is
// closed unmerged, and the rest are still open. RevertShare of the merged ones are reverted later.
// A merge that would land after the dataset's last day stays open. Like the cache shares, each
// pull request draws from a random source of its own (mergeSeed plus the session's number); the
// seed was picked so reverts stay flat, one or two a week, and suggest no story the demo lacks.
const (
	MergeShare  = 0.82
	ClosedShare = 0.08
	MergeHours  = 18.0
	RevertShare = 0.04
	mergeSeed   = 0x3e275
)

// MarkerShare is the share of a demo's commits that carry Claude Code's co-author marker: the
// rest had it stripped, and a git provider counts them as unassisted. Which commits carry it
// follows from their SHA, so nothing else the generator draws shifts.
const MarkerShare = 0.86

// CarriesMarker says whether the commit with this SHA carries the co-author marker.
func CarriesMarker(sha string) bool {
	h := fnv.New32a()
	h.Write([]byte(sha))
	return float64(h.Sum32()%1000) < MarkerShare*1000
}

// BaseStuckRate is the chance a session gets stuck once: one tool fails three or four times in a
// row, a retry loop. Each session draws it from a random source of its own (stuckSeed plus the
// session's number), and stuckTools are the tools it gets stuck on.
const (
	BaseStuckRate = 0.06
	stuckSeed     = 0x57c4
)

var stuckTools = []string{"Bash", "Bash", "Edit", "Edit", "Read", "Grep"}

// BaseFailRate is the chance a tool call fails for someone with no story on them.
const BaseFailRate = 0.08

// The tools a model call ends in. "mcp" picks one of the MCP tools below.
var toolMix = []weighted{
	{"Read", 0.30}, {"Edit", 0.18}, {"Bash", 0.20}, {"Grep", 0.12}, {"Glob", 0.06},
	{"Write", 0.04}, {"WebFetch", 0.02}, {"TodoWrite", 0.03}, {"mcp", 0.05},
}

var mcpTools = []string{"mcp__tracker__search_issues", "mcp__tracker__get_issue", "mcp__docs__search"}

// Claude Code's own subagents and slash commands, always named on every screen.
var (
	builtinSubagents = []string{"Explore", "general-purpose", "Plan"}
	builtinCommands  = []weighted{{"clear", 0.5}, {"compact", 0.25}, {"review", 0.15}, {"init", 0.1}}
)

// Effort levels people set, with weights.
var effortLevels = []weighted{{"xhigh", 0.6}, {"high", 0.3}, {"medium", 0.1}}

// The API errors a session sees now and then, with weights.
var apiErrors = []weighted{{"529", 0.6}, {"500", 0.25}, {"429", 0.15}}

// Claude Code versions in the window, oldest first: one release every two weeks. Used by the
// scenarios whose window moves with now; a fixed-window scenario uses Releases.
var appVersions = []string{"2.4.10", "2.4.14", "2.5.0", "2.5.3", "2.5.8", "2.6.1"}

// Release is one real Claude Code release and the day it was published.
type Release struct {
	Version  string
	Released time.Time
}

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

// Releases are real Claude Code releases from late January to late April 2026, oldest first, with
// their publish dates (UTC day) from the npm registry (`npm view @anthropic-ai/claude-code time`,
// read 7 December 2026; docs/DEMO-DATA.md). Not every release is listed: about two a week, plus
// every version a story names. A session never carries a version published after its date.
var Releases = []Release{
	{"2.1.27", day("2026-01-30")},
	{"2.1.30", day("2026-02-03")},
	{"2.1.33", day("2026-02-06")},
	{"2.1.39", day("2026-02-10")},
	{"2.1.42", day("2026-02-13")},
	{"2.1.47", day("2026-02-18")},
	{"2.1.51", day("2026-02-23")},
	{"2.1.59", day("2026-02-25")},
	{"2.1.63", day("2026-02-28")},
	{"2.1.68", day("2026-03-04")},
	{"2.1.70", day("2026-03-06")},
	{"2.1.73", day("2026-03-11")},
	{"2.1.77", day("2026-03-16")},
	{"2.1.80", day("2026-03-19")},
	{"2.1.84", day("2026-03-25")},
	{"2.1.85", day("2026-03-26")},
	{"2.1.89", day("2026-03-31")},
	{"2.1.92", day("2026-04-04")},
	{"2.1.94", day("2026-04-07")},
	{"2.1.101", day("2026-04-10")},
	{"2.1.105", day("2026-04-13")},
	{"2.1.110", day("2026-04-15")},
	{"2.1.114", day("2026-04-17")},
	{"2.1.117", day("2026-04-21")},
	{"2.1.120", day("2026-04-24")},
}

// ReleaseOn is the newest release published on or before date (the oldest before the table).
func ReleaseOn(date time.Time) Release {
	r := Releases[0]
	for _, c := range Releases {
		if c.Released.After(date) {
			break
		}
		r = c
	}
	return r
}

// ReleaseAtLeast reports whether version v is the named release or a later one in Releases.
func ReleaseAtLeast(v, of string) bool {
	iv, io := -1, -1
	for i, r := range Releases {
		if r.Version == v {
			iv = i
		}
		if r.Version == of {
			io = i
		}
	}
	return iv >= 0 && io >= 0 && iv >= io
}

type weighted struct {
	Value  string
	Weight float64
}
