package mcp

// Typed tool outputs. Each one is a projection of a view model the screens and the JSON API
// already build (internal/app/ui, internal/app/delivery): the floor and the 'other' fold were
// applied by the builder before the projection runs, and nothing here adds a row the builder
// did not produce. Presentation-only fields (icons, colours, hrefs, sort heads) are dropped and
// HTML fragments are flattened to plain text.

import (
	"html"
	"regexp"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

var tagRE = regexp.MustCompile(`<[^>]*>`)

// plain flattens an HTML fragment to text: tags dropped, entities decoded, space collapsed.
func plain(h ui.HTML) string {
	s := html.UnescapeString(tagRE.ReplaceAllString(string(h), ""))
	return strings.Join(strings.Fields(s), " ")
}

// MeasureOut is one Overview number with its volume and honest states.
type MeasureOut struct {
	Key         string    `json:"key"`
	Label       string    `json:"label"`
	Definition  string    `json:"definition"`
	Value       float64   `json:"value"`
	ValueText   string    `json:"value_text"`
	Unit        string    `json:"unit"`
	Volume      float64   `json:"volume"`
	VolumeLabel string    `json:"volume_label"`
	VolumeText  string    `json:"volume_text"`
	NotObserved bool      `json:"not_observed"`
	Estimated   bool      `json:"estimated"`
	Unpriced    bool      `json:"unpriced"`
	Delta       string    `json:"delta"`
	DeltaGood   bool      `json:"delta_good"`
	DeltaBad    bool      `json:"delta_bad"`
	Trend12w    []float64 `json:"trend_12w"`
}

func measureOut(m ui.Measure) MeasureOut {
	return MeasureOut{
		Key: m.Key, Label: m.Label, Definition: m.Sub, Value: m.Value, ValueText: m.ValueText,
		Unit: m.Unit, Volume: m.Volume, VolumeLabel: m.VolumeLabel, VolumeText: plain(m.Vol),
		NotObserved: m.NotObserved, Estimated: m.Estimated, Unpriced: m.Unpriced,
		Delta: m.DeltaText, DeltaGood: m.DeltaGood, DeltaBad: m.DeltaBad, Trend12w: nonNil(m.Trend),
	}
}

// InsightOut is one derived reading on top of the numbers.
type InsightOut struct {
	Tone    string `json:"tone"`
	Title   string `json:"title"`
	Text    string `json:"text"`
	Measure string `json:"measure"`
}

// ArtifactOut is one Artifacts row as the floor leaves it. Name is "other" on the fold.
type ArtifactOut struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Scope     string    `json:"scope"`
	ScopeText string    `json:"scope_text"`
	FirstWeek string    `json:"first_week"`
	People    int       `json:"people"`
	Share     string    `json:"share_of_active"`
	Uses      int       `json:"uses"`
	Trend12w  []float64 `json:"trend_12w"`
	IsOther   bool      `json:"is_other"`
	Folded    int       `json:"folded_names"`
	Dead      bool      `json:"dead"`
}

func artifactOut(r ui.ArtifactRow) ArtifactOut {
	return ArtifactOut{
		Name: r.Name, Kind: r.Kind, Scope: r.Scope, ScopeText: r.ScopeText, FirstWeek: r.First,
		People: r.People, Share: r.Share, Uses: r.Uses, Trend12w: nonNil(r.Trend),
		IsOther: r.IsOther, Folded: r.Folded, Dead: r.Dead,
	}
}

// ChangeOut is one row of the overview's change columns.
type ChangeOut struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Right string `json:"value"`
	Sub   string `json:"detail"`
}

// ChangedOut is what spread, what went quiet, and who joined.
type ChangedOut struct {
	Spread      []ChangeOut `json:"spread"`
	SpreadNote  string      `json:"spread_note"`
	Quiet       []ChangeOut `json:"quiet"`
	QuietNote   string      `json:"quiet_note"`
	Enrolled    []ChangeOut `json:"enrolled"`
	EnrollTotal string      `json:"enroll_total"`
}

func changes(rows []ui.ChangeRow) []ChangeOut {
	out := make([]ChangeOut, 0, len(rows))
	for _, r := range rows {
		out = append(out, ChangeOut{Name: r.Name, Kind: r.Kind, Right: r.Right, Sub: r.Sub})
	}
	return out
}

// KVOut is a plain key/value line.
type KVOut struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// HealthOut is the data-as-of line and the health rows.
type HealthOut struct {
	DataAsOf string  `json:"data_as_of"`
	Volume   string  `json:"volume"`
	Rows     []KVOut `json:"rows"`
}

