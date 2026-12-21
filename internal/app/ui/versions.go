package ui

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// versionRe splits "acme-standards-v1.md" into base "acme-standards", version 1, ".md".
var versionRe = regexp.MustCompile(`^(.+?)[-_.]v(\d+)(\.[A-Za-z0-9]+)?$`)

// instructionVersion reads the version out of an instructions file name: the family key (the
// name without its version) and the number. ok is false when the name carries no version.
func instructionVersion(name string) (family string, v int, ok bool) {
	m := versionRe.FindStringSubmatch(name)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	return m[1] + m[3], n, true
}

// versioned is one file of an instructions family.
type versioned struct {
	Name string
	V    int
}

// instructionFamilies groups versioned names by family, newest version first. Names without a
// version are left out.
func instructionFamilies(names []string) map[string][]versioned {
	out := map[string][]versioned{}
	for _, n := range names {
		fam, v, ok := instructionVersion(n)
		if !ok {
			continue
		}
		out[fam] = append(out[fam], versioned{n, v})
	}
	for _, vs := range out {
		sort.Slice(vs, func(i, j int) bool { return vs[i].V > vs[j].V })
	}
	return out
}

// versionsByArea is the panel on an org instructions file's page: for each area, how many
// of its active people loaded each version of the file this week. It is empty when the file has
// no sibling version or the store has no areas. An area below the floor keeps no row.
func versionsByArea(ctx context.Context, f Fetcher, s SettingsReader, week domain.Week, name string) ([]KV, string, Table) {
	ar, ok := f.(AreaFactsReader)
	if !ok {
		return nil, "", Table{}
	}
	fam, _, ok := instructionVersion(name)
	if !ok {
		return nil, "", Table{}
	}
	reach, err := f.Reach(ctx, week)
	if err != nil {
		return nil, "", Table{}
	}
	var names []string
	for _, r := range reach {
		if r.Kind == "instructions" && r.IsOrg {
			names = append(names, r.Artifact)
		}
	}
	vs := instructionFamilies(names)[fam]
	if len(vs) < 2 {
		return nil, "", Table{}
	}
	fl := floor(ctx, s)
	type areaRow struct {
		active int
		using  map[int]int
	}
	areas := map[string]*areaRow{}
	var order []string
	for _, v := range vs {
		all, err := ar.AreaAdoption(ctx, week, v.Name, "instructions")
		if err != nil {
			return nil, "", Table{}
		}
		for _, a := range all {
			r := areas[a.Team]
			if r == nil {
				r = &areaRow{active: a.Active, using: map[int]int{}}
				areas[a.Team] = r
				order = append(order, a.Team)
			}
			r.using[v.V] = a.Using
		}
	}
	// The same areas the page's take-up by area shows: active people do not depend on the
	// version, so one decision covers every column (shownBy).
	groups := make([]rollup.Group, 0, len(order))
	total := 0
	for _, area := range order {
		groups = append(groups, rollup.Group{Name: area, People: areas[area].active})
		total += areas[area].active
	}
	areaOn := rollup.Shown(groups, total, fl)
	var rows []KV
	tbl := Table{Cols: []string{"Area"}}
	for _, v := range vs {
		tbl.Cols = append(tbl.Cols, fmt.Sprintf("v%d", v.V))
	}
	tbl.Cols = append(tbl.Cols, "None", "Active")
	hidden := 0
	for _, area := range order {
		r := areas[area]
		if !areaOn[area] {
			if area != "" {
				hidden++
			}
			continue
		}
		parts := make([]string, 0, len(vs)+1)
		none := r.active
		for _, v := range vs {
			parts = append(parts, fmt.Sprintf("v%d <b>%d</b>", v.V, r.using[v.V]))
			none -= r.using[v.V]
		}
		val := strings.Join(parts, " · ") + fmt.Sprintf(" of %d active", r.active)
		if none > 0 {
			val += fmt.Sprintf(" · %d load none", none)
		}
		rows = append(rows, KV{Key: area, Val: HTML(val)})
		cells := []HTML{HTML(esc(area))}
		for i, v := range vs {
			c := fmt.Sprint(r.using[v.V])
			if i == 0 && r.using[v.V] > 0 {
				c = "<b>" + c + "</b>" // the newest version, where it landed
			}
			cells = append(cells, HTML(c))
		}
		tbl.Rows = append(tbl.Rows, append(cells, HTML(fmt.Sprint(max(none, 0))), HTML(fmt.Sprint(r.active))))
	}
	note := ""
	if hidden > 0 {
		note = strings.ReplaceAll(strings.ReplaceAll(teamsHidden(hidden, fl), " teams ", " areas "), "1 team ", "1 area ")
	}
	return rows, note, tbl
}

