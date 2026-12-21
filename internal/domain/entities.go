// Package domain holds cardo-flash's entity types: plain structs with no database tags, no
// serialization contracts and no imports outside the standard library. Everything else in the
// binary depends on this package; this package depends on nothing.
//
// The shapes mirror ENTITIES.md one to one. Timestamps are unix seconds (0 means "not recorded"),
// money is USD, tokens are counts. Value contracts of enumerated columns ("person" | "service",
// "otel" | "hook", ...) live in comments: a closed set of constants belongs to the code that
// branches on it, which is not here yet.
package domain

// Session is one Claude Code session (table: sessions, kept 90 days).
type Session struct {
	ID           string
	Pseudonym    string
	Team         string // copied from the enrollment at rollup time
	StartedAt    int64  // unix seconds
	EndedAt      int64  // unix seconds; 0 while the session is running
	AppVersion   string
	ActorKind    string // "person" | "service"
	Workflow     string // service runs only
	Source       string // "otel" | "hook"
	CommitsCount int    // claude_code.commit.count
	PRsCount     int    // claude_code.pull_request.count
}

// MetricPoint is one OTLP counter datapoint. The timestamp is the identity: an exporter retry
// re-sends the same point, so the store inserts (session_id, name, ts) once and applies the
// counter only on the first insert. Delta points add; cumulative points take the larger value.
type MetricPoint struct {
	SessionID string
	Name      string
	TS        int64
	Value     int64
	Delta     bool
}

// Turn is one model call in a session (table: turns, kept 90 days). A turn whose model is missing
// from the price table is Unpriced: its cost is not zero, it is absent, and the UI says
// "unpriced models" rather than printing $0.00.
type Turn struct {
	ID               int64
	SessionID        string
	TS               int64 // unix seconds
	PromptID         string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostUSD          float64
	CostEstimated    bool // priced from the table, not counted by Claude Code
	Unpriced         bool // model unknown to the price table
	DurationMS       int64
}

// ToolCall is one tool invocation (table: tool_calls, kept 90 days). Retry loops are derived from
// these rows at rollup time: three or more consecutive failed calls of one tool in a session.
type ToolCall struct {
	ID               int64
	SessionID        string
	TS               int64 // unix seconds
	ToolUseID        string
	ToolName         string
	Succeeded        bool
	DurationMS       int64
	IsEdit           bool
	Denied           bool
	PermissionWaitMS int64
}

// ContextEvent is one compaction or model switch (table: context_events, kept 90 days): the
// events that reshape a session's context. Token counts are 0 when the source did not report them
// (a compaction observed only through its hook carries none) — "not observed" is not zero in the
// views, and the rollups decide what to show.
type ContextEvent struct {
	ID               int64
	SessionID        string
	TS               int64  // unix seconds
	Kind             string // "compaction" | "model_switch"
	TokensBefore     int64  // 0 when not recorded
	TokensAfter      int64  // 0 when not recorded
	CacheReadTokens  int64  // 0 when not recorded
	CacheWriteTokens int64  // 0 when not recorded
	CostUSD          float64
}

// PolicyEvent is one permission decision (table: policy_events, kept 90 days): an ask when a tool
// needed a person, and the decision that followed. WaitMS is the person's answer time and is 0
// when the two ends of the wait were never both seen.
type PolicyEvent struct {
	ID        int64
	SessionID string
	TS        int64 // unix seconds
	ToolName  string
	Decision  string // "allow" | "deny" | "ask"
	Source    string // "user" | "config" | "auto"
	WaitMS    int64  // 0 when not recorded
}

// ArtifactCost is the model spend of one turn run under an artifact (table: artifact_costs): a
// turn Claude Code attributed to a skill, plugin or MCP server. Names only, like ArtifactLoad.
type ArtifactCost struct {
	SessionID string
	TS        int64 // unix seconds, the turn's
	PromptID  string
	Model     string
	Kind      string // "skill" | "plugin" | "mcp"
	Name      string
	CostUSD   float64
	Estimated bool
}

