package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/lcerrors"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/modelconfig"
	"github.com/projanvil/langchain-golang/core/streamevents"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	"github.com/projanvil/langchain-golang/langchain/agents"
	lcTypes "github.com/projanvil/langchain-golang/langgraph/types"
	anthropicpartner "github.com/projanvil/langchain-golang/partners/anthropic"
	geminipartner "github.com/projanvil/langchain-golang/partners/gemini"
	ollamapartner "github.com/projanvil/langchain-golang/partners/ollama"
	openaipartner "github.com/projanvil/langchain-golang/partners/openai"
)

// Compile-time interface assertions. LangChainProvider implements both
// AIProvider and StreamingProvider.
var (
	_ AIProvider        = (*LangChainProvider)(nil)
	_ StreamingProvider = (*LangChainProvider)(nil)
	// LangChainProvider is the ONLY provider implementing ReplyDecider: the
	// LangChain backend runs an explicit decide stage (fixed langgraph graph,
	// see langchain_graph.go). Claude SDK decides autonomously via [PASS] and
	// direct-API providers keep the legacy monologue — neither implements it.
	_ ReplyDecider = (*LangChainProvider)(nil)
)

// Supported langchain partners.
const (
	PartnerAnthropic = "anthropic"
	PartnerOpenAI    = "openai"
	PartnerOllama    = "ollama"
	PartnerGemini    = "gemini"
)

// API style values for the openai partner (DSN_47 §3.1).
const (
	APIStyleResponses       = "responses"
	APIStyleChatCompletions = "chat_completions"
)

// resolveAPIStyle implements the DSN_47 §3.1 three-level resolution for the
// openai partner: (1) an explicit opts.APIStyle wins ("chat_completions" or
// "responses"); (2) otherwise the DSN_46 BaseURL heuristic applies — a custom
// BaseURL means a third-party OpenAI-compatible endpoint → chat_completions;
// (3) the default is the first-party Responses API. Unknown non-empty values
// fall through to the automatic levels — NewLangChainProvider rejects them
// at construction time, so they never reach here through that path.
func resolveAPIStyle(opts *QueryOptions) string {
	switch opts.APIStyle {
	case APIStyleChatCompletions:
		return APIStyleChatCompletions
	case APIStyleResponses:
		return APIStyleResponses
	}
	if opts.BaseURL != "" {
		return APIStyleChatCompletions
	}
	return APIStyleResponses
}

// Retry configuration for transient langchain errors (429 rate limiting,
// transport errors, etc.). Mirrors the Claude provider's backoff (DSN_30 §4.4).
const (
	// langchainRetryMaxAttempts is the total number of attempts (1 initial + 2 retries).
	langchainRetryMaxAttempts = 3
	// langchainRetryBaseDelay is the base for exponential backoff: 1s, 2s, 4s.
	langchainRetryBaseDelay = 1 * time.Second
)

// langchainRetryBackoffScale is a test-only multiplier applied to the computed
// backoff (1.0 in production). Tests that exercise the retry-exhaustion path
// set this to a near-zero value so the full 1+2+4=7s backoff doesn't slow the
// suite. Mirrors the test-injection pattern used by claudeQuerySyncFn.
var langchainRetryBackoffScale = 1.0

// isRetryableLangChainError classifies a langchain-golang error as retryable
// (DSN_30 §4.4.1). LangChain partner errors are wrapped langchain-golang
// errors; since langchain-golang v0.10 partners classify every HTTP and
// transport failure through core/lcerrors (ProviderError + sentinels), the
// former string blacklist is replaced by typed errors.Is checks, while the
// graph-executor failures remain typed (GraphRecursionError).
//
// Policy:
//   - nil → false
//   - context.Canceled / DeadlineExceeded → false (caller gave up)
//   - typed *types.GraphRecursionError → false (deterministic for a
//     given graph+input; retrying with the same limit cannot succeed)
//   - lcerrors auth / permission / invalid-request / not-found /
//     context-overflow → false (caller-side mistakes retries cannot fix)
//   - "empty response" business sentinel → false (deterministic config
//     error: partner returned 200 OK with no usable text)
//   - rate-limit / server / connection / timeout → true
//   - unclassified → true (v0.7 DefaultRetryOn semantics: retry unless
//     definitively non-transient)
func isRetryableLangChainError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// The graph executor surfaces a typed recursion-limit error.
	// Tripping the limit is deterministic for a given graph+input — retrying
	// with the same MaxTurns just burns the attempt budget, so fail fast and
	// let the application layer surface "increase max_turns" instead.
	if _, ok := errors.AsType[*lcTypes.GraphRecursionError](err); ok {
		return false
	}
	// Typed non-retryable model errors (langchain-golang v0.10+): partners
	// wrap every HTTP failure via core/httpclient into lcerrors.ProviderError,
	// so these errors.Is probes replace the old "status code NNN" string list.
	for _, nonRetryable := range []error{
		lcerrors.ErrModelAuth,
		lcerrors.ErrModelPermissionDenied,
		lcerrors.ErrModelInvalidRequest,
		lcerrors.ErrModelNotFound,
		lcerrors.ErrModelContextOverflow,
	} {
		if errors.Is(err, nonRetryable) {
			return false
		}
	}
	// The provider's own sentinel for a deterministic config error (partner
	// returned 200 OK with no usable text — typically invalid model id /
	// partner mismatch). Retrying produces the same empty result.
	if strings.Contains(strings.ToLower(err.Error()), "empty response") {
		return false
	}
	// Rate-limit / server / connection / timeout sentinels are retryable by
	// construction; everything unclassified is retried conservatively too.
	return true
}

