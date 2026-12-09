package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	djinnv1 "github.com/empowill/djinn/gen/go/djinn/v1"
	planv1 "github.com/empowill/djinn/gen/go/plan/v1"
	"github.com/empowill/djinn/internal/fsx"
	"github.com/empowill/djinn/internal/usage"
)

// Claude runs Claude Code: `claude -p` reading and writing stream-json, one JSON message per line. The process
// stays open between turns, so Send can give it another message; it ends once every message has its result.
type Claude struct {
	// Command is the claude program; "claude", found on the PATH, by default.
	Command string
	// Grace is how long a worker asked to stop has before it is killed; Grace by default.
	Grace time.Duration
	// IdleTimeout is how long a model call that returns nothing may wait before being cut and continued; StreamIdleTimeout by default.
	IdleTimeout time.Duration
	// Extra are arguments passed after Djinn's own: the workers' bench tries --bare and a system prompt file.
	Extra []string
}

// claudeReadTools are the only tools of a read-only worker: reading files, finding them, searching them.
const claudeReadTools = "Read,Glob,Grep"

// claudeRulesFile holds spec.SystemPrompt in spec.Dir, for --append-system-prompt-file: the driven lead's rules
// exceed Windows's 32,767-character command line (CreateProcessW).
const claudeRulesFile = "rules.md"

// claudeAgentsMd has Claude read the project's AGENTS.md as well as its CLAUDE.md, the import of one by the other
// read once. The built-in plugin that reads AGENTS.md takes this option from a --settings file, not from the
// project's settings (claude 2.1.285 and later).
var claudeAgentsMd = map[string]any{
	"cc-plugin-agents-md@builtin": map[string]any{"options": map[string]any{"instructionFiles": "claude-md-and-agents-md"}},
}

// args are the arguments of claude for spec. In a project, the project's and the user's settings decide what the
// worker may do, with the project's .agents permissions on top when spec has them; nobody answers a permission
// prompt, so what they do not allow is refused. A read-only worker gets the reading tools only, in plan mode,
// without the settings files nor MCP servers.
func (c Claude) args(spec Spec) []string {
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-prompts", "none",
	}
	if spec.ReadOnly {
		args = append(args, "--restricted", "--tools", claudeReadTools, "--permission-mode", "plan", "--strict-mcp-config")
	} else {
		settings := map[string]any{"pluginConfigs": claudeAgentsMd}
		if spec.MemoryDir != "" {
			// A session on an account keeps the memory of the agent's own folder (code.claude.com/docs/en/memory:
			// autoMemoryDirectory, read from --settings too).
			settings["autoMemoryDirectory"] = spec.MemoryDir
		}
		if p := spec.Permissions; p != nil {
			perms := claudePermissions(p)
			if len(spec.WriteDirs) > 0 {
				// A deny wins over every allow: its folders' allow rules would not work. Don't-ask refuses an edit
				// elsewhere that no rule allows.
				perms["deny"] = slices.DeleteFunc(perms["deny"].([]string), func(r string) bool {
					return r == "Edit" || r == "Write" || r == "NotebookEdit"
				})
			}
			settings["permissions"] = perms
			args = append(args, "--permission-mode", perms["defaultMode"].(string))
		}
		if allow := claudeDirRules(spec); len(allow) > 0 {
			perms, _ := settings["permissions"].(map[string]any)
			if perms == nil {
				perms = map[string]any{"allow": []string{}, "deny": []string{}}
				settings["permissions"] = perms
			}
			perms["allow"] = append(perms["allow"].([]string), allow...)
		}
		if allow, deny := claudeSkillRules(spec); len(allow)+len(deny) > 0 {
			perms, _ := settings["permissions"].(map[string]any)
			if perms == nil {
				perms = map[string]any{"allow": []string{}, "deny": []string{}}
				settings["permissions"] = perms
			}
			perms["allow"] = append(perms["allow"].([]string), allow...)
			perms["deny"] = append(perms["deny"].([]string), deny...)
		}
		if spec.Admit != "" {
			// Each command of its Bash that neither reads nor edits waits until the gates admit it (gate.Hook), then
			// runs unchanged: the permissions judge it as before. The hook waits as long as the gates make it, an hour
			// at most; a failing hook lets the command run.
			settings["hooks"] = map[string]any{"PreToolUse": []any{map[string]any{
				"matcher": "Bash|Monitor",
				"hooks": []any{map[string]any{
					"type": "command", "command": spec.Admit, "args": []string{"gate", "hook"}, "timeout": 3600,
					"onFailure": "continue",
				}},
			}}}
		}
		b, _ := json.Marshal(settings) // Maps, strings, numbers and slices of them: it cannot fail.
		args = append(args, "--settings", string(b))
	}
	if spec.SkillsDir != "" {
		// Claude loads the skills of .claude/skills in a folder given with --add-dir (code.claude.com/docs/en/skills).
		args = append(args, "--add-dir", spec.SkillsDir)
	}
	if spec.Resume != "" {
		args = append(args, "--resume", spec.Resume)
		if spec.Fork {
			args = append(args, "--fork-session")
		}
	}
	if spec.TaskID != "" && (spec.Resume == "" || spec.Fork) {
		// The session is named after the task, so it is known before the agent says it; a fork names its new
		// session so (claude takes --session-id with --resume only when it forks).
		args = append(args, "--session-id", spec.TaskID)
	}
	if spec.Model != "" && !foreignModel(planv1.Provider_PROVIDER_CLAUDE, spec.Model) {
		args = append(args, "--model", spec.Model)
	}
	if spec.MaxBudgetUSD > 0 {
		args = append(args, "--max-budget-usd", strconv.FormatFloat(spec.MaxBudgetUSD, 'f', -1, 64))
	}
	if spec.MaxTurns > 0 {
		// Print mode only; a run that reaches it ends with error_max_turns (code.claude.com/docs/en/cli-reference).
		args = append(args, "--max-turns", strconv.Itoa(spec.MaxTurns))
	}
	if spec.SystemPrompt != "" {
		// The same text for every session: with the machine's sections moved to the first message, the system
		// prompt is the same from one session to the next, and its cache serves them all (cli-reference). A file
		// carries it: the driven lead's rules exceed Windows's 32,767-character command line (CreateProcessW).
		args = append(args, "--append-system-prompt-file", filepath.Join(spec.Dir, claudeRulesFile),
			"--exclude-dynamic-system-prompt-sections")
	}
	return append(args, c.Extra...)
}

