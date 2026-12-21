// cmd/cardo-flash is main: flags, subcommands and wiring only (ARCH.md). No business logic here —
// the commands call internal/platform and the adapters, and adapters call the sqlc layer.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	adapterclaude "github.com/amanachenko/cardo-flash/internal/adapter/claude"
	adapterhttp "github.com/amanachenko/cardo-flash/internal/adapter/http"
	"github.com/amanachenko/cardo-flash/internal/adapter/sqlite"
	"github.com/amanachenko/cardo-flash/internal/app/enroll"
	"github.com/amanachenko/cardo-flash/internal/demo"
	"github.com/amanachenko/cardo-flash/internal/ingest"
	"github.com/amanachenko/cardo-flash/internal/platform"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

// version is stamped at release time: go build -ldflags "-X main.version=<version>".
var version = "dev"

// releaseURL is where the release artifacts are served. scripts/release.sh stamps the real one
// at build time (-X main.releaseURL=...); a development build has none, so install.sh/enroll.sh
// refuse to guess a private default. CARDO_FLASH_BASE_URL overrides both at run time.
var releaseURL = ""

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "init":
		cmdInit(os.Args[2:])
	case "serve":
		cmdServe(os.Args[2:])
	case "enroll":
		cmdEnroll(os.Args[2:])
	case "service":
		cmdService(os.Args[2:])
	case "import":
		cmdImport(os.Args[2:])
	case "demo":
		cmdDemo(os.Args[2:])
	case "version":
		fmt.Printf("cardo-flash %s\n", version)
	case "-h", "--help", "help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "cardo-flash: unknown command %q\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}
}

func usage(w *os.File) {
	fmt.Fprint(w, `cardo-flash - one binary, one SQLite file, one page.

Usage:
  cardo-flash init    [--data-dir DIR] [--bind ADDR] [--port PORT] [--public-url URL] [--token ADMIN_TOKEN]
  cardo-flash serve   [--data-dir DIR] [--bind ADDR] [--port PORT] [--public-url URL] [--token ADMIN_TOKEN]
  cardo-flash enroll  --server URL --server-id ID [--token INVITE] [--email EMAIL] [--settings PATH] [--switch] [--replace-otel]
  cardo-flash enroll  --me
  cardo-flash enroll  --remove [--settings PATH]
  cardo-flash service install|uninstall [--data-dir DIR]
  cardo-flash import  --email EMAIL [--team TEAM] [--area AREA] [--org REGEX] [--floor N] [--plugins-dir DIR] [--settings FILE] [--data-dir DIR] PATH...
  cardo-flash demo    seed [--scenario acme|rollout|spend|workflow|large|all] [--seed N] [--key FILE] [--data-dir DIR]
  cardo-flash demo    list|wipe [--scenario NAME] [--data-dir DIR]
  cardo-flash version

enroll binds this machine to exactly one server (https, or http on this machine only): it adds
the telemetry settings and changes nothing else in the file, records the enrollment once and
keeps no token. It stops if another tool already set where telemetry goes, unless
--replace-otel. --switch moves the binding to another server; --me prints a new link to your
own page; --remove takes out what enroll put in, puts back what it replaced, and deletes the
binding.

import reads Claude Code transcripts (~/.claude/projects, files or directories) of one person
into demo.db, the demo-mode database. Only counts, times, model and artifact names are kept.

Flags fall back to CARDO_FLASH_DATA_DIR, CARDO_FLASH_BIND, CARDO_FLASH_PORT and
CARDO_FLASH_TOKEN, then to config.json written by init.
`)
}

// commonFlags is the shared config surface: --data-dir, --bind, --port, --token (SPEC: config
// from flags/env). Every default folds the environment in first, so `flag`'s view is always the
// effective value.
type commonFlags struct {
	fs        *flag.FlagSet
	dataDir   *string
	bind      *string
	port      *int
	publicURL *string
	token     *string
}

