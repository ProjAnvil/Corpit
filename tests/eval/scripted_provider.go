//go:build eval

package eval

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/provider"
)

// =====================================================================
// ScriptedProvider — deterministic (LLM-free) evaluation mode
//
// Purpose: the τ-bench methodology requires "verify the evaluator itself
// before trusting its verdicts on the model". ScriptedProvider plays the
// "ideal agent": per pre-registered rules, when a matching prompt arrives
// it invokes MCP tools in order (through the real handlers, mutating engine
// state), writes work files to disk, then returns a fixed reply. The whole
// chain (prompt → tool calls → audit → world state → Metric evaluation →
// pass^k scoring) is identical to the real-LLM mode, so a fully green
// scripted self-check = the observation and assertion layers do not lie.
//
// Registered under the provider name "scripted" (Registry.Register); needs
// no API key and runs in CI without credentials.
// =====================================================================

// ScriptedFileWrite is a file the scripted agent writes before replying —
// the deterministic stand-in for the Claude CLI Write tool.  Path is either
// absolute (recommended: bake the agent scope dir at registration time) or
// resolved against opts.WorkingDir when the provider was built with one.
type ScriptedFileWrite struct {
	Path    string
	Content string
}

// ScriptedToolUse is one MCP tool invocation the scripted agent performs.
type ScriptedToolUse struct {
	Tool string
	Args map[string]any
}

// ScriptedRule defines deterministic behaviour: when agent ForAgent (empty =
// any) receives a prompt containing Match, execute FileWrites then ToolUses
// in order, then reply with Reply.
type ScriptedRule struct {
	// ForAgent restricts the rule to the named agent (identity is resolved
	// by scanning the construction-time SystemPrompt for known agent names).
	// Required when two agents in one room must behave differently (e.g.
	// delegate vs. pick up).
	ForAgent string
	// Match is a substring that must appear in the prompt for this rule to
	// fire.  Use run-tagged unique substrings (e.g. the task title) so each
	// eval repeat binds its own rule.
	Match string
	// Once consumes the rule after its first match (use for create-type
	// tools whose re-execution is not idempotent).
	Once bool
	// Decision scripts the decide stage (broadcast gating): when set,
	// DecideReply returns exactly this and the answer stage only runs when
	// Reply is true.  When nil, a matched rule still defaults to SILENCE in
	// the decide stage — broadcast behaviour stays identical to the
	// pre-decider world (no rule → silence), so only rules that explicitly
	// opt in can speak on broadcast messages.  Mention-path (REPLY_NOW)
	// behaviour is unaffected by this field.
	Decision *ScriptedDecision
	// FileWrites execute before tool calls (mirrors an agent organising its
	// work folder before updating the board).
	FileWrites []ScriptedFileWrite
	// ToolUses execute in order through the real MCP handlers.
	ToolUses []ScriptedToolUse
	// Reply is the final text the agent sends back to the room.
	Reply string
}

// ScriptedDecision scripts one decide-stage outcome.
type ScriptedDecision struct {
	Reply  bool
	Reason string
}

// ScriptSource is the shared, thread-safe rule registry consulted by every
// ScriptedProvider instance.  Cases register rules in Given (scripted mode
// only); rules stay registered for the whole suite so repeats of later cases
// cannot accidentally match earlier ones (Match strings are run-tagged).
type ScriptSource struct {
	mu     sync.RWMutex
	rules  []ScriptedRule
	agents map[string]bool // known agent display names (for identity resolution)
	// results captures what the real MCP handlers returned for every scripted
	// tool invocation (the agent-side view of the tool response). Metrics use
	// it to assert on tool OUTPUT, not just invocation.
	results *ToolResultRecorder
}

// NewScriptSource creates an empty rule registry.
func NewScriptSource() *ScriptSource {
	return &ScriptSource{
		agents:  make(map[string]bool),
		results: NewToolResultRecorder(),
	}
}

// Results exposes the shared tool-result recorder. Wire it into EvalDeps so
// output-based metrics can read it through the trace.
func (s *ScriptSource) Results() *ToolResultRecorder {
	return s.results
}

// Add appends a rule (call from Given, before the trigger fires).
func (s *ScriptSource) Add(rule ScriptedRule) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules = append(s.rules, rule)
}

// AddAgent registers a known agent display name.  Providers resolve their
// identity by scanning their construction-time SystemPrompt for these names;
// registering all seeded names at setup makes ForAgent rules reliable.
func (s *ScriptSource) AddAgent(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.agents[name] = true
}

