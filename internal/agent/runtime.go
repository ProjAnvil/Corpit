package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/provider"
)

// Runtime manages the lifecycle and interaction of a single agent.
type Runtime struct {
	Profile  Profile
	status   atomic.Value // stores AgentStatus
	provider provider.AIProvider
	memMgr   *memory.Manager
	logger   *slog.Logger

	// corpLogger is an optional corp-level file logger for persistent agent activity logs.
	corpLogger *slog.Logger

	// llmObs fans LLM-turn trace aspects (AOP around advice) out to
	// injected observers — one start/end pair per model call (answer or
	// decide stage). Injected via WithLLMObserver; nil absorbs.
	llmObs *observer.LLMComposite

	// Context fields — injected after construction via With* methods.
	WorkspaceDir string
	currentRoom  atomic.Value // stores string; concurrency-safe room ID

	// retryCB is a per-call provider RetryCallback injected by the scheduler
	// before Chat/ChatStream/ChatWithDetails so provider-layer retry attempts
	// surface as agent.retry events on the EventBus. Per-call invariant:
	// scheduler sets it, runtime reads it via buildQueryOptions, scheduler
	// defers cleanup to nil.
	//
	// Backed by atomic.Pointer so the race detector is satisfied even when
	// the scheduler's CAS-protected invokeAgent runs back-to-back on the
	// same Runtime (DSN_30 §8 R10). The CAS serializes the chat path, but
	// the defer cleanup (SetRetryCallback(nil)) and the next invocation's
	// SetRetryCallback(cb) are not formally synchronized without this
	// atomic — the race detector flagged the previous bare-assignment
	// version in TestEventDrivenScheduler_ConcurrentEvents.
	retryCB atomic.Pointer[provider.RetryCallback]

	// toolApprovalCB is a per-call provider ToolApprovalCallback injected by
	// the scheduler before Chat/ChatStream/ChatWithDetails so supervised-mode
	// tool approvals raised during a turn are attributed to the triggering
	// room (the callback routes through ToolApprovalManager.RequestApprovalBoundary
	// with the room ID; the boot-time provider-level callback is room-less).
	// Same per-call invariant as retryCB: scheduler sets it, runtime reads it
	// via buildQueryOptions, scheduler defers cleanup to nil. atomic.Pointer
	// for the same race-detector reasons as retryCB.
	toolApprovalCB atomic.Pointer[provider.ToolApprovalCallback]

	// toolMsgSent is set to 1 when the agent sends a message via a tool during Chat().
	// Schedulers should check this to avoid posting a duplicate response.
	toolMsgSent atomic.Int32

	// turnCancels registers the cancel func of each in-flight Chat /
	// ChatStream call, keyed by room ID. CancelTurn uses it to stop one
	// agent's generation without tearing down the room scheduler (which is
	// what the engine-level CancelRoom does).
	turnMu      sync.Mutex
	turnCancels map[string]*turnCancel
}

// turnCancel is a token so that the deferred cleanup of a finished turn
// cannot delete the registration of a newer turn in the same room.
type turnCancel struct {
	cancel context.CancelFunc
}

// beginTurn derives a cancellable context and registers it for the given
// room. The returned release func MUST be deferred by the chat entry point.
func (r *Runtime) beginTurn(ctx context.Context, roomID string) (context.Context, func()) {
	turnCtx, cancel := context.WithCancel(ctx)
	token := &turnCancel{cancel: cancel}
	r.turnMu.Lock()
	if r.turnCancels == nil {
		r.turnCancels = make(map[string]*turnCancel)
	}
	r.turnCancels[roomID] = token
	r.turnMu.Unlock()
	return turnCtx, func() {
		r.turnMu.Lock()
		if r.turnCancels[roomID] == token {
			delete(r.turnCancels, roomID)
		}
		r.turnMu.Unlock()
		cancel()
	}
}

