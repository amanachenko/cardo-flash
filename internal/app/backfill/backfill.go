// Package backfill turns Claude Code session transcripts (~/.claude/projects/**/*.jsonl) into the
// telemetry Claude Code would have sent live: OTLP logs and metrics plus hook payloads. The output
// goes through the same ingest pipeline as live traffic, so the allowlist, the tripwire and the
// pseudonymisation apply unchanged.
//
// Only counts, timestamps, model names and artifact names leave this package. Prompt text, tool
// inputs, tool output and file paths are read in memory to derive a count (a `git commit` in a
// Bash call is one commit) and are never put into an event.
package backfill

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Session is everything one transcript session contributes, in time order.
type Session struct {
	ID         string
	AppVersion string
	Start, End time.Time
	Prompts    []time.Time
	Requests   []Request
	Tools      []Tool
	Compacts   []Compact
	Subagents  []Named // Agent tool calls: subagent_type
	Skills     []Named // Skill tool calls: skill name
	Commands   []Named // slash commands typed by the person
	Commits    []time.Time
	PRs        []time.Time
	Available  []Named // skills listed into the session's context (adoption's denominator)
	Hooks      []HookRun
	// CommitRecs and PRRecs are the same commits and PRs with the repository they landed in, for
	// the per-repository Delivery view. Repo is owner/name when a pr-link named it, else the
	// working directory's last path element (a project name, never a path).
	CommitRecs []CommitRec
	PRRecs     []PRRec
	// EnabledPlugins is set by the importer from the person's settings: the plugins present in
	// every session, adoption's denominator for plugins.
	EnabledPlugins []string
	// How the session ran: the surface (desktop, vscode, terminal, automation) and effort level
	// most of its turns used, the agent's wait per prompt, API errors, where prompts came from.
	Surface   string
	Effort    string
	Waits     []Wait
	APIErrors []Named // Name: HTTP status
	Sources   []Named // per prompt: typed | suggestion | automation | queued
}

// Wait is one prompt's turn duration, prompt to the agent's final answer.
type Wait struct {
	At time.Time
	MS int64
}

// CommitRec is one commit a Bash git commit made.
type CommitRec struct {
	At   time.Time
	SHA  string // from the commit's own output line; empty when it was not printed
	Repo string
	ID   string // the tool call, a stable identity when the SHA is missing
}

// PRRec is one pull request Claude Code linked.
type PRRec struct {
	At     time.Time
	Repo   string // owner/name
	Number int64
}

// HookRun is one hook execution: event, source (the hook script's name), time, timeout and the
// characters of context it added. Never the command line or its output.
type HookRun struct {
	At           time.Time
	Event        string
	Source       string
	DurationMS   int64
	TimedOut     bool
	ContextChars int64
}

// Request is one model call (one assistant message id).
type Request struct {
	At                                   time.Time
	Model                                string
	Input, Output, CacheRead, CacheWrite int64
	Skill                                string // a Skill tool call issued by this message
	// What Claude Code attributed the turn to (the skill whose instructions it ran under, the
	// plugin, the MCP server whose tool it called).
	AttrSkill, AttrPlugin, AttrMCP string
	// AgentID is the sub-agent the call ran in (sidechain); Subagent its type once resolved.
	AgentID, Subagent string
}

// Tool is one tool call with its outcome.
type Tool struct {
	At         time.Time
	Name, ID   string
	Succeeded  bool
	Done       bool // a tool_result was seen
	DurationMS int64
	// DenialKind is why the call did not run: permission-rule, user-rejected, automode-blocked...
	DenialKind string
	// Prompted is a call a person allowed at a permission prompt, so its decision's source is a
	// person's (user_temporary) rather than a rule's.
	Prompted bool
}

// Compact is one compaction boundary.
type Compact struct {
	At        time.Time
	Pre, Post int64
	Automatic bool
}

// Named is a timestamped artifact name.
type Named struct {
	At   time.Time
	Name string
}

