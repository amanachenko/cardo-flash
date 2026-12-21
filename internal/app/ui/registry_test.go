package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// registryFetcher is a week's reach and delivery rows, plus the organization's rollouts and
// timeline entries: everything the registry and the timeline read.
type registryFetcher struct {
	Fetcher
	reach   []domain.ArtifactWeek
	repos   []domain.DeliveryWeek
	rolls   []RolloutRow
	entries []TimelineEntry
}

func (f registryFetcher) Reach(context.Context, domain.Week) ([]domain.ArtifactWeek, error) {
	return f.reach, nil
}

func (f registryFetcher) Delivery(context.Context, domain.Week) ([]domain.DeliveryWeek, error) {
	return f.repos, nil
}

func (f registryFetcher) Rollouts(context.Context) ([]RolloutRow, error) { return f.rolls, nil }

func (f registryFetcher) TimelineEntries(context.Context) ([]TimelineEntry, error) {
	return f.entries, nil
}

// A change's target is stored as text and read back into what it names; anything else is an
// event, never a change to the wrong thing.
func TestTargetsReadBack(t *testing.T) {
	for _, c := range []struct {
		stored, text, short string
	}{
		{ArtifactTarget("command", "deploy-check"), "deploy-check (command)", "deploy-check"},
		{ArtifactTarget("instructions", "acme-standards.md"), "acme-standards.md (rule or instructions file)", "acme-standards"},
		{TargetOrgClaudeMD, "the organization's CLAUDE.md", "org CLAUDE.md"},
		{RepoTarget("example/payments-api"), "CLAUDE.md in example/payments-api", "payments-api CLAUDE.md"},
	} {
		tg, ok := ParseTarget(c.stored)
		if !ok || tg.Text() != c.text || tg.Short() != c.short {
			t.Errorf("%q: read %+v (%v), text %q short %q; want %q, %q", c.stored, tg, ok, tg.Text(), tg.Short(), c.text, c.short)
		}
	}
	for _, bad := range []string{"", "artifact:", "artifact:skill", "artifact:/x", "claude-md:repo:", "claude-md:team"} {
		if _, ok := ParseTarget(bad); ok {
			t.Errorf("%q read as a target", bad)
		}
	}
}