func newCommonFlags(name string) *commonFlags {
	home, _ := os.UserHomeDir()
	defaultDir := platform.DefaultDataDir(os.Geteuid(), home)
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	return &commonFlags{
		fs:        fs,
		dataDir:   fs.String("data-dir", envOr("CARDO_FLASH_DATA_DIR", defaultDir), "data directory"),
		bind:      fs.String("bind", envOr("CARDO_FLASH_BIND", platform.DefaultBind), "address to bind"),
		port:      fs.Int("port", envInt("CARDO_FLASH_PORT", platform.DefaultPort), "port to listen on"),
		publicURL: fs.String("public-url", envOr("CARDO_FLASH_PUBLIC_URL", ""), "externally reachable base URL, e.g. https://cardo.example.com"),
		token:     fs.String("token", os.Getenv("CARDO_FLASH_TOKEN"), "admin token (generated at init when empty)"),
	}
}

// chosen reports whether the caller set the value explicitly, by flag or by environment. Only an
// explicit bind or port may rewrite config.json; the defaults never overwrite an owner's edit.
func (c *commonFlags) chosen(name string) bool {
	found := false
	c.fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	if found {
		return true
	}
	switch name {
	case "bind":
		return os.Getenv("CARDO_FLASH_BIND") != ""
	case "port":
		return os.Getenv("CARDO_FLASH_PORT") != ""
	case "public-url":
		return os.Getenv("CARDO_FLASH_PUBLIC_URL") != ""
	case "token":
		return os.Getenv("CARDO_FLASH_TOKEN") != ""
	}
	return false
}

// minAdminToken is the shortest admin token --token accepts. A generated one is 64 hex characters;
// a short chosen one could be guessed at the login form.
const minAdminToken = 32

// check refuses a chosen admin token that is too short and a public address that is not plainly
// an address, before anything is written.
func (c *commonFlags) check() {
	if c.chosen("token") && len(strings.TrimSpace(*c.token)) < minAdminToken {
		fatal(fmt.Errorf("--token must be at least %d characters; leave it out and one is generated", minAdminToken))
	}
	if c.chosen("public-url") {
		if err := enroll.CheckPublicURL(*c.publicURL); err != nil {
			fatal(err)
		}
	}
}

func cmdInit(args []string) {
	c := newCommonFlags("init")
	_ = c.fs.Parse(args)
	c.check()
	res, err := platform.Init(platform.InitOptions{
		DataDir:        *c.dataDir,
		Bind:           *c.bind,
		Port:           *c.port,
		PublicURL:      *c.publicURL,
		Token:          *c.token,
		UpdateBindPort: c.chosen("bind") || c.chosen("port"),
	})
	if err != nil {
		fatal(err)
	}
	// These lines are the contract install.sh parses: key: value, one per line. The admin token
	// opens the page; developers enroll with one-time invites the admin creates in Settings. It
	// is printed only by the run that created it: an upgrade reruns init, and its log should not
	// carry the token again (nor the first one, after a rotation in Settings replaced it).
	fmt.Printf("data_dir: %s\n", res.Config.DataDir)
	fmt.Printf("server_id: %s\n", res.Config.ServerID)
	fmt.Printf("page_url: %s/\n", serverURL(res.Config))
	if res.Created {
		fmt.Printf("admin_token: %s\n", res.Config.AdminToken)
	} else {
		fmt.Printf("admin_token: unchanged\n")
	}
}

