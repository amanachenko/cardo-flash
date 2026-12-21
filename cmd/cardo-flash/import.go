package main

// `cardo-flash import`: one person's Claude Code transcripts into demo.db. The transcripts are
// rendered as the telemetry Claude Code sends live (internal/app/backfill) and fed through the
// real ingest pipeline, so the allowlist, the tripwire and the pseudonymisation are the live ones.
// Re-importing the same files is safe: the pipeline's writes are idempotent.

import (
	"context"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"

	adaptergithub "github.com/amanachenko/cardo-flash/internal/adapter/github"
	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/backfill"
	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/app/rollup"
	"github.com/amanachenko/cardo-flash/internal/app/ui"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/ingest"
	"github.com/amanachenko/cardo-flash/internal/platform"
)

// demoRetentionDays keeps imported raw rows: the default retention would trim history older than
// a few months on the first rollup pass, and the demo is that history.
const demoRetentionDays = 3650

func cmdImport(args []string) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	dataDir := fs.String("data-dir", envOr("CARDO_FLASH_DATA_DIR", platform.DefaultDataDir(os.Geteuid(), home)), "data directory")
	email := fs.String("email", "", "the person these transcripts belong to (hashed, never stored)")
	team := fs.String("team", "", "team label for this person (optional)")
	area := fs.String("area", "", "area label for this person, the group above the team (optional)")
	floorN := fs.Int("floor", 0, "min_group_size for the demo database, 5 or more (optional; default 5, the same minimum as live)")
	pluginsDir := fs.String("plugins-dir", "", "a ~/.claude/plugins tree whose hook manifests name plugin hooks (optional)")
	settingsPath := fs.String("settings", "", "the person's Claude Code settings.json, for enabledPlugins (optional)")
	org := fs.String("org", "", "org_artifacts regex to set on the demo database before importing (optional)")
	_ = fs.Parse(args)
	if *email == "" || fs.NArg() == 0 {
		fatal(fmt.Errorf("usage: cardo-flash import --email EMAIL [--team TEAM] [--area AREA] [--org REGEX] [--floor N] [--plugins-dir DIR] [--settings FILE] [--data-dir DIR] PATH..."))
	}
	if *floorN != 0 && *floorN < rollup.MinAllowedGroupSize {
		fatal(fmt.Errorf("--floor must be at least %d: the demo holds real people's sessions", rollup.MinAllowedGroupSize))
	}
	ctx := context.Background()

	cfg, err := platform.Load(*dataDir)
	if err != nil {
		fatal(err)
	}
	hasher, err := loadHasher(cfg.DataDir)
	if err != nil {
		fatal(err)
	}
	pseudo, err := enroll.New(nil, platform.Clock{}, hasher, cfg.ServerID).Prepare(*email)
	if err != nil {
		fatal(err)
	}

	files, err := backfill.Files(fs.Args())
	if err != nil {
		fatal(err)
	}
	parser := backfill.NewParser()
	parser.Hooks = backfill.LoadHookResolver(*pluginsDir, *settingsPath)
	for _, f := range files {
		if err := parser.ParseFile(f); err != nil {
			fatal(fmt.Errorf("%s: %w", f, err))
		}
	}
	sessions := parser.Sessions()
	if len(sessions) == 0 {
		fatal(fmt.Errorf("no Claude Code sessions with model calls in %d file(s)", len(files)))
	}

	store, err := sqlite.Open(platform.DemoDBPath(cfg.DataDir))
	if err != nil {
		fatal(err)
	}
	defer store.Close()
	if err := store.Set(ctx, "retention_days", strconv.Itoa(demoRetentionDays), "import"); err != nil {
		fatal(err)
	}
	// This file is the demo database: its people sent their history to be shown.
	if err := store.Set(ctx, ui.KeyDemoDB, "true", "import"); err != nil {
		fatal(err)
	}
	if *floorN > 0 {
		if err := store.Set(ctx, ui.KeyMinGroupSize, strconv.Itoa(*floorN), "import"); err != nil {
			fatal(err)
		}
	}
	if *org != "" {
		if _, err := regexp.Compile(*org); err != nil {
			fatal(fmt.Errorf("--org: %w", err))
		}
		// The org flag is decided at ingest, so the pattern has to be in place first.
		if err := store.Set(ctx, "org_artifacts", *org, "import"); err != nil {
			fatal(err)
		}
	}
	st := newStack(store, hasher)
	if _, err := st.priceSync.Sync(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "cardo-flash: pricing sync: %v (cost estimates may be missing)\n", err)
	}
	clock := &setClock{}
	pipeline := ingest.New(store, store, clock, hasher).WithEstimator(st.estimator)

	ld := &loader{pipeline: pipeline, clock: clock, git: adaptergithub.NewStore(store.DB())}
	enabled := parser.Hooks.EnabledPlugins()
	var requests, tools, commits, prs, failed int
	for _, s := range sessions {
		s.EnabledPlugins = enabled
		if err := ld.load(ctx, s, *email, pseudo, nil, nil); err != nil {
			failed++
			warnf("%v", err)
			continue
		}
		requests += len(s.Requests)
		tools += len(s.Tools)
		commits += len(s.Commits)
		prs += len(s.PRs)
	}

	first, last := sessions[0], sessions[len(sessions)-1]
	if err := store.Enroll(ctx, domain.Enrollment{
		Pseudonym: pseudo, ServerID: cfg.ServerID, EnrolledAt: first.Start.Unix(),
		LastSeenAt: last.End.Unix(), AppVersion: last.AppVersion,
	}); err != nil {
		fatal(err)
	}
	if *team != "" {
		if err := store.AssignTeam(ctx, pseudo, *team); err != nil {
			fatal(err)
		}
	}
	if *area != "" {
		if err := store.AssignArea(ctx, pseudo, *area); err != nil {
			fatal(err)
		}
	}
	weeks, err := st.builder.RebuildAll(ctx)
	if err != nil {
		fatal(fmt.Errorf("rebuild rollups: %w", err))
	}

	fmt.Printf("imported into %s\n", platform.DemoDBPath(cfg.DataDir))
	fmt.Printf("person:   %s (team %q)\n", pseudo[:12], *team)
	fmt.Printf("files:    %d\n", len(files))
	fmt.Printf("sessions: %d (%d skipped)\n", len(sessions)-failed, failed)
	fmt.Printf("span:     %s .. %s\n", first.Start.UTC().Format("2006-01-02"), last.End.UTC().Format("2006-01-02"))
	fmt.Printf("model calls %d, tool calls %d, commits %d, PRs %d, weeks rebuilt %d\n", requests, tools, commits, prs, weeks)
}
