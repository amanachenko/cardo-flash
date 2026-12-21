package ui

// The screen building blocks (UI.md, "Rules that shape every screen"). The templates draw them
// with the shared partials in web/templates/layout.html: "breakdown" and "stats".

// BreakdownTable is a breakdown drawn as a table: one row per group, a bar for its share, one
// number, and the volume behind it in a muted column (rule 3). Secondary facts go in a row's Tip,
// shown on hover, never as a sentence in the row.
type BreakdownTable struct {
	NameHead  string // "Area", "Tool and repository"
	ValueHead string // "Spend", "Used it"
	// ExtraHead names a second number beside the value ("Cache read"); empty draws no column.
	ExtraHead string
	// MoreHeads names further numbers, one column each, after the extra one ("Merged", "Median
	// merge"): a table whose rows each carry several measures, every one in its own cell.
	MoreHeads  []string
	VolumeHead string // "Tool calls"; empty draws no volume column
	Rows       []BreakdownRow
	// Empty is said instead of the table when no row reaches the floor ("No team at or above
	// the floor this week").
	Empty string
}

// BreakdownRow is one row of a BreakdownTable.
type BreakdownRow struct {
	Name   string
	Href   string // the row opens this page; empty for none
	Kind   string // a small muted label after the name ("org", "folded")
	Indent bool   // a team under its area (the area is the main group)
	Muted  bool   // "other" and folded rows: drawn quietly, at the bottom
	Bar    float64
	Value  string
	Delta  string   // "+3", "−12%"; empty for none
	Tone   string   // the delta's direction: "up" | "down" | ""
	Extra  string   // the ExtraHead column's cell
	More   []string // the MoreHeads columns' cells, in order
	Volume string
	Tip    string // on hover: the facts that are not the row's one number
}

// Stat is one number on its own: a caption, the value, and an optional line under it.
type Stat struct {
	Label string
	Value string
	Sub   string
	Tone  string // "good" | "warn" | "bad" | ""
}