// CancelTurn cancels this agent's in-flight generation in the given room.
// It returns false when no turn is registered. The scheduler keeps running,
// so other agents in the room are unaffected.
func (r *Runtime) CancelTurn(roomID string) bool {
	r.turnMu.Lock()
	token := r.turnCancels[roomID]
	r.turnMu.Unlock()
	if token == nil {
		return false
	}
	token.cancel()
	return true
}

// NewRuntime creates a new agent runtime.
func NewRuntime(profile Profile, prov provider.AIProvider, memMgr *memory.Manager) *Runtime {
	rt := &Runtime{
		Profile:  profile,
		provider: prov,
		memMgr:   memMgr,
		logger:   slog.With("agent", profile.Name, "agent_id", profile.ID),
	}
	rt.status.Store(StatusIdle)
	rt.currentRoom.Store("") // initialize; a zero-value Load would panic
	return rt
}

// WithWorkspace sets the agent's workspace directory.
// WithLLMObserver registers an LLM-turn trace aspect on this runtime.
// Nil observers are ignored; aspects fire around every model call.
func (r *Runtime) WithLLMObserver(o observer.LLMObserver) *Runtime {
	if o == nil {
		return r
	}
	if r.llmObs == nil {
		r.llmObs = observer.NewLLMComposite()
	}
	r.llmObs.Add(o)
	return r
}

// observeLLMTurnStart broadcasts the pre-call aspect for one LLM turn.
func (r *Runtime) observeLLMTurnStart(purpose string) {
	if r.llmObs == nil {
		return
	}
	r.llmObs.OnLLMTurnStart(observer.LLMTurnStart{
		AgentID:   r.Profile.ID,
		AgentName: r.Profile.Name,
		Purpose:   purpose,
		At:        time.Now(),
	})
}

// observeLLMTurnEnd broadcasts the settled-outcome aspect for one LLM turn.
func (r *Runtime) observeLLMTurnEnd(purpose, status, errText string, dur time.Duration, inputLen, responseLen int) {
	if r.llmObs == nil {
		return
	}
	r.llmObs.OnLLMTurnEnd(observer.LLMTurnEnd{
		AgentID:     r.Profile.ID,
		AgentName:   r.Profile.Name,
		Purpose:     purpose,
		Status:      status,
		Err:         errText,
		Duration:    dur,
		InputLen:    inputLen,
		ResponseLen: responseLen,
		At:          time.Now(),
	})
}

func (r *Runtime) WithWorkspace(dir string) *Runtime {
	r.WorkspaceDir = dir
	return r
}

// HasProvider returns true if the runtime has an AI provider configured.
func (r *Runtime) HasProvider() bool {
	return r.provider != nil
}

// WithCurrentRoom sets the agent's current room context.
func (r *Runtime) WithCurrentRoom(roomID string) *Runtime {
	r.currentRoom.Store(roomID)
	return r
}

// WithCorpLogger sets a corp-level file logger for persistent agent activity logs.
func (r *Runtime) WithCorpLogger(l *slog.Logger) *Runtime {
	r.corpLogger = l.With("agent", r.Profile.Name, "agent_id", r.Profile.ID)
	return r
}

// logCorp writes to the corp-level agent log file if available.
func (r *Runtime) logCorp(level slog.Level, msg string, args ...any) {
	if r.corpLogger == nil {
		return
	}
	switch level {
	case slog.LevelDebug:
		r.corpLogger.Debug(msg, args...)
	case slog.LevelInfo:
		r.corpLogger.Info(msg, args...)
	case slog.LevelWarn:
		r.corpLogger.Warn(msg, args...)
	case slog.LevelError:
		r.corpLogger.Error(msg, args...)
	}
}

// ChatResult holds the full response from a Chat call, including thinking.
type ChatResult struct {
	Response string // final text response
	Thinking string // thinking/reasoning content (if any)
}

// Chat sends a message to the agent and returns the text response.
func (r *Runtime) Chat(ctx context.Context, message string) (string, error) {
	res, err := r.ChatWithDetails(ctx, message, nil)
	if err != nil {
		return "", err
	}
	return res.Response, nil
}