// A recorded change is a timeline marker of its own kind: on the Changes lane, linked to its own
// page, drawn on charts as "<name> changed" with what it changed in
// the tooltip. It counts toward the two-changes warning like any change; a hand entry stays a hand
// entry.
func TestRecordedChangesAreMarkedAsChanges(t *testing.T) {
	ctx := context.Background()
	week := domain.Week("2026-W17")
	f := registryFetcher{
		rolls: []RolloutRow{{Artifact: "deploy-check", Kind: "command", Arrived: "2026-03-02", Mode: "org"}},
		entries: []TimelineEntry{
			{ID: 1, Day: "2026-04-07", Title: "Added a staging check", Target: ArtifactTarget("command", "deploy-check"), Goal: "loops"},
			{ID: 2, Day: "2026-04-08", Title: "Team event"},
			{ID: 3, Day: "2026-04-14", Title: "Shorter build section", Target: TargetOrgClaudeMD},
		},
	}
	ms, err := timelineMarkers(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	marks := marksOn(ms, []string{"W10", "W15", "W16"})
	want := []ChartMark{
		{Index: 0, Short: "deploy-check", Kind: "rollout"},
		{Index: 1, Short: "deploy-check changed", Kind: "change"},
		{Index: 1, Short: "Team event", Kind: "hand entry"},
		{Index: 2, Short: "org CLAUDE.md changed", Kind: "change"},
	}
	if len(marks) != len(want) {
		t.Fatalf("marks = %+v", marks)
	}
	for i, w := range want {
		if m := marks[i]; m.Index != w.Index || m.Short != w.Short || m.Kind != w.Kind {
			t.Errorf("mark %d = %+v, want %+v", i, m, w)
		}
	}
	if got := marks[1].Label; got != "7 Apr · deploy-check (command): Added a staging check" {
		t.Errorf("change tooltip = %q", got)
	}

	v, err := TimelineView(ctx, f, nil, f, week)
	if err != nil {
		t.Fatal(err)
	}
	lanes := map[string]TimelineLane{}
	for _, l := range v.Lanes.Lanes {
		lanes[l.Name] = l
	}
	// The Changes lane says it is a change, so its label is only what changed.
	if ch := lanes["Changes"]; len(ch.Dots) != 2 || ch.Dots[0].Label != "deploy-check" || ch.Dots[1].Label != "org CLAUDE.md" || !strings.HasPrefix(ch.Dots[0].Href, "/artifacts/rollouts/1?") {
		t.Errorf("Changes lane = %+v", ch.Dots)
	}
	if ro := lanes["Rollouts"]; len(ro.Dots) != 1 || ro.Dots[0].Label != "deploy-check" {
		t.Errorf("Rollouts lane = %+v", ro.Dots)
	}
	for _, m := range v.Markers {
		switch m.ID {
		case 1:
			if m.Kind != "change" || m.What != "deploy-check (command)" || m.Href == "" || !strings.Contains(m.Warning, "Team event") {
				t.Errorf("the deploy-check change = %+v", m)
			}
		case 2:
			if m.Kind != "hand entry" || m.What != "" {
				t.Errorf("the team event = %+v", m)
			}
		}
	}
	// The artifact page's warning is about its rollout, never about a later change to it.
	if w := rolloutWarning(ctx, f, "command", "deploy-check"); w != "" {
		t.Errorf("rollout warning = %q, want none (nothing else landed in W10)", w)
	}
}

// The registry lists rollouts and changes newest first, in the forms' words. Its suggestions name
// only what a screen would name: the organization's own and built-ins always, anything else once
// floor people used it; repositories once floor people worked in them.
func TestRegistryViewListsAndSuggestsWithinTheFloor(t *testing.T) {
	ctx := context.Background()
	f := registryFetcher{
		reach: []domain.ArtifactWeek{
			{Artifact: "deploy-check", Kind: "command", IsOrg: true, People: 2},
			{Artifact: "Explore", Kind: "subagent", IsBuiltin: true, People: 1},
			{Artifact: "repo-map", Kind: "skill", People: 9},
			{Artifact: "notes-to-self", Kind: "skill", People: 1},
		},
		repos: []domain.DeliveryWeek{{Repo: "example/payments-api", People: 8}, {Repo: "example/side-project", People: 2}},
		rolls: []RolloutRow{
			{Artifact: "deploy-check", Kind: "command", Arrived: "2026-03-02", Mode: "org", Goal: "loops"},
			{Artifact: "repo-map", Kind: "skill", Arrived: "2026-03-23", Mode: "chosen"},
		},
		entries: []TimelineEntry{
			{ID: 1, Day: "2026-04-07", Title: "Added a staging check", Target: ArtifactTarget("command", "deploy-check")},
			{ID: 2, Day: "2026-04-08", Title: "Team event"},
			{ID: 3, Day: "2026-04-14", Title: "Shorter build section", Target: RepoTarget("example/mobile-app")},
		},
	}
	v, err := RegistryView(ctx, f, nil, f, "2026-W17", RegistryPrefill{})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Rollouts) != 2 || v.Rollouts[0].Artifact != "repo-map" || v.Rollouts[0].ModeText != "teams chose it" || v.Rollouts[1].GoalText != "Fewer retry loops" {
		t.Errorf("rollouts = %+v", v.Rollouts)
	}
	if len(v.Changes) != 2 || v.Changes[0].What != "CLAUDE.md in example/mobile-app" || v.Changes[1].Href == "" || v.Changes[0].GoalTxt != "The usual for its kind" {
		t.Errorf("changes = %+v (the team event belongs on the Timeline only)", v.Changes)
	}
	if got := strings.Join(v.Artifacts, ","); got != "Explore,deploy-check,repo-map" {
		t.Errorf("suggested artifacts = %s, want no name fewer than five people use", got)
	}
	if got := strings.Join(v.Repos, ","); got != "example/mobile-app,example/payments-api" {
		t.Errorf("suggested repositories = %s", got)
	}

	edit, _ := RegistryView(ctx, f, nil, f, "2026-W17", RegistryPrefill{Rollout: true, Artifact: "deploy-check", Kind: "command"})
	if r := edit.Rollout; !r.Editing || r.Arrived != "2026-03-02" || r.Goal != "loops" {
		t.Errorf("edit form = %+v, want the row's values", r)
	}
	change, _ := RegistryView(ctx, f, nil, f, "2026-W17", RegistryPrefill{What: "artifact", Artifact: "deploy-check", Kind: "command"})
	if c := change.Change; c.What != "artifact" || c.Artifact != "deploy-check" || c.Kind != "command" || change.Rollout.Editing {
		t.Errorf("change form = %+v", c)
	}
}