// cacheSums is one version's token sums for one week: input, cache read, cache write.
type cacheSums struct{ in, read, write int64 }

// spendVersions is Spend's "By Claude Code version" section: the share of input read from
// cache, one line per version by week (the buildCacheHit ratio), and this week's versions as a
// breakdown: the share read from cache, with the requests behind it. A version fewer than floor people ran in a week folds into "other versions".
// The line under the chart names the versions that read clearly less from cache than the rest.
func spendVersions(ctx context.Context, f Fetcher, s SettingsReader, weeks []domain.Week) (MultiLine, HTML, BreakdownTable, string) {
	vt := BreakdownTable{NameHead: "Version", ValueHead: "Read from cache", VolumeHead: "Requests"}
	vr, ok := f.(VersionReader)
	if !ok || len(weeks) == 0 {
		return MultiLine{}, "", vt, ""
	}
	raw, err := vr.VersionWeeks(ctx, weeks[0], weeks[len(weeks)-1])
	if err != nil || len(raw) == 0 {
		return MultiLine{}, "", vt, ""
	}
	fl := floor(ctx, s)
	rows := rollup.Versions(raw, fl)

	busy := map[string]int{}
	for _, r := range rows {
		if r.Version != rollup.OtherVersions {
			busy[r.Version] += r.Requests
		}
	}
	names := make([]string, 0, len(busy))
	for n := range busy {
		names = append(names, n)
	}
	lineOf := map[string]string{}
	for _, n := range names {
		lineOf[n] = n
	}
	// Lines in release order, so the legend reads oldest to newest.
	sort.Slice(names, func(i, j int) bool { return versionLess(names[i], names[j]) })

	idx := map[domain.Week]int{}
	first := -1
	for i, w := range weeks {
		idx[w] = i
	}
	cells := map[string][]cacheSums{}
	add := func(line string, i int, r domain.VersionWeek) {
		if cells[line] == nil {
			cells[line] = make([]cacheSums, len(weeks))
		}
		c := &cells[line][i]
		c.in += r.InputTokens
		c.read += r.CacheReadTokens
		c.write += r.CacheWriteTokens
	}
	otherUsed := false
	for _, r := range rows {
		i, ok := idx[r.Week]
		if !ok {
			continue
		}
		if first < 0 || i < first {
			first = i
		}
		line, named := lineOf[r.Version]
		if !named {
			line, otherUsed = rollup.OtherVersions, true
		}
		add(line, i, r)
	}
	if first < 0 {
		return MultiLine{}, "", vt, ""
	}
	if otherUsed {
		names = append(names, rollup.OtherVersions)
	}
	ml := MultiLine{Fmt: "pct", Unit: "cached", Label: "share of input read from cache, by Claude Code version and week"}
	for _, w := range weeks[first:] {
		ml.Labels = append(ml.Labels, weekTag(w))
	}
	ml.Marks = marksOn(changes(ctx, f), ml.Labels)
	line, low := cacheOutliers(names, cells)
	// One line per version, colored by what it says: a version that read clearly less from cache
	// stands out; every other version shares one quiet color. The legend names the two groups;
	// each point's title names its version.
	const lowColor, restColor = "var(--series-6)", "var(--series-1)"
	for _, n := range names {
		vals := make([]float64, 0, len(weeks)-first)
		for _, c := range cells[n][first:] {
			if tot := c.in + c.read + c.write; tot > 0 {
				vals = append(vals, float64(c.read)/float64(tot))
			} else {
				vals = append(vals, math.NaN())
			}
		}
		color := restColor
		switch {
		case low[n]:
			color = lowColor
		case n == rollup.OtherVersions:
			color = "var(--faint)"
		}
		ml.Series = append(ml.Series, LineSeries{Name: n, Color: color, Values: vals})
	}
	if len(low) > 0 {
		ml.Legend = append(ml.Legend, LineSeries{Name: "read less from cache", Color: lowColor})
	}
	ml.Legend = append(ml.Legend, LineSeries{Name: "every other version", Color: restColor})
	if otherUsed {
		ml.Legend = append(ml.Legend, LineSeries{Name: rollup.OtherVersions, Color: "var(--faint)"})
	}

	// This week's rows, busiest first, each rate with its volume.
	week := weeks[len(weeks)-1]
	var cur []domain.VersionWeek
	for _, r := range rows {
		if r.Week == week {
			cur = append(cur, r)
		}
	}
	sort.SliceStable(cur, func(i, j int) bool {
		if (cur[i].Version == rollup.OtherVersions) != (cur[j].Version == rollup.OtherVersions) {
			return cur[j].Version == rollup.OtherVersions
		}
		return cur[i].Requests > cur[j].Requests
	})
	for _, r := range cur {
		tot := r.InputTokens + r.CacheReadTokens + r.CacheWriteTokens
		row := BreakdownRow{Name: r.Version, Value: "—", Volume: comma(int64(r.Requests)),
			Muted: r.Version == rollup.OtherVersions}
		if tot > 0 {
			share := float64(r.CacheReadTokens) / float64(tot)
			row.Value, row.Bar = pct(share), share
		}
		who := people(r.People)
		if row.Muted {
			who = fmt.Sprintf("versions under %d people each", fl)
		}
		if low[r.Version] {
			row.Kind = "reads less"
		}
		row.Tip = fmt.Sprintf("%s · %s sessions · %s input tokens", who, comma(int64(r.Sessions)), compactTokens(tot))
		vt.Rows = append(vt.Rows, row)
	}
	note := fmt.Sprintf("A version fewer than %d people ran in a week folds into “other versions”. Cache share is cache read over input plus cache read plus cache write.", fl)
	return ml, line, vt, note
}