// claudeDirRules are the permission rules of spec's WriteDirs and ReadDirs: writing in the first, reading in both.
func claudeDirRules(spec Spec) []string {
	var allow []string
	for _, dir := range spec.WriteDirs {
		allow = append(allow, "Edit("+claudeAbsolute(dir)+"/**)", "Write("+claudeAbsolute(dir)+"/**)")
	}
	for _, dir := range append(slices.Clone(spec.WriteDirs), spec.ReadDirs...) {
		allow = append(allow, "Read("+claudeAbsolute(dir)+"/**)")
	}
	return allow
}

// claudePermissions are the permissions of Claude's settings for p: allow and deny rules, and the mode. Edit
// rules cover every tool that edits files; a command prefix p becomes Bash(p *), which matches p alone and p
// followed by arguments, not a longer word. LISTED is Claude's dontAsk mode: what no rule allows is refused.
// Network off denies Claude's web tools; a command reaching the network is not stopped by a rule.
func claudePermissions(p *djinnv1.Permissions) map[string]any {
	allow, deny := []string{}, []string{}
	add := func(ok bool, rules ...string) {
		if ok {
			allow = append(allow, rules...)
		} else {
			deny = append(deny, rules...)
		}
	}
	add(p.GetEdit(), "Edit", "Write", "NotebookEdit")
	add(p.GetNetwork(), "WebFetch", "WebSearch")
	for _, c := range p.GetCommands() {
		add(true, "Bash("+c+" *)", "PowerShell("+c+" *)")
	}
	for _, c := range p.GetDeniedCommands() {
		add(false, "Bash("+c+" *)", "PowerShell("+c+" *)")
	}
	mode := "dontAsk"
	if effectiveMode(p) == djinnv1.Mode_MODE_AUTO {
		mode = "auto"
	}
	return map[string]any{"allow": allow, "deny": deny, "defaultMode": mode}
}

