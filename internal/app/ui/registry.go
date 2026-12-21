package ui

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/domain"
)

// The registry (/artifacts/rollouts) is the organization's own record of what it rolled out and
// what it changed. Claude Code reports which skill, rule file or CLAUDE.md a session loaded, never
// what the file said: when someone edits one, nothing in the data moves. A change therefore exists
// only once a person records it, here, as a timeline entry with a target.

// InfoRollouts and InfoChanges explain the registry's two tables.
const (
	InfoRollouts = "An artifact the organization put on everyone's machine, or one teams picked up themselves. Who decided changes how its spread reads: for a rollout it is reach, for a team's choice it is a vote."
	InfoChanges  = "Claude Code reports which skill, rule file or CLAUDE.md a session loaded, never what it said. When someone edits one, nothing in the data moves, so a change exists only once someone records it here."
)

// TargetOrgClaudeMD is the target of a change to the CLAUDE.md the organization puts on every
// machine through managed settings.
const TargetOrgClaudeMD = "claude-md:org"

// TargetOrgSettings is the target of a change to the managed settings themselves: an environment
// variable or a permission that applies to every session, such as turning on tool search.
const TargetOrgSettings = "settings:org"

const (
	targetArtifact = "artifact:"
	targetRepo     = "claude-md:repo:"
)

// ArtifactTarget is the target of a change to one artifact: "artifact:skill/acme-review".
func ArtifactTarget(kind, name string) string { return targetArtifact + kind + "/" + name }

// RepoTarget is the target of a change to one repository's CLAUDE.md:
// "claude-md:repo:example/payments-api".
func RepoTarget(repo string) string { return targetRepo + repo }

// Target is a change's target read back: What is "artifact", "org", "settings" or "repo".
type Target struct {
	What       string
	Kind, Name string // an artifact
	Repo       string // a repository's CLAUDE.md
}

// ParseTarget reads a stored target; ok is false for "" (an event) or anything malformed.
func ParseTarget(t string) (Target, bool) {
	switch {
	case t == TargetOrgClaudeMD:
		return Target{What: "org"}, true
	case t == TargetOrgSettings:
		return Target{What: "settings"}, true
	case strings.HasPrefix(t, targetRepo):
		repo := strings.TrimPrefix(t, targetRepo)
		return Target{What: "repo", Repo: repo}, repo != ""
	case strings.HasPrefix(t, targetArtifact):
		kind, name, ok := strings.Cut(strings.TrimPrefix(t, targetArtifact), "/")
		return Target{What: "artifact", Kind: kind, Name: name}, ok && kind != "" && name != ""
	}
	return Target{}, false
}

// Text is the target in words: "acme-review (skill)", "the organization's CLAUDE.md", "the
// managed settings", "CLAUDE.md in example/payments-api".
func (t Target) Text() string {
	switch t.What {
	case "org":
		return "the organization's CLAUDE.md"
	case "settings":
		return "the managed settings"
	case "repo":
		return "CLAUDE.md in " + t.Repo
	}
	return t.Name + " (" + KindText(t.Kind) + ")"
}

// Short is the target on a chart's event label: "acme-review", "org CLAUDE.md", "settings",
// "payments-api CLAUDE.md".
func (t Target) Short() string {
	switch t.What {
	case "org":
		return "org CLAUDE.md"
	case "settings":
		return "settings"
	case "repo":
		return t.Repo[strings.LastIndex(t.Repo, "/")+1:] + " CLAUDE.md"
	}
	return strings.TrimSuffix(t.Name, ".md")
}

// KindChoices are the kinds an artifact can be registered under, in the order the forms list
// them, with the words the forms use.
var KindChoices = []GoalChoice{
	{"skill", "skill"},
	{"command", "command"},
	{"instructions", "rule or instructions file"},
	{"plugin", "plugin"},
	{"subagent", "subagent"},
	{"mcp", "MCP server"},
}

// KindText is a kind in the forms' words; an unknown kind is shown as stored.
func KindText(kind string) string {
	for _, k := range KindChoices {
		if k.Key == kind {
			return k.Label
		}
	}
	return kind
}

// ModeChoices are who decided an artifact should be used: the organization, or teams themselves.
// For a rollout, spread is reach; for a team's choice, spread is a vote.
var ModeChoices = []GoalChoice{
	{"org", "The organization rolled it out to everyone"},
	{"chosen", "Teams picked it up themselves"},
}

// modeShort is a mode in a table cell.
func modeShort(mode string) string {
	if mode == "chosen" {
		return "teams chose it"
	}
	return "the organization"
}

// GoalText is a goal in the forms' words.
func GoalText(goal string) string {
	for _, g := range GoalChoices {
		if g.Key == goal {
			return g.Label
		}
	}
	return goal
}

