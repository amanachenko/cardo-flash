package ui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// SponsorLayout is the Overview for the person who pays for the tool: what
// moved spend, what each rollout reached and did, delivery by repository, and the risk trend.
// Spend itself is background only: one small number.
func SponsorLayout() []LayoutItem {
	return []LayoutItem{
		{ID: "spend-movers", Size: SizeL},
		{ID: "rollout-effects", Size: SizeL},
		{ID: "delivery-repos", Size: SizeM},
		{ID: "denials-trend", Size: SizeM},
		{ID: "m." + KeySpend, Size: SizeS},
	}
}

// buildSpendMovers is "What moved spend": the changes behind the cost, each with its
// dates: Claude Code versions that read less from cache, the jump in tokens every session starts
// with, and the rollouts and hand entries of the timeline. Each line points at its evidence.
func buildSpendMovers(e *widgetEnv, w *Widget) {
	w.Hint = "the 12 weeks to " + weekTag(e.week) + " · with their dates"
	var out []Story
	if vr, ok := e.f.(VersionReader); ok {
		if raw, err := vr.VersionWeeks(e.ctx, e.weeks[0], e.week); err == nil && len(raw) > 0 {
			rows := rollup.Versions(raw, e.floor)
			cells := map[string][]cacheSums{}
			idx := map[domain.Week]int{}
			for i, wk := range e.weeks {
				idx[wk] = i
			}
			seen := map[string][2]int{}
			var names []string
			for _, r := range rows {
				i, ok := idx[r.Week]
				if !ok || r.Version == rollup.OtherVersions {
					continue
				}
				if cells[r.Version] == nil {
					cells[r.Version] = make([]cacheSums, len(e.weeks))
					names = append(names, r.Version)
					seen[r.Version] = [2]int{i, i}
				}
				c := &cells[r.Version][i]
				c.in, c.read, c.write = c.in+r.InputTokens, c.read+r.CacheReadTokens, c.write+r.CacheWriteTokens
				s := seen[r.Version]
				seen[r.Version] = [2]int{min(s[0], i), max(s[1], i)}
			}
			sort.Slice(names, func(i, j int) bool { return versionLess(names[i], names[j]) })
			if line, low := cacheOutliers(names, cells); line != "" {
				var vs []string
				from, to := len(e.weeks), -1
				for _, n := range names {
					if low[n] {
						vs = append(vs, n)
						from, to = min(from, seen[n][0]), max(to, seen[n][1])
					}
				}
				out = append(out, Story{Kind: "version-cache", Tone: "bad", Icon: "i-database",
					Title: fmt.Sprintf("Claude Code %s read less from cache", versionSpan(vs)),
					Text:  fmt.Sprintf("%s to %s · %s", weekTag(e.weeks[from]), weekTag(e.weeks[to]), plainText(line)),
					Href:  "/spend?week=" + string(e.week)})
			}
		}
	}
	if j, ok := startTokenJump(e.ctx, e.f, e.s, e.weeks); ok {
		out = append(out, Story{Kind: "start-tokens", Tone: "warn", Icon: "i-database",
			Title: fmt.Sprintf("Sessions start with %s more tokens from %s", compactTokens(int64(j.delta)), j.label),
			Text:  fmt.Sprintf("%s: median %s, against %s the week before · every request pays for them again", j.series, comma(int64(j.after)), comma(int64(j.before))),
			Href:  "/spend?week=" + string(e.week)})
	}
	if src, ok := e.f.(TimelineSource); ok {
		if ms, err := timelineMarkers(e.ctx, src); err == nil {
			for _, m := range ms {
				if m.week < e.weeks[0] || m.week > e.week {
					continue
				}
				href := "/timeline?week=" + string(e.week)
				if m.kind != "" {
					href = artifactHref(m.kind, m.name, e.week)
				}
				title := m.title
				if m.m.What != "" { // a recorded change: say what it changed, and open its own page
					what := m.m.What
					if strings.HasPrefix(what, "the ") { // "The organization's CLAUDE.md", never "Deploy-check"
						what = "The " + what[len("the "):]
					}
					title = what + " changed: " + m.title
					href = ChangeHref(m.m.ID, e.week)
				}
				out = append(out, Story{Kind: "change", Tone: "info", Icon: "i-clock",
					Title: title, Text: m.m.Day + " · " + m.m.Kind, Href: href})
			}
		}
	}
	w.Stories = out
	if len(out) == 0 {
		w.Empty = "No change on record in these twelve weeks, and no version or start-up cost stood out."
	}
}

