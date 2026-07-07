package provider

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/modelconfig"
	"github.com/projanvil/langchain-golang/langchain/agents"
	anthropicpartner "github.com/projanvil/langchain-golang/partners/anthropic"
	ollamapartner "github.com/projanvil/langchain-golang/partners/ollama"
	openaipartner "github.com/projanvil/langchain-golang/partners/openai"
)

// Compile-time interface assertions. LangChainProvider implements both
// AIProvider and StreamingProvider.
var (
	_ AIProvider        = (*LangChainProvider)(nil)
	_ StreamingProvider = (*LangChainProvider)(nil)
)

// Supported langchain partners.
const (
	PartnerAnthropic = "anthropic"
	PartnerOpenAI    = "openai"
	PartnerOllama    = "ollama"
)

// LangChainProvider implements AIProvider and StreamingProvider using the
// langchain-golang CreateAgent execution engine. It is the second agent
// engine alongside the Claude SDK provider, and is the only provider that
// supports multiple partner backends (anthropic / openai / ollama) selected
// per agent via QueryOptions.Partner.
type LangChainProvider struct {
	chatModel language.ChatModel
	tools     []ToolDefinition
	opts      *QueryOptions
}

// NewLangChainProvider builds a provider over a langchain-golang agent. The
// partner backend is selected by opts.Partner; it is required and must be one
// of anthropic / openai / ollama.
func NewLangChainProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	if opts == nil {
		opts = &QueryOptions{}
	}

	partner := strings.TrimSpace(opts.Partner)
	if partner == "" {
		return nil, fmt.Errorf("langchain: partner field required (one of: anthropic, openai, ollama)")
	}

	chatModel, err := buildPartnerChatModel(partner, opts)
	if err != nil {
		return nil, err
	}

	return &LangChainProvider{
		chatModel: chatModel,
		tools:     tools,
		opts:      opts,
	}, nil
}

// buildPartnerChatModel selects the partner ChatModel implementation and
// constructs it with the standard model/baseURL/apiKey options. The key comes
// from opts.APIKey (decrypted from provider_configs by the engine) or, as a
// fallback for local development, the LANGCHAIN_API_KEY environment variable.
// This mirrors openai.go's key-priority logic.
func buildPartnerChatModel(partner string, opts *QueryOptions) (language.ChatModel, error) {
	apiKey := opts.APIKey
	if apiKey == "" {
		apiKey = os.Getenv("LANGCHAIN_API_KEY")
	}

	modelOpts := buildModelOptions(opts, apiKey)
	switch partner {
	case PartnerAnthropic:
		cm := anthropicpartner.NewChatModel(modelOpts...)
		return cm, nil
	case PartnerOpenAI:
		cm := openaipartner.NewChatModel(modelOpts...)
		return cm, nil
	case PartnerOllama:
		// ollama typically needs no API key; an empty key is fine.
		cm := ollamapartner.NewChatModel(modelOpts...)
		return cm, nil
	default:
		return nil, fmt.Errorf("langchain: unsupported partner %q (one of: anthropic, openai, ollama)", partner)
	}
}

// buildModelOptions assembles the common modelconfig options shared by all
// three partners.
func buildModelOptions(opts *QueryOptions, apiKey string) []modelconfig.Option {
	var o []modelconfig.Option
	if opts.Model != "" {
		o = append(o, modelconfig.WithModel(opts.Model))
	}
	if opts.BaseURL != "" {
		o = append(o, modelconfig.WithBaseURL(opts.BaseURL))
	}
	if apiKey != "" {
		o = append(o, modelconfig.WithAPIKey(apiKey))
	}
	return o
}

// Name returns the provider's registered name.
func (p *LangChainProvider) Name() string { return "langchain" }

// SupportsTools reports whether the provider can dispatch tool calls.
func (p *LangChainProvider) SupportsTools() bool { return true }

// Close releases provider resources. langchain-golang's ChatModels hold no
// goroutines or file handles that require explicit teardown.
func (p *LangChainProvider) Close() error { return nil }

