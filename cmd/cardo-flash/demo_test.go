package main

// The answer-key check: seed a scenario into a temporary data dir through the real pipeline, then
// compare what the rollups hold with what the generator says it planted. The floor is checked the
// way the screens apply it (rollup.Artifacts, rollup.Teams), so a name under five people that a
// screen would show fails here.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/demo"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform"
)

// Each scenario is seeded once per test run and shared: the tests only read it, and a seed is the
// slow, disk-heavy part (tens of megabytes per scenario).
var (
	seedMu    sync.Mutex
	seedDir   string
	seedCache = map[string]seeded{}
)

type seeded struct {
	store *sqlite.Store
	key   demo.Key
	dir   string
}

// pseudonymFor is the pseudonym the seed gave an invented person's email in scenario's data
// directory: the same hasher and the same enrollment preparation.
func pseudonymFor(t *testing.T, scenario, email string) string {
	t.Helper()
	seedMu.Lock()
	sd, ok := seedCache[scenario]
	seedMu.Unlock()
	if !ok {
		t.Fatalf("scenario %s not seeded", scenario)
	}
	hasher, err := loadHasher(sd.dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := platform.Load(sd.dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := enroll.New(nil, platform.Clock{}, hasher, cfg.ServerID).Prepare(email)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMain(m *testing.M) {
	code := m.Run()
	for _, sd := range seedCache {
		sd.store.Close()
	}
	if seedDir != "" {
		os.RemoveAll(seedDir)
	}
	os.Exit(code)
}

func seedForTest(t *testing.T, scenario string) (*sqlite.Store, demo.Key) {
	t.Helper()
	seedMu.Lock()
	defer seedMu.Unlock()
	if sd, ok := seedCache[scenario]; ok {
		return sd.store, sd.key
	}
	if seedDir == "" {
		d, err := os.MkdirTemp("", "cardo-flash-demo-")
		if err != nil {
			t.Fatal(err)
		}
		seedDir = d
	}
	dir := filepath.Join(seedDir, scenario)
	res, err := platform.Init(platform.InitOptions{DataDir: dir, Bind: platform.DefaultBind, Port: platform.DefaultPort})
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "key.json")
	stdout := os.Stdout
	os.Stdout, _ = os.Open(os.DevNull)
	err = seedScenario(res.Config, scenario, 1, keyPath)
	os.Stdout = stdout
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(platform.DemoScenarioDBPath(dir, scenario))
	if err != nil {
		t.Fatal(err)
	}
	k, err := readKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	seedCache[scenario] = seeded{store, k, dir}
	return store, k
}

func readKey(path string) (demo.Key, error) {
	var k demo.Key
	b, err := os.ReadFile(path)
	if err != nil {
		return k, err
	}
	return k, json.Unmarshal(b, &k)
}

// weekRows reads every artifact_week row, by week label in order.
func weekRows(t *testing.T, s *sqlite.Store) (weeks []string, rows map[string][]domain.ArtifactWeek) {
	t.Helper()
	q, err := s.DB().QueryContext(context.Background(),
		`SELECT week, artifact, kind, is_org, is_builtin, people, sessions, uses FROM artifact_week ORDER BY week, people DESC, artifact`)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	rows = map[string][]domain.ArtifactWeek{}
	for q.Next() {
		var r domain.ArtifactWeek
		var week string
		if err := q.Scan(&week, &r.Artifact, &r.Kind, &r.IsOrg, &r.IsBuiltin, &r.People, &r.Sessions, &r.Uses); err != nil {
			t.Fatal(err)
		}
		if _, ok := rows[week]; !ok {
			weeks = append(weeks, week)
		}
		rows[week] = append(rows[week], r)
	}
	return weeks, rows
}

func named(rows []domain.ArtifactWeek, floor int, artifact string) bool {
	for _, r := range rollup.Artifacts(rows, floor) {
		if r.Artifact == artifact {
			return true
		}
	}
	return false
}

func TestDemoRolloutMatchesItsAnswerKey(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds a ten-week organization")
	}
	store, key := seedForTest(t, "rollout")
	weeks, rows := weekRows(t, store)
	if len(weeks) != key.Weeks {
		t.Fatalf("weeks with artifact rows: %d, key says %d", len(weeks), key.Weeks)
	}

	// Every tracked artifact's weekly reach in the rollups is what the generator sent.
	for track, byWeek := range key.Reach {
		kind, name := track[:strings.IndexByte(track, '/')], track[strings.IndexByte(track, '/')+1:]
		if kind == "plugin-installed" {
			continue // availability has no weekly rollup row
		}
		for i, w := range weeks {
			got := 0
			for _, r := range rows[w] {
				if r.Artifact == name && r.Kind == kind {
					got = r.People
				}
			}
			if want := byWeek[i+1]; got != want {
				t.Errorf("%s week %d: %d people in artifact_week, key says %d", track, i+1, got, want)
			}
		}
	}

	floor := key.Floor
	// /standup: other until it crosses five (week 6), then named; registered in week 7, so named
	// in week 9 at four people too.
	for i, w := range weeks {
		want := i >= 5
		if got := named(rows[w], floor, "standup"); got != want {
			t.Errorf("standup week %d: named=%v, want %v", i+1, got, want)
		}
	}
	// The personal skill never shows by name.
	for i, w := range weeks {
		if named(rows[w], floor, "notes-to-self") || named(rows[w], floor, "perf-probe") {
			t.Errorf("week %d: a below-floor home-grown skill is named", i+1)
		}
	}
	// The four-person team never has a row.
	for _, tk := range key.Teams {
		if tk.Named {
			continue
		}
		q := store.DB().QueryRowContext(context.Background(),
			`SELECT COALESCE(MAX(people), 0) FROM team_week WHERE team = ?`, tk.Name)
		var most int
		if err := q.Scan(&most); err != nil {
			t.Fatal(err)
		}
		if most >= floor {
			t.Errorf("team %s reaches %d people in a week; the floor would name it", tk.Name, most)
		}
	}

	// test-writer: a before and after for eight people, failed calls falling.
	ba, err := store.BeforeAfter(context.Background(), "test-writer", "skill")
	if err != nil {
		t.Fatal(err)
	}
	var story demo.StoryKey
	for _, s := range key.Stories {
		if s.ID == "skill-before-after" {
			story = s
		}
	}
	if ba.People != int(story.Figures["people"]) {
		t.Errorf("test-writer before/after: %d people, key says %v", ba.People, story.Figures["people"])
	}
	if got, want := ba.Volumes.ToolCallsBefore, int(story.Figures["calls_before"]); got != want {
		t.Errorf("test-writer tool calls before: screen %d, key %d", got, want)
	}
	if got, want := ba.Volumes.ToolCallsAfter, int(story.Figures["calls_after"]); got != want {
		t.Errorf("test-writer tool calls after: screen %d, key %d", got, want)
	}
	if !(ba.Median.FailedPer100After < ba.Median.FailedPer100Before) {
		t.Errorf("test-writer: failed per 100 should fall, got %.1f -> %.1f", ba.Median.FailedPer100Before, ba.Median.FailedPer100After)
	}
}

// The floor holds on the detail pages too: the weeks /standup spread below five people stay
// hidden after it is registered, and a before/after of fewer people than the floor draws nothing.
func TestDemoDetailPagesKeepTheFloor(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds a ten-week organization")
	}
	store, key := seedForTest(t, "rollout")
	ctx := context.Background()
	weeks, _ := weekRows(t, store)
	last := domain.Week(weeks[len(weeks)-1])
	clk := fixedClock(time.Now())

	standup, err := ui.ArtifactDetailView(ctx, clk, store, store, last, "command", "standup")
	if err != nil {
		t.Fatal(err)
	}
	// Weeks 1 to 6 were home-grown (registered in week 7): the ones under the floor are hidden.
	want := 0
	for wk := 1; wk <= 6; wk++ {
		if n := key.Reach["command/standup"][wk]; n > 0 && n < key.Floor {
			want++
		}
	}
	hidden := 0
	for _, row := range standup.ReachRows {
		if row.Below != "" {
			hidden++
			if row.People != 0 || row.Share != "—" {
				t.Errorf("standup %s: hidden week still shows %d people, share %s", row.Week, row.People, row.Share)
			}
		}
	}
	if want == 0 || hidden != want {
		t.Errorf("standup: %d weeks hidden by the floor, want %d", hidden, want)
	}
	// The chart starts at the first week the name could be shown (week 9's four people are after
	// registration, an org name, so they may be plotted).
	if vs := standup.Reach.Values; len(vs) == 0 || vs[0] < float64(key.Floor) {
		t.Errorf("standup reach chart starts below the floor: %v", vs)
	}

	docs, err := ui.ArtifactDetailView(ctx, clk, store, store, last, "plugin", "acme-docs")
	if err != nil {
		t.Fatal(err)
	}
	if docs.BA.Empty == "" || len(docs.BA.Primary.Dots.Before) > 0 {
		t.Errorf("acme-docs before/after with %d people must draw nothing, got %+v", docs.BA.N, docs.BA.Primary)
	}
}

