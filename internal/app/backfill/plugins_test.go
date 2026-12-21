package backfill

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHookResolverSettlesSharedScriptsByEnabledPlugins(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := func(script string) string {
		return `{"hooks":{"PreToolUse":[{"hooks":[{"command":"node \"${CLAUDE_PLUGIN_ROOT}/hooks/` + script + `\""}]}]}}`
	}
	write("cache/mkt/ctx-helper/1.0/hooks/hooks.json", manifest("pretooluse.mjs"))
	write("cache/official/hook-kit/2.0/hooks/hooks.json", manifest("pretooluse.py"))
	write("cache/official/acme-tools/5.0/hooks/hooks.json", manifest("run-hook.cmd"))
	settings := filepath.Join(root, "settings.json")
	write("settings.json", `{"enabledPlugins":{"ctx-helper@mkt":true,"hook-kit@official":false,"acme-tools@official":true}}`)

	r := LoadHookResolver(root, settings)
	if got := r.Plugin("pretooluse"); got != "ctx-helper" {
		t.Errorf("shared script: %q, want ctx-helper (the enabled one)", got)
	}
	if got := r.Plugin("run-hook"); got != "acme-tools" {
		t.Errorf("unique script: %q", got)
	}
	if got := LoadHookResolver(root, "").Plugin("pretooluse"); got != "" {
		t.Errorf("without settings a shared script stays unnamed, got %q", got)
	}
	if got := r.Plugin("unknown"); got != "" {
		t.Errorf("unknown script: %q", got)
	}
}
