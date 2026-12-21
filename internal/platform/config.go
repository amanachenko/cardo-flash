package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The data dir holds exactly four things: config.json, salt, the SQLite file and the WAL pair
// beside it. Salt and config are 0600 secrets; the dir itself is 0700.
const (
	DefaultBind = "127.0.0.1"
	DefaultPort = 8080
	ConfigFile  = "config.json"
	SaltFile    = "salt"
	DBFile      = "cardo-flash.db"
	// DemoDBFile holds imported history for demo mode. It never receives live telemetry.
	DemoDBFile = "demo.db"

	saltBytes  = 32 // 32 random bytes, hex: the pseudonym salt (SPEC: Privacy)
	idBytes    = 16 // server_id
	tokenBytes = 32 // the admin and ingest tokens
)

// Config is config.json (0600, because it carries the admin and ingest tokens). The salt is deliberately a
// separate file: it never enters config.json, and it is never printed or logged.
type Config struct {
	DataDir    string `json:"-"`
	Bind       string `json:"bind"`
	Port       int    `json:"port"`
	PublicURL  string `json:"public_url,omitempty"`
	ServerID   string `json:"server_id"`
	AdminToken string `json:"admin_token"`
	// EnrollToken is read only from a config written when one token did everything: it becomes
	// the admin token if there is none, and enrolls nothing. Only one-time invites enroll.
	EnrollToken string `json:"enroll_token,omitempty"`
	IngestToken string `json:"ingest_token,omitempty"`
	CreatedAt   int64  `json:"created_at"`

	// Runtime-only facts for the enrollment surface, never serialized into config.json:
	// the salt VERSION is a label for the salt in use, reported by /healthz — it is not the salt,
	// which stays in its own 0600 file and is never shown (SPEC: Settings). The release URL is
	// where enroll.sh downloads the same release from; cmd sources it from CARDO_FLASH_BASE_URL
	// or the value stamped at release time.
	SaltVersion string `json:"-"`
	ReleaseURL  string `json:"-"`
}

// InitOptions carries what the CLI knows: effective values plus which of them the caller chose
// explicitly (a flag or an environment variable). An explicit bind or port updates an existing
// config; the defaults never overwrite an edit the owner made by hand. Token, when set, becomes
// the admin token; the enrollment fallback token is always generated separately.
type InitOptions struct {
	DataDir        string
	Bind           string // effective value; the caller applies DefaultBind when unset
	Port           int    // effective value; the caller applies DefaultPort when unset
	PublicURL      string // optional externally reachable base URL; empty keeps the bind address
	Token          string // optional explicit admin token; generated when empty
	UpdateBindPort bool   // true when Bind or Port came from a flag or env
}

// InitResult is what init did: the config in force, and whether this call generated it.
type InitResult struct {
	Config  Config
	Created bool // true when this call generated server_id, salt and tokens
}

func ConfigPath(dataDir string) string { return filepath.Join(dataDir, ConfigFile) }
func SaltPath(dataDir string) string   { return filepath.Join(dataDir, SaltFile) }
func DBPath(dataDir string) string     { return filepath.Join(dataDir, DBFile) }
func DemoDBPath(dataDir string) string { return filepath.Join(dataDir, DemoDBFile) }

// DemoDataset is one demo database: the imported transcripts (Name "transcripts", demo.db) or an
// invented scenario from `cardo-flash demo seed` (demo-<scenario>.db).
type DemoDataset struct {
	Name string
	Path string
}

// TranscriptsDataset names demo.db among the demo datasets.
const TranscriptsDataset = "transcripts"

// DemoScenarioDBPath is the database `cardo-flash demo seed` writes for one scenario.
func DemoScenarioDBPath(dataDir, scenario string) string {
	return filepath.Join(dataDir, "demo-"+scenario+".db")
}

// DemoDatasets lists the demo databases present in dataDir: demo.db first, then the scenarios in
// name order. Live telemetry never reaches any of them.
func DemoDatasets(dataDir string) []DemoDataset {
	var out []DemoDataset
	if _, err := os.Stat(DemoDBPath(dataDir)); err == nil {
		out = append(out, DemoDataset{Name: TranscriptsDataset, Path: DemoDBPath(dataDir)})
	}
	matches, _ := filepath.Glob(filepath.Join(dataDir, "demo-*.db"))
	sort.Strings(matches)
	for _, m := range matches {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), "demo-"), ".db")
		if name != "" && name != TranscriptsDataset {
			out = append(out, DemoDataset{Name: name, Path: m})
		}
	}
	return out
}

// DefaultDataDir is /var/lib/cardo-flash for root and ~/.cardo-flash otherwise — the same rule
// install.sh applies, so a manual run and an installed service find the same data.
func DefaultDataDir(euid int, home string) string {
	if euid == 0 {
		return "/var/lib/cardo-flash"
	}
	return filepath.Join(home, ".cardo-flash")
}