// An artifact page shows when it last changed, counting only changes up to the week on screen.
func TestLastChangeStat(t *testing.T) {
	stats := []Stat{{Label: "Rolled out"}, {Label: "Using it this week"}}
	cs := []TimelineEntry{{Day: "2026-03-30", Title: "First fix"}, {Day: "2026-04-07", Title: "Added a staging check"}, {Day: "2026-05-04", Title: "Later"}}
	got := withLastChange(stats, cs, "2026-W15")
	if len(got) != 3 || got[1].Label != "Last changed" || got[1].Value != "7 Apr 2026" || got[1].Sub != "2 changes recorded · Added a staging check" {
		t.Errorf("stats = %+v", got)
	}
	if got := withLastChange(stats, cs, "2026-W13"); len(got) != 2 {
		t.Errorf("before any change: %+v", got)
	}
}

// changeFetcher is registryFetcher with each person's sides around a change; it records the
// scope and weeks it was asked for.
type changeFetcher struct {
	registryFetcher
	sides  []domain.ChangeSides
	asked  *domain.ChangeScope
	before *[2]domain.Week
	after  *[2]domain.Week
}

func (f changeFetcher) ChangeSides(_ context.Context, scope domain.ChangeScope, b, a [2]domain.Week) ([]domain.ChangeSides, error) {
	*f.asked, *f.before, *f.after = scope, b, a
	return f.sides, nil
}

// side is one side's sums: calls with failed of them failing, sessions with loops among them.
func side(calls, failed, sessions, loops int) domain.SideSums {
	return domain.SideSums{Calls: calls, Failed: failed, Sessions: sessions, Loops: loops, Turns: sessions * 4, CostUSD: float64(sessions)}
}