// versionSpan names a run of versions: "2.1.85" or "2.1.85 to 2.1.94".
func versionSpan(vs []string) string {
	if len(vs) == 1 {
		return vs[0]
	}
	return vs[0] + " to " + vs[len(vs)-1]
}

// plainText drops the bold from a built line.
func plainText(h HTML) string {
	return strings.NewReplacer("<b>", "", "</b>", "").Replace(string(h))
}

// tokenJump is the week the organization's sessions started with clearly more tokens than the
// week before: the largest week-on-week rise, when it is more than a quarter of the week before.
type tokenJump struct {
	label, series        string
	delta, before, after float64
}

// startTokenJump finds the jump on the first line of the Spend page's starting-tokens chart. The
// Sponsor layout states it as a story; the person's own starting-tokens chart marks its week.
func startTokenJump(ctx context.Context, f Fetcher, s SettingsReader, weeks []domain.Week) (tokenJump, bool) {
	start, _, _, _ := spendStartTokens(ctx, f, s, weeks)
	if len(start.Series) == 0 {
		return tokenJump{}, false
	}
	v := start.Series[0].Values
	best, at := 0.0, -1
	for i := 1; i < len(v); i++ {
		if d := v[i] - v[i-1]; !math.IsNaN(d) && d > best {
			best, at = d, i
		}
	}
	if at <= 0 || best <= 0.25*v[at-1] {
		return tokenJump{}, false
	}
	return tokenJump{label: start.Labels[at], series: start.Series[0].Name, delta: best, before: v[at-1], after: v[at]}, true
}

// buildRolloutEffects is "Rollouts: reach and effect": each rollout's reach of the people
// enrolled and its "Did it help?" main measure, with the two-changes warning; then the tools
// nobody rolled out that spread past the floor on their own (a command a team wrote and others
// picked up), with theirs. The line states the two numbers; the tone only marks a gap of a tenth
// or more, never a verdict.
func buildRolloutEffects(e *widgetEnv, w *Widget) {
	src, ok := e.f.(TimelineSource)
	if !ok {
		w.Empty = "Rollouts are not recorded on this server."
		return
	}
	rolls, err := src.Rollouts(e.ctx)
	if err != nil {
		w.Empty = "Rollouts could not be read."
		return
	}
	reach := map[string]domain.ArtifactWeek{}
	var reachRows []domain.ArtifactWeek
	if rs, err := e.f.Reach(e.ctx, e.week); err == nil {
		reachRows = rs
		for _, r := range rs {
			reach[r.Kind+"/"+r.Artifact] = r
		}
	}
	enrolled := e.sum.Enrolled
	effect := func(a domain.ArtifactWeek, name, kind, warn string) (string, string) {
		h, err := artifactHelp(e.ctx, e.f, e.floor, e.week, a.FirstWeek, name, kind, warn)
		switch {
		case err != nil:
			return "", "info"
		case h.Empty != "":
			return "too few people to compare yet", "info"
		case h.Unseen:
			return "what it is for is not something Cardo Flash measures", "info"
		}
		m := h.Measures[0]
		if m.Empty != "" {
			return "too few people to compare yet", "info"
		}
		tone := "info"
		switch {
		case m.Better:
			tone = "good"
		case m.Worse:
			tone = "warn"
		}
		return fmt.Sprintf("%s (%d people)", m.Short, m.People), tone
	}
	var out []Story
	listed := map[string]bool{}
	for _, r := range rolls {
		listed[r.Kind+"/"+r.Artifact] = true
		a := reach[r.Kind+"/"+r.Artifact]
		people := fmt.Sprintf("%d of %d enrolled used it", a.People, enrolled)
		if !a.IsOrg && !a.IsBuiltin && a.People > 0 && a.People < e.floor {
			people = fmt.Sprintf("fewer than %d used it", e.floor)
		}
		parts := []string{people + " in " + weekTag(e.week)}
		warn := rolloutWarning(e.ctx, e.f, r.Kind, r.Artifact)
		text, tone := effect(a, r.Artifact, r.Kind, warn)
		if text != "" {
			parts = append(parts, text)
		}
		if warn != "" {
			parts = append(parts, warn)
			tone = "warn"
		}
		out = append(out, Story{Kind: "rollout-effect", Tone: tone, Icon: "i-check",
			Title: r.Artifact + " · " + r.Mode + " · " + r.Arrived,
			Text:  strings.Join(parts, " · "), Href: artifactHref(r.Kind, r.Artifact, e.week)})
	}
	// Tools nobody rolled out that five people or more used this week: the most used three.
	var chosen []domain.ArtifactWeek
	for _, a := range reachRows {
		switch a.Kind {
		case "command", "skill", "plugin", "subagent":
		default:
			continue
		}
		if a.IsBuiltin || listed[a.Kind+"/"+a.Artifact] || a.People < e.floor {
			continue
		}
		chosen = append(chosen, a)
	}
	sort.SliceStable(chosen, func(i, j int) bool { return chosen[i].People > chosen[j].People })
	if len(chosen) > 3 {
		chosen = chosen[:3]
	}
	for _, a := range chosen {
		parts := []string{fmt.Sprintf("%d of %d enrolled used it in %s", a.People, enrolled, weekTag(e.week))}
		text, tone := effect(a, a.Artifact, a.Kind, "")
		if text != "" {
			parts = append(parts, text)
		}
		out = append(out, Story{Kind: "rollout-effect", Tone: tone, Icon: "i-check",
			Title: a.Artifact + " · spread on its own · first used " + weekTag(a.FirstWeek),
			Text:  strings.Join(parts, " · "), Href: artifactHref(a.Kind, a.Artifact, e.week)})
	}
	if len(out) == 0 {
		w.Empty = "No rollout recorded, and no tool spread past the floor on its own. Register rollouts on Artifacts › Rollouts and changes."
		return
	}
	w.Stories = out
	w.Hint = "reach this week · each one's main measure from its page"
}