// OverviewOut is the first screen: eight numbers, readings, top artifacts, changes, health.
type OverviewOut struct {
	Week         domain.Week   `json:"week"`
	WeekLabel    string        `json:"week_label"`
	WeekDates    string        `json:"week_dates"`
	Summary      string        `json:"summary"`
	Empty        bool          `json:"empty"`
	Deltas       []string      `json:"deltas"`
	Insights     []InsightOut  `json:"insights"`
	Measures     []MeasureOut  `json:"measures"`
	TopArtifacts []ArtifactOut `json:"top_artifacts"`
	Changed      ChangedOut    `json:"changed"`
	Health       HealthOut     `json:"health"`
}

func overviewOut(v ui.Overview) OverviewOut {
	o := OverviewOut{
		Week: v.Week, WeekLabel: v.WeekLabel, WeekDates: v.WeekDates, Summary: plain(v.Sub),
		Empty: v.Empty, Deltas: []string{}, Insights: []InsightOut{}, Measures: []MeasureOut{},
		TopArtifacts: []ArtifactOut{},
		Changed: ChangedOut{
			Spread: changes(v.Changed.Spread), SpreadNote: v.Changed.SpreadNote,
			Quiet: changes(v.Changed.Quiet), QuietNote: v.Changed.QuietNote,
			Enrolled: changes(v.Changed.Enrolled), EnrollTotal: v.Changed.EnrollTotal,
		},
		Health: HealthOut{DataAsOf: v.Health.DataAsOf, Volume: v.Health.Volume, Rows: []KVOut{}},
	}
	for _, d := range v.Deltas {
		o.Deltas = append(o.Deltas, d.Text)
	}
	for _, i := range v.Insights {
		o.Insights = append(o.Insights, InsightOut{Tone: i.Tone, Title: i.Title, Text: i.Text, Measure: i.Measure})
	}
	for _, m := range v.Measures {
		o.Measures = append(o.Measures, measureOut(m))
	}
	for _, r := range v.Top {
		o.TopArtifacts = append(o.TopArtifacts, artifactOut(r))
	}
	for _, h := range v.Health.Rows {
		o.Health.Rows = append(o.Health.Rows, KVOut{Key: h.Key, Value: plain(h.Value)})
	}
	return o
}

// BarOut is one bar of a breakdown or chart.
type BarOut struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

func bars(items []ui.BarItem) []BarOut {
	out := make([]BarOut, 0, len(items))
	for _, b := range items {
		out = append(out, BarOut{Label: b.Label, Value: b.Value})
	}
	return out
}

// SeriesOut is a weekly line: labels and values, one per week.
type SeriesOut struct {
	Unit   string    `json:"unit"`
	Labels []string  `json:"labels"`
	Values []float64 `json:"values"`
	Median *float64  `json:"median,omitempty"`
}

func series(c ui.LineChart) SeriesOut {
	labels := c.Labels
	if labels == nil {
		labels = []string{}
	}
	return SeriesOut{Unit: c.Unit, Labels: labels, Values: nonNil(c.Values), Median: c.Ref}
}

// BreakdownOut explains a number: the rows behind it, after the floor.
type BreakdownOut struct {
	Title string   `json:"title"`
	Hint  string   `json:"hint"`
	Items []BarOut `json:"items"`
	Note  string   `json:"note"`
}

// TableOut is a plain table.
type TableOut struct {
	Title string     `json:"title"`
	Cols  []string   `json:"columns"`
	Rows  [][]string `json:"rows"`
}

// MeasureDetailOut is one measure's page: the 12-week line, the reading and the breakdown.
type MeasureDetailOut struct {
	Week      domain.Week   `json:"week"`
	Key       string        `json:"key"`
	Title     string        `json:"title"`
	Meta      string        `json:"meta"`
	Series    SeriesOut     `json:"series_12w"`
	SeriesTip string        `json:"series_hint"`
	Reading   string        `json:"reading"`
	Breakdown *BreakdownOut `json:"breakdown,omitempty"`
	Tables    []TableOut    `json:"tables"`
	Notes     []string      `json:"notes"`
}

func measureDetailOut(v ui.MeasureDetail) MeasureDetailOut {
	o := MeasureDetailOut{
		Week: v.Week, Key: v.Key, Title: v.Title, Meta: plain(v.Meta), Series: series(v.Chart),
		SeriesTip: v.ChartHint, Reading: v.Reading, Tables: []TableOut{}, Notes: []string{},
	}
	if v.Breakdown != nil {
		o.Breakdown = &BreakdownOut{Title: v.Breakdown.Title, Hint: v.Breakdown.Hint, Items: bars(v.Breakdown.Items), Note: v.Breakdown.Note}
	}
	for _, t := range v.Tables {
		tt := TableOut{Title: t.Title, Cols: t.Cols, Rows: [][]string{}}
		if tt.Cols == nil {
			tt.Cols = []string{}
		}
		for _, r := range t.Rows {
			row := make([]string, 0, len(r))
			for _, c := range r {
				row = append(row, plain(c))
			}
			tt.Rows = append(tt.Rows, row)
		}
		o.Tables = append(o.Tables, tt)
	}
	for _, n := range v.Notes {
		o.Notes = append(o.Notes, plain(n))
	}
	return o
}