func cmdServe(args []string) {
	c := newCommonFlags("serve")
	_ = c.fs.Parse(args)
	c.check()
	cfg, err := platform.Load(*c.dataDir)
	if err != nil {
		fatal(err)
	}
	// Precedence: explicit flag or env over config.json over defaults.
	if c.chosen("bind") {
		cfg.Bind = *c.bind
	}
	if c.chosen("port") {
		cfg.Port = *c.port
	}
	if c.chosen("public-url") {
		cfg.PublicURL = strings.TrimRight(strings.TrimSpace(*c.publicURL), "/")
	}
	if c.chosen("token") {
		cfg.AdminToken = *c.token
	}

	store, err := sqlite.Open(platform.DBPath(cfg.DataDir))
	if err != nil {
		fatal(err)
	}
	defer store.Close() // PRAGMA optimize on the way out (SPEC: pragmas)

	hasher, err := loadHasher(cfg.DataDir)
	if err != nil {
		fatal(err)
	}
	// The enrollment surface reads two runtime facts off the config: the salt VERSION
	// (never the salt) for the /healthz gate, and where the release artifacts are served so the
	// enroll.sh it generates downloads the same release this server came from.
	cfg.SaltVersion = hasher.Version()
	cfg.ReleaseURL = envOr("CARDO_FLASH_BASE_URL", releaseURL)
	pipeline := ingest.New(store, store, platform.Clock{}, hasher)

	addr := net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.Port))
	handler := adapterhttp.New(store, pipeline, cfg, version)
	adapterhttp.RegisterEnroll(handler.Mux(), enroll.New(store, platform.Clock{}, hasher, cfg.ServerID), cfg, version, store, store, store)
	// The delivery/pricing stack and the screens (wiring.go); also the bind guard.
	st := newStack(store, hasher)
	builder, priceSync := st.builder, st.priceSync

	// Demo mode (demo.go in the http adapter): every demo database in the data dir (demo.db from
	// `cardo-flash import`, demo-<scenario>.db from `cardo-flash demo seed`) gets the same screens
	// mounted over it, and the owner switches between them and live.
	type demoMount struct {
		info  adapterhttp.DemoChoice
		path  string
		stack stack
		named bool
	}
	var demos []demoMount
	for _, d := range platform.DemoDatasets(cfg.DataDir) {
		// The picker offers the demo scenarios and imported transcripts; a test fixture
		// seeded into the same directory stays off the screens.
		if d.Name != platform.TranscriptsDataset && !demo.IsDemo(d.Name) {
			continue
		}
		demoStore, err := sqlite.Open(d.Path)
		if err != nil {
			fatal(fmt.Errorf("open demo database %s: %w", d.Path, err))
		}
		defer demoStore.Close()
		m := demoMount{info: adapterhttp.DemoChoice{Name: d.Name, Title: "Imported transcripts"}, path: d.Path,
			stack: newStack(demoStore, hasher)}
		if d.Name != platform.TranscriptsDataset {
			m.named = true
			m.info.Title = d.Name
			if sc := demo.Lookup(d.Name); sc != nil {
				m.info.Title = sc.Title
			}
		}
		demos = append(demos, m)
	}
	choices := make([]adapterhttp.DemoChoice, len(demos))
	for i, d := range demos {
		choices[i] = d.info
	}
	uiServer, err := wireDeliveryAndUI(handler, st, hasher, cfg, version, adapterhttp.DemoInfo{Available: len(demos) > 0, Choices: choices})
	if err != nil {
		fatal(err)
	}
	var root http.Handler = handler.Handler()
	if len(demos) > 0 {
		muxes := map[string]http.Handler{}
		order := make([]string, len(demos))
		for i, d := range demos {
			demoMux := http.NewServeMux()
			mountUI(demoMux, d.stack, hasher, cfg, version, adapterhttp.DemoInfo{
				Active: true, Choices: choices, Name: d.info.Name, Title: d.info.Title, Invented: d.named,
				Token: uiServer.TokenSource(), DBPath: d.path, Design: uiServer.DesignSource(),
			})
			muxes[d.info.Name] = demoMux
			order[i] = d.info.Name
		}
		root = adapterhttp.DemoSwitch(root, muxes, order, uiServer.TokenSource())
	}
	root = adapterhttp.BrowserGuard(root)
	pipeline = pipeline.WithEstimator(st.estimator)
	// A hook/OTLP response must not wait for a rollup rebuild: the batch is committed first, then
	// the touched weeks are rebuilt in the background. The periodic pass is the backstop.
	pipeline.WithAfterWrite(func(_ context.Context, times []int64) {
		go func() {
			rebuildCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := builder.RebuildTouched(rebuildCtx, times...); err != nil {
				fmt.Fprintf(os.Stderr, "cardo-flash: rebuild after ingest: %v\n", err)
			}
		}()
	})
	srv := &http.Server{
		Addr:              addr,
		Handler:           root,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The rollup builder is the product's data path: it rebuilds the pages from raw, trims raw
	// past retention and VACUUMs weekly. Run does the first tick immediately, so a restart with
	// existing raw data is visible without waiting for the interval.
	go builder.Run(ctx, 10*time.Minute, func(err error) {
		fmt.Fprintf(os.Stderr, "cardo-flash: rollup pass: %v\n", err)
	})
	for _, d := range demos {
		d := d
		go d.stack.builder.Run(ctx, time.Hour, func(err error) {
			fmt.Fprintf(os.Stderr, "cardo-flash: demo %s rollup pass: %v\n", d.info.Name, err)
		})
		go func() {
			if _, err := d.stack.priceSync.Sync(ctx); err != nil {
				fmt.Fprintf(os.Stderr, "cardo-flash: demo %s pricing sync: %v\n", d.info.Name, err)
			}
		}()
	}
	// The bundled price table is local and cheap; seeding it at startup makes the default
	// pricing_source=bundled work without a manual Settings click. If the owner chose
	// openrouter, the same call is the opt-in outbound sync.
	go func() {
		if _, err := priceSync.Sync(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "cardo-flash: pricing sync: %v\n", err)
		}
	}()
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	fmt.Printf("cardo-flash %s listening on %s (data: %s)\n", version, serverURL(cfg), cfg.DataDir)
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			fatal(fmt.Errorf("listen on %s: %w", addr, err))
		}
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}
}

