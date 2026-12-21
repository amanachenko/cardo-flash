package adoption

import (
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// An MCP server rolled out to everyone counts as installed for the roster, called or not.
func TestInstalledByRolloutFillsOrgMCPServers(t *testing.T) {
	stages := []domain.AdoptionStage{
		{Artifact: "jira", Kind: "mcp", Loaded: 3},
		{Artifact: "review", Kind: "skill", Installed: 40, Loaded: 30},
	}
	rolls := []domain.RolloutReach{
		{Artifact: "jira", Kind: "mcp", Mode: "org"},
		{Artifact: "figma", Kind: "mcp", Mode: "org"},
		{Artifact: "grafana", Kind: "mcp", Mode: "chosen"},
		{Artifact: "review", Kind: "skill", Mode: "org"},
	}
	got := InstalledByRollout(stages, rolls, 60)
	by := map[string]domain.AdoptionStage{}
	for _, s := range got {
		by[s.Artifact] = s
	}
	if j := by["jira"]; j.Installed != 60 || j.Loaded != 3 || !j.IsOrg {
		t.Errorf("jira = %+v, want installed 60, loaded 3", j)
	}
	if f, ok := by["figma"]; !ok || f.Installed != 60 || f.Loaded != 0 {
		t.Errorf("a server nobody called still gets its row: %+v", f)
	}
	if _, ok := by["grafana"]; ok {
		t.Error("a chosen rollout says nothing about who has it")
	}
	if by["review"].Installed != 40 {
		t.Error("other kinds keep what Claude Code reported")
	}
}
