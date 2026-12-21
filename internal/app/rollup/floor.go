package rollup

import (
	"sort"
	"strconv"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// DefaultMinGroupSize is the floor (SPEC: Floor; settings key min_group_size): a home-grown
// artifact name shows only at >= 5 distinct people in the week, and a team row exists only at >= 5
// active people. Org artifacts and Claude Code built-ins are always named.
const DefaultMinGroupSize = 5

// MinAllowedGroupSize is the lowest floor the owner may set. It equals the default: the
// five-person minimum is a promise to the people measured, not a tunable (only the demo database,
// which holds invented or donated history, may go lower).
const MinAllowedGroupSize = 5

// Artifact scopes as the screen shows them: an origin pill and the floor's branches.
const (
	ScopeOrg     = "org"     // rolled out or matched by the org's artifact patterns
	ScopeBuiltin = "builtin" // one of Claude Code's own
	ScopeHome    = "home"    // everything the team made itself
	ScopeOther   = "other"   // the folded aggregate of below-floor home-grown names
)

// Scope classifies one artifact_week row for the pill and the floor. A name any load marked as
// builtin is Claude Code's own; a name the org owns is org; the rest is home-grown. The order is
// the floor's order: builtin and org are always named, only home-grown names can fold.
func Scope(row domain.ArtifactWeek) string {
	if row.IsBuiltin {
		return ScopeBuiltin
	}
	if row.IsOrg {
		return ScopeOrg
	}
	return ScopeHome
}

// Artifacts applies the floor to one week's artifact rows and returns the rows the Artifacts
// screen shows. The input carries every named group (a reader never hides data); the fold happens
// here so the floor is re-derivable at any min_group_size without a rebuild — the rollups publish
// named groups and 'other' stays an aggregate of them.
//
// The fold: below-floor home-grown names fold into one
// 'other' row whose people figure is the LARGEST folded group (never the union — the union would
// leak the size of the hidden set), whose uses and sessions are the summed aggregate, and whose
// kind reads "N artifacts". Order is the input's (people desc, name asc) with 'other' appended.
func Artifacts(rows []domain.ArtifactWeek, floor int) []domain.ArtifactRow {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	out := make([]domain.ArtifactRow, 0, len(rows)+1)
	folded := make([]domain.ArtifactWeek, 0, len(rows))
	for _, r := range rows {
		scope := Scope(r)
		if scope == ScopeHome && r.People < floor {
			folded = append(folded, r)
			continue
		}
		out = append(out, domain.ArtifactRow{
			Week: r.Week, Artifact: r.Artifact, Kind: r.Kind, Scope: scope,
			People: r.People, Sessions: r.Sessions, Uses: r.Uses, Teams: r.Teams,
			FirstWeek: r.FirstWeek,
		})
	}
	if len(folded) == 0 {
		return out
	}
	other := domain.ArtifactRow{
		Week: folded[0].Week, Artifact: ScopeOther, Kind: "", Scope: ScopeOther,
		Folded: len(folded),
	}
	for _, f := range folded {
		if f.People > other.People {
			other.People = f.People // the largest folded group, never the union
		}
		other.Sessions += f.Sessions // the summed aggregate, as the screen labels it
		other.Uses += f.Uses
	}
	return append(out, other)
}

// Teams applies the team floor: a team row exists only at >= floor active people in the week.
// Below the floor there is no row at all — a small team is not folded into an aggregate, it is
// simply not named.
func Teams(rows []domain.TeamWeek, floor int) []domain.TeamWeek {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	out := make([]domain.TeamWeek, 0, len(rows))
	for _, r := range rows {
		if r.People < floor {
			continue
		}
		out = append(out, r)
	}
	return out
}

// NamedByUse reports whether a name may be shown beside a count of the people who used it. Org
// and built-in names always may; a home-grown name only when at least floor people loaded it.
// Adoption keeps a home-grown row named when installed OR loaded people reach the floor, so a
// screen that shows loaded people must also pass this check, or a skill installed for five and
// loaded by three is named with a 3 beside it.
func NamedByUse(scope string, loaded, floor int) bool {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	return scope != ScopeHome || loaded >= floor
}

// DeniedTools is the top denied tools a page may name: a tool fewer than floor people had denied
// folds into one "other (below N people)" row at the end, as hook names do, since an MCP tool
// names its server and a home-grown server can identify the one person who runs it. At most top
// tools are named; the rest are dropped.
func DeniedTools(rows []domain.NamedCount, floor, top int) []domain.NamedCount {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	var out []domain.NamedCount
	other := domain.NamedCount{Name: "other (below " + strconv.Itoa(floor) + " people)"}
	for _, r := range rows {
		if r.People < floor {
			other.Count += r.Count
			continue
		}
		if len(out) < top {
			out = append(out, r)
		}
	}
	if other.Count > 0 {
		out = append(out, other)
	}
	return out
}

// Areas applies the floor to area rows exactly as Teams does to team rows: below the floor an
// area has no row at all.
func Areas(rows []domain.AreaWeek, floor int) []domain.AreaWeek {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	out := make([]domain.AreaWeek, 0, len(rows))
	for _, r := range rows {
		if r.People >= floor {
			out = append(out, r)
		}
	}
	return out
}

// OtherVersions is the folded row of every Claude Code version fewer than floor people ran.
const OtherVersions = "other versions"

// Versions applies the floor to version rows, week by week: a version fewer than floor people
// ran that week folds into one OtherVersions row per week (counts summed, people the largest
// folded group, never the union). Order within a week is the input's, 'other' last.
func Versions(rows []domain.VersionWeek, floor int) []domain.VersionWeek {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	out := make([]domain.VersionWeek, 0, len(rows))
	other := map[domain.Week]*domain.VersionWeek{}
	var order []domain.Week
	flush := func(w domain.Week) {
		if o := other[w]; o != nil {
			out = append(out, *o)
			delete(other, w)
		}
	}
	for i, r := range rows {
		if i > 0 && rows[i-1].Week != r.Week {
			flush(rows[i-1].Week)
		}
		if r.People >= floor {
			out = append(out, r)
			continue
		}
		o := other[r.Week]
		if o == nil {
			o = &domain.VersionWeek{Week: r.Week, Version: OtherVersions}
			other[r.Week] = o
			order = append(order, r.Week)
		}
		o.People = max(o.People, r.People)
		o.Sessions += r.Sessions
		o.Requests += r.Requests
		o.InputTokens += r.InputTokens
		o.CacheReadTokens += r.CacheReadTokens
		o.CacheWriteTokens += r.CacheWriteTokens
		o.OutputTokens += r.OutputTokens
		o.ToolCalls += r.ToolCalls
		o.FileReads += r.FileReads
		o.Edits += r.Edits
	}
	for _, w := range order {
		flush(w)
	}
	return out
}

// scopeOf classifies an adoption row the way Scope classifies a reach row.
func scopeOf(isOrg, isBuiltin bool) string {
	return Scope(domain.ArtifactWeek{IsOrg: isOrg, IsBuiltin: isBuiltin})
}

// AdoptionScope is the scope pill of one funnel row.
func AdoptionScope(a domain.AdoptionStage) string { return scopeOf(a.IsOrg, a.IsBuiltin) }

// Adoption applies the floor to one range's funnel rows. A home-grown name stays named only when
// the larger of its installed and loaded people reaches the floor; the rest fold into one
// 'other' row. Like Artifacts, every people figure of 'other' is the LARGEST folded group's
// (never the union), sessions and uses are the summed aggregate, and folded is the name count.
func Adoption(rows []domain.AdoptionStage, floor int) (named []domain.AdoptionStage, other domain.AdoptionStage, folded int) {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	other = domain.AdoptionStage{Artifact: ScopeOther}
	for _, r := range rows {
		if scopeOf(r.IsOrg, r.IsBuiltin) == ScopeHome && max(r.Installed, r.Loaded) < floor {
			folded++
			other.Installed = max(other.Installed, r.Installed)
			other.Loaded = max(other.Loaded, r.Loaded)
			other.Repeat = max(other.Repeat, r.Repeat)
			other.Cohort = max(other.Cohort, r.Cohort)
			other.Retained = max(other.Retained, r.Retained)
			other.Sessions += r.Sessions
			other.Uses += r.Uses
			continue
		}
		named = append(named, r)
	}
	return named, other, folded
}

// NewAdopters applies the same floor to weekly first loads: a name kept by Adoption keeps its
// weeks; every folded name's weeks fold into 'other', each week the largest folded count.
func NewAdopters(rows []domain.NewAdopters, named []domain.AdoptionStage) []domain.NewAdopters {
	keep := make(map[string]bool, len(named))
	for _, n := range named {
		keep[n.Kind+"\x00"+n.Artifact] = true
	}
	out := make([]domain.NewAdopters, 0, len(rows))
	other := map[domain.Week]int{}
	var weeks []domain.Week
	for _, r := range rows {
		if keep[r.Kind+"\x00"+r.Artifact] {
			out = append(out, r)
			continue
		}
		if _, ok := other[r.Week]; !ok {
			weeks = append(weeks, r.Week)
		}
		other[r.Week] = max(other[r.Week], r.Adopters)
	}
	sortWeeks(weeks)
	for _, w := range weeks {
		out = append(out, domain.NewAdopters{Artifact: ScopeOther, Week: w, Adopters: other[w]})
	}
	return out
}

// OtherRepos is the folded row of every repository fewer than floor people worked in.
const OtherRepos = "other repositories"

// FloorOf parses a stored min_group_size. Anything unparsable or below the lowest allowed floor
// reads as the default, on every database: a demo built from imported sessions holds real
// people's history, so it gets the same five-person minimum as live. One parser, so the screens
// and the Delivery use case read the same floor.
func FloorOf(value string) int {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < MinAllowedGroupSize {
		return DefaultMinGroupSize
	}
	return n
}

// Repos applies the floor to one week's delivery rows (P0-3). A repository is named only when at
// least floor distinct people authored its commits and PRs that week; the rest fold into one
// OtherRepos row whose counts and spend are summed and whose people figure is the largest folded
// repository's (never the union). The fleet row (Repo "") passes through untouched. A row with
// no recorded people (an older rollup) folds: unknown is not "five or more".
//
// A repository's spend has a floor of its own: it comes only from the authors who use Claude
// Code, and six authors of whom one does would show that one person's spend. Below the floor of
// people behind it, CostUSD is withheld (0, CostHidden). The folded row's spend counts the
// largest folded repository's people behind it, never the union.
func Repos(rows []domain.DeliveryWeek, floor int) []domain.DeliveryWeek {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	hide := func(r domain.DeliveryWeek) domain.DeliveryWeek {
		if r.Repo != "" && r.SpendPeople < floor {
			r.CostUSD, r.CostHidden = 0, true
		}
		return r
	}
	out := make([]domain.DeliveryWeek, 0, len(rows))
	var other *domain.DeliveryWeek
	for _, r := range rows {
		if r.Repo == "" || r.People >= floor {
			out = append(out, hide(r))
			continue
		}
		if other == nil {
			other = &domain.DeliveryWeek{Week: r.Week, Repo: OtherRepos, NoMedian: true}
		}
		other.Commits += r.Commits
		other.PROpened += r.PROpened
		other.PRMerged += r.PRMerged
		other.Reverted += r.Reverted
		other.ClaudeAssisted += r.ClaudeAssisted
		other.CostUSD += r.CostUSD
		other.Sessions += r.Sessions
		other.People = max(other.People, r.People)
		other.SpendPeople = max(other.SpendPeople, r.SpendPeople)
	}
	if other != nil {
		out = append(out, hide(*other))
	}
	return out
}

// OtherSets is the row MCPSets folds sets under the floor into.
const OtherSets = "other sets"

// MCPSets applies the floor to MCP-set rows week by week: a set fewer than floor people
// called that week folds into one OtherSets row per week, sessions summed, people the largest
// folded set (never the union), and no median: medians do not add. Input order is kept within a
// week, 'other' last.
func MCPSets(rows []domain.MCPSetWeek, floor int) []domain.MCPSetWeek {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	out := make([]domain.MCPSetWeek, 0, len(rows))
	var other *domain.MCPSetWeek
	flush := func() {
		if other != nil {
			out = append(out, *other)
			other = nil
		}
	}
	for i, r := range rows {
		if i > 0 && rows[i-1].Week != r.Week {
			flush()
		}
		if r.People >= floor {
			out = append(out, r)
			continue
		}
		if other == nil {
			other = &domain.MCPSetWeek{Week: r.Week, Servers: OtherSets, NoMedian: true}
		}
		other.Sessions += r.Sessions
		other.People = max(other.People, r.People)
	}
	flush()
	return out
}

// RepoUnknown is how a loop row with no repository reads: the session committed nothing.
const RepoUnknown = "repository unknown"

// OtherTools is the row a home-grown tool fewer than floor people hit folds into.
const OtherTools = "other tools"

// Loops applies the floor to one week's loop rows. A repository is named only when it is in
// named (the repositories the P0-3 rule names: floor or more people work in them); any other
// repository reads OtherRepos. An MCP tool (a home-grown name) fewer than floor people hit reads
// OtherTools; Claude Code's own tools keep their names. Rows that fold together sum loops and
// sessions; people is the largest folded row (never the union). Most loops first.
func Loops(rows []domain.LoopWeek, named map[string]bool, floor int) []domain.LoopWeek {
	if floor < 1 {
		floor = DefaultMinGroupSize
	}
	type key struct{ tool, repo string }
	idx := map[key]int{}
	var out []domain.LoopWeek
	for _, r := range rows {
		k := key{r.Tool, r.Repo}
		switch {
		case r.Repo == "":
			k.repo = RepoUnknown
		case !named[r.Repo]:
			k.repo = OtherRepos
		}
		if strings.HasPrefix(r.Tool, "mcp__") && r.People < floor {
			k.tool = OtherTools
		}
		i, ok := idx[k]
		if !ok {
			idx[k] = len(out)
			out = append(out, domain.LoopWeek{Week: r.Week, Tool: k.tool, Repo: k.repo})
			i = len(out) - 1
		}
		out[i].Loops += r.Loops
		out[i].Sessions += r.Sessions
		out[i].People = max(out[i].People, r.People)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Loops > out[j].Loops })
	return out
}