// Ping performs a lightweight connectivity check by sending a trivial message
// to the underlying partner ChatModel. Credentials/baseURL errors surface here.
// An empty response (the endpoint connected but returned no usable text) is
// also treated as a failure, since a "successful" ping that yields nothing is
// indistinguishable from a misconfigured model id / partner mismatch in production.
func (p *LangChainProvider) Ping(ctx context.Context) error {
	out, err := p.chatModel.Invoke(ctx, []messages.Message{messages.Human("ping")})
	if err != nil {
		return fmt.Errorf("langchain ping: %w", err)
	}
	converted := fromLangChainMessages([]messages.Message{out})
	if isEmptyProviderMessages(converted) {
		return fmt.Errorf("langchain ping: %s", p.emptyResponseError())
	}
	return nil
}

// buildAgent constructs the langchain agent with the current tools/options.
// Tools are converted from Corpit ToolDefinitions; the SystemPrompt and
// recursion limit (MaxTurns) are wired through CreateAgent options.
func (p *LangChainProvider) buildAgent() (*agents.Agent, error) {
	convTools, err := convertTools(p.tools)
	if err != nil {
		return nil, fmt.Errorf("langchain build agent: %w", err)
	}

	var agentOpts []agents.AgentOption
	if p.opts.SystemPrompt != "" {
		agentOpts = append(agentOpts, agents.WithAgentSystemPrompt(p.opts.SystemPrompt))
	}
	if p.opts.MaxTurns > 0 {
		agentOpts = append(agentOpts, agents.WithAgentRecursionLimit(p.opts.MaxTurns))
	}

	agent, err := agents.CreateAgent(p.chatModel, convTools, agentOpts...)
	if err != nil {
		return nil, fmt.Errorf("langchain create agent: %w", err)
	}
	return agent, nil
}

// QuerySync runs the agent to completion and returns the resulting messages.
// If the agent returns no usable text (empty response), a descriptive error is
// returned instead of a silent zero-length result — this catches the
// model-id-not-recognized / partner-mismatch failure mode where the endpoint
// connects and returns 200 OK with an empty body.
func (p *LangChainProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	agent, err := p.buildAgent()
	if err != nil {
		return nil, err
	}
	out, err := agent.Invoke(ctx, toLangChainMessages(prompt))
	if err != nil {
		return nil, fmt.Errorf("langchain query: %w", err)
	}
	result := fromLangChainMessages(out)
	if isEmptyProviderMessages(result) {
		return nil, fmt.Errorf("langchain query: %s", p.emptyResponseError())
	}
	return result, nil
}