// ChatWithDetails sends a message to the agent. Returns the full ChatResult
// including thinking content. The optional callback is invoked on status
// transitions and when thinking content arrives.
func (r *Runtime) ChatWithDetails(ctx context.Context, message string, cb StatusCallback) (*ChatResult, error) {
	r.SetStatus(StatusThinking)
	if cb != nil {
		cb(StatusThinking, "")
	}
	r.logger.Info("processing message", "message_len", len(message))
	r.logCorp(slog.LevelInfo, "chat_start",
		"room", r.CurrentRoom(),
		"message_len", len(message),
		"status", "thinking")
	start := time.Now()
	r.observeLLMTurnStart(observer.LLMPurposeAnswer)

	// Register a per-turn cancellation point so the human can stop this
	// agent's generation without stopping the whole room scheduler.
	turnCtx, releaseTurn := r.beginTurn(ctx, r.CurrentRoom())
	defer releaseTurn()

	msgs, err := r.provider.QuerySync(turnCtx, message, r.buildQueryOptions())
	if err != nil {
		elapsed := time.Since(start)
		r.observeLLMTurnEnd(observer.LLMPurposeAnswer, observer.LLMStatusError, err.Error(), elapsed, len(message), 0)
		r.SetStatus(StatusIdle)
		if cb != nil {
			cb(StatusIdle, "")
		}
		r.logCorp(slog.LevelError, "chat_error",
			"room", r.CurrentRoom(),
			"elapsed_ms", elapsed.Milliseconds(),
			"error", err.Error())
		return nil, fmt.Errorf("agent chat: %w", err)
	}

	r.SetStatus(StatusSpeaking)
	if cb != nil {
		cb(StatusSpeaking, "")
	}

	// Extract text and thinking from response
	var response, thinking string
	for _, msg := range msgs {
		for _, block := range msg.Content {
			switch block.Type {
			case provider.ContentText:
				if block.Text != "" {
					if response != "" {
						response += "\n"
					}
					response += block.Text
				}
			case provider.ContentThinking:
				if block.Text != "" {
					if thinking != "" {
						thinking += "\n"
					}
					thinking += block.Text
					if cb != nil {
						cb(StatusThinking, block.Text)
					}
				}
			}
		}
	}

	elapsed := time.Since(start)
	r.observeLLMTurnEnd(observer.LLMPurposeAnswer, observer.LLMStatusOK, "", elapsed, len(message), len(response))
	r.SetStatus(StatusIdle)
	if cb != nil {
		cb(StatusIdle, "")
	}
	r.logger.Info("response generated", "response_len", len(response))
	r.logCorp(slog.LevelInfo, "chat_done",
		"room", r.CurrentRoom(),
		"elapsed_ms", elapsed.Milliseconds(),
		"response_len", len(response),
		"thinking_len", len(thinking),
		"tool_msg_sent", r.DidSendToolMessage())
	return &ChatResult{Response: response, Thinking: thinking}, nil
}

// StreamDeltaCallback is invoked for each incremental token during streaming.
// It is the agent-layer alias of provider.BlockStreamCallback: one callback
// contract across layers instead of two identical unnamed func types.
// blockType is provider.BlockTypeText or provider.BlockTypeThinking.
type StreamDeltaCallback = provider.BlockStreamCallback

// StatusCallback is called when the agent's status changes during a chat.
//
// Contract:
//   - Called on every status transition: StatusThinking at the start,
//     StatusSpeaking when the model's answer text begins (or the stream's
//     first delta arrives), StatusIdle on completion or failure.
//   - For reasoning models, the assembled thinking blocks are additionally
//     delivered once the stream ends via StatusThinking calls carrying the
//     text in detail (live thinking deltas flow through StreamDeltaCallback
//     with blockType "thinking" instead).
//   - Handlers are invoked synchronously on the chat goroutine — keep them
//     non-blocking; offload anything slow.
//   - A nil callback is always tolerated.
type StatusCallback func(status AgentStatus, detail string)