// claudeSkillRules are the permission rules for the skills linked in spec.SkillsDir: reading each skill's folder
// in its source project, which a link from the added folder leads to (an allow rule must match both the link and
// its target); never editing either, whatever the mode (a deny rule matches either one).
func claudeSkillRules(spec Spec) (allow, deny []string) {
	if spec.SkillsDir == "" {
		return nil, nil
	}
	deny = append(deny, "Edit("+claudeAbsolute(spec.SkillsDir)+"/**)")
	for _, s := range spec.Skills {
		allow = append(allow, "Read("+claudeAbsolute(s.Dir)+"/**)")
		deny = append(deny, "Edit("+claudeAbsolute(s.Dir)+"/**)")
	}
	return allow, deny
}

// claudeAbsolute is an absolute path as Claude's permission rules write it: // then the path from the root, in
// POSIX form; on Windows, C:\Users becomes //c/Users.
func claudeAbsolute(path string) string {
	s := filepath.ToSlash(path)
	if vol := filepath.VolumeName(path); len(vol) == 2 && vol[1] == ':' {
		s = "/" + strings.ToLower(vol[:1]) + s[2:]
	}
	return "/" + s
}

func (c Claude) Start(ctx context.Context, spec Spec) (Worker, error) {
	command, grace := c.Command, c.Grace
	if command == "" {
		command = "claude"
	}
	if grace == 0 {
		grace = Grace
	}
	if spec.SystemPrompt != "" {
		if err := fsx.WriteAtomic(filepath.Join(spec.Dir, claudeRulesFile), []byte(spec.SystemPrompt), 0o600); err != nil {
			return nil, fmt.Errorf("write claude's system prompt: %w", err)
		}
	}
	// First, so that a caller's Env may set it otherwise; after Djinn's own environment, which it overrides.
	spec.Env = append([]string{claudeBackgroundWait}, spec.Env...)
	return startStream(ctx, spec, command, c.args(spec), grace, streamAgent{name: "claude", parser: &claudeParser{}, idle: c.IdleTimeout, encode: claudeMessageLine})
}

// claudeBackgroundWait lets claude -p wait for its background work after its last turn, however long (W80): by
// default it stops a Monitor watch, a background subagent or workflow still running 10 minutes after the result, and
// the task ended done lost a paid run its worker watched (16/10/2026, another project). The task's life bounds the
// wait instead: a stopped or ended task stops everything its worker started (stopLeft). Claude Code v2.1.182 or
// later reads it (code.claude.com/docs/en/env-vars.md, headless.md "Background tasks at exit").
const claudeBackgroundWait = "CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0"

// claudeMessageLine is a user message as claude reads it in stream-json.
func claudeMessageLine(text string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}},
	})
}

// claudeParser reads claude's stream-json; it tracks tool execution to gate idle timeouts, and counts the model's
// turns as they come: one per assistant message, whose lines share its id.
type claudeParser struct {
	toolDepth int
	message   string // the id of the last assistant message
	turns     int    // assistant messages so far
	counted   bool   // a turn is counted that no event has said yet
	// What the run spent so far, estimated from the usage of each assistant message (a subagent's too), the last line
	// of each message counting: claude says its cost at a result only (claudeSpent).
	costs  map[string]float64
	spent  float64
	unsaid bool // spent changed since an event said it
}

func (p *claudeParser) toolRunning() bool {
	return p != nil && p.toolDepth > 0
}

func (p *claudeParser) stdout(raw string) ([]Event, *turnEnd) {
	events, end, message := readClaude(raw)
	if p != nil {
		if message != "" && message != p.message {
			p.message, p.turns, p.counted = message, p.turns+1, true
		}
		// A line of withheld thinking says nothing: the next event written says the turn (a quota alone is not).
		first := slices.IndexFunc(events, func(ev Event) bool { return ev.Kind != planv1.TaskEventKind_TASK_EVENT_KIND_UNSPECIFIED })
		if p.counted && first >= 0 {
			events[first].Turns, p.counted = p.turns, false
		}
		p.estimate(raw)
		if p.unsaid && first >= 0 {
			events[first].Spent, p.unsaid = p.spent, false
		}
		for _, ev := range events {
			switch ev.Kind {
			case planv1.TaskEventKind_TASK_EVENT_KIND_TOOL_CALL:
				p.toolDepth++
			case planv1.TaskEventKind_TASK_EVENT_KIND_TOOL_RESULT:
				if p.toolDepth > 0 {
					p.toolDepth--
				}
			}
		}
		if end != nil {
			p.toolDepth = 0
		}
	}
	return events, end
}