// line is the subset of a transcript line this package reads.
type line struct {
	Type         string          `json:"type"`
	Subtype      string          `json:"subtype"`
	SessionID    string          `json:"sessionId"`
	Timestamp    string          `json:"timestamp"`
	Version      string          `json:"version"`
	IsMeta       bool            `json:"isMeta"`
	IsSidechain  bool            `json:"isSidechain"`
	IsCompact    bool            `json:"isCompactSummary"`
	PRRepository string          `json:"prRepository"`
	PRNumber     int64           `json:"prNumber"`
	DenialKind   string          `json:"toolDenialKind"`
	AttrSkill    string          `json:"attributionSkill"`
	AttrPlugin   string          `json:"attributionPlugin"`
	AttrMCP      string          `json:"attributionMcpServer"`
	AgentID      string          `json:"agentId"`
	Entrypoint   string          `json:"entrypoint"`
	EffortLevel  string          `json:"effort"`
	PromptSource string          `json:"promptSource"`
	DurationMS   int64           `json:"durationMs"`
	Error        json.RawMessage `json:"error"`
	Cwd          string          `json:"cwd"`
	Attachment   *attachment     `json:"attachment"`
	Message      json.RawMessage `json:"message"`
	Compact      *struct {
		Trigger    string `json:"trigger"`
		PreTokens  int64  `json:"preTokens"`
		PostTokens int64  `json:"postTokens"`
	} `json:"compactMetadata"`
}

type attachment struct {
	Type       string          `json:"type"`
	HookEvent  string          `json:"hookEvent"`
	HookName   string          `json:"hookName"`
	Command    string          `json:"command"`
	DurationMS int64           `json:"durationMs"`
	TimedOut   bool            `json:"timedOut"`
	Content    json.RawMessage `json:"content"`
	Names      []string        `json:"names"`
}