// A recorded change's page compares the sessions it touched in the four weeks before it with the
// weeks after, up to the week on screen, and checks against the same people's other sessions.
// The organization's CLAUDE.md touches every session and has no check; a change whose after
// weeks have not come yet has nothing to compare; a hand entry has no such page.
func TestChangePageComparesBeforeAndAfterWithACheck(t *testing.T) {
	ctx := context.Background()
	var sides []domain.ChangeSides
	for i := 0; i < 6; i++ {
		sides = append(sides, domain.ChangeSides{
			InBefore: side(100, 10, 10, 3), InAfter: side(100, 4, 10, 1),
			OutBefore: side(80, 8, 8, 2), OutAfter: side(80, 8, 8, 2),
		})
	}
	f := changeFetcher{
		registryFetcher: registryFetcher{entries: []TimelineEntry{
			{ID: 1, Day: "2026-04-07", Title: "Added a staging check", Target: ArtifactTarget("command", "deploy-check")},
			{ID: 2, Day: "2026-04-08", Title: "Team event"},
			{ID: 3, Day: "2026-03-17", Title: "Shorter build section", Target: TargetOrgClaudeMD, Goal: "start"},
			{ID: 4, Day: "2026-03-10", Title: "Payments notes", Target: RepoTarget("example/payments-api")},
		}},
		sides: sides, asked: &domain.ChangeScope{}, before: &[2]domain.Week{}, after: &[2]domain.Week{},
	}
	v, err := ChangeView(ctx, f, nil, f, "2026-W17", 1)
	if err != nil {
		t.Fatal(err)
	}
	if *f.asked != (domain.ChangeScope{Kind: "command", Name: "deploy-check"}) || *f.before != [2]domain.Week{"2026-W11", "2026-W14"} || *f.after != [2]domain.Week{"2026-W16", "2026-W17"} {
		t.Errorf("asked for %+v over %v and %v, want deploy-check, W11-W14 against W16-W17 (capped at the week on screen)", *f.asked, *f.before, *f.after)
	}
	h := v.Help
	if h.Empty != "" || h.N != 6 || h.Span != "W11 to W14 before, W16 to W17 after" {
		t.Fatalf("help = %+v", h)
	}
	m := h.Measures[0]
	if m.Key != "loops" || !m.Main || !strings.Contains(string(m.Headline), "In sessions with deploy-check: <b>10.0</b> retry loops per 100 sessions after the change, <b>30.0</b> in the four weeks before.") {
		t.Errorf("main measure = %s %q", m.Key, m.Headline)
	}
	if !strings.Contains(string(m.Control), "Their other sessions in the same weeks: <b>25.0</b> after, <b>25.0</b> before (+0%) · 6 people") {
		t.Errorf("check = %q", m.Control)
	}
	if !strings.Contains(h.Warning, "Team event") {
		t.Errorf("warning = %q, want the team event in the same week", h.Warning)
	}
	if len(v.Stats) != 3 || v.Stats[1].Value != "Retry loops" || v.Stats[2].Value != "6" || v.WhatHref == "" {
		t.Errorf("stats = %+v, link %q", v.Stats, v.WhatHref)
	}

	org, _ := ChangeView(ctx, f, nil, f, "2026-W17", 3)
	if *f.asked != (domain.ChangeScope{}) || org.Help.Measures[0].Key != "start" || !strings.Contains(string(org.Help.Measures[0].Control), "Nothing to check against") || !strings.Contains(string(org.Help.Measures[0].Headline), "In all sessions:") {
		t.Errorf("org CLAUDE.md: asked %+v, first measure %+v", *f.asked, org.Help.Measures[0])
	}
	if !strings.Contains(org.Help.Method, "no sessions without it") {
		t.Errorf("org method = %q", org.Help.Method)
	}
	repo, _ := ChangeView(ctx, f, nil, f, "2026-W17", 4)
	if f.asked.Repo != "example/payments-api" || !strings.Contains(repo.Help.Method, "only when it committed there") || repo.Help.Measures[0].Control == "" {
		t.Errorf("repository: asked %+v, method %q", *f.asked, repo.Help.Method)
	}
	early, _ := ChangeView(ctx, f, nil, f, "2026-W15", 1)
	if !strings.Contains(early.Help.Empty, "nothing to compare yet") || len(early.Stats) != 2 {
		t.Errorf("in the change's own week: %+v", early.Help)
	}
	if hand, _ := ChangeView(ctx, f, nil, f, "2026-W17", 2); !hand.NotFound {
		t.Error("a hand entry has a change page")
	}
	f.sides = sides[:4]
	few, _ := ChangeView(ctx, f, nil, f, "2026-W17", 1)
	if !strings.Contains(few.Help.Empty, "Fewer than 5 people") {
		t.Errorf("four people: %q", few.Help.Empty)
	}
}