// claudeSpent is what Djinn reads of an assistant line to estimate what it cost.
type claudeSpent struct {
	Type    string `json:"type"`
	Message *struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// estimate adds what the assistant line raw cost to what the run spent, at the prices Djinn knows (internal/usage): the
// lines of one message repeat its usage, the last one the largest, so each message counts once, at its last line. A
// line of no message, or of a model Djinn has no price for, changes nothing.
func (p *claudeParser) estimate(raw string) {
	if !strings.HasPrefix(raw, `{"type":"assistant"`) {
		return
	}
	var m claudeSpent
	if json.Unmarshal([]byte(raw), &m) != nil || m.Message == nil || m.Message.Usage == nil || m.Message.ID == "" {
		return
	}
	table, err := usage.DefaultTable()
	if err != nil {
		return
	}
	u := m.Message.Usage
	cost, priced, _ := table.Estimate(&planv1.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CacheReadTokens: u.CacheReadInputTokens, CacheWriteTokens: u.CacheCreationInputTokens}, m.Message.Model,
		planv1.Provider_PROVIDER_CLAUDE)
	if !priced {
		return
	}
	if p.costs == nil {
		p.costs = map[string]float64{}
	}
	p.spent += cost - p.costs[m.Message.ID]
	p.costs[m.Message.ID], p.unsaid = cost, true
}

func (*claudeParser) stderr(raw string) []Event {
	return []Event{{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_LOG, Text: raw, Raw: raw}}
}

func (*claudeParser) flush() []Event { return nil }

// claudeMessage is a line of claude's stream-json output; only the fields Djinn reads.
type claudeMessage struct {
	Type      string      `json:"type"`
	Subtype   string      `json:"subtype"`
	SessionID string      `json:"session_id"`
	Model     string      `json:"model"`
	Message   *claudeBody `json:"message"`
	// The tool call of a subagent's line; null on the worker's own.
	ParentToolUseID *string `json:"parent_tool_use_id"`
	// Error is the kind of error of a synthetic assistant message claude writes when the API refused the turn:
	// authentication_failed, rate_limit (testdata/claude/auth-failed.jsonl, session-limit.jsonl).
	Error string `json:"error"`
	// On a result that failed on the API: its HTTP status (401 for a key refused), and its error
	// (no_credential with no token, usage_limit_reached); unset or null otherwise.
	APIErrorStatus *int            `json:"api_error_status"`
	APIError       json.RawMessage `json:"api_error"`
	// On a result.
	Result            *string  `json:"result"`
	IsError           bool     `json:"is_error"`
	Errors            []string `json:"errors"`
	NumTurns          int      `json:"num_turns"`
	TotalCostUSD      float64  `json:"total_cost_usd"`
	PermissionDenials []struct {
		ToolName  string          `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
	} `json:"permission_denials"`
	// QueuedTurnCount is how many messages claude still holds for later turns: a message sent during a turn is
	// folded into it, and gets no result of its own. Seen on a real run (W59); older versions may omit it.
	QueuedTurnCount *int `json:"queued_turn_count"`
	Usage           *struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		ThinkingTokens           int64 `json:"thinking_tokens"`
		OutputTokensDetails      *struct {
			ThinkingTokens int64 `json:"thinking_tokens"`
		} `json:"output_tokens_details"`
	} `json:"usage"`
	// ModelUsage is the usage per model. Seen on a real run (claude 2.1.293): the root usage may be all zeros
	// while the figures are here, so it is read first.
	ModelUsage map[string]struct {
		InputTokens              int64 `json:"inputTokens"`
		OutputTokens             int64 `json:"outputTokens"`
		CacheReadInputTokens     int64 `json:"cacheReadInputTokens"`
		CacheCreationInputTokens int64 `json:"cacheCreationInputTokens"`
		ThinkingTokens           int64 `json:"thinkingTokens"`
	} `json:"modelUsage"`
	// On a rate_limit_event.
	RateLimitInfo *struct {
		Status        string `json:"status"`
		RateLimitType string `json:"rateLimitType"`
		ResetsAt      int64  `json:"resetsAt"`
		// OverageStatus tells whether the sign-in may spend extra credits past its limits: allowed or rejected.
		OverageStatus string `json:"overageStatus"`
		// UnifiedWindows are the sign-in's 5-hour and weekly windows, said on every turn (claude 2.1.293 and later).
		UnifiedWindows claudeWindows `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
}

type claudeBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	ToolUseID string          `json:"tool_use_id"`
}

