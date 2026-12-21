package backfill

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// HookResolver names the plugin behind a plugin hook. A transcript keeps the hook's command with
// ${CLAUDE_PLUGIN_ROOT} unexpanded, so only the script's name survives; the plugins' own hook
// manifests (hooks/hooks.json) map script names to plugins, and the person's enabledPlugins
// settles a script name two plugins share.
type HookResolver struct {
	byScript map[string][]string // script basename → plugins whose manifest runs it
	enabled  map[string]bool     // plugin names the person has enabled
}

var manifestScript = regexp.MustCompile(`/([A-Za-z0-9_.-]+)(?:["'\s]|$)`)

// LoadHookResolver reads every hooks/hooks.json under pluginsDir (a ~/.claude/plugins tree) and
// the enabledPlugins of settingsPath. Either may be empty or missing; the resolver then knows less.
func LoadHookResolver(pluginsDir, settingsPath string) *HookResolver {
	r := &HookResolver{byScript: map[string][]string{}, enabled: map[string]bool{}}
	if pluginsDir != "" {
		_ = filepath.WalkDir(pluginsDir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != "hooks.json" || filepath.Base(filepath.Dir(path)) != "hooks" {
				return nil
			}
			plugin := pluginOf(pluginsDir, path)
			if plugin == "" {
				return nil
			}
			var m struct {
				Hooks map[string][]struct {
					Hooks []struct {
						Command string `json:"command"`
					} `json:"hooks"`
				} `json:"hooks"`
			}
			raw, err := os.ReadFile(path)
			if err != nil || json.Unmarshal(raw, &m) != nil {
				return nil
			}
			for _, groups := range m.Hooks {
				for _, g := range groups {
					for _, h := range g.Hooks {
						for _, s := range manifestScript.FindAllStringSubmatch(h.Command, -1) {
							r.add(stripExt(s[1]), plugin)
						}
					}
				}
			}
			return nil
		})
	}
	if settingsPath != "" {
		var s struct {
			EnabledPlugins map[string]bool `json:"enabledPlugins"`
		}
		if raw, err := os.ReadFile(settingsPath); err == nil && json.Unmarshal(raw, &s) == nil {
			for id, on := range s.EnabledPlugins {
				if on {
					r.enabled[strings.SplitN(id, "@", 2)[0]] = true
				}
			}
		}
	}
	return r
}

// EnabledPlugins lists the person's enabled plugins, sorted.
func (r *HookResolver) EnabledPlugins() []string {
	out := make([]string, 0, len(r.enabled))
	for p := range r.enabled {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (r *HookResolver) add(script, plugin string) {
	for _, p := range r.byScript[script] {
		if p == plugin {
			return
		}
	}
	r.byScript[script] = append(r.byScript[script], plugin)
}

// Plugin returns the plugin that runs script, or "" when it cannot tell.
func (r *HookResolver) Plugin(script string) string {
	if r == nil {
		return ""
	}
	cands := r.byScript[script]
	if len(cands) == 1 {
		return cands[0]
	}
	var on []string
	for _, c := range cands {
		if r.enabled[c] {
			on = append(on, c)
		}
	}
	if len(on) == 1 {
		return on[0]
	}
	return ""
}

// pluginOf reads the plugin name from a manifest path: cache/<marketplace>/<plugin>/<version>/
// hooks/hooks.json or marketplaces/<marketplace>/plugins/<plugin>/hooks/hooks.json.
func pluginOf(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, p := range parts {
		switch {
		case p == "cache" && i+2 < len(parts):
			return parts[i+2]
		case p == "plugins" && i > 0 && i+1 < len(parts):
			return parts[i+1]
		}
	}
	return ""
}

func stripExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name
}