// ChatStream sends a message to the agent and streams the response token by token.
// If the provider supports StreamingProvider it uses streaming; a provider
// that additionally implements ThinkingStreamProvider delivers live
// thinking/reasoning deltas (blockType "thinking") alongside text deltas.
// Without streaming support it falls back to the synchronous QuerySync path
// and emits the full text as a single delta at the end.
func (r *Runtime) ChatStream(ctx context.Context, message string, onDelta StreamDeltaCallback, statusCB StatusCallback) (*ChatResult, error) {
	if tsp, ok := r.provider.(provider.ThinkingStreamProvider); ok {
		return r.runStream(ctx, message, statusCB, func(ctx context.Context) ([]provider.ProviderMessage, error) {
			return tsp.QueryStreamWithBlocks(ctx, message, r.buildQueryOptions(), func(delta string, blockType string) {
				if onDelta != nil {
					onDelta(delta, blockType)
				}
			})
		})
	}
	sp, ok := r.provider.(provider.StreamingProvider)
	if !ok {
		// Fallback: provider doesn't support streaming — use sync.
		result, err := r.ChatWithDetails(ctx, message, statusCB)
		if err != nil {
			return nil, err
		}
		if onDelta != nil && result.Response != "" {
			onDelta(result.Response, "text")
		}
		return result, nil
	}

	return r.runStream(ctx, message, statusCB, func(ctx context.Context) ([]provider.ProviderMessage, error) {
		return sp.QueryStream(ctx, message, r.buildQueryOptions(), func(token string) {
			if onDelta != nil {
				onDelta(token, "text")
			}
		})
	})
}

// runStream performs the shared bookkeeping around a streaming query: the
// thinking status and start log before it, the speaking→idle transitions and
// chat_stream_done/error logs after it, and extraction of the response and
// thinking text from the final trajectory (statusCB additionally receives the
// assembled thinking blocks once the stream ends).
func (r *Runtime) runStream(ctx context.Context, message string, statusCB StatusCallback, query func(context.Context) ([]provider.ProviderMessage, error)) (*ChatResult, error) {
	r.SetStatus(StatusThinking)
	if statusCB != nil {
		statusCB(StatusThinking, "")
	}
	r.logger.Info("streaming message", "message_len", len(message))
	r.logCorp(slog.LevelInfo, "chat_stream_start",
		"room", r.CurrentRoom(),
		"message_len", len(message))
	start := time.Now()
	r.observeLLMTurnStart(observer.LLMPurposeAnswer)

	// Same per-turn cancellation point as ChatWithDetails. ChatStream's
	// non-streaming fallback delegates to ChatWithDetails and therefore
	// registers exactly once.
	turnCtx, releaseTurn := r.beginTurn(ctx, r.CurrentRoom())
	defer releaseTurn()

	msgs, err := query(turnCtx)
	if err != nil {
		elapsed := time.Since(start)
		r.observeLLMTurnEnd(observer.LLMPurposeAnswer, observer.LLMStatusError, err.Error(), elapsed, len(message), 0)
		r.SetStatus(StatusIdle)
		if statusCB != nil {
			statusCB(StatusIdle, "")
		}
		r.logCorp(slog.LevelError, "chat_stream_error",
			"room", r.CurrentRoom(),
			"elapsed_ms", elapsed.Milliseconds(),
			"error", err.Error())
		return nil, fmt.Errorf("agent chat stream: %w", err)
	}

	r.SetStatus(StatusSpeaking)
	if statusCB != nil {
		statusCB(StatusSpeaking, "")
	}

	var response, thinking string
	for _, msg := range msgs {
		for _, block := range msg.Content {
			switch block.Type {
			case provider.ContentText:
				if block.Text != "" {
					if response != "" {
						response += "\n"
					}
					response += block.Text
				}
			case provider.ContentThinking:
				if block.Text != "" {
					if thinking != "" {
						thinking += "\n"
					}
					thinking += block.Text
					if statusCB != nil {
						statusCB(StatusThinking, block.Text)
					}
				}
			}
		}
	}

	elapsed := time.Since(start)
	r.observeLLMTurnEnd(observer.LLMPurposeAnswer, observer.LLMStatusOK, "", elapsed, len(message), len(response))
	r.SetStatus(StatusIdle)
	if statusCB != nil {
		statusCB(StatusIdle, "")
	}
	r.logCorp(slog.LevelInfo, "chat_stream_done",
		"room", r.CurrentRoom(),
		"elapsed_ms", elapsed.Milliseconds(),
		"response_len", len(response),
		"thinking_len", len(thinking))
	return &ChatResult{Response: response, Thinking: thinking}, nil
}