// lowCacheVersions is the set of Claude Code versions that read clearly less from cache than every
// other version over weeks: the same finding the Spend page states (cacheOutliers), for a chart
// that only needs to know which versions they are.
func lowCacheVersions(ctx context.Context, f Fetcher, s SettingsReader, weeks []domain.Week) map[string]bool {
	_, low := cacheFinding(ctx, f, s, weeks)
	return low
}

// cacheFinding is the Spend page's cache finding over weeks: the sentence that names the versions
// reading clearly less from cache, with both shares, and the set of those versions.
func cacheFinding(ctx context.Context, f Fetcher, s SettingsReader, weeks []domain.Week) (HTML, map[string]bool) {
	vr, ok := f.(VersionReader)
	if !ok || len(weeks) == 0 {
		return "", nil
	}
	raw, err := vr.VersionWeeks(ctx, weeks[0], weeks[len(weeks)-1])
	if err != nil {
		return "", nil
	}
	cells := map[string][]cacheSums{}
	var names []string
	for _, r := range rollup.Versions(raw, floor(ctx, s)) {
		if r.Version == rollup.OtherVersions {
			continue
		}
		if cells[r.Version] == nil {
			names = append(names, r.Version)
		}
		cells[r.Version] = append(cells[r.Version], cacheSums{in: r.InputTokens, read: r.CacheReadTokens, write: r.CacheWriteTokens})
	}
	return cacheOutliers(names, cells)
}

// cacheOutliers names the versions whose pooled cache share over the window sits more than ten
// points below every other version's pooled share, with both shares and the volume behind them.
func cacheOutliers(names []string, cells map[string][]cacheSums) (HTML, map[string]bool) {
	type tot struct{ read, all int64 }
	per := map[string]tot{}
	var fleet tot
	for _, n := range names {
		var t tot
		for _, c := range cells[n] {
			t.read += c.read
			t.all += c.in + c.read + c.write
		}
		per[n] = t
		fleet.read += t.read
		fleet.all += t.all
	}
	share := func(t tot) float64 {
		if t.all == 0 {
			return math.NaN()
		}
		return float64(t.read) / float64(t.all)
	}
	var low []string
	var lowT tot
	for _, n := range names {
		if n == rollup.OtherVersions {
			continue
		}
		rest := tot{fleet.read - per[n].read, fleet.all - per[n].all}
		if share(per[n]) < share(rest)-0.10 {
			low = append(low, n)
			lowT.read += per[n].read
			lowT.all += per[n].all
		}
	}
	if len(low) == 0 {
		return "", nil
	}
	rest := tot{fleet.read - lowT.read, fleet.all - lowT.all}
	bold := make([]string, len(low))
	set := make(map[string]bool, len(low))
	for i, n := range low {
		bold[i] = "<b>" + esc(n) + "</b>"
		set[n] = true
	}
	return HTML(fmt.Sprintf("Read less from cache: %s · <b>%s</b> cached over %s input tokens, against <b>%s</b> for every other version over %s.",
		strings.Join(bold, ", "), pct(share(lowT)), compactTokens(lowT.all), pct(share(rest)), compactTokens(rest.all))), set
}

// versionLess orders "2.1.9" before "2.1.10": numeric parts compared as numbers.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea != nil || eb != nil {
			if pa[i] != pb[i] {
				return pa[i] < pb[i]
			}
			continue
		}
		if na != nb {
			return na < nb
		}
	}
	return len(pa) < len(pb)
}

// compactTokens reads a large token count at a glance: 2.5B, 340M, 12K.
func compactTokens(n int64) string {
	f := float64(n)
	switch {
	case f >= 1e9:
		return fmt.Sprintf("%.1fB", f/1e9)
	case f >= 1e6:
		return fmt.Sprintf("%.0fM", f/1e6)
	case f >= 1e4:
		return fmt.Sprintf("%.0fK", f/1e3)
	}
	return comma(n)
}