// withLangChainRetry mirrors Claude's withRetry but uses langchain's
// isRetryableLangChainError classifier. Reuses the same RetryCallback contract
// for symmetry across providers (DSN_30 §4.4.1).
//
// onRetry is invoked before each retry backoff (willRetry=true) and once on
// final exhaustion (willRetry=false). Nil onRetry = no-op. Context cancellation
// during backoff short-circuits to ctx.Err() WITHOUT calling onRetry.
func withLangChainRetry[T any](ctx context.Context, onRetry RetryCallback, op func(context.Context) (T, error)) (T, error) {
	var zero T
	var lastErr error
	start := time.Now()

	for attempt := 1; attempt <= langchainRetryMaxAttempts; attempt++ {
		result, err := op(ctx)
		if err == nil {
			return result, nil
		}
		lastErr = err

		if !isRetryableLangChainError(err) {
			return zero, err
		}
		if attempt == langchainRetryMaxAttempts {
			break
		}

		if onRetry != nil {
			onRetry(attempt, langchainRetryMaxAttempts, err, true)
		}

		backoff := langchainRetryBaseDelay * time.Duration(1<<(attempt-1))
		jitter := time.Duration(float64(backoff) * (rand.Float64()*0.4 - 0.2))
		wait := time.Duration(float64(backoff+jitter) * langchainRetryBackoffScale)

		slog.Warn("langchain query retrying after retryable error",
			"attempt", attempt,
			"max_attempts", langchainRetryMaxAttempts,
			"backoff", wait.String(),
			"elapsed", time.Since(start).Round(time.Millisecond).String(),
			"error", err.Error(),
		)

		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(wait):
		}
	}

	if onRetry != nil {
		onRetry(langchainRetryMaxAttempts, langchainRetryMaxAttempts, lastErr, false)
	}

	return zero, fmt.Errorf("langchain query failed: retried %d times in %s: %w",
		langchainRetryMaxAttempts, time.Since(start).Round(time.Millisecond), lastErr)
}

// LangChainProvider implements AIProvider and StreamingProvider using the
// langchain-golang CreateAgent execution engine. It is the second agent
// engine alongside the Claude SDK provider, and is the only provider that
// supports multiple partner backends (anthropic / openai / ollama / gemini)
// selected per agent via QueryOptions.Partner.
type LangChainProvider struct {
	chatModel language.ChatModel
	tools     []ToolDefinition
	opts      *QueryOptions

	// mcpSource holds the external MCP server connections (DSN_42 W1).
	// Eagerly built at construction — opts.MCPServers is final by then —
	// and torn down in Close; agent rebuilds per query reuse the cached
	// tools (they are immutable and reference the long-lived clients).
	mcpSource *mcpToolSource

	// replyGraphOnce/replyGraph lazily build the fixed decide→answer
	// langgraph graph backing the ReplyDecider implementation. Built once
	// because compilation is pure validation; the compiled graph is stateless
	// and safe for concurrent Invoke.
	replyGraphOnce sync.Once
	replyGraph     *LangChainReplyGraph
}

