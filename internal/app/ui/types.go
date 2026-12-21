// Package ui assembles the screen read models: the Overview's eight numbers, the Artifacts
// table as the floor leaves it, the artifact detail's reach and before/after panels, the measure
// detail pages, the Settings screen and the private /me figures. It is the sibling of
// app/delivery: view assembly on ports, tested against fakes, no SQL and no HTTP.
//
// Rules this package exists to enforce (UI.md):
//   - No person is a row: the only per-person model is Me, read for the one person a /me token
//     resolves to. The roster is code/team/last seen/sessions only, for assignment.
//   - Every rate carries its volume; a rate without one is a bug and RateVolume test fails it.
//   - "Not observed" is not zero; zero money with tokens reads "unpriced models".
//   - The floor is visible: below the floor (default five) an artifact folds into 'other' and a team has no
//     row at all, and the screen says why once.
package ui

import (
	"context"
	"fmt"
	"html/template"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// HTML is a presentation fragment built as a string (a render function's markup). The templates write these verbatim; everything a fragment contains
// is escaped or a number, never a user-supplied string without escaping.
type HTML = template.HTML

// The screen and state copy is fixed by UI.md. Centralised so the
// render tests and the screens can never drift apart.
const (
	// CopyEmptyOverview is the first-run state (UI.md: Overview).
	CopyEmptyOverview = "No session yet — run the enroll command on a developer machine."
	// CopyFloorTeam is the three-person state: a team below the floor has no row at all.
	CopyFloorTeam = "No team rows — a team below the floor has no row at all."
	// CopyNotObserved is the honest label for a signal nobody collected (never 0).
	CopyNotObserved = "not observed"
	// CopyUnpriced is the label for zero money while tokens ran (never $0.00).
	CopyUnpriced = "unpriced models"
	// CopySpendUnderFloor replaces a repository's cost when fewer than the floor are behind it:
	// the spend comes only from the authors who use Claude Code.
	CopySpendUnderFloor = "too few people"
	// CopyBACaption is the before/after honesty caption (UI.md: Artifact detail).
	CopyBACaption = "Direction, not proof. n below 10 is a case series."
	// CopyBATooFew replaces the before/after below the floor: n people, the floor.
	CopyBATooFew = "Too few people to compare: %d with four weeks on both sides of their first use, and the floor is %d. Nothing is drawn, so no rate points at a handful of people."
	// CopyRevertNote is the revert detector's honesty caption (app/delivery keeps the source).
	CopyRevertNote = "Revert detection from the PR title is approximate."
	// CopyCountsOnly is the Delivery empty state when only Claude Code counts exist.
	CopyCountsOnly = "Counts from Claude Code; turn on a git adapter in Settings for per-commit detail."
	// CopyMeStored and CopyMeRemove are the /me footer lines.
	CopyMeStored = "Counts and names only; never prompts, code, paths or email."
	CopyMeRemove = `curl -fsSL "<this server>/enroll.sh" | sh -s -- --remove`
	// InfoUnseen is the ⓘ on "Did it help?" when the rollout says the artifact's purpose is
	// something Cardo Flash does not see.
	InfoUnseen = "Cardo Flash knows an artifact only by its name and kind, never what it does. Whoever registered this rollout said what it should improve is something Cardo Flash does not measure, so no view here is the main one: these are side effects. Merges and reverts by repository, on Delivery, are the nearest thing Cardo Flash sees."
	// The private page's ⓘ notes: what sits behind each short line.
	InfoMeStored = "Under your code, never your email: when each session started and ended, its model calls with tokens and cost, tool calls with failures and the permission prompts you answered, the artifact names it loaded, your team and area labels, commits from the repositories the GitHub sync reads, and when this page was opened. Raw events go after the retention period; the weekly totals are kept for good."
	InfoMeRemove = "Takes out the hooks and puts back the settings enrollment changed, so this machine stops sending. The server keeps what it already received: ask the admin to remove it. --switch moves you to another server instead."
	InfoMeLink   = "Your link carries its token after the #, so it never reaches the server's access logs. The server keeps only its hash. To replace it, run the enroll link with --me on the machine you enrolled: the old link stops opening."
	InfoMeDemo   = "What one person in this made-up organization sees on their own private link: their week against their own past, never anyone else's. On a real server the page opens only with that person's link."
	// CopyBAFolded is why a folded aggregate gets no before/after.
	CopyBAFolded = "Before/after is not computed for a folded aggregate; the fold exists to keep small groups untraceable."
	// CopyDeliveryNote is the Delivery screen footnote.
	CopyDeliveryNote = "A repository with no merged PRs shows <b>—</b> and \u201cnot observed\u201d, never 0%. Revert detection from the PR title is approximate."
	// CopySuggestionNote is the one-suggestion rule's footnote.
	CopySuggestionNote = "One suggestion at a time, drawn from what the fleet has shown; there is no score and no ranking."
)

// The floor copy carries the floor in force (Settings → Floor), and says which names it never
// applies to, so a one-person org or built-in row never reads as a leak.

// FloorFootnote explains the fold once, in the footnote (UI.md: the floor is visible).
func FloorFootnote(floor int) string {
	return fmt.Sprintf("Org and built-in names are always shown. A home-grown or third-party name is shown when at least <b>%d</b> people used it that week; below the floor it is folded into <b>other</b>. A missing signal is <b>—</b>, never 0.", floor)
}

// ArtifactsNote is the artifact detail footnote.
func ArtifactsNote(floor int) string {
	return fmt.Sprintf("Org and built-in names are always shown; a home-grown name needs at least %d people in the week. <b>other</b> is an aggregate, not a name.", floor)
}

// RosterNote keeps the roster's purpose honest (UI.md: assignment, not evaluation).
func RosterNote(floor int) string {
	return fmt.Sprintf("Totals only: no screen lists a person or their code, and the email is never stored. A team with fewer than %d active people has no row in the views.", floor)
}

// Floor is the floor in force for a settings store (min_group_size, default 5, never below 5).
func Floor(ctx context.Context, s SettingsReader) int { return floor(ctx, s) }

// Measure keys, one to one with the tiles.
const (
	KeyActive    = "active"
	KeySessions  = "sessions"
	KeySpend     = "spend"
	KeyCommits   = "commits"
	KeyPRs       = "prs"
	KeyCPC       = "cpc"
	KeyFailed    = "failed"
	KeyLoops     = "loops"
	KeyCompacts  = "compactions"
	KeyContextAt = "context_start"
)

// Metric units. A unit in rateUnits is a rate and must carry its volume (SPEC: Metrics rules).
const (
	UnitCount  = "count"
	UnitUSD    = "usd"
	UnitPer100 = "per-100"
	UnitShare  = "share"
	UnitHours  = "hours"
	// UnitPerSession is a figure divided by the week's sessions (compactions, starting tokens).
	UnitPerSession = "per-session"
)

// IsRate says whether a measure is a rate: a rate without its volume is a bug. Cost per commit
// is money per unit, so it is a rate even though its unit is usd.
func IsRate(unit, key string) bool {
	switch unit {
	case UnitPer100, UnitShare, UnitHours:
		return true
	}
	return key == KeyCPC
}

// Measure is one tile's data: the number, the volume it was computed from, the honest states
// and the formatted presentation the tile shows.
// Primary marks the four tiles the Overview draws large; the rest sit in the compact strip.
var Primary = map[string]bool{KeyActive: true, KeySpend: true, KeyCPC: true, KeyFailed: true}

type Measure struct {
	Key   string
	Icon  string // sprite symbol id, e.g. "i-users"
	Color string // "var(--series-1)"
	Soft  string // "var(--series-1-soft)"
	Label string // "Active people"
	Sub   string // one-line definition ("Enrolled, seen this week")
	Def   string // tooltip definition
	Href  string // the addressable page behind the number

	// The facts. Every rate carries Volume and VolumeLabel; NotObserved renders "not observed"
	// and Unpriced renders "unpriced models" — never $0.00.
	Value       float64
	Unit        string
	Volume      float64
	VolumeLabel string
	NotObserved bool
	Estimated   bool
	Unpriced    bool

	// Presentation (the rendered tile).
	ValueText string // "18", "$412.80", "4.8"
	Vol       HTML   // "<b>22</b> enrolled · 4 no data"
	DeltaText string // "+2.3%"
	DeltaIcon string // "i-arrow-up" | "i-arrow-down" | "i-minus"
	DeltaGood bool
	DeltaBad  bool
	Trend     []float64 // 12-week sparkline
	Primary   bool      // drawn large on the Overview
}

// Delta is the small colored chip in the view head.
type Delta struct {
	Text string
	Good bool
	Bad  bool
}

// Insight is one derived reading on top of the eight numbers (the insight strip).
type Insight struct {
	Tone    string // "good" | "warn" | "bad" | "info"
	Icon    string
	Title   string
	Text    string
	Measure string // the measure it opens
	Href    string // where it opens: a measure drill-down (drawer) or a page
}

// ArtifactRow is one row of the Artifacts table as the floor leaves it.
type ArtifactRow struct {
	Name      string
	Href      string
	Kind      string
	KindIcon  string
	Scope     string // "org" | "home" | "third" | "builtin" | "other"
	ScopeText string // "Org" | "Home-grown" | "Third-party" | "Built-in" | "folded"
	First     string // first week tag, "W38" or "—"
	People    int
	Share     string // "94%"
	Uses      int
	Trend     []float64
	IsOther   bool
	Folded    int     // on 'other': how many names are folded in
	Dead      bool    // no use in the selected week
	Cost      string  // spend attributed to the artifact this week, or "—"
	Adoption  string  // skills: "used of had it in context", or "—"
	CostUSD   float64 // the same spend as a number, for ordering
	Repeat    string  // "9 of 12": people who loaded it in 2+ sessions, of people who loaded it
	Retained  string  // "8 of 10": cohort from 4+ weeks ago that loaded it in the last 4 weeks
	New       string  // "+3": people loading it for the first time this week
}

// ChangeRow is one row of the "changed" columns under the overview.
type ChangeRow struct {
	Href  string
	Name  string
	Kind  string
	Right string
	Sub   string
	// Indent marks a team row drawn under its area's row (the area is the main group).
	Indent bool
}

// Changed is the overview's three change columns.
type Changed struct {
	Spread      []ChangeRow
	SpreadNote  string
	Quiet       []ChangeRow
	QuietNote   string
	Enrolled    []ChangeRow
	EnrollTotal string
}

// HealthRow is one line of the health block.
type HealthRow struct {
	Key   string
	Value HTML
}

// Health is the overview's footer block: data as of, volume, and the health line.
type Health struct {
	DataAsOf string
	Volume   string
	Rows     []HealthRow
}

// Overview is the whole first screen.
// FrictionView is the Overview's "harness cost" pair: hooks that ran around every call, and tool
// calls a permission stopped. Hook sources below the floor fold into one row.
type FrictionView struct {
	HookLine   HTML
	Sources    []ChangeRow
	DenialLine HTML
	Tools      []ChangeRow
}

// WorkView is the Overview's "how the team works" strip: models, surfaces, the agent's wait and
// API errors. Counts and shares only.
type WorkView struct {
	Models   []ChangeRow
	Surfaces []ChangeRow
	WaitLine HTML
	Prompts  []ChangeRow
	Errors   []ChangeRow
	Effort   string
	Context  []ChangeRow
	// ContextNote states the long-context share of spend, when there is spend.
	ContextNote string
	// LongShare and LongPrompts are the over-400K band's share of spend and of prompts.
	LongShare, LongPrompts float64
}

type Overview struct {
	Work     *WorkView
	Friction *FrictionView
	// HasEnrollments separates "nobody enrolled yet" (first run) from "nobody worked this week".
	HasEnrollments bool
	WeekLabel      string
	WeekDates      string
	Sub            HTML
	Deltas         []Delta
	Insights       []Insight
	Measures       []Measure
	Top            []ArtifactRow
	Changed        Changed
	Health         Health
	Empty          bool // no sessions at all: show the enroll empty state instead of a grid of zeros
	Week           domain.Week
	// Layout is the saved widget layout (or the default); Widgets and Runs are what it built.
	Layout  []LayoutItem
	Widgets []Widget
	Runs    []WidgetRun
}

// FilterChip is one Artifacts filter.
type FilterChip struct {
	Key    string
	Label  string
	Href   string
	Active bool
}

// SortHead is one sortable table header.
type SortHead struct {
	Key   string
	Label string
	Href  string
	Dir   string // "↑" | "↓" | ""
	Right bool
}

// Artifacts is the artifacts screen.
type Artifacts struct {
	WeekLabel  string
	Week       domain.Week
	Filter     string
	Search     string
	Filters    []FilterChip
	Chart      []BarItem
	ChartNote  string
	ChartEmpty string
	Heads      []SortHead
	Rows       []ArtifactRow
	Note       HTML
	Funnel     []FunnelStep // skills: installed → loaded → 2+ sessions → came back
	FunnelNote string
}

// BarItem is one breakdown bar (web.HBarChart draws these).
type BarItem struct {
	Label string
	Value float64
}

// LineChart is one trend chart's data (web.LineChart draws it).
type LineChart struct {
	Values []float64
	Labels []string
	Fmt    string // web formatter name: "int" | "money" | "one" | "axis"
	Color  string
	Unit   string
	Label  string // aria-label
	Ref    *float64
	Marks  []ChartMark // changes drawn as event lines; an artifact's first week is kind "first"
	H      float64     // drawing height; 0 is the default
}

// MultiLine is several series on one chart over the same weeks. A NaN value is a week the
// series has no row; the line breaks there.
type MultiLine struct {
	Labels []string
	Series []LineSeries
	Fmt    string // web formatter name
	Unit   string
	Label  string // aria-label
	// Legend, when set, replaces the per-series legend: lines colored by group name the groups.
	Legend []LineSeries
	Marks  []ChartMark // changes drawn as event lines
	H      float64     // drawing height; 0 is the default
	Ref    *float64    // a dashed median line; nil draws none
	// RefText is the median line's label when the sentence above the chart states the median:
	// the same text, so the two never disagree ("7.5k" against "8k").
	RefText string
}

// LineSeries is one line of a MultiLine: its name (the legend), color token and values.
type LineSeries struct {
	Name   string
	Color  string
	Values []float64
}

// ReachRow is one week of an artifact's reach table.
type ReachRow struct {
	Week   string
	Dates  string
	People int
	// Below is set ("under 5") for a week the floor hides: the artifact was home-grown that week
	// and fewer people than the floor used it. People and Share are then not shown.
	Below  string
	Share  string
	Volume string // "18 active"
	First  bool
}

// KV is one key/value line of a volumes block.
type KV struct {
	Key string
	Val HTML
}

// BAPanel is one before/after panel (primary or secondary).
type BAPanel struct {
	Title string
	Icon  string
	Chart LineChart // unused: the chart is drawn as dots (web.BeforeAfterChart)
	Dots  BADots
	Note  HTML
}

// BADots is the dot data for web.BeforeAfterChart.
type BADots struct {
	Before []float64
	After  []float64
	MedB   float64
	MedA   float64
	Prefix string
	Label  string
	// Left and Right name the two columns ("without it", "with it"); empty is before and after.
	Left, Right string
	// RefWord names the reference lines ("median", or "overall" for a pooled rate); Fmt is how
	// values read ("one", "money", "axis").
	RefWord, Fmt string
}

// BeforeAfter holds both panels and the honesty caption.
type BeforeAfter struct {
	Primary   BAPanel
	Secondary BAPanel
	Caption   string
	Empty     string // when the fold forbids the comparison
	N         int
	// Warning is set when another change landed in the same week as the artifact's rollout.
	Warning string
}

// ArtifactDetail is the artifact detail page.
type ArtifactDetail struct {
	Name       string
	Kind       string
	ScopeText  string
	FirstWeek  string
	WeekLabel  string
	Week       domain.Week
	Sub        HTML
	Reach      LineChart
	ReachRows  []ReachRow
	ReachHint  string
	ReachEmpty string
	BA         BeforeAfter
	Volumes    []KV
	// Decision is the line an operator decides from: rolled out when, installed by how many, used
	// by how many, what its hooks and its calls cost this week. Only what is observed is listed.
	Decision []KV
	// Teams is the artifact's take-up per team at or above the floor; TeamNote says what was left out.
	Teams    []KV
	TeamNote string
	// Areas is the artifact's reach by area: people in the area who used it, of the area's
	// active people; an area below the floor has no row. AreaNote says what was left out.
	Areas    []KV
	AreaNote string
	// AreaTable is the same take-up drawn as a breakdown table (UI.md rule 3).
	AreaTable BreakdownTable
	// Stats is the row of numbers at the top of the page (artifactStats).
	Stats []Stat
	// Help is "Did it help?" (help.go): with and without, or before and after for instructions.
	Help Help
	// VersionTable is Versions as a table: one row per area, one column per version.
	VersionTable Table
	// Versions is, for an org instructions file with sibling versions, each area's people by the
	// version they loaded this week. VersionsNote says which areas were left out.
	Versions     []KV
	VersionsNote string
	SessionsHref string
	// Registered says the artifact is on the rollout list. RolloutHref opens the registry's
	// rollout form for it (register, or edit the row); ChangeHref its change form.
	Registered  bool
	RolloutHref string
	ChangeHref  string
	// ChangeLinks open each recorded change's own "Did it help?", newest first.
	ChangeLinks []Link
	Aggregate   bool // the 'other' fold: no name, no before/after
	NotFound    bool
	Note        HTML
}

// MeasureDetail is one measure's addressable detail page (the drill-down).
type MeasureDetail struct {
	WeekLabel string
	Key       string
	Icon      string
	Color     string
	Title     string
	Meta      HTML
	Chart     LineChart
	ChartHint string
	Reading   string
	Breakdown *Breakdown
	Tables    []Table
	Notes     []HTML
	Week      domain.Week
}

// Breakdown is the bar chart beside a measure chart.
type Breakdown struct {
	Title string
	Icon  string
	Hint  string
	Items []BarItem
	Fmt   string
	Note  string
}

// Table is one entity table on a detail page. Cells are presentation fragments.
type Table struct {
	Title string
	Cols  []string
	Rows  [][]HTML
}

// RosterRow is one enrollment as the store reads it: code, team, last seen, sessions. It stays
// inside the server: Settings and the roster API turn it into TeamTotals and show nothing per
// person (UI.md).
type RosterRow struct {
	Code       string // short display code ("p-7f3a")
	CodeValue  string // the code's storage key — the value a form posts back
	Team       string
	LastSeen   string // "14:02" / "yesterday" / "2 Nov"
	LastSeenAt int64  // unix seconds, the raw fact behind LastSeen
	Sessions   int
}

// RolloutRow is one rollout table line (Settings).
type RolloutRow struct {
	Artifact string
	Kind     string
	Arrived  string
	Mode     string // "org" | "chosen"
	Note     string
	Goal     string // what "Did it help?" reads it for: a measure key, GoalUnseen, or "" (by kind)
}

// PageOpen is one open of a person's /me page: when, and by whom ("you" or "admin").
type PageOpen struct {
	At   time.Time
	Role string
}

// InviteRow is one developer-invite line (Settings). The raw invite token is never in this
// struct: it is shown once by the mint handler and then only its hash exists on disk.
type InviteRow struct {
	ID        string
	Label     string
	Created   string
	Expires   string
	State     string // "active" | "used" | "expired" | "revoked"; never who used it
	Revocable bool
}

// Settings is the Settings screen: every tunable, every status, no secret values.
type Settings struct {
	ServerURL string
	PlainHTTP bool // the address is plain http to another machine: developer machines refuse it
	PublicURL string
	ServerID  string
	AdminSet  bool
	AdminURL  string // present once after an admin-token rotation

	Design string // classic | studio: the look of every page (KeyUIDesign)

	Teams      []TeamTotal // each team label and its enrolled people; no person is a row
	TeamCounts HTML        // "22 enrolled · 18 active · 2 unassigned · floor 5"
	Floor      int
	Retention  int

	OrgPatterns string
	ThirdParty  string // the organization's third-party pattern; empty shows the default
	ThirdDflt   string
	Rollouts    []RolloutRow
	Goals       []GoalChoice // what a rollout can be for, as the form lists them

	PricingSource string // "bundled" | "openrouter"
	PricingSync   string // "2 h ago · bundled v2026.11.03" or the stale badge text
	PricingStale  bool

	GitProvider  string
	GitTokenSet  bool
	GitRepos     string
	CommitSource string // "otel" | "git"
	GitSync      string // "14:02 · 15 min interval"

	Invites []InviteRow

	AdminRotated string // set by the handler after a rotate, shown once
	MintedInvite string // set by the handler after a mint, shown once
	ExportPath   string // the danger zone's export target
}

// MeMetric is one of /me's own numbers against that person's own 8-week median. A rate carries
// its volume like every other rate in the product.
type MeMetric struct {
	Key   string
	Icon  string
	Color string
	Soft  string
	Label string
	Value string
	Note  string // "own 8-week median 34" / "own median 4.6 · 304 tool calls"

	Unit        string
	Volume      float64
	VolumeLabel string
	NotObserved bool
	Rate        bool
}

// Me is the private page's data. The shell HTML carries none of it: the token lives in the URL
// fragment and the page fetches /api/me with it (UI.md: /me).
type Me struct {
	Code      string // "p-7f3a"
	WeekLabel string
	Metrics   []MeMetric
	// Trends are the person's own weekly lines behind the switch; the first is the main one.
	Trends     []MeTrend
	Suggestion *Suggestion
	Stored     string
	Remove     string
}

// Suggestion is the one suggestion, only when at least 5 people use the artifact, in this person's
// area or as the organization's own, and this person has not (UI.md: one suggestion only).
type Suggestion struct {
	Text HTML
}
