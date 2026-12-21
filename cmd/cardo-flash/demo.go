package main

// `cardo-flash demo`: invented organizations for demo mode (internal/demo). `seed` generates one
// scenario and loads it through the real ingest pipeline into demo-<scenario>.db; `serve` mounts
// every demo database it finds beside the live one, and the owner switches between them. Nothing
// here ever touches the live database.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	adaptergithub "github.com/amanachenko/cardo-flash/internal/adapter/github"
	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/delivery"
	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/demo"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/ingest"
	"github.com/amanachenko/cardo-flash/internal/platform"
)

func cmdDemo(args []string) {
	if len(args) == 0 {
		fatal(errors.New("usage: cardo-flash demo seed|list|wipe [flags]"))
	}
	switch args[0] {
	case "seed":
		demoSeed(args[1:])
	case "list":
		demoList(args[1:])
	case "wipe":
		demoWipe(args[1:])
	default:
		fatal(fmt.Errorf("cardo-flash demo: unknown subcommand %q (seed, list, wipe)", args[0]))
	}
}

func demoDataDir(fs *flag.FlagSet) *string {
	home, _ := os.UserHomeDir()
	return fs.String("data-dir", envOr("CARDO_FLASH_DATA_DIR", platform.DefaultDataDir(os.Geteuid(), home)), "data directory")
}

func demoList(args []string) {
	fs := flag.NewFlagSet("demo list", flag.ExitOnError)
	dataDir := demoDataDir(fs)
	_ = fs.Parse(args)
	have := map[string]bool{}
	for _, d := range platform.DemoDatasets(*dataDir) {
		have[d.Name] = true
	}
	for _, s := range demo.Scenarios() {
		mark := " "
		if have[s.Name] {
			mark = "*"
		}
		fmt.Printf("%s %-9s %s\n  %s\n", mark, s.Name, s.Title, s.About)
	}
	if have[platform.TranscriptsDataset] {
		fmt.Printf("* %-9s imported Claude Code transcripts (cardo-flash import)\n", platform.TranscriptsDataset)
	}
	fmt.Println("\n* = loaded in", *dataDir)
}

func demoWipe(args []string) {
	fs := flag.NewFlagSet("demo wipe", flag.ExitOnError)
	dataDir := demoDataDir(fs)
	name := fs.String("scenario", "", "the scenario to remove (default: every invented scenario; demo.db is kept)")
	_ = fs.Parse(args)
	for _, d := range platform.DemoDatasets(*dataDir) {
		if d.Name == platform.TranscriptsDataset || (*name != "" && d.Name != *name) {
			continue
		}
		removeDB(d.Path)
		fmt.Println("removed", d.Path)
	}
}

func removeDB(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			fatal(err)
		}
	}
}

func demoSeed(args []string) {
	fs := flag.NewFlagSet("demo seed", flag.ExitOnError)
	dataDir := demoDataDir(fs)
	name := fs.String("scenario", "rollout", fmt.Sprintf("scenario to generate: %v, or all", demo.Names()))
	seed := fs.Int64("seed", 1, "random seed: the same seed gives the same organization")
	keyPath := fs.String("key", "", "write the answer key (JSON) here (optional)")
	_ = fs.Parse(args)
	names := []string{*name}
	if *name == "all" {
		names = demo.Names()
	}
	cfg, err := platform.Load(*dataDir)
	if err != nil {
		fatal(err)
	}
	for _, n := range names {
		kp := *keyPath
		if kp != "" && len(names) > 1 {
			kp = fmt.Sprintf("%s.%s.json", kp, n)
		}
		if err := seedScenario(cfg, n, *seed, kp); err != nil {
			fatal(err)
		}
	}
}

