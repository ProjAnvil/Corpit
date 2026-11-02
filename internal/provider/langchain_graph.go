package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	"github.com/projanvil/langchain-golang/langgraph/graph"
	"github.com/projanvil/langchain-golang/langgraph/runtime"
	"github.com/projanvil/langchain-golang/langgraph/types"
)

// This file implements the LangChain backend's decide→answer pipeline as a
// fixed langgraph StateGraph:
//
//	decide ──(router)──► answer ──► END
//	   │
//	   └──(SILENCE)──► END
//
// The decide node is a decision-only, no-tools LLM call emitting
// {"thinking","action":"REPLY"|"SILENCE","reason"} — it deliberately does NOT
// draft content (that is the answer node's job). The answer node builds the
// same tools-enabled agent LangChainProvider uses for its regular answer path
// (newLangChainAgent, shared with buildAgent) so a REPLY decision produces a
// reply of identical quality to today's direct QuerySync path.
//
// Degradation contract (mirrors the legacy InnerMonologue): a decide-stage
// LLM error or unparseable output yields a SILENCE decision, never an error —
// the decide stage is auxiliary and must not fail the pipeline. Answer-stage
// errors ARE surfaced: they are real reply failures the scheduler must handle.

// Node names and state keys for the fixed graph. types.START / types.END are
// reserved by langgraph; "decide" / "answer" are the graph's only nodes.
const (
	replyGraphNodeDecide = "decide"
	replyGraphNodeAnswer = "answer"

	// stateKeyDecideContext (input) carries the *DecideContext for the run.
	stateKeyDecideContext = "decide_context"
	// stateKeyAnswerPrompt (input) carries the fully-assembled answer prompt;
	// the graph never builds prompts itself so schedulers keep owning prompt
	// assembly (ContextAssembler / legacy builders).
	stateKeyAnswerPrompt = "answer_prompt"
	// stateKeyDecision (output of decide) holds the *ReplyDecision.
	stateKeyDecision = "decision"
	// stateKeyAnswer (output of answer) holds the []ProviderMessage reply.
	stateKeyAnswer = "answer_messages"
)

// LangChainReplyGraph is the LangChain backend's fixed decide→answer graph.
// The compiled graph is built lazily on first use and is safe for concurrent
// Invoke (langgraph's executor keeps per-run state in channels, not on the
// CompiledGraph), so one instance serves all evaluations of a provider.
type LangChainReplyGraph struct {
	chatModel language.ChatModel
	tools     []ToolDefinition
	opts      *QueryOptions
	mcpTools  []coretools.Tool // external MCP tools (DSN_42 W1), nil-safe

	compileOnce sync.Once
	compiled    *graph.CompiledGraph
	compileErr  error
}

// NewLangChainReplyGraph creates the graph holder. Compilation is deferred to
// the first Run call so construction never fails; a compile error surfaces
// once from Run and is cached (the graph shape is static, so retrying a
// failed compile cannot succeed).
func NewLangChainReplyGraph(chatModel language.ChatModel, tools []ToolDefinition, opts *QueryOptions, mcpTools []coretools.Tool) *LangChainReplyGraph {
	return &LangChainReplyGraph{chatModel: chatModel, tools: tools, opts: opts, mcpTools: mcpTools}
}

// compiledGraph returns the lazily-compiled graph.
func (g *LangChainReplyGraph) compiledGraph() (*graph.CompiledGraph, error) {
	g.compileOnce.Do(func() {
		g.compiled, g.compileErr = g.build()
	})
	return g.compiled, g.compileErr
}

// build assembles and compiles the fixed decide→answer graph.
func (g *LangChainReplyGraph) build() (*graph.CompiledGraph, error) {
	sg := graph.NewStateGraph()
	sg.AddNode(replyGraphNodeDecide, g.decideNode)
	// Router: REPLY → answer node; SILENCE (or a missing/garbled decision —
	// unreachable in practice because decideNode degrades internally) → END.
	sg.AddConditionalEdges(replyGraphNodeDecide, func(_ runtime.Runtime, state map[string]any) ([]any, error) {
		if dec, ok := state[stateKeyDecision].(*ReplyDecision); ok && dec != nil && dec.Reply {
			return graph.To(replyGraphNodeAnswer), nil
		}
		return graph.To(types.END), nil
	})
	sg.AddNode(replyGraphNodeAnswer, g.answerNode)
	sg.AddEdge(replyGraphNodeAnswer, types.END)
	sg.SetEntryPoint(replyGraphNodeDecide)
	return sg.Compile()
}

