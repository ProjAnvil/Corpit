package provider

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/woca/engine/tracing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runScopeProbe records the woca tracing run scope observed by a
// provider.ToolHandler installed on the host plane. It is the same ctx
// Corpit's mcp.bridgeHandler receives through AsProviderTools, and the one
// mcp.callTurnID reads tracing.RunFrom on to derive the idempotency turn id.
type runScopeProbe struct {
	mu       sync.Mutex
	calls    int
	found    bool
	runID    string
	session  string
	observed []string
}

func (p *runScopeProbe) record(ctx context.Context, tool string) {
	scope, ok := tracing.RunFrom(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.observed = append(p.observed, tool)
	if ok {
		p.found, p.runID, p.session = true, scope.RunID, scope.SessionID
	}
}

func (p *runScopeProbe) snapshot() (int, bool, string, string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls, p.found, p.runID, p.session, append([]string(nil), p.observed...)
}

// TestWocaTurnContextCarriesRunScopeToHostToolHandler proves with a real
// woca engine turn that the ctx reaching Corpit's provider tool handler
// carries the tracing.WithRun scope set in engine.Session.turn (woca
// v0.4.6 engine.go:344). No fake session or fake engine option is used:
// the fake chat model emits one tool call, the engine assembles its graph,
// and the handler inspects the live ctx.
func TestWocaTurnContextCarriesRunScopeToHostToolHandler(t *testing.T) {
	const threadID = "agent-run-scope-probe"

	model := language.NewFakeChatModel(
		language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true}),
		language.WithResponses(
			messages.Message{Role: messages.RoleAI, Content: "Working.", ToolCalls: []messages.ToolCall{
				{ID: "call-1", Name: "corpit_scope_probe", Args: map[string]any{"file_path": "note.txt"}},
			}},
			messages.AI("done"),
		),
	)

	probe := &runScopeProbe{}
	decls, err := wocaToolDecls([]ToolDefinition{{
		Name:        "corpit_scope_probe",
		Description: "records the ctx run scope",
		Handler: func(ctx context.Context, args map[string]any) (map[string]any, error) {
			probe.record(ctx, "corpit_scope_probe")
			return map[string]any{"ok": true}, nil
		},
	}})
	require.NoError(t, err, "the host tool must convert to a woca ToolDecl")

	opts := &QueryOptions{
		AgentID:      threadID,
		Partner:      PartnerAnthropic,
		Model:        "claude-sonnet-4-5",
		SystemPrompt: "you are a corp agent",
		WorkingDir:   t.TempDir(),
		ConfigRoot:   t.TempDir(),
		MaxTurns:     4,
	}
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(model, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err, "the real woca engine must assemble")
	p := &WoCAProvider{eng: eng, chatModel: model, opts: opts, checkpointDir: wocaCheckpointDir(opts)}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	msgs, err := p.QuerySync(ctx, "use the probe tool", nil)
	require.NoError(t, err, "the engine must complete the tool-call turn")
	require.NotEmpty(t, msgs, "the turn must return a trajectory")

	calls, found, runID, sessionID, observed := probe.snapshot()
	require.Equal(t, []string{"corpit_scope_probe"}, observed,
		"the host tool handler must have been invoked exactly once")
	assert.Equal(t, 1, calls, "exactly one tool invocation must be observed")
	require.True(t, found, "the handler ctx must carry a woca tracing run scope")
	assert.NotEmpty(t, runID, "the woca RunID must be non-empty on the host tool ctx")
	assert.Equal(t, threadID, sessionID,
		"the run scope SessionID must equal the WithThreadID-pinned agent id")
}

// TestWocaTurnContextRunScopeIsPerTurn pins that the scope is a real run
// identity, not a constant: two consecutive turns on the same pinned
// thread must hand the handler two distinct RunIDs while the SessionID
// stays on the agent's thread.
func TestWocaTurnContextRunScopeIsPerTurn(t *testing.T) {
	const threadID = "agent-run-scope-twice"

	toolCall := messages.Message{Role: messages.RoleAI, Content: "Working.", ToolCalls: []messages.ToolCall{
		{ID: "call-1", Name: "corpit_scope_probe", Args: map[string]any{"file_path": "note.txt"}},
	}}
	model := language.NewFakeChatModel(
		language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true}),
		language.WithResponses(toolCall, messages.AI("done"), toolCall, messages.AI("done again")),
	)

	var mu sync.Mutex
	var scopes []tracing.RunScope
	var found []bool
	decls, err := wocaToolDecls([]ToolDefinition{{
		Name:        "corpit_scope_probe",
		Description: "records the ctx run scope",
		Handler: func(ctx context.Context, _ map[string]any) (map[string]any, error) {
			scope, ok := tracing.RunFrom(ctx)
			mu.Lock()
			scopes, found = append(scopes, scope), append(found, ok)
			mu.Unlock()
			return map[string]any{"ok": true}, nil
		},
	}})
	require.NoError(t, err)

	opts := &QueryOptions{
		AgentID: threadID, Partner: PartnerAnthropic, Model: "m",
		SystemPrompt: "you are a corp agent", WorkingDir: t.TempDir(),
		ConfigRoot: t.TempDir(), MaxTurns: 4,
	}
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(model, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: model, opts: opts, checkpointDir: wocaCheckpointDir(opts)}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i := 0; i < 2; i++ {
		_, err := p.QuerySync(ctx, "use the probe tool", nil)
		require.NoError(t, err, "turn %d must complete", i)
	}

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, scopes, 2, "both turns must invoke the host tool")
	require.True(t, found[0] && found[1], "every turn ctx must carry the run scope")
	assert.NotEqual(t, scopes[0].RunID, scopes[1].RunID,
		"each woca turn must mint a fresh RunID for the idempotency key")
	for i, sc := range scopes {
		assert.NotEmpty(t, sc.RunID, "turn %d RunID must be non-empty", i)
		assert.Equal(t, threadID, sc.SessionID, "turn %d must stay on the pinned thread", i)
	}
}