// QueryStream runs the agent with token-level streaming via langchain-golang
// v0.3.1's Agent.StreamEvents. Each model_delta event fires the StreamCallback
// with the delta text; the final StreamEnd event supplies the result via its
// State["messages"] (the full agent trajectory, matching QuerySync semantics).
//
// Dedup contract (DSN_29 P0-A): only the terminal StreamEnd event contributes
// to the returned []ProviderMessage. Intermediate model_end events carry
// per-call assembled messages that would duplicate the trajectory, so they are
// ignored. The cb is invoked only for model_delta text — never for the
// assembled result — so the chat bubble receives each delta exactly once.
//
// Error handling: a stream-level Next error or a terminal StreamEnd.Err is
// wrapped and returned. ctx cancellation propagates via stream.Close (deferred)
// which signals the producer goroutine to unwind.
func (p *LangChainProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
	agent, err := p.buildAgent()
	if err != nil {
		return nil, err
	}

	stream, err := agent.StreamEvents(ctx, toLangChainMessages(prompt))
	if err != nil {
		return nil, fmt.Errorf("langchain stream: %w", err)
	}
	defer stream.Close()

	var result []ProviderMessage
	var terminalErr error
	sawTerminal := false

	for {
		ev, ok, err := stream.Next(ctx)
		if err != nil {
			// Stream-level error (ctx cancel or producer failure before the
			// terminal event). Surface as-is; do not also run the empty-response
			// defense — the caller can distinguish "got an error mid-stream"
			// from "stream succeeded but yielded no text".
			return nil, fmt.Errorf("langchain stream: %w", err)
		}
		if !ok {
			// Channel closed. We expect to have seen StreamEnd first; if not,
			// the producer exited abnormally (e.g. panic in graph.InvokeStream).
			if !sawTerminal {
				return nil, fmt.Errorf("langchain stream: stream closed without a terminal event")
			}
			break
		}

		switch ev.Type {
		case agents.StreamModelDelta:
			// Per-chunk text delta. The bridge populates Text for text-delta
			// events and leaves it empty for non-text (tool_call_chunk etc.),
			// so a non-empty Text guard is both a correctness check and a
			// minor optimization.
			if cb != nil && ev.Text != "" {
				cb(ev.Text)
			}
		case agents.StreamEnd:
			sawTerminal = true
			if ev.Err != nil {
				terminalErr = ev.Err
				continue
			}
			// Extract the full final trajectory from State["messages"],
			// matching QuerySync's contract (Invoke returns state["messages"]).
			// We deliberately do NOT also pull from ev.Message here: Message is
			// just the last entry of State["messages"], so iterating it alone
			// would drop intermediate AI/Tool messages from multi-turn agent
			// runs. Reading State gives parity with QuerySync.
			if stateMsgs, ok := ev.State["messages"].([]messages.Message); ok && len(stateMsgs) > 0 {
				result = fromLangChainMessages(stateMsgs)
			} else if ev.Message != nil {
				// Fallback for the (theoretically impossible) case where State
				// has no messages slice but Message is populated.
				result = fromLangChainMessages([]messages.Message{*ev.Message})
			}
		case agents.StreamModelEnd:
			// Intentionally ignored: model_end fires once per model call with
			// that call's assembled AI message. Surfacing it here as a
			// ProviderMessage would duplicate the StreamEnd trajectory (each
			// model_end message is also an entry in State["messages"]). cb has
			// already received this text as deltas.
			// no-op
		}
	}

	if terminalErr != nil {
		return nil, fmt.Errorf("langchain stream: %w", terminalErr)
	}
	if isEmptyProviderMessages(result) {
		return nil, fmt.Errorf("langchain stream: %s", p.emptyResponseError())
	}
	slog.Debug("langchain QueryStream delivered via StreamEvents",
		"messages", len(result))
	return result, nil
}

// isEmptyProviderMessages reports whether the converted ProviderMessages
// contain no usable non-empty text block. This is the definition of an "empty
// response": either the slice is nil/empty, or every ContentBlock across all
// messages is either non-text or has an empty Text field. A response that
// carries only tool_use / tool_result blocks (no text) is also considered empty,
// because the end user would see nothing in the chat bubble.
func isEmptyProviderMessages(msgs []ProviderMessage) bool {
	if len(msgs) == 0 {
		return true
	}
	for _, pm := range msgs {
		for _, block := range pm.Content {
			if block.Type == ContentText && block.Text != "" {
				return false
			}
		}
	}
	return true
}

// emptyResponseError assembles the descriptive error string used by all three
// call sites (QuerySync / QueryStream / Ping) when the partner endpoint
// returned an empty response. The context fields (partner, model, base_url)
// come from the provider's own opts so the message is self-contained and
// actionable for debugging. The caller wraps it with its own prefix
// ("langchain query: " etc.).
func (p *LangChainProvider) emptyResponseError() string {
	partner := "unknown"
	model := "unknown"
	if p.opts != nil {
		if p.opts.Partner != "" {
			partner = p.opts.Partner
		}
		if p.opts.Model != "" {
			model = p.opts.Model
		}
	}
	baseURL := "(default)"
	if p.opts != nil && p.opts.BaseURL != "" {
		baseURL = fmt.Sprintf("%q", p.opts.BaseURL)
	}
	return fmt.Sprintf("partner %q returned an empty response for model %q (base_url=%s) — likely causes: invalid model id for this endpoint, base_url/partner mismatch, or authentication issue",
		partner, model, baseURL)
}