// NewLangChainProvider builds a provider over a langchain-golang agent. The
// partner backend is selected by opts.Partner; it is required and must be one
// of anthropic / openai / ollama / gemini.
func NewLangChainProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	if opts == nil {
		opts = &QueryOptions{}
	}

	partner := strings.TrimSpace(opts.Partner)
	if partner == "" {
		return nil, fmt.Errorf("langchain: partner field required (one of: anthropic, openai, ollama, gemini)")
	}

	// DSN_47 §3.1: api_style is only consumed (and validated) by the openai
	// partner; other partners ignore the field entirely.
	if partner == PartnerOpenAI {
		switch opts.APIStyle {
		case "", APIStyleResponses, APIStyleChatCompletions:
		default:
			return nil, fmt.Errorf("langchain: invalid api_style %q (must be %q or %q)",
				opts.APIStyle, APIStyleResponses, APIStyleChatCompletions)
		}
	}

	chatModel, err := buildPartnerChatModel(partner, opts)
	if err != nil {
		return nil, err
	}

	p := &LangChainProvider{
		chatModel: chatModel,
		tools:     tools,
		opts:      opts,
	}
	// DSN_42 W1: connect external MCP services eagerly so a broken server
	// surfaces at boot (as a warning) instead of mid-conversation. Failure
	// degrades to zero external tools — the builtin toolset is unaffected.
	if len(opts.MCPServers) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), mcpConnectTimeout*time.Duration(len(opts.MCPServers)))
		defer cancel()
		p.mcpSource = buildMCPToolSource(ctx, opts.MCPServers, builtinToolNames(tools), slog.Default())
	}
	return p, nil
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
	var cm language.ChatModel
	switch partner {
	case PartnerAnthropic:
		cm = anthropicpartner.NewChatModel(modelOpts...)
	case PartnerOpenAI:
		ocm := openaipartner.NewChatModel(modelOpts...)
		// API style resolution (DSN_47 §3.1): an explicit api_style wins
		// over the DSN_46 BaseURL heuristic. Absent an explicit choice, a
		// custom BaseURL means a third-party OpenAI-compatible endpoint
		// (DeepSeek, Zhipu, vLLM, ...). Those endpoints fully implement
		// /chat/completions but commonly reject the Responses API — the
		// Responses builder serializes tool results as role="tool" message
		// items, which such endpoints refuse with 422 "unknown variant
		// `tool`" once a tool call lands in the history. Only the
		// first-party OpenAI endpoint (or an explicit api_style=responses
		// override for a Responses-capable gateway) keeps the Responses API.
		if resolveAPIStyle(opts) == APIStyleChatCompletions {
			ocm = ocm.WithChatCompletions()
		}
		cm = ocm
	case PartnerOllama:
		// ollama typically needs no API key; an empty key is fine.
		cm = ollamapartner.NewChatModel(modelOpts...)
	case PartnerGemini:
		cm = geminipartner.NewChatModel(modelOpts...)
	default:
		return nil, fmt.Errorf("langchain: unsupported partner %q (one of: anthropic, openai, ollama, gemini)", partner)
	}
	return cm, nil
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
	// Temperature forward (DSN_47 T2): >0-only, mirroring the legacy direct
	// providers' semantics — 0 means "unset" and the upstream default applies.
	if opts.Temperature > 0 {
		o = append(o, modelconfig.WithTemperature(opts.Temperature))
	}
	return o
}

// Name returns the provider's registered name.
func (p *LangChainProvider) Name() string { return "langchain" }

// SupportsTools reports whether the provider can dispatch tool calls.
func (p *LangChainProvider) SupportsTools() bool { return true }

// Close releases provider resources: the partner ChatModels hold no
// goroutines or file handles, but external MCP connections (DSN_42 W1)
// own stdio child processes and HTTP sessions that must be torn down —
// the engine calls this on every agent exit path (reboot / fire /
// shutdown).
func (p *LangChainProvider) Close() error {
	return p.mcpSource.Close()
}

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

// mcpTools returns the external MCP tool slice (nil when none connected).
func (p *LangChainProvider) mcpTools() []coretools.Tool {
	if p.mcpSource == nil {
		return nil
	}
	return p.mcpSource.tools
}

// buildAgent constructs the langchain agent with the current tools/options.
func (p *LangChainProvider) buildAgent() (*agents.Agent, error) {
	return newLangChainAgent(p.chatModel, p.tools, p.opts, p.mcpTools())
}

