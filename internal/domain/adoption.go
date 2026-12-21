package domain

// Adoption read models: how an artifact moves from installed to loaded to used, and the raw-window
// series the Overview widgets chart. Every figure is a count of distinct people or an aggregate;
// no row names a person. The floor is applied in internal/app/rollup, never here.

// AdoptionStage is one artifact's funnel over a week range: people who had it in context
// (Installed), people who loaded it (Loaded), people who loaded it in two or more sessions
// (Repeat), and the four-week retention cohort.
type AdoptionStage struct {
	Artifact  string
	Kind      string
	IsOrg     bool
	IsBuiltin bool
	Installed int // people with the artifact in a session's context (skills, plugins)
	Loaded    int // people with at least one load
	Repeat    int // people with loads in two or more sessions
	Sessions  int
	Uses      int
	FirstWeek Week // first week anyone loaded it ("" when never loaded)
	Cohort    int  // people whose first load was four or more weeks ago
	Retained  int  // of Cohort, people who loaded it again in the last four weeks
}

// NewAdopters is how many people loaded an artifact for the first time in one week.
type NewAdopters struct {
	Artifact string
	Kind     string
	Week     Week
	Adopters int
}

// RolloutReach is one rollout row (Artifacts › Rollouts and changes) with the people who have loaded the
// artifact up to the selected week.
type RolloutReach struct {
	Artifact  string
	Kind      string
	ArrivedAt string
	Mode      string
	People    int
}

// DailyAmount is one name's turns and spend on one UTC day (Day is unix seconds / 86400).
type DailyAmount struct {
	Day     int64
	Name    string
	Turns   int
	CostUSD float64
}

// ToolStat is one tool name's calls, failures and permission waits in a window.
type ToolStat struct {
	Tool   string
	Calls  int
	Failed int
	Waited int   // calls that waited for a permission answer
	WaitMS int64 // total time those calls waited
}

// HeatCell is one UTC weekday (0 = Sunday) and hour: turns and distinct people.
type HeatCell struct {
	Weekday int
	Hour    int
	Turns   int
	People  int
}

// HookDay is one hook source's runs and time on one UTC day.
type HookDay struct {
	Day    int64
	Source string
	Runs   int
	MS     int64
	People int
}

// KindFunnel is one artifact kind's funnel in a week, in distinct people across every artifact of
// the kind: had one in context, loaded one, loaded one in two or more sessions, and loaded one in
// the four weeks before too (came back).
type KindFunnel struct {
	Kind      string
	Installed int
	Loaded    int
	Repeat    int
	Returning int
}

// TeamModelSpend is one team label's spend on one model in a window.
type TeamModelSpend struct {
	Team    string
	Model   string
	Turns   int
	CostUSD float64
}