// cmdEnroll is the developer-side enrolment (SPEC: Install - developer): the health gate, the
// one-server binding, the settings merge and the one-time POST, all through the use case in
// internal/app/enroll. The flow writes nothing until the server has accepted the enrollment, and
// the token is dropped when this command returns — it is never written to disk.
func cmdEnroll(args []string) {
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet("enroll", flag.ExitOnError)
	server := fs.String("server", "", "server URL to send telemetry to (e.g. https://cardo.example.com; plain http only on this machine)")
	serverID := fs.String("server-id", "", "the server's id, as printed by the owner's enroll command")
	token := fs.String("token", os.Getenv("CARDO_FLASH_INVITE"), "the one-time invite, also read from CARDO_FLASH_INVITE (used once for the enrollment POST, never stored)")
	email := fs.String("email", "", "email to enroll with (default: the git identity, else a prompt)")
	settings := fs.String("settings", filepath.Join(home, ".claude", "settings.json"), "Claude Code settings file to merge into")
	remove := fs.Bool("remove", false, "take out what enroll put into the settings, put back what it replaced, and delete the binding")
	replaceOTel := fs.Bool("replace-otel", false, "replace a telemetry endpoint another tool set in the settings (--remove puts it back)")
	me := fs.Bool("me", false, "print a new link to your own page; the old link stops working")
	switchServer := fs.Bool("switch", false, "allow moving the binding from another server")
	_ = fs.Parse(args)

	client := enroll.Client{
		Settings:     adapterclaude.SettingsFile{Path: *settings},
		Clock:        platform.Clock{},
		StatePath:    filepath.Join(home, ".cardo-flash", "client.json"),
		SettingsPath: *settings,
	}

	if *me {
		if *remove || *server != "" || *switchServer || *replaceOTel {
			fmt.Fprintln(os.Stderr, "cardo-flash enroll: --me takes no other flag")
			os.Exit(2)
		}
		bind, ok, err := enroll.ReadBinding(client.StatePath)
		if err != nil {
			fatal(err)
		}
		if !ok {
			fatal(enroll.ErrNotEnrolled)
		}
		client.API = adapterhttp.NewEnrollClient(bind.ServerURL)
		link, err := client.Me(context.Background())
		if err != nil {
			fatal(err)
		}
		fmt.Printf("your_page: %s\n", link)
		fmt.Printf("Only you have this link, and the previous one no longer opens. Anyone you give it to sees your page.\n")
		return
	}

	if *remove {
		if *server != "" || *switchServer || *replaceOTel {
			fmt.Fprintln(os.Stderr, "cardo-flash enroll: --remove does not take --server, --switch or --replace-otel")
			os.Exit(2)
		}
		rep, err := client.Remove(context.Background())
		if err != nil {
			fatal(err)
		}
		how := "cardo-flash's entries taken out and the values it replaced put back; your other settings and later edits kept"
		if rep.Exact {
			how = "back to exactly what it was before the first enrollment"
		}
		fmt.Printf("settings_file: %s (%s)\n", rep.SettingsPath, how)
		if rep.BackupPath != "" {
			fmt.Printf("backup: %s (your settings from before the first enrollment, kept to compare; delete it when you no longer need it)\n", rep.BackupPath)
		}
		fmt.Printf("binding: %s (deleted)\n", client.StatePath)
		fmt.Printf("removed: this machine no longer sends telemetry.\n")
		return
	}

	if *server == "" || *serverID == "" {
		fmt.Fprintln(os.Stderr, "cardo-flash enroll: --server and --server-id are required")
		os.Exit(2)
	}
	addr, err := resolveEmail(*email)
	if err != nil {
		fatal(err)
	}

	client.API = adapterhttp.NewEnrollClient(*server)
	rep, err := client.Enroll(context.Background(), enroll.Options{
		ServerURL:   *server,
		ServerID:    *serverID,
		Token:       *token,
		Email:       addr,
		AppVersion:  version,
		Switch:      *switchServer,
		ReplaceOTel: *replaceOTel,
	})
	if err != nil {
		fatal(err)
	}

	created := "merged"
	if rep.SettingsCreated {
		created = "created"
	}
	fmt.Printf("settings_file: %s (%s)\n", rep.SettingsPath, created)
	if _, err := os.Stat(rep.BackupPath); err == nil {
		fmt.Printf("backup: %s\n", rep.BackupPath)
	} else {
		// Only a first enrollment backs up, and only a file that was there.
		fmt.Printf("backup: none (enroll copies the settings file only on the first enrollment, and only if there was one)\n")
	}
	fmt.Printf("diff (env and hooks only):\n")
	fmt.Printf("  env:   %d keys -> %s\n", len(rep.EnvKeys), rep.ServerURL)
	fmt.Printf("  hooks: %d events -> %s\n", rep.HooksEvents, rep.HooksURL)
	if rep.SwitchedFrom != "" {
		fmt.Printf("switched: %s -> %s (previous binding backed up beside %s)\n", rep.SwitchedFrom, rep.ServerURL, client.StatePath)
	}
	if rep.OTelReplaced != "" {
		fmt.Printf("replaced: telemetry went to %s; --remove puts it back\n", rep.OTelReplaced)
	}
	name := rep.ServerName
	if name == "" {
		name = rep.ServerID
	}
	fmt.Printf("server: %s (%s)\n", name, rep.ServerID)
	fmt.Printf("enrolled: Claude Code sends telemetry to %s from the next session; the email was hashed at the server and not stored.\n", rep.ServerURL)
	if rep.MeURL != "" {
		fmt.Printf("your_page: %s\n", rep.MeURL)
		fmt.Printf("Only you get this link: no admin screen makes one. Anyone you give it to sees your page. If it stops working and you did not enroll again, someone enrolled under your email: ask the admin for a new invite.\n")
		fmt.Printf("For a new link (the old one stops working): curl -fsSL %s/enroll.sh | sh -s -- --me\n", rep.ServerURL)
	}
}