// buildDeliveryRepos is delivery by repository for the week: commits, merges, median
// merge time and reverts, with the P0-3 floor (a repository fewer than floor people work in
// folds into "other repositories", which has no median).
func buildDeliveryRepos(e *widgetEnv, w *Widget) {
	rows, err := deliveryRows(e.ctx, e.f, e.s, e.week)
	if err != nil || len(rows) == 0 {
		w.Empty = "No delivery data this week: connect git in Settings."
		return
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].NoMedian != rows[j].NoMedian {
			return rows[j].NoMedian // the folded row last
		}
		return rows[i].Commits > rows[j].Commits
	})
	var out []Story
	for _, d := range rows {
		if d.Repo == "" || (d.Commits == 0 && d.PRMerged == 0) {
			continue
		}
		merge := ""
		if !d.NoMedian && d.PRMerged > 0 {
			merge = fmt.Sprintf(" · median merge %.0fh", d.MedianMergeHours)
		}
		tone := "info"
		if d.Reverted > 0 {
			tone = "warn"
		}
		who := fmt.Sprintf(" · %d people", d.People)
		if d.NoMedian {
			who = fmt.Sprintf(" · repositories under %d people each", e.floor)
		}
		out = append(out, Story{Kind: "delivery-repo", Tone: tone, Icon: "i-branch", Title: d.Repo,
			Text: fmt.Sprintf("%d commits · %d PRs opened, %d merged%s · %d reverted%s", d.Commits, d.PROpened, d.PRMerged, merge, d.Reverted, who),
			Href: "/delivery?week=" + string(e.week)})
	}
	w.Stories = out
	w.Hint = weekTag(e.week) + " · by repository, five people or more"
	if len(out) == 0 {
		w.Empty = "No commits or merges this week."
	}
}

// buildDenialsTrend is the risk trend: tool calls stopped by a permission, per
// week, with no names; all tool decisions are the volume.
func buildDenialsTrend(e *widgetEnv, w *Widget) {
	sr, ok := e.f.(SignalReader)
	if !ok {
		w.Empty = "Permission decisions are " + errNotRecorded.Error() + "."
		return
	}
	vals := make([]float64, len(e.weeks))
	decisions := 0
	for i, wk := range e.weeks {
		fr, err := sr.Friction(e.ctx, wk)
		if err != nil {
			continue
		}
		for _, d := range fr.Denials {
			vals[i] += float64(d.Count)
		}
		decisions += fr.Decisions
	}
	if decisions == 0 {
		w.Empty = "No permission decisions recorded in these twelve weeks."
		return
	}
	w.Chart = &ChartSpec{Type: "line", Line: LineChart{Values: vals, Labels: weekTags(e.weeks), Fmt: "int", Color: "var(--series-6)", Unit: "denied", Label: "tool calls stopped by a permission, 12 weeks"}}
	w.Hint = "12 weeks · no names"
	w.Vol = HTML(fmt.Sprintf("on <b>%s</b> permission decisions over the twelve weeks", comma(int64(decisions))))
}