// decideNode runs the decision-only LLM call and writes the *ReplyDecision
// into state. Per langgraph's NodeFunc contract the returned map is merged
// into state via each key's channel. All LLM/parse failures degrade to a
// SILENCE decision inside runDecide, so this node never errors.
func (g *LangChainReplyGraph) decideNode(rt runtime.Runtime, state map[string]any) (any, error) {
	dc, _ := state[stateKeyDecideContext].(*DecideContext)
	if dc == nil {
		dc = &DecideContext{}
	}
	// runtime.Runtime satisfies context.Context, so it can be passed straight
	// to the model call (see langgraph graph.NodeFunc docs).
	dec := g.runDecide(rt, dc)
	return map[string]any{stateKeyDecision: dec}, nil
}

// answerNode builds the tools-enabled agent exactly like
// LangChainProvider.buildAgent and runs it on the caller-assembled answer
// prompt. Unlike the decide node, errors here are real reply failures and
// propagate to the graph caller.
func (g *LangChainReplyGraph) answerNode(rt runtime.Runtime, state map[string]any) (any, error) {
	prompt, _ := state[stateKeyAnswerPrompt].(string)
	agent, err := newLangChainAgent(g.chatModel, g.tools, g.opts, g.mcpTools)
	if err != nil {
		return nil, err
	}
	out, err := agent.Invoke(rt, toLangChainMessages(prompt))
	if err != nil {
		return nil, fmt.Errorf("langchain reply graph answer: %w", err)
	}
	return map[string]any{stateKeyAnswer: fromLangChainMessages(out)}, nil
}

// runDecide executes the decide stage against the chat model: build the
// decision-only prompt, invoke, parse tolerantly. LLM errors and parse
// failures both degrade to a SILENCE decision — same contract as the legacy
// InnerMonologue.Deliberate.
func (g *LangChainReplyGraph) runDecide(ctx context.Context, dc *DecideContext) *ReplyDecision {
	out, err := g.chatModel.Invoke(ctx, []messages.Message{messages.Human(buildDecidePrompt(dc))})
	if err != nil {
		return &ReplyDecision{Reply: false, Reason: fmt.Sprintf("LLM error: %v", err)}
	}
	dec, err := parseReplyDecision(langChainMessageText(out))
	if err != nil {
		return &ReplyDecision{
			Reply:    false,
			Reason:   "JSON parse failure",
			Thinking: langChainMessageText(out),
		}
	}
	return dec
}

// DecideReply runs ONLY the decide stage (a single decision-only model call).
// It backs the ReplyDecider interface: schedulers that just want a gate before
// their own answer path do not need the full graph.
func (g *LangChainReplyGraph) DecideReply(ctx context.Context, dc *DecideContext) (*ReplyDecision, error) {
	if dc == nil {
		dc = &DecideContext{}
	}
	return g.runDecide(ctx, dc), nil
}