// RegistryPage is /artifacts/rollouts: the rollouts and the recorded changes, newest first, and
// the two forms that add to them.
type RegistryPage struct {
	WeekLabel string
	Rollouts  []RegistryRollout
	Changes   []RegistryChange
	Kinds     []GoalChoice
	Modes     []GoalChoice
	Goals     []GoalChoice
	// Artifacts and Repos fill the forms' suggestions. An artifact is suggested only where a
	// screen would name it: the organization's own, Claude Code's built-ins, and anything else
	// at least floor people used this week. A repository likewise, once floor people worked in it.
	Artifacts []string
	Repos     []string
	Rollout   RolloutForm
	Change    ChangeForm
}

// RegistryRollout is one row of the rollout table.
type RegistryRollout struct {
	Artifact, Kind, KindText string
	Href                     string
	Day, DayText             string
	Mode, ModeText           string
	Goal, GoalText           string
	Note                     string
	EditHref                 string
}

// RegistryChange is one row of the change table.
type RegistryChange struct {
	ID            int64
	Day, DayText  string
	What, Href    string // the target in words, and its page when it has one
	Title, Note   string
	Goal, GoalTxt string
	Page          string // the change's own page: did it help?
}

// RolloutForm is the rollout form's starting values: empty, or one artifact's, when the artifact
// page's "Register as a rollout" (or a row's Edit) opened it. Saving an artifact and kind that is
// already registered replaces that row.
type RolloutForm struct {
	Artifact, Kind, Arrived, Mode, Goal, Note string
	Editing                                   bool
}

// ChangeForm is the change form's starting values.
type ChangeForm struct {
	What, Artifact, Kind, Repo string
}

// RegistryPrefill is what the page's query asks the forms to start with.
type RegistryPrefill struct {
	Artifact, Kind string // rollout=1 prefills the rollout form, else the change form
	Rollout        bool
	What, Repo     string
}

// PrefillFrom reads a RegistryPrefill from the page's query.
func PrefillFrom(q url.Values) RegistryPrefill {
	return RegistryPrefill{
		Artifact: strings.TrimSpace(q.Get("artifact")), Kind: strings.TrimSpace(q.Get("kind")),
		Rollout: q.Get("form") == "rollout", What: q.Get("what"), Repo: strings.TrimSpace(q.Get("repo")),
	}
}

// RegistryHref is the registry with a form prefilled for one artifact: form "rollout" or "change".
func RegistryHref(form, kind, name string) string {
	q := url.Values{"artifact": {name}, "kind": {kind}}
	anchor := "#changeForm"
	if form == "rollout" {
		q.Set("form", "rollout")
		anchor = "#rolloutForm"
	} else {
		q.Set("what", "artifact")
	}
	return "/artifacts/rollouts?" + q.Encode() + anchor
}

// RegistryView builds /artifacts/rollouts.
func RegistryView(ctx context.Context, f Fetcher, s SettingsReader, src TimelineSource, week domain.Week, pre RegistryPrefill) (RegistryPage, error) {
	v := RegistryPage{WeekLabel: weekNumber(week), Kinds: KindChoices, Modes: ModeChoices, Goals: GoalChoices}
	rolls, err := src.Rollouts(ctx)
	if err != nil {
		return v, err
	}
	entries, err := src.TimelineEntries(ctx)
	if err != nil {
		return v, err
	}
	sort.SliceStable(rolls, func(i, j int) bool { return rolls[i].Arrived > rolls[j].Arrived })
	for _, r := range rolls {
		v.Rollouts = append(v.Rollouts, RegistryRollout{
			Artifact: r.Artifact, Kind: r.Kind, KindText: KindText(r.Kind), Href: artifactHref(r.Kind, r.Artifact, week),
			Day: r.Arrived, DayText: dayLabel(r.Arrived), Mode: r.Mode, ModeText: modeShort(r.Mode),
			Goal: r.Goal, GoalText: GoalText(r.Goal), Note: r.Note,
			EditHref: RegistryHref("rollout", r.Kind, r.Artifact),
		})
		if pre.Rollout && r.Artifact == pre.Artifact && r.Kind == pre.Kind {
			v.Rollout = RolloutForm{Artifact: r.Artifact, Kind: r.Kind, Arrived: r.Arrived, Mode: r.Mode, Goal: r.Goal, Note: r.Note, Editing: true}
		}
	}
	if pre.Rollout && !v.Rollout.Editing {
		v.Rollout = RolloutForm{Artifact: pre.Artifact, Kind: pre.Kind, Mode: "org"}
	}
	repos := map[string]bool{}
	for i := len(entries) - 1; i >= 0; i-- { // newest first
		e := entries[i]
		t, ok := ParseTarget(e.Target)
		if !ok {
			continue // an event: it lives on the Timeline
		}
		c := RegistryChange{ID: e.ID, Day: e.Day, DayText: dayLabel(e.Day), What: t.Text(), Title: e.Title, Note: e.Note,
			Goal: e.Goal, GoalTxt: GoalText(e.Goal), Page: ChangeHref(e.ID, week)}
		if t.What == "artifact" {
			c.Href = artifactHref(t.Kind, t.Name, week)
		}
		if t.What == "repo" {
			repos[t.Repo] = true
		}
		v.Changes = append(v.Changes, c)
	}
	sort.SliceStable(v.Changes, func(i, j int) bool { return v.Changes[i].Day > v.Changes[j].Day })
	v.Change = ChangeForm{What: "artifact", Artifact: pre.Artifact, Kind: pre.Kind}
	if !pre.Rollout {
		switch pre.What {
		case "org", "settings", "repo":
			v.Change.What = pre.What
		}
		v.Change.Repo = pre.Repo
	}
	if v.Rollout.Kind == "" {
		v.Rollout.Kind = "skill"
	}
	if v.Change.Kind == "" {
		v.Change.Kind = "skill"
	}
	if v.Rollout.Mode == "" {
		v.Rollout.Mode = "org"
	}
	fl := floor(ctx, s)
	v.Artifacts = suggestedArtifacts(ctx, f, fl, week)
	for _, r := range suggestedRepos(ctx, f, fl, week) {
		repos[r] = true
	}
	for r := range repos {
		v.Repos = append(v.Repos, r)
	}
	sort.Strings(v.Repos)
	return v, nil
}

