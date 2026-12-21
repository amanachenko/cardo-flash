package sqlite

import "testing"

func TestMCPServerOfReadsTheServer(t *testing.T) {
	for tool, want := range map[string]string{
		"mcp__jira__search":     "jira",
		"mcp__stripe-docs__get": "stripe-docs",
		"mcp__broken":           "",
		"Bash":                  "",
	} {
		if got := mcpServerOf(tool); got != want {
			t.Errorf("mcpServerOf(%q) = %q, want %q", tool, got, want)
		}
	}
	if medianInt([]int64{1, 3, 10}) != 3 || medianInt([]int64{1, 3, 5, 10}) != 4 || medianInt(nil) != 0 {
		t.Fatal("median")
	}
}
