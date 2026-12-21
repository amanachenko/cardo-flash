package delivery

import "github.com/amanachenko/cardo-flash/internal/domain"

// Labels the Delivery screen is contracted to show (UI.md: Delivery; SPEC: Metrics rules).
const (
	// RevertNote is the honest caption beside the revert rate: the detector reads the PR title.
	RevertNote = "Revert detection from the PR title is approximate."
	// LabelUnpriced is shown instead of $0.00 when money is zero while tokens ran: the models
	// were not priced, the work was not free (SPEC: zero with tokens = "unpriced models").
	LabelUnpriced = "unpriced models"
	// CountsOnlyNote is the empty state when only Claude Code's counts exist (UI.md).
	CountsOnlyNote = "Counts from Claude Code; turn on a git adapter in Settings for per-commit detail."
	// TranscriptNote is the Delivery note when the per-repository rows come from Claude Code
	// transcripts (commits and PRs Claude Code made) rather than a git adapter.
	TranscriptNote = "Per repository from Claude Code: commits and PRs it made. Merges, time to merge and reverts need a git adapter in Settings."
)

// Measure is one rate or count as the screen shows it: the value, the volume it was computed
// from, and the two honest states — NotObserved ("not observed", never 0) and Estimated (money
// that mixes table-priced turns). Label carries the short human string a tile shows beside the
// number ("2 of 21 merged", "unpriced models").
type Measure struct {
	Name        string  `json:"name"`
	Value       float64 `json:"value"`
	Volume      float64 `json:"volume"`
	VolumeLabel string  `json:"volume_label"`
	Unit        string  `json:"unit"` // "count" | "usd" | "hours" | "share"
	NotObserved bool    `json:"not_observed"`
	Estimated   bool    `json:"estimated"`
	Label       string  `json:"label,omitempty"`
}

// Summary is the Delivery page's KPI strip — the same measures every row carries, at fleet level.
type Summary struct {
	Commits          Measure `json:"commits"`
	PROpened         Measure `json:"prs_opened"`
	PRMerged         Measure `json:"prs_merged"`
	MedianMergeHours Measure `json:"median_merge_hours"`
	RevertRate       Measure `json:"revert_rate"`
	CostPerCommit    Measure `json:"cost_per_commit"`
	ClaudeAssisted   Measure `json:"claude_assisted_share"`
	CountsOnly       bool    `json:"counts_only"`
	CountsOnlyNote   string  `json:"counts_only_note,omitempty"`
}

// Row is one repository's week. Trend is its 12-week commit sparkline.
type Row struct {
	Repo             string  `json:"repo"`
	Commits          Measure `json:"commits"`
	PROpened         Measure `json:"prs_opened"`
	PRMerged         Measure `json:"prs_merged"`
	MedianMergeHours Measure `json:"median_merge_hours"`
	RevertRate       Measure `json:"revert_rate"`
	CostPerCommit    Measure `json:"cost_per_commit"`
	ClaudeAssisted   Measure `json:"claude_assisted_share"`
	Trend            []int   `json:"trend,omitempty"`
}

// View is the whole Delivery response: the fleet summary, the per-repository rows, and the one
// caption the UI must not drop.
type View struct {
	Week       domain.Week `json:"week"`
	RevertNote string      `json:"revert_note"`
	Summary    Summary     `json:"summary"`
	Rows       []Row       `json:"rows"`
}