func TestDemoScenariosLoadWithoutRefusals(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds organizations")
	}
	for _, sc := range demo.Scenarios() {
		name := sc.Name
		t.Run(name, func(t *testing.T) {
			if sc.Slow && os.Getenv("CARDO_FLASH_TEST_SLOW_DEMO") == "" {
				t.Skip("seeding takes minutes; set CARDO_FLASH_TEST_SLOW_DEMO=1")
			}
			store, key := seedForTest(t, name)
			var sessions, unnamedTeams int
			if err := store.DB().QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil {
				t.Fatal(err)
			}
			if sessions == 0 {
				t.Fatal("no sessions loaded")
			}
			for _, tk := range key.Teams {
				if !tk.Named {
					unnamedTeams++
					var most int
					_ = store.DB().QueryRow(`SELECT COALESCE(MAX(people), 0) FROM team_week WHERE team = ?`, tk.Name).Scan(&most)
					if most >= key.Floor {
						t.Errorf("team %s reaches the floor", tk.Name)
					}
				}
			}
			// Spend's split by area and team never names a team under the floor, and Workflow
			// names no team at all: friction is compared by tool and repository.
			weeks, _ := weekRows(t, store)
			last := domain.Week(weeks[len(weeks)-1])
			sp, err := ui.SpendView(context.Background(), store, store, last)
			if err != nil {
				t.Fatal(err)
			}
			wf, err := ui.WorkflowView(context.Background(), store, store, last)
			if err != nil {
				t.Fatal(err)
			}
			wfRows := append(append(append([]ui.BreakdownRow{}, wf.LoopTable.Rows...), wf.DenialTable.Rows...), wf.HookTable.Rows...)
			for _, tk := range key.Teams {
				for _, r := range sp.TeamTable.Rows {
					if !tk.Named && r.Name == tk.Name {
						t.Errorf("team %s (%d people) is named on Spend's split", tk.Name, tk.Size)
					}
				}
				for _, r := range wfRows {
					if r.Name == tk.Name {
						t.Errorf("team %s is a row on Workflow", tk.Name)
					}
				}
			}
			if len(sp.TeamTable.Rows) == 0 || sp.TeamsNote == "" && unnamedTeams > 0 {
				t.Errorf("spend team split: %d rows, note %q", len(sp.TeamTable.Rows), sp.TeamsNote)
			}
			if v, _ := store.Get(context.Background(), "demo_scenario"); v != name {
				t.Errorf("demo_scenario setting = %q", v)
			}
		})
	}
}