// resolveAgent returns the known agent name stated in the system prompt's
// Identity layer, or "".  The identity layer is localized (zh: "- **姓名**:
// <name>", en: "- **Name**: <name>"), so anchor on the bullet shape instead
// of one hard-coded label.  A colleague line uses "- **<name>** — ..." and
// never ends in "**: <name>", so it cannot be mistaken for the agent's own
// identity row (map iteration order made a plain substring scan flaky).
func (s *ScriptSource) resolveAgent(systemPrompt string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, line := range strings.Split(systemPrompt, "\n") {
		line = strings.TrimSpace(line)
		for name := range s.agents {
			if name != "" && strings.HasPrefix(line, "- **") &&
				strings.HasSuffix(line, "**: "+name) {
				return name
			}
		}
	}
	return ""
}

// match returns the first rule matching (agent, prompt), consuming it when
// rule.Once is set.
func (s *ScriptSource) match(agentName, prompt string) (ScriptedRule, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, rule := range s.rules {
		if rule.ForAgent != "" && rule.ForAgent != agentName {
			continue
		}
		if rule.Match != "" && strings.Contains(prompt, rule.Match) {
			if rule.Once {
				s.rules = append(s.rules[:i], s.rules[i+1:]...)
			}
			return rule, true
		}
	}
	return ScriptedRule{}, false
}

// peek returns the first rule matching (agent, prompt) WITHOUT consuming it.
// The decide stage uses this so a decide-REPLY leaves the rule in place for
// the subsequent answer call (which executes FileWrites/ToolUses/Reply and
// performs the normal Once consumption).
func (s *ScriptSource) peek(agentName, prompt string) (ScriptedRule, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rule := range s.rules {
		if rule.ForAgent != "" && rule.ForAgent != agentName {
			continue
		}
		if rule.Match != "" && strings.Contains(prompt, rule.Match) {
			return rule, true
		}
	}
	return ScriptedRule{}, false
}

// ScriptedProvider implements provider.AIProvider with rule-driven
// deterministic behaviour.  Tool invocations go through the real handlers
// injected at construction (the engine's MCP bridge tools), so side effects
// (task mutations, audit rows, events) are identical to production.
type ScriptedProvider struct {
	source    *ScriptSource
	agentName string // resolved from the construction-time SystemPrompt
	tools     []provider.ToolDefinition
	opts      *provider.QueryOptions
}

// NewScriptedProvider builds a scripted provider over the shared rule source.
func NewScriptedProvider(source *ScriptSource, tools []provider.ToolDefinition, opts *provider.QueryOptions) *ScriptedProvider {
	agentName := ""
	if source != nil && opts != nil && opts.SystemPrompt != "" {
		agentName = source.resolveAgent(opts.SystemPrompt)
	}
	return &ScriptedProvider{source: source, agentName: agentName, tools: tools, opts: opts}
}

// RegisterScriptedProvider registers the "scripted" provider type on the
// given registry.  The returned factory binds every created provider to the
// shared source.
func RegisterScriptedProvider(registry *provider.Registry, source *ScriptSource) {
	registry.Register("scripted", func(tools []provider.ToolDefinition, opts *provider.QueryOptions) (provider.AIProvider, error) {
		return NewScriptedProvider(source, tools, opts), nil
	})
}

func (p *ScriptedProvider) Name() string { return "scripted" }

// Ping always succeeds — there is no remote endpoint.
func (p *ScriptedProvider) Ping(ctx context.Context) error { return nil }

// SupportsTools reports true: the scripted provider executes real tool
// handlers passed at construction.
func (p *ScriptedProvider) SupportsTools() bool { return true }

// Close is a no-op.
func (p *ScriptedProvider) Close() error { return nil }

// DecideReply implements provider.ReplyDecider: it scripts the decide stage
// (broadcast gating) from the same rules that drive the answer stage, using
// a NON-consuming lookup so a decide-REPLY leaves the rule available to the
// answer call.
//
// Semantics (deliberately conservative — broadcast must stay identical to
// the pre-decider world unless a rule explicitly opts in):
//
//	rule matches, Decision set   → that decision verbatim
//	rule matches, Decision nil   → SILENCE ("no explicit decision")
//	no rule matches              → SILENCE ("no rule matched")
//
// It NEVER returns an error (ReplyDecider contract: the decide stage must
// degrade to silence, never fail the pipeline).
func (p *ScriptedProvider) DecideReply(_ context.Context, dc *provider.DecideContext) (*provider.ReplyDecision, error) {
	if dc == nil {
		return &provider.ReplyDecision{Reply: false, Reason: "scripted: no decide context"}, nil
	}
	rule, ok := p.source.peek(p.agentName, dc.TriggerMessage)
	if !ok {
		return &provider.ReplyDecision{Reply: false, Reason: "scripted: no rule matched"}, nil
	}
	if rule.Decision == nil {
		return &provider.ReplyDecision{Reply: false, Reason: "scripted: rule matched but carries no explicit decision"}, nil
	}
	return &provider.ReplyDecision{Reply: rule.Decision.Reply, Reason: rule.Decision.Reason}, nil
}

