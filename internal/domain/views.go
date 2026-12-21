package domain

// Week is an ISO week label, "2026-W45". It is the one period grain cardo-flash reports in: every
// rollup, every screen and the before/after comparison agree on it. Week arithmetic (the four
// weeks before first use) is done on the week's Monday, never on the label's digits — the Go side
// does it on Mondays (internal/app/rollup/week.go), the SQL side in queries.sql. Labels sort
// chronologically as plain strings ("2020-W53" < "2021-W01"), which is why range scans on week
// labels are index scans.
type Week string

// Metric is one measure as a screen shows it: a name, its value and the volume the value was
// computed from. Every rate carries its volume (SPEC: a rate without its volume is not a metric).
// A signal nobody collected is NotObserved — the UI renders "—" and "not observed", never 0.
type Metric struct {
	Name        string
	Value       float64
	Volume      float64 // the count the rate comes from; 0 when the metric is a count itself
	Unit        string  // "count" | "usd" | "per-100" | "hours" | "share"
	NotObserved bool
	Estimated   bool // money mixed from table-priced tokens, not counted cost
}

// Read models below are rows a screen renders. They are derived from the weekly rollups — results,
// not stored entities — and carry no persistence contract.

// ArtifactWeek is one artifact's reach in one week (rollup: artifact_week). Teams is a count of
// team labels its people carry, never which teams. IsBuiltin says the name is one of Claude Code's
// own; together with IsOrg it classifies the name for the floor (built-ins and org artifacts are
// always named).
type ArtifactWeek struct {
	Week      Week
	Artifact  string
	Kind      string
	IsOrg     bool
	IsBuiltin bool
	People    int
	Sessions  int
	Uses      int
	Teams     int
	FirstWeek Week
}

// ArtifactRow is one row of the Artifacts screen as the floor leaves it (rollup.Artifacts). A
// named row keeps its name; every home-grown name below the floor folds into one 'other'
// aggregate. The aggregate is deliberately re-derivable: the rollups publish named groups and the
// fold happens here, so changing the floor setting needs no rebuild.
type ArtifactRow struct {
	Week      Week
	Artifact  string // the name, or "other" for the folded aggregate
	Kind      string // the artifact kind; on 'other', how many names are folded reads "N artifacts"
	Scope     string // "org" | "builtin" | "home" | "other"
	People    int    // on 'other': the largest folded group, never the union
	Sessions  int    // on 'other': the summed aggregate (a session folding two names counts in both)
	Uses      int    // on 'other': the summed aggregate
	Teams     int    // on 'other': 0 — the union of teams behind the fold is not published
	FirstWeek Week   // empty on 'other'
	Folded    int    // 'other' only: how many names are folded into the row
}

// SessionVersion is the Claude Code version one of a person's sessions ran, and when it started.
// It is read only for that person's own page, from their raw sessions (kept 90 days).
type SessionVersion struct {
	StartedAt int64 // unix seconds
	Version   string
}

// PersonWeek is one person's own week (rollup: person_week). It is the only read model that
// carries a pseudonym, and it is only ever read for the one person a /me token resolves to — no
// admin screen selects one. The fleet's week is FleetWeek: the same sums without the person.
type PersonWeek struct {
	Pseudonym          string
	Week               Week
	Sessions           int
	ActiveDays         int
	Turns              int
	InputTokens        int64
	OutputTokens       int64
	CacheReadTokens    int64
	CacheWriteTokens   int64
	CostUSD            float64
	CostEstimatedUSD   float64
	ToolCalls          int
	FailedCalls        int
	Loops              int
	Compactions        int
	PermissionWaitMS   int64
	ContextStartTokens int64
	Commits            int
	PRs                int
}

// FleetWeek is the whole fleet's week: person_week summed over the week, with the people count
// the sums cover. It is what the Overview's eight numbers and their 12-week sparklines are built
// from — the screen reads rollups, never raw rows.
type FleetWeek struct {
	Week             Week
	People           int // active people: person_week rows in the week, person sessions only
	Sessions         int
	Turns            int
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostUSD          float64
	CostEstimatedUSD float64
	ToolCalls        int
	FailedCalls      int
	Loops            int
	Compactions      int
	Commits          int
	PRs              int
	PermissionWaitMS int64 // time tool calls waited for a permission answer
}

// TeamWeek is one team's week (rollup: team_week). A team is a label on enrollments, never a
// directory; a row below the floor has no row on the screen at all (rollup.TeamFloor).
type TeamWeek struct {
	Week        Week
	Team        string
	Area        string // the team's area; "" when no member has one
	People      int
	Sessions    int
	CostUSD     float64
	ToolCalls   int
	FailedCalls int
	Loops       int
	Compactions int
}

// PersonPoint is one person's before/after pair on the two measures the comparison is read on:
// failed calls / 100 tool calls (primary) and cost / 100 tool calls (secondary). Points are
// anonymous dots: the artifact detail page draws them, never a person's row (UI.md: no person is
// a row).
type PersonPoint struct {
	FailedPer100Before float64
	FailedPer100After  float64
	CostPer100Before   float64
	CostPer100After    float64
}

// WindowVolumes are the counts behind one before/after comparison: the volume every rate was
// computed from (SPEC: a rate without its volume is not a metric). The estimated part of the cost
// is carried separately so the screen can name `cost_estimated` wherever money mixes.
type WindowVolumes struct {
	ToolCallsBefore  int
	ToolCallsAfter   int
	FailedBefore     int
	FailedAfter      int
	CostUSDBefore    float64
	CostUSDAfter     float64
	CostEstUSDBefore float64
	CostEstUSDAfter  float64
}