// newLangChainAgent constructs a tools-enabled langchain agent from the given
// model/tools/options. Tools are converted from Corpit ToolDefinitions; the
// SystemPrompt and recursion limit (MaxTurns) are wired through CreateAgent
// options. mcpTools carries already-converted external MCP tools (DSN_42 W1),
// appended after the builtins. Shared by LangChainProvider.buildAgent
// (regular answer path) and the LangChainReplyGraph answer node
// (decide→answer graph) so both produce identically-configured agents.
func newLangChainAgent(chatModel language.ChatModel, tools []ToolDefinition, opts *QueryOptions, mcpTools []coretools.Tool) (*agents.Agent, error) {
	convTools, err := convertTools(tools)
	if err != nil {
		return nil, fmt.Errorf("langchain build agent: %w", err)
	}
	convTools = append(convTools, mcpTools...)

	var agentOpts []agents.AgentOption
	if opts != nil && opts.SystemPrompt != "" {
		agentOpts = append(agentOpts, agents.WithAgentSystemPrompt(opts.SystemPrompt))
	}
	if opts != nil && opts.MaxTurns > 0 {
		agentOpts = append(agentOpts, agents.WithAgentRecursionLimit(opts.MaxTurns))
	}
	// DSN_42 W4: intra-query history compression for long tool loops,
	// carrying the v0.11 overflow recovery; and the optional
	// parallel_tool_calls kill switch (nil = leave provider defaults).
	agentOpts = append(agentOpts, agents.WithAgentMiddleware(newCorpitSummarizationMiddleware(chatModel)))
	if opts != nil && opts.DisableParallelToolCalls != nil && *opts.DisableParallelToolCalls {
		agentOpts = append(agentOpts, agents.WithAgentMiddleware(disableParallelToolCallsMiddleware{}))
	}

	agent, err := agents.CreateAgent(chatModel, convTools, agentOpts...)
	if err != nil {
		return nil, fmt.Errorf("langchain create agent: %w", err)
	}
	return agent, nil
}

// DecideReply implements ReplyDecider: it runs ONLY the decide stage of the
// fixed langgraph decide→answer graph (a single decision-only, no-tools model
// call — see langchain_graph.go). Schedulers gate their own answer path on the
// returned decision, so the full graph's answer node is not exercised here.
func (p *LangChainProvider) DecideReply(ctx context.Context, dc *DecideContext) (*ReplyDecision, error) {
	p.replyGraphOnce.Do(func() {
		p.replyGraph = NewLangChainReplyGraph(p.chatModel, p.tools, p.opts, p.mcpTools())
	})
	return p.replyGraph.DecideReply(ctx, dc)
}

// QuerySync runs the agent to completion and returns the resulting messages.
// If the agent returns no usable text (empty response), a descriptive error is
// returned instead of a silent zero-length result — this catches the
// model-id-not-recognized / partner-mismatch failure mode where the endpoint
// connects and returns 200 OK with an empty body.
//
// DSN_30 §4.4.2: the agent invocation is wrapped in withLangChainRetry so
// transient errors (429 rate limit, transport, 5xx) trigger up to 2 retries
// with the same backoff the Claude provider uses. opts.OnRetry is invoked
// before each retry backoff and on final exhaustion, mirroring the Claude
// provider's contract. OnRetry is per-call — read once here, NOT merged
// via mergeSafeOpts.
func (p *LangChainProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	var onRetry RetryCallback
	if opts != nil {
		onRetry = opts.OnRetry
	}
	return withLangChainRetry(ctx, onRetry, func(ctx context.Context) ([]ProviderMessage, error) {
		agent, err := p.buildAgent()
		if err != nil {
			return nil, err
		}
		out, err := agent.Invoke(ctx, toLangChainMessages(withBoundaryReminder(prompt, opts)))
		if err != nil {
			return nil, fmt.Errorf("langchain query: %w", err)
		}
		result := fromLangChainMessages(out)
		if isEmptyProviderMessages(result) {
			return nil, fmt.Errorf("langchain query: %s", p.emptyResponseError())
		}
		return result, nil
	})
}

// QueryStreamWithBlocks implements ThinkingStreamProvider: like QueryStream,
// but each delta is tagged with its content-block type so reasoning models'
// thinking (anthropic extended thinking, openai reasoning_content) reaches
// the caller live with BlockTypeThinking instead of only after the stream
// ends via the returned trajectory.
func (p *LangChainProvider) QueryStreamWithBlocks(ctx context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	return p.queryStream(ctx, prompt, opts, cb)
}

