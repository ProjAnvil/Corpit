package provider

import "context"

// This file defines the shared contract for the "decide whether to reply"
// stage of the decide→answer pipeline split.
//
// Design rationale: historically every backend decided AND drafted the reply
// in a single LLM call (the agent package's InnerMonologue). That couples two
// concerns with very different resource profiles — decision-making wants a
// cheap, no-tools, JSON-only call; answering wants the full tools-enabled
// agent. The split is realized per backend:
//
//   - LangChain backend: a fixed langgraph graph (see langchain_graph.go)
//     runs an explicit decide node before the tools-enabled answer node.
//   - Claude SDK backend: no explicit decide stage at all — the agent decides
//     autonomously inside the main answer call via the [PASS] protocol, so
//     ClaudeProvider deliberately does NOT implement ReplyDecider.
//   - Direct-API providers (claude-api/openai/gemini/ollama): keep the legacy
//     InnerMonologue path; they do NOT implement ReplyDecider either.
//
// Callers distinguish these cases with the (decision, ok, err) triple returned
// by agent.Runtime.DecideReply: ok=true only for backends with an explicit
// decide stage.

// DecideContext carries everything a decide stage needs to judge whether the
// agent should reply to a triggering message. All fields are best-effort:
// schedulers populate what they already have at hand (perception scores only
// exist on the AutoChat path, for example), and decide prompts must tolerate
// zero values.
type DecideContext struct {
	AgentName string // the deciding agent's display name
	AgentRole string // the deciding agent's org role
	Persona   string // the deciding agent's persona/system flavor text

	TriggerMessage string // content of the message that triggered the evaluation
	SenderName     string // display name of the trigger message's sender
	SenderRole     string // role of the trigger message's sender (best-effort)

	// ContextMessages holds recent room messages, pre-formatted one per line
	// (e.g. "[15:04:05] alice: hello"). The caller owns the formatting so the
	// decide stage stays storage-agnostic.
	ContextMessages []string

	TopicSummary string   // current room topic summary, if a tracker exists
	GraphScore   float64  // social-graph relation score (AutoChat only; 0 elsewhere)
	Memories     []string // recalled episodic/semantic memories, pre-formatted
}

// ReplyDecision is the structured output of a decide stage. Unlike the legacy
// monologue result it carries NO drafted content — drafting is the answer
// stage's job.
type ReplyDecision struct {
	Reply    bool   // true = proceed to the answer stage; false = stay silent
	Reason   string // short human-readable justification (persisted for observability)
	Thinking string // the model's free-form reasoning (observability only)
}

// ReplyDecider is implemented by providers that expose an explicit decide
// stage. Implementations MUST degrade to a SILENCE decision (never return an
// error) when the decide LLM call fails or its output cannot be parsed — the
// decide stage is auxiliary decision-making and must never fail the pipeline.
// Errors are reserved for construction-level failures (e.g. graph compile).
type ReplyDecider interface {
	DecideReply(ctx context.Context, dc *DecideContext) (*ReplyDecision, error)
}