func seedScenario(cfg platform.Config, name string, seed int64, keyPath string) error {
	ctx := context.Background()
	began := time.Now()
	ds, err := demo.Generate(name, seed, time.Now())
	if err != nil {
		return err
	}
	hasher, err := loadHasher(cfg.DataDir)
	if err != nil {
		return err
	}
	path := platform.DemoScenarioDBPath(cfg.DataDir, name)
	removeDB(path) // a seed is a fresh organization, never a merge into an old one
	store, err := sqlite.Open(path)
	if err != nil {
		return err
	}
	defer store.Close()
	sc := ds.Scenario
	for _, kv := range [][2]string{
		{"retention_days", strconv.Itoa(demoRetentionDays)},
		{ui.KeyDemoDB, "true"},
		{ui.KeyDemoScenario, name},
		{ui.KeyMinGroupSize, strconv.Itoa(sc.Floor)},
		{"org_artifacts", sc.OrgPattern}, // the org flag is decided at ingest, so it goes first
		// The demo stands in for the git adapter (merges and reverts), so Delivery reads its rows.
		// Nothing syncs a demo database: a sync is a write, and writes go to the live one.
		{delivery.KeyGitProvider, "github"},
		{delivery.KeyCommitSource, "git"},
	} {
		if err := store.Set(ctx, kv[0], kv[1], "demo"); err != nil {
			return err
		}
	}
	if layout, err := scenarioLayout(sc); err != nil {
		return err
	} else if layout != "" {
		if err := store.Set(ctx, ui.KeyOverviewLayout, layout, "demo"); err != nil {
			return err
		}
	}
	st := newStack(store, hasher)
	if _, err := st.priceSync.Sync(ctx); err != nil {
		warnf("pricing sync: %v (cost estimates may be missing)", err)
	}
	clock := &setClock{}
	ld := &loader{pipeline: ingest.New(store, store, clock, hasher).WithEstimator(st.estimator),
		clock: clock, git: adaptergithub.NewStore(store.DB()), gitStandIn: true}

	pseudo := map[int]string{}
	prep := enroll.New(nil, platform.Clock{}, hasher, cfg.ServerID)
	for _, p := range ds.People {
		if pseudo[p.N], err = prep.Prepare(p.Email); err != nil {
			return err
		}
	}
	first, last := map[int]time.Time{}, map[int]demoSeen{}
	settings := ds.Settings
	failed := 0
	for i, s := range ds.Sessions {
		// Settings changes the history plants (a pattern widened when a command is registered)
		// apply once the load reaches their time, so the ingest sees them when a real server would.
		for len(settings) > 0 && !settings[0].At.After(s.S.Start) {
			if err := store.Set(ctx, settings[0].Key, settings[0].Value, "demo"); err != nil {
				return err
			}
			settings = settings[1:]
		}
		p := s.Person
		if err := ld.load(ctx, s.S, p.Email, pseudo[p.N], s.Hooks, demoPRs(s.PRs, pseudo[p.N])); err != nil {
			failed++
			warnf("%v", err)
			continue
		}
		if _, ok := first[p.N]; !ok {
			first[p.N] = s.S.Start
		}
		last[p.N] = demoSeen{s.S.End, s.S.AppVersion}
		if i > 0 && i%2000 == 0 {
			fmt.Fprintf(os.Stderr, "  %s: %d of %d sessions\n", name, i, len(ds.Sessions))
		}
	}
	for _, p := range ds.People {
		f, ok := first[p.N]
		if !ok {
			continue
		}
		if err := store.Enroll(ctx, domain.Enrollment{Pseudonym: pseudo[p.N], ServerID: cfg.ServerID,
			EnrolledAt: f.Unix(), LastSeenAt: last[p.N].at.Unix(), AppVersion: last[p.N].version}); err != nil {
			return err
		}
		if err := store.AssignTeam(ctx, pseudo[p.N], p.Team); err != nil {
			return err
		}
		if p.Area != "" {
			if err := store.AssignArea(ctx, pseudo[p.N], p.Area); err != nil {
				return err
			}
		}
	}
	if sc.Me > 0 && pseudo[sc.Me] != "" {
		if err := store.Set(ctx, ui.KeyDemoMe, pseudo[sc.Me], "demo"); err != nil {
			return err
		}
	}
	for _, r := range ds.Rollouts {
		if err := store.PutRollout(ctx, ui.RolloutRow{Artifact: r.Artifact, Kind: r.Kind,
			Arrived: ds.WeekStart(r.Week).Format("2006-01-02"), Mode: r.Mode, Note: r.Note, Goal: r.Goal}); err != nil {
			return err
		}
	}
	for _, n := range ds.Timeline {
		if _, err := store.AddTimelineEntry(ctx, ui.TimelineEntry{Day: n.Day.Format("2006-01-02"), Title: n.Title, Note: n.Note,
			Target: n.Target, Goal: n.Goal}); err != nil {
			return err
		}
	}
	weeks, err := st.builder.RebuildAll(ctx)
	if err != nil {
		return fmt.Errorf("rebuild rollups: %w", err)
	}
	if keyPath != "" {
		if err := ds.Key.WriteFile(keyPath); err != nil {
			return err
		}
	}
	fmt.Printf("%s: %d people, %d sessions (%d refused), %d weeks from %s, rollups %d weeks, %s -> %s\n",
		name, len(ds.People), len(ds.Sessions), failed, ds.Weeks, ds.Start.Format("2006-01-02"), weeks,
		time.Since(began).Round(time.Second), path)
	return nil
}

// demoPRs turns a demo session's pull requests into the rows the git adapter would save.
func demoPRs(prs []demo.PR, pseudo string) []domain.PullRequest {
	unix := func(t time.Time) int64 {
		if t.IsZero() {
			return 0
		}
		return t.Unix()
	}
	out := make([]domain.PullRequest, 0, len(prs))
	for _, p := range prs {
		state := "open"
		switch {
		case !p.Merged.IsZero():
			state = "merged"
		case !p.Closed.IsZero():
			state = "closed"
		}
		out = append(out, domain.PullRequest{Number: p.Number, Repo: p.Repo, Pseudonym: pseudo,
			OpenedAt: unix(p.Opened), MergedAt: unix(p.Merged), ClosedAt: unix(p.Closed), State: state,
			Reverted: p.Reverted, ClaudeAssisted: true, Source: "git"})
	}
	return out
}

type demoSeen struct {
	at      time.Time
	version string
}

// scenarioLayout is the scenario's Overview layout in the form the settings store keeps,
// validated against the widget registry; "" when the scenario keeps the default.
func scenarioLayout(sc *demo.Scenario) (string, error) {
	if len(sc.Layout) == 0 {
		return "", nil
	}
	items := make([]ui.LayoutItem, len(sc.Layout))
	for i, w := range sc.Layout {
		items[i] = ui.LayoutItem{ID: w.ID, Size: ui.WidgetSize(w.Size)}
	}
	parsed, err := ui.ParseLayout(ui.LayoutJSON(items))
	if err != nil {
		return "", fmt.Errorf("scenario %s layout: %w", sc.Name, err)
	}
	return ui.LayoutJSON(parsed), nil
}