// resolveEmail finds the address to enroll with: --email, else the terminal prompt defaulting to
// the git identity, else the git identity alone when there is no terminal. The prompt goes to
// /dev/tty, never to stdin — under `curl | sh` the script is still streaming on stdin.
//
// `git var GIT_AUTHOR_IDENT` is how the identity is read: it is the address the person's commits
// are authored with, which is the one the delivery adapter will hash to the same pseudonym — and
// it keeps this file free of the identity field's name, which the ingest tripwire refuses outside
// the scrub (internal/ingest/privacy_test.go).
func resolveEmail(explicit string) (string, error) {
	gitEmail := ""
	if out, err := exec.Command("git", "var", "GIT_AUTHOR_IDENT").Output(); err == nil {
		gitEmail = identEmail(string(out))
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return enroll.ResolveEmail(explicit, gitEmail, nil, os.Stderr)
	}
	defer tty.Close()
	return enroll.ResolveEmail(explicit, gitEmail, tty, tty)
}

// identEmail pulls the address out of a `git var GIT_AUTHOR_IDENT` line ("Name <a@b> 123 +0200").
func identEmail(ident string) string {
	open := strings.Index(ident, "<")
	end := strings.Index(ident, ">")
	if open < 0 || end < open {
		return ""
	}
	return strings.TrimSpace(ident[open+1 : end])
}

