package main

// The shared load path of `import` and `demo seed`: one importer-shaped session rendered as the
// telemetry Claude Code sends live and fed through the real ingest pipeline, with the pipeline's
// clock set to each event's own time. The clock is in-process only: the HTTP ingest never takes a
// time from the sender.

import (
	"context"
	"fmt"
	"sync"
	"time"

	adaptergithub "github.com/amanachenko/cardo-flash/internal/adapter/github"
	"github.com/amanachenko/cardo-flash/internal/app/backfill"
	"github.com/amanachenko/cardo-flash/internal/demo"
	"github.com/amanachenko/cardo-flash/internal/domain"
	"github.com/amanachenko/cardo-flash/internal/ingest"
)

// setClock is the pipeline clock during a load: hook rows are stamped with the clock, so it is
// set to each event's original time before the event is ingested.
type setClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *setClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *setClock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// loader feeds sessions into one database.
type loader struct {
	pipeline *ingest.Pipeline
	clock    *setClock
	git      *adaptergithub.Store
	// gitStandIn marks a demo's load: it stands in for the git adapter, so its commits are saved
	// as source=git and its pull requests arrive merged, closed or reverted (load's prs) in place
	// of the opened-only rows a transcript gives.
	gitStandIn bool
}

// load ingests one session. pre are hook payloads ingested before the session's logs (a
// permission prompt must be seen before the decision that answers it). A refused logs request
// skips the session and is returned; a refused metric or hook is reported and the load goes on.
// prs are the session's pull requests as the git adapter would report them, read only when the
// loader stands in for it.
func (l *loader) load(ctx context.Context, s backfill.Session, email, pseudo string, pre []backfill.Hook, prs []domain.PullRequest) error {
	tel, err := backfill.Emit(s, email)
	if err != nil {
		return err
	}
	for _, h := range pre {
		l.clock.set(h.At)
		if err := l.pipeline.IngestHooks(ctx, h.Body); err != nil {
			warnf("session %s hook: %v", s.ID, err)
		}
	}
	l.clock.set(s.Start)
	if err := l.pipeline.IngestLogs(ctx, tel.Logs); err != nil {
		return fmt.Errorf("session %s logs: %w", s.ID, err)
	}
	if err := l.pipeline.IngestMetrics(ctx, tel.Metrics); err != nil {
		warnf("session %s metrics: %v", s.ID, err)
	}
	for _, h := range tel.Hooks {
		l.clock.set(h.At)
		if err := l.pipeline.IngestHooks(ctx, h.Body); err != nil {
			warnf("session %s hook: %v", s.ID, err)
		}
	}
	// Commits and PRs with their repository feed the per-repository Delivery view. On an import
	// they are marked source=transcript: merges and reverts stay "not observed" without a git
	// adapter. A demo's commits and PRs are what its stand-in git adapter reports (source=git).
	source := "transcript"
	if l.gitStandIn {
		source = "git"
	}
	var cs []domain.Commit
	for _, c := range s.CommitRecs {
		if c.Repo == "" {
			continue
		}
		sha := c.SHA
		if sha == "" {
			sha = "transcript:" + c.ID
		}
		// A git provider knows a commit was assisted only by its co-author marker, and some
		// people strip it: a demo's commits carry it at the rate the demo sets.
		assisted := !l.gitStandIn || demo.CarriesMarker(sha)
		cs = append(cs, domain.Commit{SHA: sha, Repo: c.Repo, Pseudonym: pseudo, AuthoredAt: c.At.Unix(),
			SessionID: s.ID, ClaudeAssisted: assisted, Source: source})
	}
	if err := l.git.SaveCommits(ctx, cs); err != nil {
		return err
	}
	if l.gitStandIn {
		return l.git.SavePullRequests(ctx, prs)
	}
	var ps []domain.PullRequest
	for _, p := range s.PRRecs {
		ps = append(ps, domain.PullRequest{Number: p.Number, Repo: p.Repo, Pseudonym: pseudo,
			OpenedAt: p.At.Unix(), State: "open", ClaudeAssisted: true, Source: "transcript"})
	}
	return l.git.SavePullRequests(ctx, ps)
}