// scriptedNoRuleReply is returned when no rule matches the prompt.  A text
// reply (rather than an error) keeps the scheduler flow intact and makes the
// miss visible in the eval report's agent-messages section.
const scriptedNoRuleReply = "(scripted: no rule matched this prompt)"

// scriptedFileWriteTool is the pseudo tool name recorded for deterministic
// FileWrites so traces carry file-creation evidence (see the FileWrites
// loop below). It never matches a real MCP tool name.
const scriptedFileWriteTool = "script_file_write"

// QuerySync applies the first matching rule: file writes, then tool calls
// (through the real handlers), then the scripted reply text.
func (p *ScriptedProvider) QuerySync(ctx context.Context, prompt string, opts *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	effective := opts
	if effective == nil {
		effective = p.opts
	}

	rule, ok := p.source.match(p.agentName, prompt)
	slog.Debug("scripted provider query",
		"agent", p.agentName,
		"matched", ok,
		"match", rule.Match,
		"prompt_head", truncateForReason(prompt, 160))
	if !ok {
		return []provider.ProviderMessage{{
			Role:    provider.RoleAssistant,
			Content: []provider.ContentBlock{{Type: provider.ContentText, Text: scriptedNoRuleReply}},
		}}, nil
	}

	// 1. File writes (deterministic stand-in for the CLI Write tool).
	// Each write is recorded as a pseudo tool call so the trace/judge layer
	// sees the same evidence a real Write tool call would leave — without
	// this, output-based judging flags the scripted reply as fabricated.
	for _, fw := range rule.FileWrites {
		path := fw.Path
		if !filepath.IsAbs(path) && effective != nil && effective.WorkingDir != "" {
			path = filepath.Join(effective.WorkingDir, path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("scripted file write %s: %w", path, err)
		}
		if err := os.WriteFile(path, []byte(fw.Content), 0o644); err != nil {
			return nil, fmt.Errorf("scripted file write %s: %w", path, err)
		}
		p.source.results.Record(RecordedToolResult{
			AgentName: p.agentName,
			Tool:      scriptedFileWriteTool,
			Args:      map[string]any{"path": path},
			Result:    map[string]any{"content_bytes": len(fw.Content)},
			Status:    observer.ToolStatusOK,
			At:        time.Now(),
		})
	}

	// 2. Tool calls through the real handlers (openai.go executeTool pattern).
	result := []provider.ProviderMessage{}
	var useBlocks []provider.ContentBlock
	for _, tu := range rule.ToolUses {
		handler, err := p.findHandler(tu.Tool)
		if err != nil {
			slog.Error("scripted tool lookup failed", "agent", p.agentName, "tool", tu.Tool, "error", err)
			return nil, err
		}
		args := tu.Args
		if args == nil {
			args = map[string]any{}
		}
		toolRes, err := handler(ctx, args)
		_ = toolRes // recorded by the bridge aspect; only err gates the loop
		if err != nil {
			slog.Error("scripted tool call failed", "agent", p.agentName, "tool", tu.Tool, "args", args, "error", err)
			// Outcome recording happens in the mcp bridge aspect (the
			// handler IS the bridge), so failures are recorded there too.
			return nil, fmt.Errorf("scripted tool call %s: %w", tu.Tool, err)
		}
		// The bridge aspect records the REAL handler return (agent-side
		// view); this loop only assembles the trajectory blocks.
		useBlocks = append(useBlocks, provider.ContentBlock{
			Type:     provider.ContentToolUse,
			ToolName: tu.Tool,
			ToolArgs: args,
		})
	}
	if len(useBlocks) > 0 {
		result = append(result, provider.ProviderMessage{
			Role:    provider.RoleAssistant,
			Content: useBlocks,
		})
	}

	// 3. Final reply text.
	reply := rule.Reply
	if reply == "" {
		reply = fmt.Sprintf("(scripted: executed %d tool call(s))", len(rule.ToolUses))
	}
	result = append(result, provider.ProviderMessage{
		Role:    provider.RoleAssistant,
		Content: []provider.ContentBlock{{Type: provider.ContentText, Text: reply}},
	})
	return result, nil
}

// findHandler locates the real handler for the named tool.
func (p *ScriptedProvider) findHandler(name string) (provider.ToolHandler, error) {
	for _, t := range p.tools {
		if t.Name == name {
			if t.Handler == nil {
				return nil, fmt.Errorf("scripted: tool %s has no handler", name)
			}
			return t.Handler, nil
		}
	}
	return nil, fmt.Errorf("scripted: unknown tool %q (available: %s)", name, toolNames(p.tools))
}

func toolNames(tools []provider.ToolDefinition) string {
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Name)
	}
	return strings.Join(names, ", ")
}