// GetStatus returns the current agent status (concurrency-safe).
func (r *Runtime) GetStatus() AgentStatus {
	return r.status.Load().(AgentStatus)
}

// CurrentRoom returns the agent's current room ID (concurrency-safe).
func (r *Runtime) CurrentRoom() string {
	return r.currentRoom.Load().(string)
}

// GetProvider returns the agent's AI provider.
func (r *Runtime) GetProvider() provider.AIProvider {
	return r.provider
}

// DecideReply runs the backend's explicit decide stage (one decision-only
// model call — see provider/decide_helpers.go). The answer stage runs on the
// woca engine's own loop.
//
// Since DSN_46 langchain is the only agent engine: every production provider
// implements provider.ReplyDecider, so ok=false is a purely defensive branch
// (reachable only by test stubs or a future provider without a decide stage)
// — callers must treat it as silence, never as a cue to run an alternative
// decide path.
//
// ok=true is returned only when the provider implements provider.ReplyDecider.
// Per the ReplyDecider contract, LLM/parse failures inside the decide stage
// degrade to a SILENCE decision rather than an error; a non-nil err indicates
// a construction-level failure and callers decide their own fallback
// (fail-open for gating paths, silence for the monologue-replacement path).
func (r *Runtime) DecideReply(ctx context.Context, dc *provider.DecideContext) (dec *provider.ReplyDecision, ok bool, err error) {
	// Capability probe walks the middleware chain (LoggingProvider /
	// MetricsProvider implement Unwrap) so a wrapped provider's decide
	// stage is not silently dropped by the wrapper. Depth-capped against
	// pathological (cyclic) wrapper chains.
	p := r.provider
	var decider provider.ReplyDecider
	for range 8 {
		if d, ok := p.(provider.ReplyDecider); ok {
			decider = d
			break
		}
		u, ok := p.(interface{ Unwrap() provider.AIProvider })
		if !ok {
			return nil, false, nil
		}
		p = u.Unwrap()
	}
	if decider == nil {
		return nil, false, nil
	}
	start := time.Now()
	r.observeLLMTurnStart(observer.LLMPurposeDecide)
	dec, err = decider.DecideReply(ctx, dc)
	status := observer.LLMStatusOK
	errText := ""
	if err != nil {
		status = observer.LLMStatusError
		errText = err.Error()
	}
	r.observeLLMTurnEnd(observer.LLMPurposeDecide, status, errText, time.Since(start), len(dc.TriggerMessage), 0)
	return dec, true, err
}

// SetStatus updates the agent status (concurrency-safe).
func (r *Runtime) SetStatus(s AgentStatus) {
	r.status.Store(s)
}

// CompareAndSwapStatus atomically transitions the agent status from old to
// new only if the current status equals old. Returns true if the swap
// succeeded.
//
// The scheduler's invokeAgent entry point uses this to claim the agent in a
// single step, eliminating the check-then-go TOCTOU of the GetStatus+SetStatus
// pair (each field is atomic on its own, but the two-step combination is not:
// two goroutines can both pass the idle check and then each call
// SetStatus(thinking), invoking the same agent twice). CAS fuses "check +
// claim" into one atomic operation.
func (r *Runtime) CompareAndSwapStatus(old, new AgentStatus) bool {
	return r.status.CompareAndSwap(old, new)
}

