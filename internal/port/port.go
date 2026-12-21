// Package port declares the interfaces the use cases depend on: one small interface per consumer,
// never one god Store. Implementations live in the adapter packages; nothing here or in
// internal/app may import them. A port grows a method only when its named consumer needs that
// method.
package port

import (
	"context"
	"time"

	"github.com/amanachenko/cardo-flash/internal/domain"
)

// Clock is the one source of time. Consumers: every use case that windows or ages data — week
// boundaries, retention cut-offs, settings audit stamps. Tests replace it to make time stand
// still; nothing outside internal/platform may call time.Now.
type Clock interface {
	Now() time.Time
}

// SessionReader reads the session aggregate. Consumers: the session detail page
// (GET /api/session) and the private /me page listing one person's own sessions. Reads raw rows,
// so anything older than the retention window returns nothing — history lives in the rollups.
type SessionReader interface {
	Session(ctx context.Context, id string) (domain.Session, error)
	PersonSessions(ctx context.Context, pseudonym string, from, to int64) ([]domain.Session, error)
}

// SessionWriter is the ingest write side. Consumer: the hook and OTLP handlers
// (POST /v1/hooks, /v1/logs, /v1/metrics). One method per row batch; the adapter owns upsert
// semantics (a session seen again is updated, a tool call seen from both sides is merged). Writes
// go to raw tables only — rollups are rebuilt from them. NoteBatch records the ingest health line
// (last hook, last OTLP batch, errors) in settings, without an audit row: these are machine
// counters, and settings_audit records tunable changes made through SettingsStore.Set.
//
// InTx runs one request's whole write as one transaction: the batch is all-or-nothing at the
// storage level, which is what the tripwire's phase split promises. Outside an InTx every method
// is its own transaction.
type SessionWriter interface {
	InTx(ctx context.Context, fn func(SessionWriter) error) error
	SaveSession(ctx context.Context, s domain.Session) error
	SaveMetricPoint(ctx context.Context, p domain.MetricPoint) error
	SaveTurns(ctx context.Context, turns []domain.Turn) error
	SaveToolCalls(ctx context.Context, calls []domain.ToolCall) error
	SaveArtifactLoads(ctx context.Context, loads []domain.ArtifactLoad) error
	SaveContextEvents(ctx context.Context, events []domain.ContextEvent) error
	SavePolicyEvents(ctx context.Context, events []domain.PolicyEvent) error
	SaveSignals(ctx context.Context, s domain.Signals) error
	NoteBatch(ctx context.Context, surface string, at int64, events int, rejected bool) error
}

// ArtifactReader reads artifact reach and the before/after comparison. Consumers: the Artifacts
// screen and the artifact detail page. The floor (a home-grown name shows only at >= 5 people) is
// applied by the caller on top of these rows — a reader never hides data.
type ArtifactReader interface {
	Reach(ctx context.Context, week domain.Week) ([]domain.ArtifactWeek, error)
	BeforeAfter(ctx context.Context, artifact, kind string) (domain.BeforeAfter, error)
}

// RollupReader reads the weekly rollups the screens are built from. Consumers: the Overview
// screen, the Delivery screen, and the private /me page (one person's rows only — the query is
// scoped by pseudonym and can return no other person's figures).
type RollupReader interface {
	Overview(ctx context.Context, week domain.Week) ([]domain.Metric, error)
	Delivery(ctx context.Context, week domain.Week) ([]domain.DeliveryWeek, error)
	PersonWeek(ctx context.Context, pseudonym string, week domain.Week) ([]domain.Metric, error)
}

// EnrollmentStore holds who enrolled from this server and which team they are labeled with.
// Consumers: the enroll endpoint (Enroll), the team CSV upload and roster (AssignTeam), and the
// Overview's enrollments summary (Summary). An email is hashed before it ever reaches Enroll.
type EnrollmentStore interface {
	Enroll(ctx context.Context, e domain.Enrollment) error
	AssignTeam(ctx context.Context, pseudonym, team string) error
	AssignArea(ctx context.Context, pseudonym, area string) error
	Summary(ctx context.Context, week domain.Week) (domain.EnrollmentSummary, error)
}

// SettingsStore is the single source of truth for tunables (SPEC: Settings). Consumer: every use
// case that reads a tunable — floor, retention, pricing source, delivery source — and the Settings
// screen. Set writes a settings_audit row naming the actor; secrets are recorded as "set"/"unset",
// never as values.
type SettingsStore interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value, actor string) error
}

// PricingSource returns a per-token price table. Consumers: the pricing sync job and the turn-cost
// estimator in ingest. Two implementations: the bundled table shipped in the binary (default) and
// the opt-in OpenRouter GET, which carries nothing about the organization.
type PricingSource interface {
	PriceList(ctx context.Context) ([]domain.ModelPrice, error)
}

// GitSource reads commits and pull requests from the organization's repositories. Consumer: the
// delivery sync job (git_provider=github). The implementation hashes author emails with the
// same salt ingest uses before anything is returned; no names, no titles, no code.
type GitSource interface {
	Commits(ctx context.Context, repo string, since int64) ([]domain.Commit, error)
	PullRequests(ctx context.Context, repo string, since int64) ([]domain.PullRequest, error)
}