// ArtifactAvailable is an artifact that was in a session's context, used or not (table:
// artifact_available): the denominator of adoption.
type ArtifactAvailable struct {
	SessionID string
	TS        int64
	Kind      string // "skill"
	Name      string
}

// HookRun is one hook execution (table: hook_runs): which event, which source (a plugin name,
// or "settings" for hand-written hooks), how long, whether it timed out, and how many characters
// of context it injected. Never the command or its output.
type HookRun struct {
	SessionID    string
	TS           int64
	Event        string
	Source       string
	DurationMS   int64
	TimedOut     bool
	ContextChars int64
}

// ArtifactSignal is one artifact's week beyond reach: the spend attributed to it and, for skills,
// how many people had it in context at all (adoption = people who used it / people who had it).
type ArtifactSignal struct {
	CostUSD         float64
	AvailablePeople int
}

// HookSource is one hook source's week: runs, time, timeouts and context added.
type HookSource struct {
	Source   string
	People   int
	Runs     int
	Timeouts int
	MS       int64
	Chars    int64
}

// NamedCount is a label with a count.
type NamedCount struct {
	Name   string
	Count  int
	People int // the people behind Count, where the reader counts them
}

// Friction is a week's cost of the harness itself: hooks that ran on every call and permission
// decisions that stopped one. Counts and names only.
type Friction struct {
	HookRuns     int
	HookTimeouts int
	HookMS       int64
	ContextChars int64
	Sources      []HookSource // by time spent, descending
	Denials      []NamedCount // by source: config (a rule), user, auto
	DeniedTools  []NamedCount // denied tools by count, each with its people; fold below the floor (rollup.DeniedTools)
	Decisions    int          // all tool decisions, the denials' volume
	// Prompted is the decisions a person made at a permission prompt (tool_decision source
	// user_*: yes, yes and don't ask again, no, or dismissed). It counts the prompts people saw,
	// with no hook: the PermissionRequest hook is not registered, since its answer could approve.
	Prompted int
}

// SessionEvent is one labelled fact about how a session ran (table: session_events): the surface
// it ran in, the effort level, the agent's wait for one prompt, an API error, a prompt's source.
// Traits (surface, effort) carry TS 0 so a session has each label once.
type SessionEvent struct {
	SessionID string
	TS        int64
	Kind      string // "surface" | "effort" | "wait" | "api_error" | "prompt"
	Label     string
	Value     int64 // wait: milliseconds; otherwise 1
}

// Signals are the per-request facts beyond the core tables.
type Signals struct {
	Costs     []ArtifactCost
	Available []ArtifactAvailable
	Hooks     []HookRun
	Events    []SessionEvent
}

// Empty reports whether there is nothing to write.
func (s Signals) Empty() bool {
	return len(s.Costs)+len(s.Available)+len(s.Hooks)+len(s.Events) == 0
}

// ModelRow is one model's week: turns and spend.
type ModelRow struct {
	Model string
	Turns int
	Cost  float64
}

// WorkFacts is how the team worked in a week: models, surfaces, the agent's wait per prompt,
// API errors and where prompts came from. Counts only.
type WorkFacts struct {
	Models    []ModelRow   // by spend
	Surfaces  []NamedCount // sessions per surface
	Effort    []NamedCount // sessions per effort level
	Prompts   []NamedCount // prompts per source (typed, suggestion, automation)
	APIErrors []NamedCount // by status
	WaitN     int
	WaitP50MS int64
	WaitP90MS int64
	Context   []ContextBucket // prompts by context size at their start
}

// ContextBucket is the week's prompts that started with a context in one size band: how many,
// and what they cost. Long sessions carry their context into every call.
type ContextBucket struct {
	Label   string
	Prompts int
	Cost    float64
}