// claudeBody is the message of an assistant or user line: an assistant message's lines share its id.
type claudeBody struct {
	ID      string          `json:"id"`
	Content json.RawMessage `json:"content"`
}

// parseClaude turns one line of claude's output into events, and says what the turn's result was when the line
// is one. Nothing is lost: a line Djinn does not understand becomes an OTHER event that keeps it raw.
func parseClaude(raw string) ([]Event, *turnEnd) {
	events, end, _ := readClaude(raw)
	return events, end
}

// readClaude is parseClaude, and says the id of the assistant message the line is part of, when it is one of the
// worker's own: a model turn.
func readClaude(raw string) ([]Event, *turnEnd, string) {
	var m claudeMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return []Event{{Kind: planv1.TaskEventKind_TASK_EVENT_KIND_OTHER, Text: raw, Raw: raw}}, nil, ""
	}
	var message string
	if m.Type == "assistant" && m.Message != nil && m.ParentToolUseID == nil {
		message = m.Message.ID
	}
	var events lineEvents
	add := events.add
	var res *turnEnd
	switch m.Type {
	case "system":
		if m.Subtype == "init" {
			text := "session " + m.SessionID
			if m.Model != "" {
				text += ", model " + m.Model
			}
			ev := add(planv1.TaskEventKind_TASK_EVENT_KIND_STATUS, text)
			ev.SessionID = m.SessionID
			ev.Model = m.Model
		}
		if m.Subtype == "thinking_tokens" {
			return nil, nil, message // An estimate of the thinking under way; the result counts it.
		}
	case "rate_limit_event":
		info := m.RateLimitInfo
		if info == nil {
			return nil, nil, message
		}
		quota := info.UnifiedWindows.quota()
		if quota != nil {
			quota.Extra = overageUsable(info.OverageStatus)
		}
		if info.Status == "allowed" {
			if quota == nil {
				return nil, nil, message // Said on every turn while under the limit.
			}
			return []Event{{Raw: raw, Quota: quota}}, nil, message // The sign-in's quota alone: not written.
		}
		text := "rate limit " + info.Status
		if info.RateLimitType != "" {
			text += " (" + info.RateLimitType + ")"
		}
		if info.ResetsAt > 0 {
			text += ", resets at " + time.Unix(info.ResetsAt, 0).UTC().Format(time.RFC3339)
		}
		ev := add(planv1.TaskEventKind_TASK_EVENT_KIND_STATUS, text)
		ev.Quota = quota
		if info.Status == "rejected" {
			// The account's limit is reached: the turn fails next, and the task waits for the reset.
			ev.Limit = &Limit{What: limitWhat(info.RateLimitType), Family: limitFamily(info.RateLimitType)}
			if info.ResetsAt > 0 {
				ev.Limit.Until = time.Unix(info.ResetsAt, 0)
			}
		}
	case "assistant", "user":
		bs := blocks(m.Message)
		if len(bs) > 0 && !slices.ContainsFunc(bs, func(b claudeBlock) bool {
			return b.Type != "thinking" && b.Type != "redacted_thinking" || strings.TrimSpace(b.Thinking) != ""
		}) {
			return nil, nil, message // Thinking whose text is withheld: nothing to read.
		}
		for _, b := range bs {
			switch b.Type {
			case "thinking":
				if strings.TrimSpace(b.Thinking) != "" {
					add(planv1.TaskEventKind_TASK_EVENT_KIND_OTHER, "thinking: "+b.Thinking)
				}
			case "redacted_thinking":
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					add(planv1.TaskEventKind_TASK_EVENT_KIND_TEXT, b.Text)
				}
			case "tool_use":
				add(planv1.TaskEventKind_TASK_EVENT_KIND_TOOL_CALL, strings.TrimSpace(b.Name+" "+compact(b.Input)))
			case "tool_result":
				text := contentText(b.Content)
				if b.IsError {
					text = "error: " + text
				}
				add(planv1.TaskEventKind_TASK_EVENT_KIND_TOOL_RESULT, text)
				events[len(events)-1].ToolError = b.IsError
			}
		}
	case "result":
		res = &turnEnd{queued: m.QueuedTurnCount}
		// An error subtype (error_max_turns, error_during_execution…) fails the turn even when is_error is false.
		if m.IsError || m.Subtype != "" && m.Subtype != "success" {
			res.failure = strings.Join(m.Errors, "; ")
			if res.failure == "" && m.Result != nil {
				res.failure = *m.Result
			}
			if res.failure == "" {
				res.failure = m.Subtype
			}
			add(planv1.TaskEventKind_TASK_EVENT_KIND_ERROR, res.failure)
		}
		for _, d := range m.PermissionDenials {
			// Refused because the worker's permission mode does not allow it: the agent went on without it.
			add(planv1.TaskEventKind_TASK_EVENT_KIND_STATUS, strings.TrimSpace(permissionDenied+d.ToolName+" "+compact(d.ToolInput)))
		}
		usage := &planv1.Usage{CostUsd: m.TotalCostUSD}
		for _, u := range m.ModelUsage {
			usage.InputTokens += u.InputTokens
			usage.OutputTokens += u.OutputTokens
			usage.CacheReadTokens += u.CacheReadInputTokens
			usage.CacheWriteTokens += u.CacheCreationInputTokens
			usage.ThinkingTokens += u.ThinkingTokens
		}
		if u := m.Usage; len(m.ModelUsage) == 0 && u != nil {
			usage.InputTokens, usage.OutputTokens = u.InputTokens, u.OutputTokens
			usage.CacheReadTokens, usage.CacheWriteTokens = u.CacheReadInputTokens, u.CacheCreationInputTokens
		}
		if u := m.Usage; usage.ThinkingTokens == 0 && u != nil {
			usage.ThinkingTokens = u.ThinkingTokens
			if usage.ThinkingTokens == 0 && u.OutputTokensDetails != nil {
				usage.ThinkingTokens = u.OutputTokensDetails.ThinkingTokens
			}
		}
		ev := add(planv1.TaskEventKind_TASK_EVENT_KIND_USAGE, fmt.Sprintf("%d turns, %d tokens in, %d out, $%.4f",
			m.NumTurns, usage.GetInputTokens(), usage.GetOutputTokens(), usage.GetCostUsd()))
		ev.Usage, ev.SessionID = usage, m.SessionID
	}
	what := m.Type
	if m.Subtype != "" {
		what += " " + m.Subtype
	}
	out := events.done(raw, what)
	if claudeSignedOut(m, res) {
		for i := range out {
			out[i].SignedOut = true
		}
	}
	return out, res, message
}

