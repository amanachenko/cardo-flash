// Package app holds the use cases. It depends on internal/domain and internal/port only — never
// on the adapter packages, sqlc, SQL, HTTP or the clock's implementation. The methods are thin on
// purpose: this stage carries no business logic, only the seams the use cases fill. When logic
// arrives it arrives here, tested against fakes.
package app

import (
	"context"

	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/port"
)

// Ports is the set of collaborators a Service needs. Grouping them keeps New honest: adding a
// port is a visible change here, not a growing parameter list.
type Ports struct {
	Clock       port.Clock
	Sessions    port.SessionReader
	Ingest      port.SessionWriter
	Artifacts   port.ArtifactReader
	Rollups     port.RollupReader
	Enrollments port.EnrollmentStore
	Settings    port.SettingsStore
	Pricing     port.PricingSource
	Git         port.GitSource
}

// Service is the application's entry point. Every use case is a method on it; handlers and
// commands call these and nothing else.
type Service struct {
	ports Ports
}

// New wires a Service from its ports.
func New(p Ports) Service {
	return Service{ports: p}
}

// Overview returns the week's headline measures (screen: Overview).
func (s Service) Overview(ctx context.Context, week domain.Week) ([]domain.Metric, error) {
	return s.ports.Rollups.Overview(ctx, week)
}

// ArtifactReach returns every artifact's reach in the week (screen: Artifacts). The floor is
// applied on top of this, never inside it.
func (s Service) ArtifactReach(ctx context.Context, week domain.Week) ([]domain.ArtifactWeek, error) {
	return s.ports.Artifacts.Reach(ctx, week)
}

// BeforeAfter returns one artifact's four weeks before first use against the four after
// (screen: Artifact detail).
func (s Service) BeforeAfter(ctx context.Context, artifact, kind string) (domain.BeforeAfter, error) {
	return s.ports.Artifacts.BeforeAfter(ctx, artifact, kind)
}

// Delivery returns per-repository commits and PRs for the week (screen: Delivery).
func (s Service) Delivery(ctx context.Context, week domain.Week) ([]domain.DeliveryWeek, error) {
	return s.ports.Rollups.Delivery(ctx, week)
}

// EnrollmentSummary returns the roster counts (screen: Overview). No cost, no efficiency.
func (s Service) EnrollmentSummary(ctx context.Context, week domain.Week) (domain.EnrollmentSummary, error) {
	return s.ports.Enrollments.Summary(ctx, week)
}

// PersonWeek returns one person's own measures for the week (page: /me). The port is scoped by
// pseudonym and can return no other person's figures.
func (s Service) PersonWeek(ctx context.Context, pseudonym string, week domain.Week) ([]domain.Metric, error) {
	return s.ports.Rollups.PersonWeek(ctx, pseudonym, week)
}

// Session returns one session (page: session detail).
func (s Service) Session(ctx context.Context, id string) (domain.Session, error) {
	return s.ports.Sessions.Session(ctx, id)
}