// SpendOut is the spend page and the cost-per-commit page side by side.
type SpendOut struct {
	Spend         MeasureDetailOut `json:"spend"`
	CostPerCommit MeasureDetailOut `json:"cost_per_commit"`
}

// WorkflowOut is the friction measures: failed calls and retry loops + compactions.
type WorkflowOut struct {
	FailedCalls MeasureDetailOut `json:"failed_calls_per_100"`
	Loops       MeasureDetailOut `json:"loops_compactions_per_100_sessions"`
}

// ArtifactsOut is the Artifacts screen.
type ArtifactsOut struct {
	Week      domain.Week   `json:"week"`
	Filter    string        `json:"filter"`
	Kind      string        `json:"kind,omitempty"`
	Rows      []ArtifactOut `json:"rows"`
	TopChart  []BarOut      `json:"top_by_people"`
	ChartNote string        `json:"chart_note"`
	Note      string        `json:"note"`
}

// ReachOut is one week of an artifact's reach.
type ReachOut struct {
	Week   string `json:"week"`
	Dates  string `json:"dates"`
	People int    `json:"people"`
	Share  string `json:"share_of_active"`
	Volume string `json:"volume"`
	First  bool   `json:"first_week"`
}

// BAPanelOut is one before/after measure: each person a value, no names.
type BAPanelOut struct {
	Title        string    `json:"title"`
	Label        string    `json:"label"`
	Before       []float64 `json:"before"`
	After        []float64 `json:"after"`
	MedianBefore float64   `json:"median_before"`
	MedianAfter  float64   `json:"median_after"`
	Note         string    `json:"note"`
}

// BeforeAfterOut is the before/after comparison (direction, not proof).
type BeforeAfterOut struct {
	N         int        `json:"n_people"`
	Caption   string     `json:"caption"`
	Empty     string     `json:"empty,omitempty"`
	Primary   BAPanelOut `json:"primary"`
	Secondary BAPanelOut `json:"secondary"`
}

func baPanel(p ui.BAPanel) BAPanelOut {
	return BAPanelOut{Title: p.Title, Label: p.Dots.Label, Before: nonNil(p.Dots.Before), After: nonNil(p.Dots.After),
		MedianBefore: p.Dots.MedB, MedianAfter: p.Dots.MedA, Note: plain(p.Note)}
}

