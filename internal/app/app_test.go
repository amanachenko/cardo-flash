package app

import (
	"context"
	"testing"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// The fake strategy, in one place for now: one fake per port, defined beside the test that needs
// them, returning fixed data. No sqlite, no files, no network, no real clock — this file must run
// anywhere. A second test file needing the same fakes promotes them to an internal/app test
// helper, not to a shared package.

type fakeClock struct{ t time.Time }

func (f fakeClock) Now() time.Time { return f.t }

type fakeSessionReader struct{ session domain.Session }

func (f fakeSessionReader) Session(context.Context, string) (domain.Session, error) {
	return f.session, nil
}

func (f fakeSessionReader) PersonSessions(context.Context, string, int64, int64) ([]domain.Session, error) {
	return []domain.Session{f.session}, nil
}

type fakeSessionWriter struct{ saved int }

func (f *fakeSessionWriter) SaveSession(context.Context, domain.Session) error {
	f.saved++
	return nil
}

func (f *fakeSessionWriter) SaveMetricPoint(context.Context, domain.MetricPoint) error {
	f.saved++
	return nil
}

func (f *fakeSessionWriter) SaveTurns(context.Context, []domain.Turn) error {
	f.saved++
	return nil
}

func (f *fakeSessionWriter) SaveToolCalls(context.Context, []domain.ToolCall) error {
	f.saved++
	return nil
}

func (f *fakeSessionWriter) SaveArtifactLoads(context.Context, []domain.ArtifactLoad) error {
	f.saved++
	return nil
}

func (f *fakeSessionWriter) SaveContextEvents(context.Context, []domain.ContextEvent) error {
	f.saved++
	return nil
}

func (f *fakeSessionWriter) SaveSignals(context.Context, domain.Signals) error { return nil }

func (f *fakeSessionWriter) SavePolicyEvents(context.Context, []domain.PolicyEvent) error {
	f.saved++
	return nil
}

func (f *fakeSessionWriter) InTx(_ context.Context, fn func(port.SessionWriter) error) error {
	return fn(f)
}

func (f *fakeSessionWriter) NoteBatch(context.Context, string, int64, int, bool) error {
	f.saved++
	return nil
}

type fakeArtifactReader struct {
	reach       []domain.ArtifactWeek
	beforeAfter domain.BeforeAfter
}

func (f fakeArtifactReader) Reach(context.Context, domain.Week) ([]domain.ArtifactWeek, error) {
	return f.reach, nil
}

func (f fakeArtifactReader) BeforeAfter(context.Context, string, string) (domain.BeforeAfter, error) {
	return f.beforeAfter, nil
}

type fakeRollupReader struct {
	overview []domain.Metric
	delivery []domain.DeliveryWeek
	person   []domain.Metric
}

func (f fakeRollupReader) Overview(context.Context, domain.Week) ([]domain.Metric, error) {
	return f.overview, nil
}

func (f fakeRollupReader) Delivery(context.Context, domain.Week) ([]domain.DeliveryWeek, error) {
	return f.delivery, nil
}

func (f fakeRollupReader) PersonWeek(context.Context, string, domain.Week) ([]domain.Metric, error) {
	return f.person, nil
}

type fakeEnrollmentStore struct {
	summary domain.EnrollmentSummary
}

func (f fakeEnrollmentStore) Enroll(context.Context, domain.Enrollment) error  { return nil }
func (f fakeEnrollmentStore) AssignTeam(context.Context, string, string) error { return nil }
func (f fakeEnrollmentStore) AssignArea(context.Context, string, string) error { return nil }

func (f fakeEnrollmentStore) Summary(context.Context, domain.Week) (domain.EnrollmentSummary, error) {
	return f.summary, nil
}

type fakeSettingsStore struct{ kv map[string]string }

func (f fakeSettingsStore) Get(_ context.Context, key string) (string, error) {
	return f.kv[key], nil
}

func (f fakeSettingsStore) Set(_ context.Context, key, value, _ string) error {
	f.kv[key] = value
	return nil
}

type fakePricingSource struct{ prices []domain.ModelPrice }

func (f fakePricingSource) PriceList(context.Context) ([]domain.ModelPrice, error) {
	return f.prices, nil
}

type fakeGitSource struct {
	commits []domain.Commit
	prs     []domain.PullRequest
}

func (f fakeGitSource) Commits(context.Context, string, int64) ([]domain.Commit, error) {
	return f.commits, nil
}

func (f fakeGitSource) PullRequests(context.Context, string, int64) ([]domain.PullRequest, error) {
	return f.prs, nil
}

// TestServiceRunsWithFakes proves the application layer compiles and runs end to end on fake
// ports alone: no sqlite, no adapter, no clock. If this file ever needs a real database to pass,
// the dependency rule has been broken.
func TestServiceRunsWithFakes(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)

	session := domain.Session{ID: "s1", Pseudonym: "p1", ActorKind: "person", Source: "hook", StartedAt: now.Unix()}
	metrics := []domain.Metric{{Name: "sessions", Value: 3, Unit: "count"}}
	reach := []domain.ArtifactWeek{{Week: "2026-W45", Artifact: "/review", Kind: "command", People: 7}}
	ba := domain.BeforeAfter{Artifact: "/review", Kind: "command", People: 5,
		Before: []domain.Metric{{Name: "failed_per_100", Value: 4.2, Volume: 500, Unit: "per-100"}},
		After:  []domain.Metric{{Name: "failed_per_100", Value: 2.1, Volume: 520, Unit: "per-100"}}}
	delivery := []domain.DeliveryWeek{{Week: "2026-W45", Repo: "github.com/org/api", Commits: 12}}
	summary := domain.EnrollmentSummary{Enrolled: 3, Active: 3, NoData: 0, Teams: 2}

	s := New(Ports{
		Clock:       fakeClock{t: now},
		Sessions:    fakeSessionReader{session: session},
		Ingest:      &fakeSessionWriter{},
		Artifacts:   fakeArtifactReader{reach: reach, beforeAfter: ba},
		Rollups:     fakeRollupReader{overview: metrics, delivery: delivery, person: metrics},
		Enrollments: fakeEnrollmentStore{summary: summary},
		Settings:    fakeSettingsStore{kv: map[string]string{"min_group_size": "5"}},
		Pricing:     fakePricingSource{prices: []domain.ModelPrice{{ModelID: "claude-opus-5", Prompt: 5e-6, Completion: 25e-6, Source: "bundled"}}},
		Git: fakeGitSource{
			commits: []domain.Commit{{SHA: "abc", Repo: "github.com/org/api"}},
			prs:     []domain.PullRequest{{Number: 4, Repo: "github.com/org/api", State: "merged"}},
		},
	})

	got, err := s.Overview(ctx, "2026-W45")
	if err != nil || len(got) != 1 || got[0].Name != "sessions" {
		t.Fatalf("Overview = %v, %v", got, err)
	}
	gotReach, err := s.ArtifactReach(ctx, "2026-W45")
	if err != nil || len(gotReach) != 1 || gotReach[0].Artifact != "/review" {
		t.Fatalf("ArtifactReach = %v, %v", gotReach, err)
	}
	gotBA, err := s.BeforeAfter(ctx, "/review", "command")
	if err != nil || gotBA.People != 5 || len(gotBA.Before) != 1 || len(gotBA.After) != 1 {
		t.Fatalf("BeforeAfter = %v, %v", gotBA, err)
	}
	gotDelivery, err := s.Delivery(ctx, "2026-W45")
	if err != nil || len(gotDelivery) != 1 || gotDelivery[0].Commits != 12 {
		t.Fatalf("Delivery = %v, %v", gotDelivery, err)
	}
	gotSummary, err := s.EnrollmentSummary(ctx, "2026-W45")
	if err != nil || gotSummary.Enrolled != 3 {
		t.Fatalf("EnrollmentSummary = %v, %v", gotSummary, err)
	}
	gotPerson, err := s.PersonWeek(ctx, "p1", "2026-W45")
	if err != nil || len(gotPerson) != 1 {
		t.Fatalf("PersonWeek = %v, %v", gotPerson, err)
	}
	gotSession, err := s.Session(ctx, "s1")
	if err != nil || gotSession.ID != "s1" {
		t.Fatalf("Session = %v, %v", gotSession, err)
	}
}