// screenText renders one part of a page for a week, as the text a person reads there. target is
// the fact's Target (an artifact "kind/name", or a person's email on the private page).
func screenText(t *testing.T, scenario string, store *sqlite.Store, screen, target string, week domain.Week) string {
	t.Helper()
	ctx := context.Background()
	start, _, err := rollup.WeekRange(week)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	// A table row reads as its name, the facts on its hover, then each column with its heading:
	// "search 6 people · mostly opus | Spend $412.00 +210% | Cache read 81% | Model calls 1,204".
	table := func(bt ui.BreakdownTable) {
		for _, r := range bt.Rows {
			b.WriteString(r.Name)
			if r.Kind != "" {
				b.WriteString(" [" + r.Kind + "]")
			}
			b.WriteString(" " + r.Tip + " | " + bt.ValueHead + " " + r.Value)
			if r.Delta != "" {
				b.WriteString(" " + r.Delta)
			}
			if bt.ExtraHead != "" {
				b.WriteString(" | " + bt.ExtraHead + " " + r.Extra)
			}
			for i, h := range bt.MoreHeads {
				if i < len(r.More) {
					b.WriteString(" | " + h + " " + r.More[i])
				}
			}
			if bt.VolumeHead != "" {
				b.WriteString(" | " + bt.VolumeHead + " " + r.Volume)
			}
			b.WriteString("\n")
		}
		if len(bt.Rows) == 0 {
			b.WriteString(bt.Empty + "\n")
		}
	}
	switch screen {
	case demo.ScreenFeed:
		ov, err := ui.OverviewView(ctx, fixedClock(time.Unix(start+7*86400-1, 0)), store, store, store, week)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range ov.Widgets {
			for _, s := range w.Stories {
				b.WriteString(s.Title + " · " + s.Text + "\n")
			}
		}
	case demo.ScreenOverview:
		var layout []ui.LayoutItem
		for _, g := range ui.Gallery() {
			layout = append(layout, ui.LayoutItem{ID: g.ID, Size: g.Sizes[len(g.Sizes)-1]})
		}
		ov, err := ui.OverviewWithLayout(ctx, fixedClock(time.Unix(start+7*86400-1, 0)), store, store, store, week, layout)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range ov.Widgets {
			b.WriteString("[" + w.ID + "] " + w.Title + " " + w.Empty + " " + string(w.Vol) + "\n")
			for _, s := range w.Stories {
				b.WriteString(s.Title + " · " + s.Text + "\n")
			}
			if c := w.Chart; c != nil {
				for _, it := range c.Items {
					b.WriteString(it.Label + " " + it.ValueText + " " + it.Note + "\n")
				}
				for _, it := range c.Bars {
					b.WriteString(it.Label + "\n")
				}
				for _, s := range c.Series {
					b.WriteString(s.Name + "\n")
				}
				for _, s := range c.Steps {
					b.WriteString(s.Label + " " + s.Note + "\n")
				}
				for _, p := range c.Panels {
					b.WriteString(p.Title + " " + p.Note + "\n")
				}
				b.WriteString(strings.Join(c.Rows, " ") + "\n")
			}
			for _, l := range w.Legend {
				b.WriteString(l.Label + "\n")
			}
		}
	case demo.ScreenSponsor:
		ov, err := ui.OverviewWithLayout(ctx, fixedClock(time.Unix(start+7*86400-1, 0)), store, store, store, week, ui.SponsorLayout())
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range ov.Widgets {
			b.WriteString("[" + w.ID + "] " + w.Empty + " " + string(w.Vol) + "\n")
			for _, s := range w.Stories {
				b.WriteString(s.Title + " · " + s.Text + "\n")
			}
		}
	case demo.ScreenSpendTeams:
		sp, err := ui.SpendView(ctx, store, store, week)
		if err != nil {
			t.Fatal(err)
		}
		table(sp.TeamTable)
		b.WriteString(sp.TeamsNote + "\n")
	case demo.ScreenSpendVersions:
		sp, err := ui.SpendView(ctx, store, store, week)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(string(sp.VersionsLine) + "\n")
		table(sp.VersionTable)
	case demo.ScreenSpendStart:
		sp, err := ui.SpendView(ctx, store, store, week)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(string(sp.StartLine) + "\n")
		table(sp.StartTable)
	case demo.ScreenWorkflowFriction, demo.ScreenWorkflowHooks, demo.ScreenWorkflowSteps:
		wf, err := ui.WorkflowView(ctx, store, store, week)
		if err != nil {
			t.Fatal(err)
		}
		switch screen {
		case demo.ScreenWorkflowFriction:
			b.WriteString(string(wf.DenialLine) + "\n")
			table(wf.DenialTable)
		case demo.ScreenWorkflowSteps:
			b.WriteString(string(wf.LoopLine) + "\n")
			table(wf.LoopTable)
			b.WriteString(wf.LoopStepsNote + "\n")
		default:
			b.WriteString(string(wf.HookLine) + "\n")
			table(wf.HookTable)
		}
	case demo.ScreenArtifacts:
		av, err := ui.ArtifactsView(ctx, store, store, week, ui.ArtifactsOpts{Filter: "all"})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range av.Rows {
			fmt.Fprintf(&b, "%s %s %s %d people %d uses\n", r.Name, r.Kind, r.ScopeText, r.People, r.Uses)
		}
	case demo.ScreenArtifact:
		kind, name, ok := strings.Cut(target, "/")
		if !ok {
			t.Fatalf("artifact fact target %q is not kind/name", target)
		}
		d, err := ui.ArtifactDetailView(ctx, fixedClock(time.Unix(start+7*86400-1, 0)), store, store, week, kind, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range d.Stats {
			b.WriteString(st.Label + " " + st.Value + " " + st.Sub + "\n")
		}
		for _, r := range d.AreaTable.Rows {
			b.WriteString(r.Name + " " + r.Value + " of " + r.Volume + "\n")
		}
		for _, row := range d.VersionTable.Rows {
			for i, c := range row {
				if i > 0 {
					b.WriteString(" " + d.VersionTable.Cols[i] + " ")
				}
				b.WriteString(string(c))
			}
			b.WriteString("\n")
		}
		h := d.Help
		b.WriteString(h.Warning + "\n" + string(h.Headline) + " " + h.Change + "\n" + h.Sub + "\n" + h.Empty + "\n" + d.AreaNote + "\n" + d.VersionsNote + "\n")
		// Every measure of "Did it help?": "[loops main] In sessions with … −37%", and
		// "[unseen]" when the rollout says Cardo Flash does not see what it is for.
		if h.Unseen {
			b.WriteString("[unseen]\n")
		}
		for _, m := range h.Measures {
			tag := m.Key
			if m.Main {
				tag += " main"
			}
			b.WriteString("[" + tag + "] " + string(m.Headline) + " " + m.Change + m.Empty + "\n")
		}
		for _, l := range d.ChangeLinks {
			b.WriteString("[change] " + l.Text + "\n")
		}
	case demo.ScreenChange:
		entries, err := store.TimelineEntries(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var id int64
		for _, e := range entries {
			if e.Title == target && e.Target != "" {
				id = e.ID
			}
		}
		if id == 0 {
			t.Fatalf("no recorded change titled %q", target)
		}
		c, err := ui.ChangeView(ctx, store, store, store, week, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range c.Stats {
			b.WriteString(st.Label + " " + st.Value + " " + st.Sub + "\n")
		}
		h := c.Help
		b.WriteString(h.Warning + "\n" + h.Empty + "\n")
		// "[failed main] In sessions with deploy-check: … −24%", then the check under it.
		for _, m := range h.Measures {
			tag := m.Key
			if m.Main {
				tag += " main"
			}
			b.WriteString("[" + tag + "] " + string(m.Headline) + " " + m.Change + m.Empty + "\n  " + string(m.Control) + "\n")
		}
	case demo.ScreenTimeline:
		tv, err := ui.TimelineView(ctx, store, store, store, week)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range tv.Markers {
			b.WriteString(m.Title + " " + m.Note + " " + string(m.Judgement) + " " + m.Warning + "\n")
			// A Claude Code version change is read from the data and comes most weeks: it never
			// raises the two-changes warning.
			if strings.Contains(m.Warning, "became the version most people ran") {
				t.Errorf("%s: a Claude Code version change raised a two-changes warning: %s", week, m.Warning)
			}
		}
		for _, m := range tv.Versions {
			b.WriteString("[Claude Code] " + m.WeekLabel + " " + m.Title + " · " + m.Note + "\n")
		}
		// The picture: each lane's labels, "red" on a version drawn in the warning colour.
		for _, l := range tv.Lanes.Lanes {
			for _, d := range l.Dots {
				red := ""
				if d.Alert {
					red = " red"
				}
				b.WriteString("[lane " + l.Name + "] " + d.Label + red + "\n")
			}
		}
		if tv.LanesNote != "" {
			b.WriteString("[lanes note] " + string(tv.LanesNote) + "\n")
		}
	case demo.ScreenMe:
		me, err := ui.MeView(ctx, store, store, week, pseudonymFor(t, scenario, target))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range me.Metrics {
			b.WriteString(m.Label + " " + m.Value + " " + m.Note + "\n")
		}
		// Each of the person's lines: "[cost main] <headline>", then the changes drawn on it.
		for _, tr := range me.Trends {
			main := ""
			if tr.Main {
				main = " main"
			}
			b.WriteString("[" + tr.Key + main + "] " + string(tr.Headline) + tr.Empty + "\n")
			for _, mk := range tr.Chart.Marks {
				b.WriteString("  mark " + mk.Label + "\n")
			}
		}
		if me.Suggestion != nil {
			b.WriteString(string(me.Suggestion.Text) + "\n")
		}
	default:
		t.Fatalf("unknown screen %q in the key", screen)
	}
	return b.String()
}

// Every screen fact in the key holds on the screen it names: what a story must show is there in
// its week, and what the floor hides is absent in every week.
func TestDemoScreensMatchTheKey(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds organizations")
	}
	for _, sc := range demo.Scenarios() {
		name := sc.Name
		t.Run(name, func(t *testing.T) {
			if sc.Slow && os.Getenv("CARDO_FLASH_TEST_SLOW_DEMO") == "" {
				t.Skip("seeding takes minutes; set CARDO_FLASH_TEST_SLOW_DEMO=1")
			}
			store, key := seedForTest(t, name)
			start, err := time.Parse("2006-01-02", key.Start)
			if err != nil {
				t.Fatal(err)
			}
			weekOf := func(w int) domain.Week { return rollup.WeekOf(start.AddDate(0, 0, 7*(w-1)+3)) }
			facts := 0
			for _, s := range key.Stories {
				for _, f := range s.Shows {
					weeks := []int{f.Week}
					if f.Week == 0 {
						weeks = nil
						for w := 1; w <= key.Weeks; w++ {
							weeks = append(weeks, w)
						}
					}
					for _, w := range weeks {
						facts++
						text := screenText(t, name, store, f.Screen, f.Target, weekOf(w))
						if got := strings.Contains(text, f.Contains); got == f.Absent {
							verb := "missing"
							if f.Absent {
								verb = "shown, and must not be"
							}
							t.Errorf("%s: week %d %s: %q %s\n--- screen ---\n%s", s.ID, w, f.Screen, f.Contains, verb, text)
						}
					}
				}
			}
			if facts == 0 {
				t.Fatal("the key has no screen facts")
			}
		})
	}
}

// Every scenario's Overview layout names real widgets at sizes they allow, and opens on its feed.
func TestDemoLayoutsAreValid(t *testing.T) {
	for _, sc := range demo.Scenarios() {
		layout, err := scenarioLayout(sc)
		if err != nil {
			t.Error(err)
			continue
		}
		if layout != "" && !strings.HasPrefix(layout, `[{"id":"stories"`) {
			t.Errorf("%s: the layout should open on the story feed, got %s", sc.Name, layout)
		}
	}
}

// On the Acme data, Spend lists 4 areas and 7 teams; the five teams under five people have no
// line, and neither has plat-infra, which would let Platform minus its shown teams give away
// plat-observability's three; the picker offers Acme and no test fixture.
func TestAcmeSplitsByAreaThenTeam(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds organizations")
	}
	store, key := seedForTest(t, "acme")
	start, err := time.Parse("2006-01-02", key.Start)
	if err != nil {
		t.Fatal(err)
	}
	last := rollup.WeekOf(start.AddDate(0, 0, 7*(key.Weeks-1)+3))
	sp, err := ui.SpendView(context.Background(), store, store, last)
	if err != nil {
		t.Fatal(err)
	}
	var areas, teams []string
	for _, r := range sp.TeamTable.Rows {
		if r.Indent {
			teams = append(teams, r.Name)
		} else {
			areas = append(areas, r.Name)
		}
	}
	if len(areas) != 4 || len(teams) != 7 {
		t.Fatalf("spend split: areas %v, teams %v; want 4 areas and 7 teams", areas, teams)
	}
	for _, small := range []string{"pay-fraud", "pay-billing", "plat-observability", "mobile-android", "mobile-web", "plat-infra"} {
		for _, n := range teams {
			if n == small {
				t.Errorf("team %s has a line", small)
			}
		}
	}
	if !demo.IsDemo("acme") || demo.IsDemo("rollout") || len(demo.DemoScenarios()) != 1 {
		t.Error("the demo picker must offer Acme only")
	}
}

// In the rollout scenario /standup spreads from one person to four before it crosses the floor.
// Its sparkline on the Artifacts list must not count those weeks: a home-grown name's week under
// the floor reads 0, as on its own page.
func TestSparklinesNeverCountUnderTheFloor(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds organizations")
	}
	store, key := seedForTest(t, "rollout")
	start, err := time.Parse("2006-01-02", key.Start)
	if err != nil {
		t.Fatal(err)
	}
	for w := 1; w <= key.Weeks; w++ {
		week := rollup.WeekOf(start.AddDate(0, 0, 7*(w-1)+3))
		av, err := ui.ArtifactsView(context.Background(), store, store, week, ui.ArtifactsOpts{Filter: "all"})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range av.Rows {
			if r.Scope != rollup.ScopeHome && r.Scope != "third" {
				continue // org and built-in names are always counted
			}
			for i, v := range r.Trend {
				if v > 0 && v < rollup.DefaultMinGroupSize {
					t.Errorf("week %d: %s's sparkline counts %v people at point %d", w, r.Name, v, i)
				}
			}
		}
	}
}