// loadHasher builds the pseudonym hasher from the 0600 salt file (SPEC: Privacy). Without the
// salt the server cannot pseudonymize, and the contract says never store identity — so it must
// not start at all.
func loadHasher(dataDir string) (*pseudonym.Hasher, error) {
	raw, err := os.ReadFile(platform.SaltPath(dataDir))
	if err != nil {
		return nil, fmt.Errorf("read salt: %w", err)
	}
	return pseudonym.New(strings.TrimSpace(string(raw)), envOr("CARDO_SALT_VERSION", "v1"))
}

func cmdService(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "cardo-flash service: need `install` or `uninstall`")
		os.Exit(2)
	}
	sub := args[0]
	fs := flag.NewFlagSet("service", flag.ExitOnError)
	dataDir := fs.String("data-dir", envOr("CARDO_FLASH_DATA_DIR", defaultDataDir()), "data directory")
	_ = fs.Parse(args[1:])

	switch sub {
	case "install":
		execPath, err := os.Executable()
		if err != nil {
			fatal(fmt.Errorf("locate binary: %w", err))
		}
		if execPath, err = filepath.EvalSymlinks(execPath); err != nil {
			fatal(fmt.Errorf("resolve binary path: %w", err))
		}
		mgr, err := platform.ServiceInstall(execPath, *dataDir)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("service_manager: %s\n", mgr.Manager)
		fmt.Printf("service_scope: %s\n", mgr.Scope)
		fmt.Printf("unit_path: %s\n", mgr.UnitPath)
		fmt.Printf("service_state: started\n")
	case "uninstall":
		mgr, err := platform.ServiceUninstall()
		if err != nil {
			fatal(err)
		}
		fmt.Printf("unit_path: %s\n", mgr.UnitPath)
		fmt.Printf("service_state: removed\n")
	default:
		fmt.Fprintf(os.Stderr, "cardo-flash service: unknown subcommand %q\n", sub)
		os.Exit(2)
	}
}

func defaultDataDir() string {
	home, _ := os.UserHomeDir()
	return platform.DefaultDataDir(os.Geteuid(), home)
}

// serverURL is the page and enroll base URL: http://<bind>:<port>.
func serverURL(cfg platform.Config) string {
	if base := strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/"); base != "" {
		return base
	}
	return "http://" + net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.Port))
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// warnf reports a problem that does not stop the command.
func warnf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "cardo-flash: "+format+"\n", args...)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "cardo-flash: %v\n", err)
	os.Exit(1)
}