// ArtifactLoad is one load of a named artifact (table: artifact_loads, kept 90 days). Kind is
// "skill" | "command" | "subagent" | "mcp" | "instructions"; FileKind is "org" | "project" |
// "user" | "builtin". Only counts and names here — never the artifact's content or its path.
type ArtifactLoad struct {
	ID         int64
	SessionID  string
	TS         int64 // unix seconds
	Kind       string
	Name       string
	FileKind   string
	LoadReason string
	IsOrg      bool
}

// Enrollment is one developer enrolled from this server (table: enrollments, kept until removed).
// A team is a label on an enrollment, never a directory: the owner assigns it by CSV upload or the
// roster. No email is ever stored — the pseudonym is the identity.
type Enrollment struct {
	Pseudonym  string
	ServerID   string
	Team       string
	Area       string // the group above the team; a label like Team
	EnrolledAt int64  // unix seconds
	LastSeenAt int64  // unix seconds; 0 until the first session
	AppVersion string
	Status     string // "active" | "removed"
	RemovedAt  int64  // unix seconds; 0 while active
}

// EnrollInvite is one developer invitation (table: enroll_invites). The raw token is never stored;
// the store resolves it by SHA-256. An invite is one-time, may expire and may be revoked; it is
// not an admin credential and cannot open the UI. Nothing in it names who used it: the label is
// cleared once the enrollment is recorded, because the time it was used matches the enrollment's
// to the second and would tie the label to that person's pseudonym.
type EnrollInvite struct {
	ID        string
	Label     string // empty once used
	CreatedAt int64  // unix seconds
	ExpiresAt int64  // unix seconds; 0 = no expiry
	UsedAt    int64  // unix seconds; 0 = unused
	RevokedAt int64  // unix seconds; 0 = active
}

// Commit is one commit in an organization repository (table: commits, kept 90 days). Pseudonym is
// the hashed git author email; no names, no titles, no code.
type Commit struct {
	ID             int64
	SHA            string
	Repo           string // org repos only: host/owner/name
	Pseudonym      string // hashed git author email; empty when unmatched
	AuthoredAt     int64  // unix seconds
	LinesAdded     int64
	LinesRemoved   int64
	SessionID      string // matched by repo + time when possible
	ClaudeAssisted bool   // co-author marker
	Source         string // "otel_count" | "git"
}

// PullRequest is one PR in an organization repository (table: pull_requests, kept 90 days).
type PullRequest struct {
	ID             int64
	Number         int64
	Repo           string
	Pseudonym      string // hashed git author email; empty when unmatched
	OpenedAt       int64  // unix seconds; 0 when unknown
	MergedAt       int64  // unix seconds; 0 when not merged
	ClosedAt       int64  // unix seconds; 0 when open
	State          string // "open" | "merged" | "closed"
	Reverted       bool
	ClaudeAssisted bool
	Source         string // "otel_count" | "git"
}

// ModelPrice is one model's per-token price (table: pricing_models, kept forever). USD per token.
// A model absent from the table is unpriced, never free.
type ModelPrice struct {
	ModelID    string
	Prompt     float64 // USD per input token
	Completion float64 // USD per output token
	CacheRead  float64 // USD per cache-read token; 0 when the source does not price it
	CacheWrite float64 // USD per cache-write token; 0 when the source does not price it
	Source     string  // "bundled" | "openrouter"
	UpdatedAt  int64   // unix seconds
}

// TeamFacts is one team's week: its people and what they spent and hit. A screen shows a team
// only at or above the floor; the reader returns every team, and the floor is the screen's job.
type TeamFacts struct {
	Team          string
	People        int
	CostUSD       float64
	Turns         int
	TopModel      string  // the model most of the team's spend ran on
	TopModelShare float64 // that model's share of the team's spend, 0..1
	CacheRead     int64   // cache-read tokens
	ContextTokens int64   // input + cache read + cache write tokens: the context the calls carried
	ToolCalls     int
	FailedCalls   int
	Asks          int   // tool calls that waited on a permission prompt
	WaitMS        int64 // summed permission wait
}

// TeamAdoption is one team's take-up of one artifact in a week: how many of its active people used it.
type TeamAdoption struct {
	Team   string
	Active int
	Using  int
}