// Run executes the full decide→answer graph. It returns the decision and, when
// the decision is REPLY, the answer stage's messages (nil when SILENCE).
// Answer-stage and graph-infra errors are returned; decide-stage problems
// degrade to SILENCE per runDecide's contract.
func (g *LangChainReplyGraph) Run(ctx context.Context, dc *DecideContext, answerPrompt string) (*ReplyDecision, []ProviderMessage, error) {
	compiled, err := g.compiledGraph()
	if err != nil {
		return nil, nil, fmt.Errorf("langchain reply graph compile: %w", err)
	}
	res, err := compiled.Invoke(ctx, map[string]any{
		stateKeyDecideContext: dc,
		stateKeyAnswerPrompt:  answerPrompt,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("langchain reply graph invoke: %w", err)
	}
	dec, _ := res.Values[stateKeyDecision].(*ReplyDecision)
	if dec == nil {
		// Defensive: decideNode always writes a decision, so a missing value
		// means the graph was interrupted before decide completed. Treat as
		// silence rather than inventing a reply.
		dec = &ReplyDecision{Reply: false, Reason: "graph ended before decide completed"}
	}
	if !dec.Reply {
		return dec, nil, nil
	}
	answer, _ := res.Values[stateKeyAnswer].([]ProviderMessage)
	return dec, answer, nil
}

// decideJSON is the wire shape the decide prompt asks the model for. It is
// intentionally content-free: drafting is the answer stage's job.
type decideJSON struct {
	Thinking string `json:"thinking"`
	Action   string `json:"action"` // "REPLY" | "SILENCE"
	Reason   string `json:"reason"`
}

// parseReplyDecision parses the decide stage's LLM output into a
// ReplyDecision. It tries a direct JSON parse first, then tolerant extraction
// via ExtractAllJSONObjects (markdown fences, surrounding prose, braces inside
// string literals), preferring blocks that carry a known action. Returns
// ErrNoJSON when nothing parseable exists.
func parseReplyDecision(text string) (*ReplyDecision, error) {
	text = strings.TrimSpace(text)

	toDecision := func(d *decideJSON) *ReplyDecision {
		action := strings.ToUpper(strings.TrimSpace(d.Action))
		return &ReplyDecision{
			Reply:    action == "REPLY",
			Reason:   d.Reason,
			Thinking: d.Thinking,
		}
	}

	// Fast path: the whole response is one JSON object.
	direct := &decideJSON{}
	if err := json.Unmarshal([]byte(text), direct); err == nil {
		return toDecision(direct), nil
	}

	// Tolerant path: scan all balanced JSON objects, prefer decision-shaped
	// ones (carrying an action field), and honor the LAST decision block —
	// models occasionally emit a corrected decision after a first attempt.
	var fallback *decideJSON
	var decided *decideJSON
	for _, block := range ExtractAllJSONObjects(text) {
		candidate := &decideJSON{}
		if err := json.Unmarshal([]byte(block), candidate); err != nil {
			continue
		}
		action := strings.ToUpper(strings.TrimSpace(candidate.Action))
		if action == "REPLY" || action == "SILENCE" {
			decided = candidate
		} else if fallback == nil {
			fallback = candidate
		}
	}
	if decided != nil {
		return toDecision(decided), nil
	}
	if fallback != nil {
		return toDecision(fallback), nil
	}
	return nil, ErrNoJSON
}

// buildDecidePrompt assembles the decision-only Chinese prompt. It is adapted
// from the legacy InnerMonologue.buildPrompt (same inputs via DecideContext)
// with the content-drafting instruction removed — the model only judges
// whether to reply; the answer stage writes the actual reply.
func buildDecidePrompt(dc *DecideContext) string {
	var sb strings.Builder

	// Context messages (pre-formatted by the caller).
	sb.WriteString("=== 最近群聊上下文 (最近消息) ===\n")
	for _, m := range dc.ContextMessages {
		sb.WriteString(m)
		sb.WriteString("\n")
	}

	// Current topic.
	if dc.TopicSummary != "" {
		sb.WriteString(fmt.Sprintf("\n=== 当前话题 ===\n%s\n", dc.TopicSummary))
	}

	// Sender profile.
	sb.WriteString("\n=== 发送者画像 ===\n")
	sb.WriteString(fmt.Sprintf("姓名: %s, 角色: %s\n", dc.SenderName, dc.SenderRole))
	sb.WriteString(fmt.Sprintf("与你的关系强度: %.2f\n", dc.GraphScore))

	// Recalled memories (best-effort; AutoChat fills these, other schedulers
	// leave them empty).
	if len(dc.Memories) > 0 {
		sb.WriteString("\n=== 相关记忆 ===\n")
		for _, m := range dc.Memories {
			sb.WriteString(fmt.Sprintf("- %s\n", m))
		}
	}

	// Trigger message.
	sb.WriteString(fmt.Sprintf("\n=== 新消息 ===\n[%s]: %s\n", dc.SenderName, dc.TriggerMessage))

	// Self-identity.
	sb.WriteString("\n=== 你的身份 ===\n")
	sb.WriteString(fmt.Sprintf("你是 %s, %s", dc.AgentName, dc.AgentRole))
	if dc.Persona != "" {
		sb.WriteString(fmt.Sprintf(", 人设: %s", dc.Persona))
	}

	sb.WriteString("\n\n=== 你的内心独白 ===\n")
	sb.WriteString("请用第一人称思考，判断是否要回复这条消息。只需要做决定，不要撰写回复内容。输出 JSON:\n")
	sb.WriteString(`{"thinking":"你的思考过程...","action":"REPLY或SILENCE","reason":"简短原因"}`)

	return sb.String()
}

// langChainMessageText extracts the text payload of a model response,
// preferring the flat Content and falling back to text content blocks (some
// partners populate only ContentBlocks).
func langChainMessageText(m messages.Message) string {
	if m.Content != "" {
		return m.Content
	}
	var sb strings.Builder
	for _, block := range m.ContentBlocks {
		switch b := block.(type) {
		case messages.TextBlock:
			sb.WriteString(b.Text)
		case messages.PlainTextBlock:
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}