// ArtifactDetailOut is one artifact's page, or the 'other' aggregate when it is below the floor.
type ArtifactDetailOut struct {
	Week        domain.Week     `json:"week"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	ScopeText   string          `json:"scope_text"`
	FirstWeek   string          `json:"first_week"`
	Summary     string          `json:"summary"`
	Aggregate   bool            `json:"aggregate"`
	NotFound    bool            `json:"not_found"`
	Reach       SeriesOut       `json:"reach_12w"`
	ReachRows   []ReachOut      `json:"reach_rows"`
	ReachEmpty  string          `json:"reach_empty,omitempty"`
	BeforeAfter *BeforeAfterOut `json:"before_after,omitempty"`
	DidItHelp   *HelpOut        `json:"did_it_help,omitempty"`
	Volumes     []KVOut         `json:"volumes"`
	Note        string          `json:"note"`
}

// HelpOut is the artifact page's "Did it help?" panel: the same people with and without the
// artifact in the same weeks, or before and after for an instructions file. It states the two
// numbers and how they were made; it never says whether the difference is enough.
type HelpOut struct {
	Mode     string `json:"mode"` // "with" | "before"
	Headline string `json:"headline,omitempty"`
	Who      string `json:"who,omitempty"`
	Change   string `json:"change,omitempty"`
	Volume   string `json:"volume,omitempty"`
	Method   string `json:"method"`
	Warning  string `json:"warning,omitempty"`
	Empty    string `json:"empty,omitempty"`
	People   int    `json:"people"`
	// Unseen: the rollout says its purpose is something Cardo Flash does not measure, so no measure
	// is main. Measures lists every measure, the main one first; the fields above repeat it.
	Unseen   bool             `json:"unseen,omitempty"`
	Measures []HelpMeasureOut `json:"measures,omitempty"`
}

// HelpMeasureOut is one measure of "Did it help?": failed calls, retry loops, compactions, cost
// per prompt, or starting context (before/after only).
type HelpMeasureOut struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Main     bool   `json:"main,omitempty"`
	Headline string `json:"headline,omitempty"`
	Who      string `json:"who,omitempty"`
	Change   string `json:"change,omitempty"`
	Volume   string `json:"volume,omitempty"`
	How      string `json:"how"`
	Empty    string `json:"empty,omitempty"`
}

func artifactDetailOut(v ui.ArtifactDetail) ArtifactDetailOut {
	o := ArtifactDetailOut{
		Week: v.Week, Name: v.Name, Kind: v.Kind, ScopeText: v.ScopeText, FirstWeek: v.FirstWeek,
		Summary: plain(v.Sub), Aggregate: v.Aggregate, NotFound: v.NotFound, Reach: series(v.Reach),
		ReachRows: []ReachOut{}, ReachEmpty: v.ReachEmpty, Volumes: []KVOut{}, Note: plain(v.Note),
	}
	for _, r := range v.ReachRows {
		o.ReachRows = append(o.ReachRows, ReachOut{Week: r.Week, Dates: r.Dates, People: r.People, Share: r.Share, Volume: r.Volume, First: r.First})
	}
	if !v.NotFound {
		o.BeforeAfter = &BeforeAfterOut{N: v.BA.N, Caption: v.BA.Caption, Empty: v.BA.Empty,
			Primary: baPanel(v.BA.Primary), Secondary: baPanel(v.BA.Secondary)}
	}
	if h := v.Help; h.Mode != "" {
		o.DidItHelp = &HelpOut{Mode: h.Mode, Headline: plain(h.Headline), Who: h.Sub, Change: h.Change,
			Volume: plain(h.Volume), Method: h.Method, Warning: h.Warning, Empty: h.Empty, People: h.N, Unseen: h.Unseen}
		for _, m := range h.Measures {
			o.DidItHelp.Measures = append(o.DidItHelp.Measures, HelpMeasureOut{Key: m.Key, Label: m.Label, Main: m.Main,
				Headline: plain(m.Headline), Who: m.Sub, Change: m.Change, Volume: plain(m.Volume), How: m.How, Empty: m.Empty})
		}
	}
	for _, kv := range v.Volumes {
		o.Volumes = append(o.Volumes, KVOut{Key: kv.Key, Value: plain(kv.Val)})
	}
	return o
}

// TeamOut is one team row that cleared the floor.
type TeamOut struct {
	Team   string `json:"team"`
	People int    `json:"people"`
}

// TeamsOut is team people counts after the floor (a team below it has no row) plus the roster
// counts. No pseudonym ever appears here.
type TeamsOut struct {
	Week          domain.Week `json:"week"`
	Floor         int         `json:"floor"`
	Teams         []TeamOut   `json:"teams"`
	Enrolled      int         `json:"enrolled"`
	Active        int         `json:"active"`
	NoData        int         `json:"no_data"`
	TeamsAssigned int         `json:"team_labels_assigned"`
	Notes         []string    `json:"notes"`
}

// EnrollmentOut is the roster counts: who enrolled, who is active, who sent nothing.
type EnrollmentOut struct {
	Week         domain.Week `json:"week"`
	Enrolled     int         `json:"enrolled"`
	Active       int         `json:"active"`
	NoData       int         `json:"no_data"`
	Removed      int         `json:"removed"`
	Teams        int         `json:"team_labels_assigned"`
	EnrolledWeek int         `json:"enrolled_this_week"`
}

// RolloutOut is one rollout row (Artifacts › Rollouts and changes).
type RolloutOut struct {
	Artifact string `json:"artifact"`
	Kind     string `json:"kind"`
	Arrived  string `json:"arrived_at"`
	Mode     string `json:"mode"`
	Note     string `json:"note"`
	Goal     string `json:"goal,omitempty"` // what "Did it help?" reads it for; empty: by kind
}

// RolloutsOut wraps the rollout table (a tool output is an object).
type RolloutsOut struct {
	Rollouts []RolloutOut `json:"rollouts"`
}

// SettingsOut is the non-secret tunables. Secrets are reported as set/unset only.
type SettingsOut struct {
	Version       string `json:"version"`
	PublicURL     string `json:"public_url"`
	MinGroupSize  int    `json:"min_group_size"`
	RetentionDays string `json:"retention_days"`
	OrgArtifacts  string `json:"org_artifacts"`
	PricingSource string `json:"pricing_source"`
	GitProvider   string `json:"git_provider"`
	GitRepos      string `json:"git_repos"`
	GitLastSync   string `json:"git_last_sync_at"`
	GitTokenSet   bool   `json:"git_token_set"`
}

func nonNil(v []float64) []float64 {
	if v == nil {
		return []float64{}
	}
	return v
}