// ResetToolMessageSent clears the tool-message-sent flag. Call before Chat().
func (r *Runtime) ResetToolMessageSent() { r.toolMsgSent.Store(0) }

// MarkToolMessageSent sets the flag indicating the agent already sent a message via a tool.
func (r *Runtime) MarkToolMessageSent() { r.toolMsgSent.Store(1) }

// DidSendToolMessage returns true if the agent sent a message via a tool since last reset.
func (r *Runtime) DidSendToolMessage() bool { return r.toolMsgSent.Load() != 0 }

// SetRetryCallback sets a per-call provider RetryCallback (DSN_30 §5.2.1).
// Pass nil to clear. The scheduler must call this BEFORE Chat/ChatStream/
// ChatWithDetails and clear it via defer to avoid leaking the callback to the
// next invocation.
//
// Backed by atomic.Pointer so concurrent defer-cleanup + next-invocation
// sequences don't trip the race detector (DSN_30 §8 R10).
func (r *Runtime) SetRetryCallback(cb provider.RetryCallback) {
	if cb == nil {
		r.retryCB.Store(nil)
		return
	}
	r.retryCB.Store(&cb)
}

// SetToolApprovalCallback sets a per-call provider ToolApprovalCallback. Pass
// nil to clear. The scheduler must call this BEFORE Chat/ChatStream/
// ChatWithDetails and clear it via defer (same lifecycle as
// SetRetryCallback) so the room-scoped callback does not leak into the next
// invocation. Providers ignore the callback when not in supervised
// permission mode, so schedulers can set it unconditionally.
//
// Backed by atomic.Pointer so concurrent defer-cleanup + next-invocation
// sequences don't trip the race detector (mirrors SetRetryCallback).
func (r *Runtime) SetToolApprovalCallback(cb provider.ToolApprovalCallback) {
	if cb == nil {
		r.toolApprovalCB.Store(nil)
		return
	}
	r.toolApprovalCB.Store(&cb)
}

// buildQueryOptions constructs per-call provider QueryOptions. Only OnRetry
// and ToolApprovalCallback are populated today (both per-call state,
// intentionally NOT part of the mergeSafeOpts surface); the rest of the
// QueryOptions surface is set at provider construction time. Returns nil
// when no per-call state is needed, preserving the pre-DSN_30 calling
// convention (providers handle nil opts as no-op).
func (r *Runtime) buildQueryOptions() *provider.QueryOptions {
	retryPtr := r.retryCB.Load()
	taPtr := r.toolApprovalCB.Load()
	if retryPtr == nil && taPtr == nil {
		return nil
	}
	opts := &provider.QueryOptions{}
	if retryPtr != nil {
		opts.OnRetry = *retryPtr
	}
	if taPtr != nil {
		opts.ToolApprovalCallback = *taPtr
	}
	return opts
}

