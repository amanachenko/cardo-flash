package ui

// Team rows for the operational screens. A team is the only "who" the screens may name, and only
// at or above the floor: a smaller team has no row, and the screens say how many were left out.

import (
	"context"
	"fmt"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// TeamReader is implemented by stores that can split a week by team.
type TeamReader interface {
	TeamFacts(ctx context.Context, week domain.Week) ([]domain.TeamFacts, error)
	TeamAdoption(ctx context.Context, week domain.Week, artifact, kind string) ([]domain.TeamAdoption, error)
}

// AreaFactsReader is implemented by stores that can split a week by area. The figures are
// TeamFacts and TeamAdoption with the area in the Team field.
type AreaFactsReader interface {
	AreaFacts(ctx context.Context, week domain.Week) ([]domain.TeamFacts, error)
	AreaAdoption(ctx context.Context, week domain.Week, artifact, kind string) ([]domain.TeamAdoption, error)
}

// teamFacts returns the week's teams and last week's, every group as the store has it, the
// unnamed group of people with no team included. The caller applies the floor (shownGroups),
// because what may be shown depends on what else the page shows. ok is false when the store
// cannot split by team.
func teamFacts(ctx context.Context, f Fetcher, week domain.Week) (cur []domain.TeamFacts, prev map[string]domain.TeamFacts, ok bool) {
	tr, isTR := f.(TeamReader)
	if !isTR {
		return nil, nil, false
	}
	return groupFactsOf(ctx, tr.TeamFacts, week)
}

// areaFacts is teamFacts per area. ok is false when nobody has an area.
func areaFacts(ctx context.Context, f Fetcher, week domain.Week) (cur []domain.TeamFacts, prev map[string]domain.TeamFacts, ok bool) {
	ar, isAR := f.(AreaFactsReader)
	if !isAR {
		return nil, nil, false
	}
	cur, prev, ok = groupFactsOf(ctx, ar.AreaFacts, week)
	named := false
	for _, a := range cur {
		named = named || a.Team != ""
	}
	if !ok || !named {
		return nil, nil, false // nobody has an area: the screens stay split by team
	}
	return cur, prev, true
}

// groupFactsOf reads one week's groups and last week's.
func groupFactsOf(ctx context.Context, read func(context.Context, domain.Week) ([]domain.TeamFacts, error), week domain.Week) (cur []domain.TeamFacts, prev map[string]domain.TeamFacts, ok bool) {
	// Last week is read beside this one: the two reads are independent.
	var ps []domain.TeamFacts
	var perr error
	done := make(chan struct{})
	pw, pwErr := rollup.AddWeeks(week, -1)
	go func() {
		defer close(done)
		if pwErr == nil {
			ps, perr = read(ctx, pw)
		}
	}()
	cur, err := read(ctx, week)
	<-done
	if err != nil {
		return nil, nil, false
	}
	prev = map[string]domain.TeamFacts{}
	if pwErr == nil && perr == nil {
		for _, t := range ps {
			prev[t.Team] = t
		}
	}
	return cur, prev, true
}

// shownBy decides which teams and areas a page may show: the floor, and the complementary
// suppression that keeps any total minus the shown groups, and any area minus its shown teams,
// at nobody or at least the floor (rollup.Shown). The total is every team's people, the unnamed
// group's included. Without areas, only teams are decided.
func shownBy(teams, areas []rollup.Group, fl int) (teamOn, areaOn map[string]bool) {
	total := 0
	for _, t := range teams {
		total += t.People
	}
	if len(areas) == 0 {
		return rollup.Shown(teams, total, fl), map[string]bool{}
	}
	areaOn, teamOn = rollup.ShownNested(areas, teams, total, fl)
	return teamOn, areaOn
}

// factGroups turns facts into groups for shownBy; areaOf places each team in its area.
func factGroups(facts []domain.TeamFacts, areaOf map[string]string) []rollup.Group {
	out := make([]rollup.Group, 0, len(facts))
	for _, t := range facts {
		out = append(out, rollup.Group{Name: t.Team, Parent: areaOf[t.Team], People: t.People})
	}
	return out
}

// keepFacts is the facts of the groups on, in their order.
func keepFacts(facts []domain.TeamFacts, on map[string]bool) []domain.TeamFacts {
	var out []domain.TeamFacts
	for _, t := range facts {
		if on[t.Team] {
			out = append(out, t)
		}
	}
	return out
}

// hiddenNamed counts the named groups not on: the people with no team are not a group the page
// would name.
func hiddenNamed(names []string, on map[string]bool) int {
	n := 0
	for _, name := range names {
		if name != "" && !on[name] {
			n++
		}
	}
	return n
}

func factNames(facts []domain.TeamFacts) []string {
	out := make([]string, 0, len(facts))
	for _, t := range facts {
		out = append(out, t.Team)
	}
	return out
}

func factList(m map[string]domain.TeamFacts) []domain.TeamFacts {
	out := make([]domain.TeamFacts, 0, len(m))
	for _, t := range m {
		out = append(out, t)
	}
	return out
}

// areaOf maps each team to its area for the week (team_week.area). Empty without areas.
func areaOf(ctx context.Context, f Fetcher, week domain.Week) map[string]string {
	out := map[string]string{}
	if rows, err := f.TeamWeeks(ctx, week); err == nil {
		for _, t := range rows {
			if t.Area != "" {
				out[t.Team] = t.Area
			}
		}
	}
	return out
}

// nestRows lays out each area's row with its own team rows under it (the area is the main
// group; a team at or above the floor keeps its line). Teams with no area shown above them follow
// at the end, unindented. With no area rows it returns the team rows unchanged.
func nestRows(areas, teams []BreakdownRow, areaOf map[string]string) []BreakdownRow {
	if len(areas) == 0 {
		return teams
	}
	shown := map[string]bool{}
	for _, a := range areas {
		shown[a.Name] = true
	}
	out := make([]BreakdownRow, 0, len(areas)+len(teams))
	for _, a := range areas {
		out = append(out, a)
		for _, t := range teams {
			if areaOf[t.Name] == a.Name {
				t.Indent = true
				out = append(out, t)
			}
		}
	}
	for _, t := range teams {
		if !shown[areaOf[t.Name]] {
			out = append(out, t)
		}
	}
	return out
}

// groupsHidden is the line under an area-and-team list when the floor left groups out.
func groupsHidden(areas, teams, fl int) string {
	switch {
	case areas == 0:
		return teamsHidden(teams, fl)
	case teams == 0:
		return fmt.Sprintf("%s %s not shown, so that nothing shown, or worked out by subtraction, is about fewer than %d people.", plural(areas, "area"), isAre(areas), fl)
	}
	return fmt.Sprintf("%s and %s are not shown, so that nothing shown, or worked out by subtraction, is about fewer than %d people; a small team still counts in its area.",
		plural(areas, "area"), plural(teams, "team"), fl)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// teamsHidden is the line under a team list when the floor left teams out. A team at or above
// the floor can be left out too, when showing it would let a smaller group be worked out.
func teamsHidden(n, fl int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%s %s not shown, so that nothing shown, or worked out by subtraction, is about fewer than %d people.", plural(n, "team"), isAre(n), fl)
}

// groupFacts holds a week's teams and areas, each with last week's, as teamFacts and areaFacts
// return them.
type groupFacts struct {
	cur, acur    []domain.TeamFacts
	prev, aprev  map[string]domain.TeamFacts
	ok, hasAreas bool
}

// bothFacts reads teams and areas side by side: each is two independent reads of the store.
func bothFacts(ctx context.Context, f Fetcher, week domain.Week) groupFacts {
	var g groupFacts
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.acur, g.aprev, g.hasAreas = areaFacts(ctx, f, week)
	}()
	g.cur, g.prev, g.ok = teamFacts(ctx, f, week)
	<-done
	return g
}

// spendTable is Spend's breakdown by area, each area's teams under it (the area is the main
// group): spend with its change on last week, the share of input read from cache, and the model
// calls behind it. The model mix is on hover. One bar scale for every row, so a team's bar reads
// against its area's. Groups under the floor are left out and counted in the note.
func spendTable(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week) (BreakdownTable, string) {
	t := BreakdownTable{NameHead: "Area and team", ValueHead: "Spend", ExtraHead: "Cache read", VolumeHead: "Model calls",
		Empty: "No team at or above the floor this week."}
	g := bothFacts(ctx, f, week)
	if !g.ok {
		return t, ""
	}
	fl := floor(ctx, s)
	now, before := map[string]string{}, map[string]string{}
	var areasNow, areasBefore []domain.TeamFacts
	if g.hasAreas {
		now, areasNow, areasBefore = areaOf(ctx, f, week), g.acur, factList(g.aprev)
		if pw, err := rollup.AddWeeks(week, -1); err == nil {
			before = areaOf(ctx, f, pw)
		}
	}
	teamOn, areaOn := shownBy(factGroups(g.cur, now), factGroups(areasNow, nil), fl)
	// Last week's figure shows only as the change on a group shown both weeks: a change on a
	// group last week hid would give that week's hidden figure back.
	prevTeamOn, prevAreaOn := shownBy(factGroups(factList(g.prev), before), factGroups(areasBefore, nil), fl)
	teams := spendRows(keepFacts(g.cur, teamOn), keepPrev(g.prev, prevTeamOn))
	if !g.hasAreas {
		t.NameHead = "Team"
		t.Rows = scaleBars(teams)
		return t, teamsHidden(hiddenNamed(factNames(g.cur), teamOn), fl)
	}
	t.Rows = scaleBars(nestRows(spendRows(keepFacts(g.acur, areaOn), keepPrev(g.aprev, prevAreaOn)), teams, now))
	return t, groupsHidden(hiddenNamed(factNames(g.acur), areaOn), hiddenNamed(factNames(g.cur), teamOn), fl)
}

// keepPrev is last week's facts of the groups on.
func keepPrev(prev map[string]domain.TeamFacts, on map[string]bool) map[string]domain.TeamFacts {
	out := map[string]domain.TeamFacts{}
	for name, t := range prev {
		if on[name] {
			out[name] = t
		}
	}
	return out
}

// spendRows is one row per group (a team, or an area) for Spend. Bar holds the spend until
// scaleBars turns it into a share of the largest.
func spendRows(cur []domain.TeamFacts, prev map[string]domain.TeamFacts) []BreakdownRow {
	var rows []BreakdownRow
	for _, t := range cur {
		p := prev[t.Team]
		cache := "—"
		if t.ContextTokens > 0 {
			cache = pct(float64(t.CacheRead) / float64(t.ContextTokens))
		}
		tip := fmt.Sprintf("%s · mostly %s (%s of spend)", people(t.People), t.TopModel, pct(t.TopModelShare))
		if p.TopModel != "" && p.TopModel != t.TopModel {
			tip += " · was mostly " + p.TopModel
		}
		delta := ""
		if p.Turns > 0 {
			delta = compare(t.CostUSD, p.CostUSD, true).text()
		}
		rows = append(rows, BreakdownRow{Name: t.Team, Bar: t.CostUSD,
			Value: moneyOrUnpriced(t.CostUSD, int64(t.Turns)), Delta: delta,
			Extra: cache, Volume: comma(int64(t.Turns)), Tip: tip})
	}
	return rows
}

// scaleBars turns each row's Bar from an amount into its share of the largest row's.
func scaleBars(rows []BreakdownRow) []BreakdownRow {
	top := 0.0
	for _, r := range rows {
		top = max(top, r.Bar)
	}
	for i := range rows {
		if top > 0 {
			rows[i].Bar /= top
		} else {
			rows[i].Bar = 0
		}
	}
	return rows
}

// adoptionGroups is an artifact's take-up for one week by team and by area: people in each who
// used it, of its active people. The two are decided together (shownBy), because the page shows
// both: no area minus its shown teams, and no total minus what is shown, is about fewer than
// floor people. The area table is the same areas as a breakdown: the bar is the share of the
// area's active people who used it, the volume the area's active people.
func adoptionGroups(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, name, kind string) (teams []KV, teamNote string, areas []KV, areaNote string, table BreakdownTable) {
	table = BreakdownTable{NameHead: "Area", ValueHead: "Used it", VolumeHead: "Active"}
	tr, ok := f.(TeamReader)
	if !ok {
		return nil, "", nil, "", table
	}
	tall, err := tr.TeamAdoption(ctx, week, name, kind)
	if err != nil {
		return nil, "", nil, "", table
	}
	var aall []domain.TeamAdoption
	if ar, isAR := f.(AreaFactsReader); isAR {
		if rows, err := ar.AreaAdoption(ctx, week, name, kind); err == nil && hasNamed(rows) {
			aall = rows
		}
	}
	place := map[string]string{}
	if len(aall) > 0 {
		place = areaOf(ctx, f, week)
	}
	fl := floor(ctx, s)
	teamOn, areaOn := shownBy(adoptionGroupsOf(tall, place), adoptionGroupsOf(aall, nil), fl)
	teams, teamNote = adoptionRows(tall, teamOn, fl)
	if len(aall) == 0 {
		return teams, teamNote, nil, "", table
	}
	areas, areaNote = adoptionRows(aall, areaOn, fl)
	areaNote = strings.ReplaceAll(strings.ReplaceAll(areaNote, " teams ", " areas "), "1 team ", "1 area ")
	for _, a := range aall {
		if !areaOn[a.Team] || a.Active == 0 {
			continue
		}
		table.Rows = append(table.Rows, BreakdownRow{
			Name: a.Team, Bar: float64(a.Using) / float64(a.Active),
			Value: fmt.Sprint(a.Using), Volume: fmt.Sprint(a.Active),
			Tip: fmt.Sprintf("%d of %d active people in %s used it this week (%s)", a.Using, a.Active, a.Team, shareOf(a.Using, a.Active)),
		})
	}
	return teams, teamNote, areas, areaNote, table
}

// hasNamed reports whether any row has a name: without one, nobody has an area.
func hasNamed(rows []domain.TeamAdoption) bool {
	for _, r := range rows {
		if r.Team != "" {
			return true
		}
	}
	return false
}

// adoptionGroupsOf turns take-up rows into groups for shownBy, sized by active people.
func adoptionGroupsOf(rows []domain.TeamAdoption, areaOf map[string]string) []rollup.Group {
	out := make([]rollup.Group, 0, len(rows))
	for _, a := range rows {
		out = append(out, rollup.Group{Name: a.Team, Parent: areaOf[a.Team], People: a.Active})
	}
	return out
}

// adoptionRows is the take-up rows of the groups on (teams or areas). What is left out is
// counted in the note, and pooled once it covers at least the floor.
func adoptionRows(all []domain.TeamAdoption, on map[string]bool, fl int) ([]KV, string) {
	var rows []KV
	hidden, restActive, restUsing := 0, 0, 0
	for _, a := range all {
		if !on[a.Team] {
			if a.Team != "" {
				hidden++
			}
			restActive += a.Active
			restUsing += a.Using
			continue
		}
		not := a.Active - a.Using
		val := fmt.Sprintf("%d of %d active", a.Using, a.Active)
		if not > 0 {
			val += fmt.Sprintf(" · %d not using it", not)
		}
		rows = append(rows, KV{Key: a.Team, Val: HTML(esc(val))})
	}
	note := ""
	if hidden > 0 {
		note = teamsHidden(hidden, fl)
		// Pooled, everyone not shown, people with no team included, covers 0 or at least the
		// floor (shownBy), so the pooled figure may be shown.
		if restActive >= fl {
			note += fmt.Sprintf(" Everyone else together: %d of %d active use it.", restUsing, restActive)
		}
	}
	return rows, note
}