type message struct {
	ID      string          `json:"id"`
	Model   string          `json:"model"`
	Content json.RawMessage `json:"content"`
	Usage   *struct {
		Input      int64 `json:"input_tokens"`
		Output     int64 `json:"output_tokens"`
		CacheRead  int64 `json:"cache_read_input_tokens"`
		CacheWrite int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Text      string          `json:"text"`
	Content   json.RawMessage `json:"content"`
}

var (
	commitLine  = regexp.MustCompile(`\[[^\]\s]+(?: \(root-commit\))? ([0-9a-f]{7,40})\]`)
	commandName = regexp.MustCompile(`<command-name>/?([A-Za-z0-9_:.-]+)</command-name>`)
	gitCommit   = regexp.MustCompile(`(^|[\s;&|(])git(\s+-[^\s]+(\s+[^\s-][^\s]*)?)*\s+commit(\s|$)`)
	ghPRCreate  = regexp.MustCompile(`\bgh\s+pr\s+create\b`)
)

// builtinCommands are Claude Code's own slash commands; they are not artifacts anyone wrote.
var builtinCommands = map[string]bool{
	"clear": true, "compact": true, "resume": true, "help": true, "exit": true, "login": true,
	"logout": true, "model": true, "config": true, "cost": true, "status": true, "init": true,
	"memory": true, "permissions": true, "doctor": true, "mcp": true, "agents": true,
	"hooks": true, "context": true, "rewind": true, "usage": true, "export": true, "plugin": true,
}

// Files lists the transcript files under each path: a .jsonl file as given, or every .jsonl below
// a directory (sub-agent transcripts included).
func Files(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			out = append(out, p)
			continue
		}
		err = filepath.WalkDir(p, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && (strings.HasSuffix(d.Name(), ".jsonl") || strings.HasSuffix(d.Name(), ".meta.json")) {
				out = append(out, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

// Parser accumulates sessions across files: a sub-agent transcript carries its parent's session
// id and lands on the same session.
type Parser struct {
	// Hooks names plugin hooks; nil leaves them as "plugin:<script>".
	Hooks    *HookResolver
	sessions map[string]*acc
	agents   map[string]string // sub-agent id → type (from subagents/agent-<id>.meta.json)
	dirRepo  map[string]string // project directory name → owner/name, from pr-links
	prs      map[string]bool   // pr-link keys counted, across sessions: one PR is counted once
}

type acc struct {
	s        Session
	requests map[string]int // message id -> index in s.Requests
	tools    map[string]int // tool_use id -> index in s.Tools
	bash     map[string]string
	ghPRs    []time.Time
	dir      string // the session's working directory name, last seen
	surfaces map[string]int
	efforts  map[string]int // `gh pr create` calls; used only when no pr-link line exists
}

// NewParser starts an empty parse.
func NewParser() *Parser {
	return &Parser{sessions: map[string]*acc{}, prs: map[string]bool{}, agents: map[string]string{}, dirRepo: map[string]string{}}
}

// ParseFile reads one transcript file. Lines it cannot decode are skipped: transcripts are
// append-only logs and a truncated last line is normal.
func (p *Parser) ParseFile(path string) error {
	if base := filepath.Base(path); strings.HasSuffix(base, ".meta.json") {
		// subagents/agent-<id>.meta.json: which type of sub-agent the id ran.
		var m struct {
			AgentType string `json:"agentType"`
		}
		if raw, err := os.ReadFile(path); err == nil && json.Unmarshal(raw, &m) == nil && m.AgentType != "" {
			p.agents[strings.TrimSuffix(strings.TrimPrefix(base, "agent-"), ".meta.json")] = m.AgentType
		}
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return p.Parse(f)
}

// Parse reads one transcript stream.
func (p *Parser) Parse(r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var l line
		if json.Unmarshal(sc.Bytes(), &l) != nil || l.SessionID == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, l.Timestamp)
		if err != nil {
			continue
		}
		a := p.session(l.SessionID)
		a.touch(at, l.Version)
		if l.Cwd != "" {
			a.dir = filepath.Base(strings.TrimRight(l.Cwd, "/"))
		}
		if sf := surfaceOf(l.Entrypoint); sf != "" && !l.IsSidechain {
			a.surfaces[sf]++
		}
		if l.Type == "assistant" && l.EffortLevel != "" {
			a.efforts[l.EffortLevel]++
		}
		switch l.Type {
		case "assistant":
			a.assistant(l, at)
		case "user":
			a.user(l, at)
		case "system":
			if l.Subtype == "turn_duration" && l.DurationMS > 0 && !l.IsSidechain {
				a.s.Waits = append(a.s.Waits, Wait{At: at, MS: l.DurationMS})
			}
			if l.Subtype == "api_error" {
				a.s.APIErrors = append(a.s.APIErrors, Named{At: at, Name: errorStatus(l.Error)})
			}
			if l.Subtype == "compact_boundary" && l.Compact != nil {
				a.s.Compacts = append(a.s.Compacts, Compact{At: at, Pre: l.Compact.PreTokens,
					Post: l.Compact.PostTokens, Automatic: l.Compact.Trigger == "auto"})
			}
		case "attachment":
			if l.Attachment != nil {
				a.attach(*l.Attachment, at, p.Hooks)
			}
		case "pr-link":
			// Claude Code repeats the pr-link line on every resume, and a PR can come back in a later
			// session: one PR is one repo + number for the whole import.
			key := l.PRRepository + "#" + strconv.FormatInt(l.PRNumber, 10)
			if l.PRRepository != "" && a.dir != "" {
				p.dirRepo[a.dir] = l.PRRepository
			}
			if !p.prs[key] {
				p.prs[key] = true
				a.s.PRs = append(a.s.PRs, at)
				if l.PRRepository != "" && l.PRNumber > 0 {
					a.s.PRRecs = append(a.s.PRRecs, PRRec{At: at, Repo: l.PRRepository, Number: l.PRNumber})
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read transcript: %w", err)
	}
	return nil
}

func (p *Parser) session(id string) *acc {
	a := p.sessions[id]
	if a == nil {
		a = &acc{s: Session{ID: id}, requests: map[string]int{}, tools: map[string]int{}, bash: map[string]string{},
			surfaces: map[string]int{}, efforts: map[string]int{}}
		p.sessions[id] = a
	}
	return a
}

func (a *acc) touch(at time.Time, version string) {
	if a.s.Start.IsZero() || at.Before(a.s.Start) {
		a.s.Start = at
	}
	if at.After(a.s.End) {
		a.s.End = at
	}
	if version != "" && version > a.s.AppVersion {
		a.s.AppVersion = version
	}
}

func (a *acc) assistant(l line, at time.Time) {
	var m message
	if json.Unmarshal(l.Message, &m) != nil || m.ID == "" || m.Model == "" || m.Model == "<synthetic>" {
		return
	}
	// One API response is written as several lines (one per content block), each repeating the
	// message id and its usage: the last usage seen is the final one.
	i, ok := a.requests[m.ID]
	if !ok {
		a.s.Requests = append(a.s.Requests, Request{At: at, Model: m.Model})
		i = len(a.s.Requests) - 1
		a.requests[m.ID] = i
	}
	if m.Usage != nil {
		r := &a.s.Requests[i]
		r.Input, r.Output, r.CacheRead, r.CacheWrite = m.Usage.Input, m.Usage.Output, m.Usage.CacheRead, m.Usage.CacheWrite
	}
	if l.IsSidechain && l.AgentID != "" {
		a.s.Requests[i].AgentID = l.AgentID
	}
	if r := &a.s.Requests[i]; l.AttrSkill != "" || l.AttrPlugin != "" || l.AttrMCP != "" {
		r.AttrSkill, r.AttrPlugin, r.AttrMCP = l.AttrSkill, l.AttrPlugin, mcpName(l.AttrMCP)
	}
	var blocks []block
	if json.Unmarshal(m.Content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		if b.Type != "tool_use" || b.ID == "" {
			continue
		}
		if _, seen := a.tools[b.ID]; seen {
			continue
		}
		a.s.Tools = append(a.s.Tools, Tool{At: at, Name: b.Name, ID: b.ID})
		a.tools[b.ID] = len(a.s.Tools) - 1
		var in map[string]any
		_ = json.Unmarshal(b.Input, &in)
		switch b.Name {
		case "Agent", "Task":
			name, _ := in["subagent_type"].(string)
			if name == "" {
				name = "general-purpose"
			}
			a.s.Subagents = append(a.s.Subagents, Named{At: at, Name: name})
		case "Skill":
			if name, _ := in["skill"].(string); name != "" {
				a.s.Skills = append(a.s.Skills, Named{At: at, Name: name})
				a.s.Requests[i].Skill = name
			}
		case "Bash":
			if cmd, _ := in["command"].(string); cmd != "" {
				a.bash[b.ID] = cmd // kept only until its result decides a count
			}
		}
	}
}

func (a *acc) user(l line, at time.Time) {
	var m message
	if json.Unmarshal(l.Message, &m) != nil {
		return
	}
	var text string
	var blocks []block
	if json.Unmarshal(m.Content, &text) != nil {
		if json.Unmarshal(m.Content, &blocks) != nil {
			return
		}
	}
	results := false
	for _, b := range blocks {
		switch b.Type {
		case "tool_result":
			results = true
			a.result(b, at, l.DenialKind)
		case "text":
			text += b.Text
		}
	}
	if results || l.IsMeta || l.IsCompact || l.IsSidechain {
		return
	}
	if mm := commandName.FindStringSubmatch(text); mm != nil {
		if !builtinCommands[mm[1]] {
			a.s.Commands = append(a.s.Commands, Named{At: at, Name: mm[1]})
		}
		return
	}
	if strings.TrimSpace(text) != "" {
		a.s.Prompts = append(a.s.Prompts, at)
		a.s.Sources = append(a.s.Sources, Named{At: at, Name: promptSource(l.PromptSource, l.Entrypoint)})
	}
}

func (a *acc) result(b block, at time.Time, denial string) {
	i, ok := a.tools[b.ToolUseID]
	if !ok {
		return
	}
	t := &a.s.Tools[i]
	if t.Done {
		return
	}
	t.Done, t.Succeeded = true, !b.IsError
	if denial != "" && denial != "interrupted" {
		t.DenialKind = denial
	}
	if d := at.Sub(t.At).Milliseconds(); d > 0 {
		t.DurationMS = d
	}
	if cmd, ok := a.bash[b.ToolUseID]; ok {
		delete(a.bash, b.ToolUseID)
		if t.Succeeded && gitCommit.MatchString(cmd) {
			a.s.Commits = append(a.s.Commits, at)
			sha := ""
			if m := commitLine.FindStringSubmatch(resultText(b.Content)); m != nil {
				sha = m[1]
			}
			a.s.CommitRecs = append(a.s.CommitRecs, CommitRec{At: at, SHA: sha, Repo: a.dir, ID: b.ToolUseID})
		}
		if t.Succeeded && ghPRCreate.MatchString(cmd) {
			a.ghPRs = append(a.ghPRs, at)
		}
	}
}

// surfaceOf maps Claude Code's entrypoint onto a surface.
func surfaceOf(entrypoint string) string {
	switch e := strings.ToLower(entrypoint); {
	case e == "":
		return ""
	case strings.Contains(e, "desktop"):
		return "desktop"
	case strings.Contains(e, "vscode"):
		return "vscode"
	case strings.Contains(e, "jetbrains"):
		return "jetbrains"
	case strings.HasPrefix(e, "sdk"):
		return "automation"
	case e == "cli":
		return "terminal"
	default:
		return e
	}
}

// promptSource groups Claude Code's promptSource: a person typed it, accepted a suggestion, a
// program sent it, or it waited in the queue.
func promptSource(s, entrypoint string) string {
	switch s {
	case "typed", "":
		return "typed"
	case "suggestion_accepted":
		return "suggestion"
	case "queued":
		return "queued"
	case "system":
		return "system" // Claude Code's own follow-ups (task notifications, hooks)
	case "sdk":
		// The desktop app and IDE extensions send what a person typed through the SDK; only an
		// SDK entrypoint is a program.
		if !strings.HasPrefix(entrypoint, "sdk") {
			return "typed"
		}
	}
	return "automation"
}

// errorStatus reads the HTTP status of an api_error line, or "unknown".
func errorStatus(raw json.RawMessage) string {
	var e struct {
		Status        int             `json:"status"`
		IsNetworkDown bool            `json:"isNetworkDown"`
		Connection    json.RawMessage `json:"connection"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return "unknown"
	}
	if e.Status > 0 {
		return strconv.Itoa(e.Status)
	}
	if e.IsNetworkDown || (len(e.Connection) > 0 && string(e.Connection) != "null") {
		return "network"
	}
	return "unknown"
}

// most is the most frequent key of a count map ("" when empty).
func most(m map[string]int) string {
	best, n := "", 0
	for k, v := range m {
		if v > n || (v == n && k < best) {
			best, n = k, v
		}
	}
	return best
}

// resultText is a tool result's text, whether stored as a string or as text blocks. It is read
// only to find a commit's SHA and is never kept.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []block
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var b strings.Builder
	for _, x := range blocks {
		b.WriteString(x.Text)
	}
	return b.String()
}

// attach reads the attachment lines: the skills listed into context and hook executions.
func (a *acc) attach(x attachment, at time.Time, res *HookResolver) {
	switch x.Type {
	case "skill_listing":
		seen := map[string]bool{}
		for _, n := range a.s.Available {
			seen[n.Name] = true
		}
		for _, n := range x.Names {
			if n != "" && !seen[n] {
				seen[n] = true
				a.s.Available = append(a.s.Available, Named{At: at, Name: n})
			}
		}
	case "hook_success", "hook_cancelled":
		src := hookSource(x.Command)
		if script, ok := strings.CutPrefix(src, "plugin:"); ok {
			if p := res.Plugin(script); p != "" {
				src = "plugin:" + p
			}
		}
		a.s.Hooks = append(a.s.Hooks, HookRun{At: at, Event: hookEvent(x), Source: src,
			DurationMS: x.DurationMS, TimedOut: x.Type == "hook_cancelled" && x.TimedOut})
	case "hook_additional_context":
		n := int64(len(x.Content))
		// The context belongs to the run of the same hook that just finished.
		for i := len(a.s.Hooks) - 1; i >= 0 && i >= len(a.s.Hooks)-8; i-- {
			if a.s.Hooks[i].Event == hookEvent(x) {
				a.s.Hooks[i].ContextChars += n
				return
			}
		}
		a.s.Hooks = append(a.s.Hooks, HookRun{At: at, Event: hookEvent(x), Source: "settings", ContextChars: n})
	}
}

// hookEvent is the event a hook ran on ("PreToolUse"), without the matcher.
func hookEvent(x attachment) string {
	e := x.HookEvent
	if e == "" {
		e = x.HookName
	}
	if i := strings.IndexByte(e, ':'); i > 0 {
		e = e[:i]
	}
	return e
}

var scriptPath = regexp.MustCompile(`[^\s"']*/([A-Za-z0-9_.-]+)`)

// hookSource names a hook by its script: the basename without extension, never a directory.
// A plugin hook (${CLAUDE_PLUGIN_ROOT}/...) is marked "plugin:"; anything else is "settings:".
func hookSource(command string) string {
	m := scriptPath.FindAllStringSubmatch(command, -1)
	if len(m) == 0 {
		return "settings"
	}
	name := m[len(m)-1][1]
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	if len(name) > 40 {
		name = name[:40]
	}
	if strings.Contains(command, "CLAUDE_PLUGIN_ROOT") || strings.Contains(command, "/plugins/") {
		return "plugin:" + name
	}
	return "settings:" + name
}

// mcpName turns Claude Code's attribution label into the server name tool calls use:
// "plugin:ctx-helper:ctx-helper" → "plugin_ctx-helper_ctx-helper", "Claude Browser" →
// "Claude_Browser". The ingest side normalises plugin and connector names from there.
func mcpName(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, ":", "_")
	return strings.ReplaceAll(s, " ", "_")
}

// Sessions returns every parsed session that made at least one model call, oldest first.
func (p *Parser) Sessions() []Session {
	out := make([]Session, 0, len(p.sessions))
	for _, a := range p.sessions {
		if len(a.s.Requests) == 0 {
			continue
		}
		s := a.s
		s.Surface, s.Effort = most(a.surfaces), most(a.efforts)
		for i := range s.Requests {
			if id := s.Requests[i].AgentID; id != "" {
				s.Requests[i].Subagent = p.agents[id]
				if s.Requests[i].Subagent == "" {
					s.Requests[i].Subagent = "subagent"
				}
			}
		}
		for i := range s.CommitRecs {
			if full := p.dirRepo[s.CommitRecs[i].Repo]; full != "" {
				s.CommitRecs[i].Repo = full
			}
		}
		if len(p.prs) == 0 {
			// Older transcripts have no pr-link line at all; only then do `gh pr create` calls
			// count. With pr-link lines present, a gh call is the same PR seen from another side.
			s.PRs = a.ghPRs
		}
		sort.SliceStable(s.Requests, func(i, j int) bool { return s.Requests[i].At.Before(s.Requests[j].At) })
		sort.SliceStable(s.Tools, func(i, j int) bool { return s.Tools[i].At.Before(s.Tools[j].At) })
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}