// claudeSignedOut tells whether line m, its result res, says that the session failed to sign in: the synthetic
// assistant message of an authentication error, or a failed result with HTTP status 401, no credential, or the words
// of one (authIn), as recorded (testdata/claude/auth-failed.jsonl, auth-no-credential.jsonl).
func claudeSignedOut(m claudeMessage, res *turnEnd) bool {
	switch {
	case m.Type == "assistant" && m.Error == "authentication_failed":
		return true
	case m.Type != "result" || res == nil || res.failure == "":
		return false
	case m.APIErrorStatus != nil && *m.APIErrorStatus == 401:
		return true
	}
	var apiError string
	if json.Unmarshal(m.APIError, &apiError) == nil && apiError == "no_credential" {
		return true
	}
	return authIn(res.failure)
}

// blocks are the content blocks of a message; a plain string is one text block.
func blocks(msg *claudeBody) []claudeBlock {
	if msg == nil || len(msg.Content) == 0 {
		return nil
	}
	var out []claudeBlock
	if json.Unmarshal(msg.Content, &out) == nil {
		return out
	}
	var s string
	if json.Unmarshal(msg.Content, &s) == nil {
		return []claudeBlock{{Type: "text", Text: s}}
	}
	return nil
}

// contentText is the text of a tool result: a string, or the text of its blocks.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []claudeBlock
	if json.Unmarshal(raw, &parts) == nil {
		var texts []string
		for _, p := range parts {
			if p.Type == "text" {
				texts = append(texts, p.Text)
			} else {
				texts = append(texts, "["+p.Type+"]")
			}
		}
		return strings.Join(texts, "\n")
	}
	return compact(raw)
}

// compact writes JSON on one line.
func compact(raw json.RawMessage) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return string(raw)
	}
	return b.String()
}