// Init creates the data dir, the salt and config.json exactly once and is idempotent after that:
// a second call keeps server_id, salt and tokens (pseudonyms and enrolled developers depend
// on them) and updates bind/port only when the caller passed them explicitly.
func Init(opts InitOptions) (InitResult, error) {
	if opts.DataDir == "" {
		return InitResult{}, errors.New("data dir is empty")
	}
	if opts.Bind == "" {
		opts.Bind = DefaultBind
	}
	if opts.Port == 0 {
		opts.Port = DefaultPort
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return InitResult{}, fmt.Errorf("create data dir: %w", err)
	}
	if err := os.Chmod(opts.DataDir, 0o700); err != nil {
		return InitResult{}, fmt.Errorf("restrict data dir: %w", err)
	}

	cfgPath := ConfigPath(opts.DataDir)
	saltPath := SaltPath(opts.DataDir)
	raw, err := os.ReadFile(cfgPath)
	switch {
	case err == nil:
		var cfg Config
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return InitResult{}, fmt.Errorf("parse %s: %w", cfgPath, err)
		}
		if _, err := os.Stat(saltPath); err != nil {
			return InitResult{}, fmt.Errorf("%s exists but %s is missing; the salt cannot be regenerated because every pseudonym depends on it", cfgPath, saltPath)
		}
		cfg.DataDir = opts.DataDir
		changed := false
		// Older configs had one token. Keep it as the admin token so an existing login still
		// works; fresh configs get two independent tokens.
		if cfg.AdminToken == "" && cfg.EnrollToken != "" {
			cfg.AdminToken = cfg.EnrollToken
			changed = true
		}
		if cfg.IngestToken == "" {
			token, err := RandomHex(tokenBytes)
			if err != nil {
				return InitResult{}, err
			}
			cfg.IngestToken = token
			changed = true
		}
		if opts.UpdateBindPort {
			if cfg.Bind != opts.Bind {
				cfg.Bind = opts.Bind
				changed = true
			}
			if cfg.Port != opts.Port {
				cfg.Port = opts.Port
				changed = true
			}
		}
		if opts.PublicURL != "" && cfg.PublicURL != opts.PublicURL {
			cfg.PublicURL = opts.PublicURL
			changed = true
		}
		if changed {
			if err := writeConfig(cfg); err != nil {
				return InitResult{}, err
			}
		}
		return InitResult{Config: cfg}, nil
	case !errors.Is(err, os.ErrNotExist):
		return InitResult{}, fmt.Errorf("read %s: %w", cfgPath, err)
	}

	// First run. A salt without config.json is a half-made installation or somebody else's data;
	// overwriting it would silently repseudonymize everybody already recorded.
	if _, err := os.Stat(saltPath); err == nil {
		return InitResult{}, fmt.Errorf("%s exists without config.json; refusing to overwrite a salt that pseudonyms may depend on", saltPath)
	}
	salt, err := RandomHex(saltBytes)
	if err != nil {
		return InitResult{}, err
	}
	if err := writeFileExclusive(saltPath, []byte(salt+"\n")); err != nil {
		return InitResult{}, fmt.Errorf("write salt: %w", err)
	}
	serverID, err := RandomHex(idBytes)
	if err != nil {
		return InitResult{}, err
	}
	token := opts.Token
	if token == "" {
		if token, err = RandomHex(tokenBytes); err != nil {
			return InitResult{}, err
		}
	}
	ingestToken, err := RandomHex(tokenBytes)
	if err != nil {
		return InitResult{}, err
	}
	cfg := Config{
		DataDir:     opts.DataDir,
		Bind:        opts.Bind,
		Port:        opts.Port,
		PublicURL:   strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/"),
		ServerID:    serverID,
		AdminToken:  token,
		IngestToken: ingestToken,
		CreatedAt:   time.Now().Unix(),
	}
	if err := writeConfig(cfg); err != nil {
		return InitResult{}, err
	}
	return InitResult{Config: cfg, Created: true}, nil
}

// Load reads config.json for serve and the service commands. A missing config is a real answer:
// run init first.
func Load(dataDir string) (Config, error) {
	raw, err := os.ReadFile(ConfigPath(dataDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("no %s in %s; run `cardo-flash init` first", ConfigFile, dataDir)
		}
		return Config{}, fmt.Errorf("read %s: %w", ConfigPath(dataDir), err)
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", ConfigPath(dataDir), err)
	}
	cfg.DataDir = dataDir
	cfg.PublicURL = strings.TrimRight(strings.TrimSpace(cfg.PublicURL), "/")
	// A config written before admin and enrollment tokens were split used one token for both.
	// Keep that login working; fresh configs always carry two independent tokens.
	if cfg.AdminToken == "" {
		cfg.AdminToken = cfg.EnrollToken
	}
	if cfg.IngestToken == "" {
		token, err := RandomHex(tokenBytes)
		if err != nil {
			return Config{}, err
		}
		cfg.IngestToken = token
		if err := writeConfig(cfg); err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

func writeConfig(cfg Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	// Overwrite is safe here: both call sites hold the parsed identifiers (first run only when
	// the file provably does not exist) and rewrite them unchanged.
	return writeFile(ConfigPath(cfg.DataDir), append(raw, '\n'))
}

// writeFile writes a 0600 file, creating or truncating it.
func writeFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := RestrictFile(path); err != nil {
		return fmt.Errorf("restrict %s: %w", path, err)
	}
	return nil
}

// writeFileExclusive creates a 0600 file that must not exist yet. The salt is never overwritten
// in place: a lost salt is data loss — every pseudonym already recorded depends on it.
func writeFileExclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := RestrictFile(path); err != nil {
		return fmt.Errorf("restrict %s: %w", path, err)
	}
	return nil
}