// suggestedArtifacts is the names a form may suggest: what a screen would name this week.
func suggestedArtifacts(ctx context.Context, f Fetcher, fl int, week domain.Week) []string {
	rs, err := f.Reach(ctx, week)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range rs {
		if r.Artifact == "" || seen[r.Artifact] {
			continue
		}
		if r.IsOrg || r.IsBuiltin || r.People >= fl {
			seen[r.Artifact] = true
			out = append(out, r.Artifact)
		}
	}
	sort.Strings(out)
	return out
}

// suggestedRepos is the repositories at least floor people worked in during the twelve weeks up
// to week: the ones Delivery names.
func suggestedRepos(ctx context.Context, f Fetcher, fl int, week domain.Week) []string {
	seen := map[string]bool{}
	var out []string
	for _, w := range weeksBack(week, seriesWeeks) {
		rows, err := f.Delivery(ctx, w)
		if err != nil {
			continue
		}
		for _, r := range rows {
			if r.Repo == "" || r.Repo == rollup.OtherRepos || r.People < fl || seen[r.Repo] {
				continue
			}
			seen[r.Repo] = true
			out = append(out, r.Repo)
		}
	}
	return out
}

// ArtifactChanges is the recorded changes to one artifact, oldest first.
func ArtifactChanges(ctx context.Context, f any, kind, name string) []TimelineEntry {
	src, ok := f.(TimelineSource)
	if !ok {
		return nil
	}
	es, err := src.TimelineEntries(ctx)
	if err != nil {
		return nil
	}
	want := ArtifactTarget(kind, name)
	var out []TimelineEntry
	for _, e := range es {
		if e.Target == want {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out
}

// ValidDay says whether day is a date in the forms' format, YYYY-MM-DD.
func ValidDay(day string) bool {
	_, err := time.Parse("2006-01-02", day)
	return err == nil
}

// withLastChange adds "Last changed" after the first of an artifact page's numbers (its rollout or
// first use) when a change to it is recorded up to the week on screen.
func withLastChange(stats []Stat, changes []TimelineEntry, week domain.Week) []Stat {
	var shown []TimelineEntry
	for _, c := range changes {
		if t, err := time.Parse("2006-01-02", c.Day); err == nil && rollup.WeekOf(t) <= week {
			shown = append(shown, c)
		}
	}
	if len(shown) == 0 {
		return stats
	}
	last := shown[len(shown)-1]
	st := Stat{Label: "Last changed", Value: dayLabel(last.Day), Sub: last.Title}
	if len(shown) > 1 {
		st.Sub = fmt.Sprintf("%d changes recorded · %s", len(shown), last.Title)
	}
	at := 0
	if len(stats) > 0 {
		at = 1
	}
	out := append([]Stat{}, stats[:at]...)
	out = append(out, st)
	return append(out, stats[at:]...)
}

// registered says whether the artifact is on the rollout list.
func registered(ctx context.Context, f Fetcher, name, kind string) bool {
	rl, ok := f.(RolloutLister)
	if !ok {
		return false
	}
	rs, err := rl.Rollouts(ctx)
	if err != nil {
		return false
	}
	for _, r := range rs {
		if r.Artifact == name && r.Kind == kind {
			return true
		}
	}
	return false
}