// reasoningFinishText extracts the live thinking payload from a model_delta's
// raw protocol event, if any. Partners emit one ReasoningBlock chunk per
// reasoning slice (anthropic thinking_delta, openai/DeepSeek
// reasoning_content); v0.12's chunk bridge surfaces each slice as a
// content-block-finish model_delta whose content carries that slice's
// reasoning text. The "reasoning-delta" map shape is accepted too — it is the
// protocol-event spelling, kept as defense if a future partner emits it on
// the chunk path. Text-block finishes carry no reasoning and return "".
func reasoningFinishText(delta *streamevents.Event) string {
	if delta == nil || delta.Event != streamevents.EventContentBlockFinish || delta.Content == nil {
		return ""
	}
	m := messages.BlockToMap(delta.Content)
	switch m["type"] {
	case "reasoning", "reasoning-delta":
		if s, ok := m["reasoning"].(string); ok {
			return s
		}
	}
	return ""
}

// QueryStream runs the agent with token-level streaming via langchain-golang
// v0.3.1's Agent.StreamEvents. Each model_delta event fires the StreamCallback
// with the delta text; the final StreamEnd event supplies the result via its
// State["messages"] (the full agent trajectory, matching QuerySync semantics).
//
// Dedup contract (DSN_29 P0-A): only the terminal StreamEnd event contributes
// to the returned []ProviderMessage. Intermediate model_end events carry
// per-call assembled messages that would duplicate the trajectory, so they are
// ignored. The cb is invoked only for model_delta content — never for the
// assembled result — so the chat bubble receives each delta exactly once.
//
// Error handling: a stream-level Next error or a terminal StreamEnd.Err is
// wrapped and returned. ctx cancellation propagates via stream.Close (deferred)
// which signals the producer goroutine to unwind.
//
// DSN_30 §4.4.2: the stream is wrapped in withLangChainRetry so transient
// errors (429 / transport / 5xx) trigger up to 2 retries with the same backoff
// as QuerySync. opts.OnRetry is invoked before each retry backoff and on final
// exhaustion. NOTE: on mid-stream retry, the cb may re-emit deltas already
// produced in the previous attempt — the frontend handles this by clearing
// content on agent.retry events (DSN_30 §5.3.2). True provider-level delta
// buffering is deferred to P2.
func (p *LangChainProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
	return p.queryStream(ctx, prompt, opts, func(delta string, blockType string) {
		// Legacy contract: text deltas only. Thinking deltas are exclusive to
		// QueryStreamWithBlocks so existing callers' chat bubbles never see
		// reasoning text mixed in.
		if cb != nil && blockType == BlockTypeText {
			cb(delta)
		}
	})
}

// queryStream is the shared StreamEvents loop behind QueryStream and
// QueryStreamWithBlocks; cb receives every delta tagged with its block type.
func (p *LangChainProvider) queryStream(ctx context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	var onRetry RetryCallback
	if opts != nil {
		onRetry = opts.OnRetry
	}
	return withLangChainRetry(ctx, onRetry, func(ctx context.Context) ([]ProviderMessage, error) {
		agent, err := p.buildAgent()
		if err != nil {
			return nil, err
		}

		stream, err := agent.StreamEvents(ctx, toLangChainMessages(withBoundaryReminder(prompt, opts)))
		if err != nil {
			return nil, fmt.Errorf("langchain stream: %w", err)
		}
		defer stream.Close()

		var result []ProviderMessage
		var terminalErr error
		sawTerminal := false
		// Thinking streams changed shape across langchain-golang
		// versions: v0.15's bridge surfaced one reasoning SLICE per
		// content-block finish; v0.16 (Python block-merge parity)
		// carries the CUMULATIVE reasoning on each finish. The cb
		// contract is append-only deltas, so finish payloads are
		// delta-ified here: a payload extending the already-sent text
		// emits only its suffix; a non-extending payload (slice shape,
		// or a fresh reasoning block) is emitted whole.
		thinkingSent := ""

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
					cb(ev.Text, BlockTypeText)
				}
				// Thinking chunks arrive as content-block-finish events
				// carrying the reasoning payload (see reasoningFinishText);
				// each finish is delta-ified against thinkingSent above so
				// cb consumers always receive append-only slices.
				if cb != nil {
					if thinking := reasoningFinishText(ev.Delta); thinking != "" {
						delta := thinking
						if strings.HasPrefix(delta, thinkingSent) {
							delta = delta[len(thinkingSent):]
						} else if strings.HasPrefix(thinkingSent, delta) {
							// A payload already covered by what was sent
							// (block re-finish, dedup echo) carries nothing
							// new — swallow it rather than re-emit.
							delta = ""
						}
						if delta != "" {
							thinkingSent += delta
							cb(delta, BlockTypeThinking)
						}
					}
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
	})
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
