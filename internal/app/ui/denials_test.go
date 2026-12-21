package ui

import (
	"strings"
	"testing"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Workflow's permission line says how many prompts a person answered, counted from telemetry,
// and says nothing about waits when none was measured.
func TestDenialsLineCountsThePromptsAPersonAnswered(t *testing.T) {
	fr := domain.Friction{Decisions: 40, Prompted: 12, Denials: []domain.NamedCount{{Name: "user", Count: 2}}}
	line, _ := denials(fr, domain.FleetWeek{}, 5)
	if !strings.Contains(string(line), "<b>12</b> permission prompts a person answered") {
		t.Errorf("line = %s, want the 12 prompts", line)
	}
	if strings.Contains(string(line), "waiting") {
		t.Errorf("line = %s, want no wait when none was measured", line)
	}
	fr.Prompted = 0
	if line, _ := denials(fr, domain.FleetWeek{}, 5); strings.Contains(string(line), "prompts a person answered") {
		t.Errorf("line = %s, want no prompt count when there were none", line)
	}
}
