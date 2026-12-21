package ingest

// Test fakes: a recording SessionWriter, a map-backed SettingsStore and a standing clock. The
// pipeline is tested against these; the behavioural tests against real SQLite live in
// privacy_test.go and import_test.go.

import (
	"context"
	"strconv"
	"time"

	"github.com/amanachenko/cardo-flash/internal/port"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/platform/pseudonym"
)

type fakeWriter struct {
	sessions      []domain.Session
	metrics       []domain.MetricPoint
	metricSeen    map[string]bool
	turns         []domain.Turn
	toolCalls     []domain.ToolCall
	artifacts     []domain.ArtifactLoad
	contextEvents []domain.ContextEvent
	signals       domain.Signals
	policyEvents  []domain.PolicyEvent
	notes         []string
}

func (f *fakeWriter) InTx(_ context.Context, fn func(port.SessionWriter) error) error {
	return fn(f)
}

func (f *fakeWriter) SaveSession(_ context.Context, s domain.Session) error {
	for i := range f.sessions {
		if f.sessions[i].ID != s.ID {
			continue
		}
		// Mirror the store's merge: one row per session, counters survive, a later non-empty
		// pseudonym wins, and the earliest start/forward end win.
		if s.Pseudonym != "" {
			f.sessions[i].Pseudonym = s.Pseudonym
		}
		if s.StartedAt != 0 && (f.sessions[i].StartedAt == 0 || s.StartedAt < f.sessions[i].StartedAt) {
			f.sessions[i].StartedAt = s.StartedAt
		}
		if s.EndedAt > f.sessions[i].EndedAt {
			f.sessions[i].EndedAt = s.EndedAt
		}
		return nil
	}
	f.sessions = append(f.sessions, s)
	return nil
}
func (f *fakeWriter) SaveMetricPoint(_ context.Context, p domain.MetricPoint) error {
	key := p.SessionID + "\x00" + p.Name + "\x00" + strconv.FormatInt(p.TS, 10) + "\x00" + strconv.FormatInt(p.Value, 10) + "\x00" + strconv.FormatBool(p.Delta)
	if f.metricSeen == nil {
		f.metricSeen = map[string]bool{}
	}
	if f.metricSeen[key] {
		return nil
	}
	f.metricSeen[key] = true
	f.metrics = append(f.metrics, p)
	for i := range f.sessions {
		if f.sessions[i].ID != p.SessionID {
			continue
		}
		switch p.Name {
		case "claude_code.commit.count":
			if p.Delta {
				f.sessions[i].CommitsCount += int(p.Value)
			} else if int(p.Value) > f.sessions[i].CommitsCount {
				f.sessions[i].CommitsCount = int(p.Value)
			}
		case "claude_code.pull_request.count":
			if p.Delta {
				f.sessions[i].PRsCount += int(p.Value)
			} else if int(p.Value) > f.sessions[i].PRsCount {
				f.sessions[i].PRsCount = int(p.Value)
			}
		}
	}
	return nil
}
func (f *fakeWriter) SaveTurns(_ context.Context, turns []domain.Turn) error {
	f.turns = append(f.turns, turns...)
	return nil
}
func (f *fakeWriter) SaveToolCalls(_ context.Context, calls []domain.ToolCall) error {
	f.toolCalls = append(f.toolCalls, calls...)
	return nil
}
func (f *fakeWriter) SaveArtifactLoads(_ context.Context, loads []domain.ArtifactLoad) error {
	f.artifacts = append(f.artifacts, loads...)
	return nil
}
func (f *fakeWriter) SaveContextEvents(_ context.Context, events []domain.ContextEvent) error {
	f.contextEvents = append(f.contextEvents, events...)
	return nil
}
func (f *fakeWriter) SavePolicyEvents(_ context.Context, events []domain.PolicyEvent) error {
	f.policyEvents = append(f.policyEvents, events...)
	return nil
}
func (f *fakeWriter) SaveSignals(_ context.Context, s domain.Signals) error {
	f.signals.Costs = append(f.signals.Costs, s.Costs...)
	f.signals.Available = append(f.signals.Available, s.Available...)
	f.signals.Hooks = append(f.signals.Hooks, s.Hooks...)
	f.signals.Events = append(f.signals.Events, s.Events...)
	return nil
}
func (f *fakeWriter) NoteBatch(_ context.Context, surface string, _ int64, events int, rejected bool) error {
	state := "stored"
	if rejected {
		state = "rejected"
	}
	f.notes = append(f.notes, surface+":"+state)
	_ = events
	return nil
}

// storedValues returns every string the writer holds, for marker sweeps.
func (f *fakeWriter) storedValues() []string {
	var out []string
	add := func(ss ...string) { out = append(out, ss...) }
	for _, s := range f.sessions {
		add(s.ID, s.Pseudonym, s.Team, s.AppVersion, s.ActorKind, s.Workflow, s.Source)
	}
	for _, m := range f.metrics {
		add(m.SessionID, m.Name)
	}
	for _, t := range f.turns {
		add(t.SessionID, t.PromptID, t.Model)
	}
	for _, c := range f.toolCalls {
		add(c.SessionID, c.ToolUseID, c.ToolName)
	}
	for _, a := range f.artifacts {
		add(a.SessionID, a.Kind, a.Name, a.FileKind, a.LoadReason)
	}
	for _, e := range f.contextEvents {
		add(e.SessionID, e.Kind)
	}
	for _, e := range f.policyEvents {
		add(e.SessionID, e.ToolName, e.Decision, e.Source)
	}
	return out
}

type fakeSettings map[string]string

func (f fakeSettings) Get(_ context.Context, key string) (string, error) { return f[key], nil }
func (f fakeSettings) Set(_ context.Context, key, value, _ string) error {
	f[key] = value
	return nil
}

// fakeClock stands still, then takes one step per call so two timestamps in one request differ
// only when a test asks for it.
type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time { return c.t }

// testHasher is a hasher on a throwaway salt. Its output is deterministic per email, which is
// what the tests assert on.
func testHasher(t interface{ Fatalf(string, ...any) }) *pseudonym.Hasher {
	h, err := pseudonym.New("0123456789abcdef0123456789abcdef", "v1")
	if err != nil {
		t.Fatalf("hasher: %v", err)
	}
	return h
}