// BeforeAfter is one artifact's four weeks before a person's first use against the four weeks
// after it (the first-use week itself is excluded), same person (screen: Artifact detail; SPEC:
// Before/after). Points carry one dot per person; Median is the pooled median of those dots (the
// line they are read against); People is the number of dots; Volumes are the counts behind every
// rate. Before and After repeat the comparison as the two pooled measures with their volumes,
// which is the shape the measure tiles render. Before/after is not computed for a folded
// aggregate — the fold exists to keep small groups untraceable.
type BeforeAfter struct {
	Artifact string
	Kind     string
	People   int           // n people with data in both windows
	Points   []PersonPoint // one per person, anonymous
	Median   PersonPoint   // pooled median across the points
	Volumes  WindowVolumes // the counts every rate came from
	Before   []Metric      // primary + secondary pooled rates over the before window
	After    []Metric      // primary + secondary pooled rates over the after window
}

// SideSums are one person's sums on one side of a "Did it help?" comparison: their sessions,
// prompts, tool calls and failed calls there, their retry loops, compactions and starting context,
// and the cost. Unrecorded is true when a week on this side was rolled up before loops,
// compactions and starting context were kept per artifact: those three are then unknown.
type SideSums struct {
	Sessions    int
	Turns       int
	Calls       int
	Failed      int
	Loops       int
	Compactions int
	StartTokens int64
	CostUSD     float64
	Unrecorded  bool
}

// ChangeScope is the sessions a recorded change touched, as the store reads them: one artifact's
// (Kind and Name), one repository's (Repo: the sessions that committed there), or, with neither,
// every session (the organization's CLAUDE.md loads in all of them).
type ChangeScope struct {
	Kind, Name string
	Repo       string
}

// ChangeSides is one person's work around a change: the sessions it touched (In) and their other
// sessions in the same weeks (Out), in the weeks before the change and the weeks after. A scope of
// every session has no Out. It carries no pseudonym: the store returns one anonymous row per
// person.
type ChangeSides struct {
	InBefore, InAfter, OutBefore, OutAfter SideSums
}

// SessionSplit is one person's work over a span of weeks, split by whether a session used one
// artifact: the sessions that did (With), and the person's other sessions in the same weeks
// (Without). Only weeks with sessions of both kinds count. It carries no pseudonym: the store
// returns one anonymous row per person.
type SessionSplit struct {
	With, Without SideSums
	Weeks         int // the weeks that had sessions of both kinds
}

// Comparison is one measure over the two sides of a "Did it help?" panel, for the same people:
// Left is without (or before), Right with (or after). Each side holds one anonymous point per
// person, in the same order; LeftValue and RightValue are the two numbers the panel states (the
// middle person, or the pooled rate for a count too rare to have a middle); the sums over exactly
// the people compared are the volume.
type Comparison struct {
	Measure               string
	People                int
	Left, Right           []float64
	LeftValue, RightValue float64
	LeftSums, RightSums   SideSums
}

// DeliveryWeek is one repository's delivery in one week (rollup: delivery_week). Every rate on the
// Delivery screen is computed from these counts and shown with them; per repository, never per
// person.
type DeliveryWeek struct {
	Week             Week
	Repo             string
	Commits          int
	PROpened         int
	PRMerged         int
	MedianMergeHours float64
	Reverted         int
	ClaudeAssisted   int
	CostUSD          float64
	Sessions         int
	People           int  // distinct authors of the week's commits and PRs: the repo floor's count
	SpendPeople      int  // distinct people whose sessions are behind CostUSD: the spend's floor
	NoMedian         bool // a folded row: medians of several repositories do not combine
	// CostHidden: fewer than the floor are behind the spend, so CostUSD is withheld (0). Six
	// authors of whom one uses Claude Code would otherwise show that one person's spend.
	CostHidden bool
}

// EnrollmentSummary is the roster counts the Overview shows: who installed from this server, who
// sent data, who installed but sent nothing. No cost and no efficiency appear here, by design.
type EnrollmentSummary struct {
	Enrolled     int // everyone bound to this server
	Active       int // sent at least one session
	NoData       int // enrolled, sent nothing — counted here, never a team row
	Removed      int
	Teams        int // distinct team labels assigned
	EnrolledWeek int // enrolled count the week's NoData rate is read against
	JoinedWeek   int // people who enrolled during the week
}

// AreaWeek is one area's week (rollup: area_week): team_week one level up. Teams counts the team
// labels in the area, small ones included (a count names nothing). Below the floor an area has
// no row at all, like a team.
type AreaWeek struct {
	Week        Week
	Area        string
	Teams       int
	People      int
	Sessions    int
	CostUSD     float64
	ToolCalls   int
	FailedCalls int
	Loops       int
	Compactions int
}

// VersionWeek is the fleet's week on one Claude Code version (rollup: version_week). Every
// rate drawn from it carries its volume: cache share of input with requests, output per request
// with requests, file reads per edit with edits.
type VersionWeek struct {
	Week             Week
	Version          string
	People           int
	Sessions         int
	Requests         int
	InputTokens      int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	OutputTokens     int64
	ToolCalls        int
	FileReads        int
	Edits            int
}

// MCPSetWeek is one week's sessions that called one set of MCP servers (rollup: mcp_set_week).
// Servers is sorted and comma-joined; "" is the sessions that called none. StartP50 is the
// median of the tokens those sessions started with. NoMedian marks a row folded from several sets
// under the floor: medians do not add, so it carries none.
type MCPSetWeek struct {
	Week     Week
	Servers  string
	Sessions int
	People   int
	StartP50 int64
	NoMedian bool
}

// LoopWeek is one week's retry loops of one tool in one repository (rollup: loop_week).
// Repo is "" for sessions that committed nothing (repository unknown).
type LoopWeek struct {
	Week     Week
	Tool     string
	Repo     string
	Loops    int
	Sessions int
	People   int
}
