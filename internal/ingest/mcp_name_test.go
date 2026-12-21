package ingest

import "testing"

func TestMCPServerNames(t *testing.T) {
	for tool, want := range map[string]string{
		"mcp__playwright__browser_click":                    "playwright",
		"mcp__plugin_playwright_playwright__browser_click":  "playwright",
		"mcp__plugin_ctx-helper_ctx-helper__ctx_execute":    "ctx-helper",
		"mcp__0f0f0f0f-0000-4000-8000-000000000001__update": "claude.ai connector",
		"mcp__github__create_pull_request":                  "github",
		"mcp__plugin_x__tool":                               "plugin_x",
		"Bash":                                              "",
		"mcp____tool":                                       "",
	} {
		if got := mcpServerOf(tool); got != want {
			t.Errorf("%s: %q, want %q", tool, got, want)
		}
	}
	for server, want := range map[string]bool{
		"ccd_turn": true, "Claude_Browser": true, "claude.ai connector": true, "visualize": true,
		"playwright": false, "github": false, "ctx-helper": false,
	} {
		if got := builtinMCP(server); got != want {
			t.Errorf("builtinMCP(%q) = %v", server, got)
		}
	}
}