// CreateMemoryTools returns MCP tool definitions for memory operations.
func (r *Runtime) CreateMemoryTools() []provider.ToolDefinition {
	agentID := r.Profile.ID

	return []provider.ToolDefinition{
		{
			Name:        "remember",
			Description: "Store a new memory or learning",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"content":    map[string]any{"type": "string", "description": "The content to remember"},
					"category":   map[string]any{"type": "string", "description": "Category: fact, experience, preference, or skill"},
					"importance": map[string]any{"type": "number", "description": "Importance from 0.0 to 1.0"},
				},
				"required": []string{"content", "category"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				content, _ := args["content"].(string)
				category, _ := args["category"].(string)
				importance := 0.5
				if imp, ok := args["importance"].(float64); ok {
					importance = imp
				}
				result, err := r.memMgr.Store(ctx, agentID, memory.ScopeAgent, category, content, importance, nil)
				if err != nil {
					return nil, err
				}
				// Sync memories to workspace file (best-effort)
				if r.WorkspaceDir != "" {
					go r.memMgr.SyncToFile(context.Background(), agentID, memory.ScopeAgent, r.WorkspaceDir+"/memory")
				}
				return map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": fmt.Sprintf("Memory stored (id: %s)", result.ID)},
					},
				}, nil
			},
		},
		{
			Name:        "recall",
			Description: "Search your memories for relevant information",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Search query"},
					"limit": map[string]any{"type": "number", "description": "Max results to return"},
				},
				"required": []string{"query"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				query, _ := args["query"].(string)
				limit := 5
				if l, ok := args["limit"].(float64); ok {
					limit = int(l)
				}
				results, err := r.memMgr.Search(ctx, agentID, memory.ScopeAgent, query, limit)
				if err != nil {
					return nil, err
				}
				var text strings.Builder
				text.WriteString(fmt.Sprintf("Found %d memories:\n", len(results)))
				for i, r := range results {
					text.WriteString(fmt.Sprintf("%d. [%s] %s\n", i+1, r.Category, r.Content))
				}
				return map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": text.String()},
					},
				}, nil
			},
		},
		{
			Name:        "forget",
			Description: "Delete a memory entry by ID",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"memory_id": map[string]any{"type": "string", "description": "The memory ID to delete"},
				},
				"required": []string{"memory_id"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				memID, _ := args["memory_id"].(string)
				if err := r.memMgr.Delete(ctx, memID); err != nil {
					return nil, err
				}
				// Sync memories to workspace file (best-effort)
				if r.WorkspaceDir != "" {
					go r.memMgr.SyncToFile(context.Background(), agentID, memory.ScopeAgent, r.WorkspaceDir+"/memory")
				}
				return map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": "Memory deleted successfully."},
					},
				}, nil
			},
		},
		{
			Name:        "reflect",
			Description: "Summarize your memories on a specific topic",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"topic": map[string]any{"type": "string", "description": "The topic to reflect on"},
				},
				"required": []string{"topic"},
			},
			Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
				topic, _ := args["topic"].(string)
				text, err := r.memMgr.Reflect(ctx, agentID, memory.ScopeAgent, topic)
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": text},
					},
				}, nil
			},
		},
	}
}

// WorkOnTask executes an independent work loop for a given task.
// The agent reads the task description, uses tools to do the work,
// and returns a summary of what was accomplished. subtaskNotes carries
// optional context about the task's subtasks (e.g. their results when the
// parent is resumed after they finished); pass "" when there is none.
func (r *Runtime) WorkOnTask(ctx context.Context, taskID, taskTitle, taskDescription, subtaskNotes string) (string, error) {
	r.SetStatus(StatusWorking)
	r.logger.Info("starting work on task", "task", taskTitle, "task_id", taskID)

	prompt := fmt.Sprintf(
		"You have been assigned a task. Work on it independently using your available tools.\n\n"+
			"Task ID: %s\n"+
			"Task: %s\n"+
			"Description: %s\n"+
			"%s"+
			"## Task Lifecycle Instructions\n"+
			"1. If the work needs several steps, publish your plan first with `corpit_update_plan` (task_id \"%s\" + the full step list) and update it as you progress — the owner sees it live on the board.\n"+
			"2. Work on the task to the best of your ability using your tools.\n"+
			"3. When you are done, report completion via `corpit_update_task_status` with task_id \"%s\" and status `completed` (it then awaits review by your superior; declared deliverables are verified — produce them first).\n"+
			"4. If you cannot proceed (missing dependency, missing resource, repeated failure), report `blocked` with the same tool and say why in your reply.\n"+
			"5. Provide a summary of what you accomplished.\n",
		taskID, taskTitle, taskDescription, subtaskNotes, taskID, taskID,
	)

	result, err := r.ChatWithDetails(ctx, prompt, nil)
	if err != nil {
		r.SetStatus(StatusIdle)
		return "", fmt.Errorf("work on task: %w", err)
	}

	r.SetStatus(StatusReporting)
	r.logger.Info("task work completed", "task", taskTitle, "response_len", len(result.Response))

	return result.Response, nil
}
