package provider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/woca/engine"
	wocaperm "github.com/projanvil/woca/engine/permissions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMain isolates the whole provider suite from the developer's real
// CORPIT_HOME: wocaCheckpointDir falls back to config.HomeDir(), so tests
// that build engine options with an empty QueryOptions would otherwise
// create ~/.corpit/checkpoints/checkpoints.db. Leftover saver handles are
// closed before the temp home is removed.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "corpit-provider-tests-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "provider TestMain: create temp CORPIT_HOME:", err)
		os.Exit(1)
	}
	prev, had := os.LookupEnv("CORPIT_HOME")
	if err := os.Setenv("CORPIT_HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, "provider TestMain: set CORPIT_HOME:", err)
		os.Exit(1)
	}
	code := m.Run()
	closeAllWocaCheckpointSavers()
	if had {
		_ = os.Setenv("CORPIT_HOME", prev)
	} else {
		_ = os.Unsetenv("CORPIT_HOME")
	}
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// TestProviderSuite_UsesIsolatedCorpHome guards the TestMain isolation:
// option-mapping tests with an empty QueryOptions must create the durable
// saver under the suite's temp CORPIT_HOME, never under the real home.
func TestProviderSuite_UsesIsolatedCorpHome(t *testing.T) {
	home := os.Getenv("CORPIT_HOME")
	require.NotEmpty(t, home, "TestMain must set an isolated CORPIT_HOME")
	assert.Equal(t, filepath.Join(home, "checkpoints"), wocaCheckpointDir(&QueryOptions{}))

	var got engine.Options
	for _, fn := range wocaCheckpointOptions(&QueryOptions{}) {
		fn(&got)
	}
	require.NotNil(t, got.Storage.Saver)
	_, err := os.Stat(filepath.Join(home, "checkpoints", "checkpoints.db"))
	require.NoError(t, err, "the checkpoint db must live under the isolated home")
}

func TestNewWoCAProvider_AllPartners(t *testing.T) {
	for _, partner := range []string{PartnerAnthropic, PartnerOpenAI, PartnerOllama, PartnerGemini} {
		partner := partner
		t.Run(partner, func(t *testing.T) {
			t.Parallel()
			p, err := NewWoCAProvider(nil, &QueryOptions{
				Partner:      partner,
				Model:        DefaultModelFor(partner),
				SystemPrompt: "you are a corp agent",
				WorkingDir:   t.TempDir(),
			})
			require.NoError(t, err)
			assert.Equal(t, "woca", p.Name())
			assert.True(t, p.SupportsTools())
			require.NoError(t, p.Close())
		})
	}
}

func TestWoCAProvider_AskSmoke(t *testing.T) {
	fake := &fakeChatModel{
		responses: []messages.Message{messages.AI("hello from woca")},
		streamChunks: [][]messages.Message{
			{messages.AI("hello "), messages.AI("from woca")},
		},
	}
	opts := &QueryOptions{
		Partner:      PartnerAnthropic,
		Model:        "claude-sonnet-4-5",
		SystemPrompt: "you are a corp agent",
		WorkingDir:   t.TempDir(),
		MaxTurns:     4,
	}
	decls, err := wocaToolDecls(nil)
	require.NoError(t, err)
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(fake, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: fake, opts: opts}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var deltas []string
	msgs, err := p.QueryStreamWithBlocks(ctx, "hi", nil, func(delta, _ string) {
		deltas = append(deltas, delta)
	})
	require.NoError(t, err)
	assert.NotEmpty(t, msgs)
	assert.Contains(t, strings.Join(deltas, ""), "hello from woca")

	// The synchronous path shares the same Ask loop with no delta callback.
	syncFake := &fakeChatModel{
		responses: []messages.Message{messages.AI("sync reply")},
		streamChunks: [][]messages.Message{
			{messages.AI("sync reply")},
		},
	}
	eng2, err := wocaNewEngine(context.Background(), wocaEngineOptions(syncFake, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p2 := &WoCAProvider{eng: eng2, chatModel: syncFake, opts: opts}
	defer p2.Close()
	msgs, err = p2.QuerySync(ctx, "hi", nil)
	require.NoError(t, err)
	assert.NotEmpty(t, msgs)
}

func TestWocaEngineOptions_MapsHostPlane(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{}
	decls, err := wocaToolDecls([]ToolDefinition{{
		Name:        "corpit_read",
		Description: "read",
		Handler:     func(context.Context, map[string]any) (map[string]any, error) { return nil, nil },
	}})
	require.NoError(t, err)

	opts := &QueryOptions{
		AgentID:        "agent-approval-test",
		SystemPrompt:   "you are a corp agent",
		Model:          "claude-sonnet-4-5",
		MaxTurns:       12,
		WorkingDir:     "/tmp/corpit-agent",
		Partner:        PartnerAnthropic,
		Temperature:    0.4,
		PermissionMode: "supervised",
		StopValidator: func(context.Context) string {
			return "finish the file"
		},
		CompactContextProvider: func(context.Context) string {
			return "scope constraint"
		},
		ToolApprovalCallback: func(string, map[string]any) (bool, error) { return true, nil },
	}

	var got engine.Options
	for _, fn := range wocaEngineOptions(model, PartnerAnthropic, decls, opts) {
		fn(&got)
	}

	assert.Equal(t, model, got.Model.Model)
	assert.Equal(t, "claude-sonnet-4-5", got.Model.Name)
	assert.Equal(t, PartnerAnthropic, got.Model.Provider)
	assert.Equal(t, "/tmp/corpit-agent", got.Workdir)
	assert.Equal(t, 12, got.Limits.MaxTurns)
	assert.Equal(t, 0.4, got.Temperature)
	assert.NotEmpty(t, got.ConfigRoot)
	assert.True(t, strings.HasPrefix(got.ConfigRoot, filepath.Join(os.TempDir(), "corpit-woca-")))
	assert.True(t, got.NoHostImports)
	assert.True(t, got.Stateless)
	assert.True(t, got.StreamDeltas)
	assert.True(t, got.Memory.Disabled)
	assert.True(t, got.NoBuiltinTools, "v0.2.3: the tool list can never restore woca builtins")
	assert.Len(t, got.Tools, 1)
	assert.Equal(t, "default", string(got.Permission.Mode))
	assert.Empty(t, got.Permission.Rules.Allow, "supervised must keep permission interrupts")
	require.NotNil(t, got.Prompt)
	assert.Equal(t, "you are a corp agent", got.Prompt.ForTurn(context.Background(), engine.PromptRequest{}))
	require.Len(t, got.Plugins, 1)
	gate, ok := got.Plugins[0].(engine.StopGate)
	require.True(t, ok)
	assert.Equal(t, "finish the file", gate.ValidateStop(context.Background()))
	injector, ok := got.Plugins[0].(engine.CompactInjector)
	require.True(t, ok)
	assert.Equal(t, "scope constraint", injector.CompactContext(context.Background()))
	_, isGuard := got.Plugins[0].(engine.ToolGuard)
	assert.False(t, isGuard, "no observer means speculative tool execution stays on")
	require.True(t, got.Interrupts.Deferred, "checkpoint pauses must be parked, not auto-answered")
	assert.Nil(t, got.Interrupts.Handler, "deferred interrupts are mutually exclusive with a sync handler")
	require.NotNil(t, got.Storage.Saver, "the durable saver must be injected through the woca seam")
	assert.Equal(t, "agent-approval-test", got.ThreadID, "thread identity must equal the agent id")
}

func TestWocaEngineOptions_ProviderPassthroughAndNoBuiltins(t *testing.T) {
	t.Parallel()
	var got engine.Options
	for _, fn := range wocaEngineOptions(&fakeChatModel{}, PartnerGemini, nil, &QueryOptions{}) {
		fn(&got)
	}
	// v0.2.3 #7: Normalize no longer whitelists providers. The real partner
	// reaches cfg verbatim instead of being blanked out to dodge validation.
	assert.Equal(t, PartnerGemini, got.Model.Provider)
	assert.Equal(t, DefaultModelFor(PartnerGemini), got.Model.Name)
	// v0.2.3 #1: a nil tool list compiles to the empty host-only registry.
	assert.True(t, got.NoBuiltinTools)
	assert.Equal(t, "bypassPermissions", string(got.Permission.Mode))
	assert.Equal(t, []string{"corpit_.*", "mcp__.*"}, got.Permission.Rules.Allow)
}

func TestWocaEngineOptions_ProviderPassthroughBuilds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, partner := range []string{PartnerOllama, PartnerGemini} {
		eng, err := wocaNewEngine(ctx, wocaEngineOptions(&fakeChatModel{}, partner, nil, &QueryOptions{
			WorkingDir: t.TempDir(),
		})...)
		require.NoError(t, err, "partner %s must assemble with a host-owned model", partner)
		require.NoError(t, eng.Close())
	}
}

func TestWocaToolDecls(t *testing.T) {
	t.Parallel()

	t.Run("valid tools become host decls", func(t *testing.T) {
		t.Parallel()
		decls, err := wocaToolDecls([]ToolDefinition{
			{Name: "corpit_read", Handler: func(context.Context, map[string]any) (map[string]any, error) { return nil, nil }},
			{Name: "corpit_write", Handler: func(context.Context, map[string]any) (map[string]any, error) { return nil, nil }},
		})
		require.NoError(t, err)
		assert.Len(t, decls, 2)
	})

	t.Run("invalid tool definition rejected", func(t *testing.T) {
		t.Parallel()
		_, err := wocaToolDecls([]ToolDefinition{{Name: ""}})
		require.Error(t, err)
	})

	t.Run("empty list is non-nil", func(t *testing.T) {
		t.Parallel()
		decls, err := wocaToolDecls(nil)
		require.NoError(t, err)
		assert.NotNil(t, decls)
	})
}

func TestWocaMCPSpecs(t *testing.T) {
	t.Parallel()
	specs, skipped := wocaMCPSpecs([]MCPServerSpec{
		{Name: "local", Transport: "stdio", Command: "server", Args: []string{"--x"}, Env: map[string]string{"K": "V"}},
		{Name: "remote", Transport: "http", URL: "https://example.test/mcp", Headers: map[string]string{"A": "B"}},
		{Name: "legacy", Transport: "sse", URL: "https://example.test/sse", Headers: map[string]string{"C": "D"}},
		{Name: "sse-no-url", Transport: "sse"},
		{Name: "broken", Transport: "stdio"},
	})
	assert.Equal(t, 2, skipped)
	require.Len(t, specs, 3)
	assert.Equal(t, "local", specs[0].Name)
	assert.Equal(t, "stdio", string(specs[0].Transport))
	assert.Equal(t, []string{"--x"}, specs[0].Args)
	assert.Equal(t, "remote", specs[1].Name)
	assert.Equal(t, "http", string(specs[1].Transport))
	// v0.2.4: sse maps to MCPSSE instead of being dropped.
	assert.Equal(t, "legacy", specs[2].Name)
	assert.Equal(t, "sse", string(specs[2].Transport))
	assert.Equal(t, "https://example.test/sse", specs[2].URL)
	assert.Equal(t, map[string]string{"C": "D"}, specs[2].Headers)
	for _, sp := range specs {
		assert.True(t, sp.Optional, "one broken server must not abort boot")
		require.NoError(t, sp.Validate())
	}

	var got engine.Options
	for _, fn := range wocaMCPOption(specs) {
		fn(&got)
	}
	assert.Len(t, got.MCPServerSpecs, 3)
	assert.Empty(t, wocaMCPOption(nil))
}

func TestWocaOptionalMCPServerDoesNotAbortBoot(t *testing.T) {
	t.Parallel()
	// All three transports are well-formed but unreachable. With Optional
	// set, ConnectMCPStructured drops each one with a warning instead of
	// failing engine.New, and the agent still boots with its host tools.
	specs, skipped := wocaMCPSpecs([]MCPServerSpec{
		{Name: "missing-binary", Transport: "stdio", Command: "corpit-no-such-mcp-binary-xyz"},
		{Name: "closed-port", Transport: "http", URL: "http://127.0.0.1:1/mcp"},
		{Name: "closed-sse", Transport: "sse", URL: "http://127.0.0.1:1/sse"},
	})
	require.Len(t, specs, 3)
	assert.Zero(t, skipped)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	base := wocaEngineOptions(&fakeChatModel{}, PartnerAnthropic, nil, &QueryOptions{
		WorkingDir: t.TempDir(),
	})
	eng, err := wocaNewEngine(ctx, append(base, wocaMCPOption(specs)...)...)
	require.NoError(t, err)
	require.NoError(t, eng.Close())
}

func TestWocaPermissionMode(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "default", wocaPermissionMode(&QueryOptions{PermissionMode: "supervised"}))
	assert.Equal(t, "bypassPermissions", wocaPermissionMode(&QueryOptions{PermissionMode: "restricted"}))
	assert.Equal(t, "bypassPermissions", wocaPermissionMode(&QueryOptions{PermissionMode: "open"}))
	assert.Equal(t, "bypassPermissions", wocaPermissionMode(&QueryOptions{}))
}

func TestWocaPermissionOptions_ModeSplit(t *testing.T) {
	t.Parallel()

	t.Run("supervised keeps interrupts", func(t *testing.T) {
		t.Parallel()
		var got engine.Options
		for _, fn := range wocaPermissionOptions(&QueryOptions{PermissionMode: "supervised"}) {
			fn(&got)
		}
		assert.Equal(t, "default", string(got.Permission.Mode))
		assert.Empty(t, got.Permission.Rules.Allow, "an allow rule would short-circuit the permission interrupt")
		assert.Empty(t, got.Permission.Rules.Deny)
		assert.Empty(t, got.Permission.Rules.Ask)
	})

	t.Run("headless tier allows host and MCP namespaces", func(t *testing.T) {
		t.Parallel()
		var got engine.Options
		for _, fn := range wocaPermissionOptions(&QueryOptions{PermissionMode: "open"}) {
			fn(&got)
		}
		assert.Equal(t, "bypassPermissions", string(got.Permission.Mode))
		require.Equal(t, []string{"corpit_.*", "mcp__.*"}, got.Permission.Rules.Allow)
		for _, name := range []string{
			"corpit_read", "corpit_write", "mcp__files__read", "mcp__files__prompts",
		} {
			action, ok := got.Permission.Rules.Action(name, nil)
			require.True(t, ok, "allowlist must match %s", name)
			assert.Equal(t, wocaperm.ActionAllow, action)
		}
	})
}

func TestWocaAnswerInterrupt(t *testing.T) {
	t.Parallel()
	allow := func(string, map[string]any) (bool, error) { return true, nil }
	deny := func(string, map[string]any) (bool, error) { return false, nil }

	t.Run("permission maps to yes/no", func(t *testing.T) {
		t.Parallel()
		i := engine.Interrupt{Kind: "permission", Permission: &engine.PermissionInterrupt{
			ToolName: "Bash", ToolArgs: map[string]any{"command": "ls"},
		}}
		assert.Equal(t, "y", wocaAnswerInterrupt(i, allow))
		assert.Equal(t, "n", wocaAnswerInterrupt(i, deny))
		assert.Equal(t, "n", wocaAnswerInterrupt(i, nil))
	})

	t.Run("approvals map to decisions", func(t *testing.T) {
		t.Parallel()
		i := engine.Interrupt{Kind: "approvals", Approvals: &engine.ApprovalsInterrupt{
			Asks: []engine.AskView{{CallID: "c1", ToolName: "Write"}},
		}}
		ans, ok := wocaAnswerInterrupt(i, allow).(engine.ApprovalAnswer)
		require.True(t, ok)
		assert.Equal(t, "allow", ans.Decisions["c1"].Outcome)
	})

	t.Run("multi pause keys every card", func(t *testing.T) {
		t.Parallel()
		i := engine.Interrupt{Kind: "multi", Interrupts: []engine.Interrupt{
			{NS: "ns-1", Kind: "permission", Permission: &engine.PermissionInterrupt{ToolName: "Read"}},
		}}
		ans, ok := wocaAnswerInterrupt(i, allow).(engine.ListAnswer)
		require.True(t, ok)
		require.Len(t, ans, 1)
		assert.Equal(t, "ns-1", ans[0].Key)
		assert.Equal(t, "y", ans[0].Value)
	})

	t.Run("ask_user gets empty answers", func(t *testing.T) {
		t.Parallel()
		ans, ok := wocaAnswerInterrupt(engine.Interrupt{Kind: "ask_user"}, nil).(engine.AskUserAnswer)
		require.True(t, ok)
		assert.Empty(t, ans.Answers)
	})
}

func TestWocaInterruptHandler(t *testing.T) {
	t.Parallel()
	cb := func(name string, _ map[string]any) (bool, error) { return name == "Read", nil }
	h := wocaInterruptHandler(cb)
	ans, err := h(context.Background(), engine.Interrupt{
		Kind:       "permission",
		Permission: &engine.PermissionInterrupt{ToolName: "Read"},
	})
	require.NoError(t, err)
	assert.Equal(t, "y", ans)
}

func TestWocaAssistantMessage(t *testing.T) {
	t.Parallel()

	t.Run("text and thinking blocks", func(t *testing.T) {
		t.Parallel()
		pm := wocaAssistantMessage(&engine.Message{
			Role: "assistant",
			ContentBlocks: []engine.ContentBlock{
				{Type: "thinking", Text: "reasoning"},
				{Type: "text", Text: "answer"},
			},
		})
		require.Len(t, pm.Content, 2)
		assert.Equal(t, ContentThinking, pm.Content[0].Type)
		assert.Equal(t, "reasoning", pm.Content[0].Text)
		assert.Equal(t, ContentText, pm.Content[1].Type)
		assert.Equal(t, "answer", pm.Content[1].Text)
	})

	t.Run("flat content is not duplicated", func(t *testing.T) {
		t.Parallel()
		pm := wocaAssistantMessage(&engine.Message{
			Role:          "assistant",
			Content:       "answer",
			ContentBlocks: []engine.ContentBlock{{Type: "text", Text: "answer"}},
		})
		require.Len(t, pm.Content, 1)
		assert.Equal(t, "answer", pm.Content[0].Text)
	})

	t.Run("flat content fallback", func(t *testing.T) {
		t.Parallel()
		pm := wocaAssistantMessage(&engine.Message{Role: "assistant", Content: "answer"})
		require.Len(t, pm.Content, 1)
		assert.Equal(t, ContentText, pm.Content[0].Type)
	})

	t.Run("tool calls become tool_use blocks", func(t *testing.T) {
		t.Parallel()
		pm := wocaAssistantMessage(&engine.Message{
			Role:      "assistant",
			ToolCalls: []engine.ToolCall{{ID: "t1", Name: "corpit_read", Args: map[string]any{"path": "a"}}},
		})
		require.Len(t, pm.Content, 1)
		assert.Equal(t, ContentToolUse, pm.Content[0].Type)
		assert.Equal(t, "corpit_read", pm.Content[0].ToolName)
	})
}

func TestWocaToolResultMessage(t *testing.T) {
	t.Parallel()
	pm := wocaToolResultMessage(&engine.Message{Role: "user", ToolCallID: "t1", Content: "result"})
	assert.Equal(t, RoleTool, pm.Role)
	require.Len(t, pm.Content, 1)
	assert.Equal(t, ContentToolResult, pm.Content[0].Type)
	assert.Equal(t, "t1", pm.Content[0].ToolName)
	assert.Equal(t, "result", pm.Content[0].Text)
}

func TestWocaMessageKey_DistinguishesMessages(t *testing.T) {
	t.Parallel()
	a := &engine.Message{Role: "assistant", Content: "hello"}
	b := &engine.Message{Role: "assistant", Content: "world"}
	assert.NotEqual(t, wocaMessageKey(a), wocaMessageKey(b))
}

func TestWocaToolObserverPlugin(t *testing.T) {
	t.Parallel()
	var gotName string
	var gotArgs map[string]any
	var gotResponse any
	p := wocaToolObserverPlugin{observer: func(_ context.Context, name string, input map[string]any, response any) {
		gotName, gotArgs, gotResponse = name, input, response
	}}

	// BeforeTool never decides authorization; the permission gate stays the
	// single decision point.
	before := p.BeforeTool(context.Background(), engine.ToolCallInfo{
		ID: "c1", Name: "corpit_write", Args: map[string]any{"file_path": "a.txt"},
	})
	assert.Equal(t, engine.ToolAllow, before.Action)
	assert.Empty(t, before.Reason)

	call := engine.ToolCallInfo{ID: "c1", Name: "corpit_write", Args: map[string]any{"file_path": "a.txt"}}
	result := engine.ToolResultInfo{
		ID: "c1", Name: "corpit_write", Args: call.Args, Content: "written",
	}
	post := p.AfterTool(context.Background(), call, result)
	assert.Empty(t, post.Feedback)
	assert.Equal(t, "corpit_write", gotName)
	assert.Equal(t, map[string]any{"file_path": "a.txt"}, gotArgs)
	assert.Equal(t, "written", gotResponse)
}

func TestWocaEngineOptions_ObserverPluginCondition(t *testing.T) {
	t.Parallel()
	var without engine.Options
	for _, fn := range wocaEngineOptions(&fakeChatModel{}, PartnerAnthropic, nil, &QueryOptions{}) {
		fn(&without)
	}
	require.Len(t, without.Plugins, 1)
	_, isGuard := without.Plugins[0].(engine.ToolGuard)
	assert.False(t, isGuard, "no observer: speculative tool execution stays on")

	var with engine.Options
	opts := &QueryOptions{
		PostToolObserver: func(context.Context, string, map[string]any, any) {},
	}
	for _, fn := range wocaEngineOptions(&fakeChatModel{}, PartnerAnthropic, nil, opts) {
		fn(&with)
	}
	require.Len(t, with.Plugins, 2)
	_, isGuard = with.Plugins[1].(engine.ToolGuard)
	assert.True(t, isGuard)
	assert.Equal(t, "corpit-post-tool-observer", with.Plugins[1].Name())
}

// TestWoCAProvider_PostToolObserverFires proves the Go-level PostToolUse seam
// is wired through the real engine assembly, not just the adapter unit: the
// model calls a host tool, the tool runs, and AfterTool delivers its full
// result and exact arguments to Corpit's observer.
func TestWoCAProvider_PostToolObserverFires(t *testing.T) {
	model := language.NewFakeChatModel(
		language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true}),
		language.WithResponses(
			messages.Message{Role: messages.RoleAI, Content: "Working.", ToolCalls: []messages.ToolCall{
				{ID: "call-1", Name: "corpit_probe", Args: map[string]any{"file_path": "note.txt"}},
			}},
			messages.AI("done"),
		))
	decls, err := wocaToolDecls([]ToolDefinition{{
		Name:        "corpit_probe",
		Description: "probe",
		Handler: func(context.Context, map[string]any) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		},
	}})
	require.NoError(t, err)

	var mu sync.Mutex
	var observed []string
	opts := &QueryOptions{
		Partner:      PartnerAnthropic,
		Model:        "claude-sonnet-4-5",
		SystemPrompt: "you are a corp agent",
		WorkingDir:   t.TempDir(),
		MaxTurns:     4,
		PostToolObserver: func(_ context.Context, name string, input map[string]any, _ any) {
			mu.Lock()
			defer mu.Unlock()
			path, _ := input["file_path"].(string)
			observed = append(observed, name+":"+path)
		},
	}
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(model, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: model, opts: opts}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	msgs, err := p.QuerySync(ctx, "use the tool", nil)
	require.NoError(t, err)
	assert.NotEmpty(t, msgs)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"corpit_probe:note.txt"}, observed)
}

func TestWoCAProvider_QueryStream_TextOnly(t *testing.T) {
	fake := &fakeChatModel{
		responses: []messages.Message{messages.AI("hello from woca")},
		streamChunks: [][]messages.Message{
			{messages.AI("hello "), messages.AI("from woca")},
		},
	}
	decls, err := wocaToolDecls(nil)
	require.NoError(t, err)
	opts := &QueryOptions{
		Partner: PartnerAnthropic, Model: "claude-sonnet-4-5",
		SystemPrompt: "you are a corp agent", WorkingDir: t.TempDir(),
	}
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(fake, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: fake, opts: opts}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var deltas []string
	msgs, err := p.QueryStream(ctx, "hi", nil, func(delta string) {
		deltas = append(deltas, delta)
	})
	require.NoError(t, err, "QueryStream must drain the text lane")
	assert.NotEmpty(t, msgs)
	assert.Equal(t, "hello from woca", strings.Join(deltas, ""),
		"the legacy stream contract delivers text deltas only")
}

func TestWoCAProvider_EmptyResponseError(t *testing.T) {
	t.Parallel()
	p := &WoCAProvider{opts: &QueryOptions{
		Partner: PartnerAnthropic, Model: "claude-sonnet-4-5",
		BaseURL: "https://proxy.example/v1",
	}}
	text := p.emptyResponseError()
	assert.Contains(t, text, "anthropic", "the error must name the partner")
	assert.Contains(t, text, "claude-sonnet-4-5", "the error must name the model")
	assert.Contains(t, text, "https://proxy.example/v1", "the error must name the base URL")

	bare := (&WoCAProvider{opts: &QueryOptions{}}).emptyResponseError()
	assert.Contains(t, bare, "unknown", "missing fields must fall back to unknown")
	assert.Contains(t, bare, "(default)", "an absent base URL must be labelled default")
}

func TestWoCAProvider_Ping_Errors(t *testing.T) {
	t.Parallel()

	t.Run("model error is wrapped", func(t *testing.T) {
		t.Parallel()
		p := &WoCAProvider{chatModel: &fakeChatModel{}, opts: &QueryOptions{}}
		err := p.Ping(context.Background())
		require.Error(t, err, "an exhausted fake model must fail the ping")
		assert.Contains(t, err.Error(), "woca ping")
	})

	t.Run("empty response is a failure", func(t *testing.T) {
		t.Parallel()
		p := &WoCAProvider{
			chatModel: &fakeChatModel{responses: []messages.Message{messages.AI("")}},
			opts:      &QueryOptions{},
		}
		err := p.Ping(context.Background())
		require.Error(t, err, "a 200 OK with no text must fail the ping")
		assert.Contains(t, err.Error(), "empty response")
	})
}

func TestWoCAProvider_QuerySync_EmptyResponse(t *testing.T) {
	fake := &fakeChatModel{
		responses:    []messages.Message{messages.AI("")},
		streamChunks: [][]messages.Message{{messages.AI("")}},
	}
	decls, err := wocaToolDecls(nil)
	require.NoError(t, err)
	opts := &QueryOptions{Partner: PartnerAnthropic, Model: "m", WorkingDir: t.TempDir()}
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(fake, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: fake, opts: opts}
	defer p.Close()

	_, err = p.QuerySync(context.Background(), "hi", nil)
	require.Error(t, err, "an empty trajectory must surface an error")
	assert.Contains(t, err.Error(), "empty response",
		"the empty-response guard must fire before the retry wrapper")
}

func TestWocaHarnessPlugin_NilCallbacks(t *testing.T) {
	t.Parallel()
	p := wocaHarnessPlugin{}
	assert.Equal(t, "corpit-harness", p.Name())
	assert.Empty(t, p.ValidateStop(context.Background()),
		"a nil stop validator must allow the stop")
	assert.Empty(t, p.CompactContext(context.Background()),
		"a nil compact injector must add nothing")
}

func TestWocaAnswerInterrupt_RemainingKinds(t *testing.T) {
	t.Parallel()
	allow := func(string, map[string]any) (bool, error) { return true, nil }

	t.Run("subagent permission maps to yes/no", func(t *testing.T) {
		t.Parallel()
		i := engine.Interrupt{Kind: "subagent_permission", Permission: &engine.PermissionInterrupt{ToolName: "Read"}}
		assert.Equal(t, "y", wocaAnswerInterrupt(i, allow))
	})
	t.Run("permission without detail denies", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "n", wocaAnswerInterrupt(engine.Interrupt{Kind: "permission"}, nil))
	})
	t.Run("approvals without detail yields empty decisions", func(t *testing.T) {
		t.Parallel()
		ans, ok := wocaAnswerInterrupt(engine.Interrupt{Kind: "approvals"}, allow).(engine.ApprovalAnswer)
		require.True(t, ok)
		assert.Empty(t, ans.Decisions)
	})
	t.Run("unknown kind denies", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "n", wocaAnswerInterrupt(engine.Interrupt{Kind: "future_kind"}, allow))
	})
}

func TestWocaApprove_CallbackError(t *testing.T) {
	t.Parallel()
	cb := func(string, map[string]any) (bool, error) {
		return true, errors.New("approval backend down")
	}
	assert.False(t, wocaApprove(cb, "Read", nil),
		"a callback error must deny the call")
	assert.Equal(t, "n", wocaYesNo(cb, "Read", nil))
	assert.Equal(t, "deny", wocaOutcome(cb, "Read", nil))
}

func TestRetryCallbackOf_NilAndSet(t *testing.T) {
	t.Parallel()
	assert.Nil(t, retryCallbackOf(nil), "a nil per-call opts must yield no callback")

	var calls int
	cb := func(int, int, error, bool) { calls++ }
	got := retryCallbackOf(&QueryOptions{OnRetry: cb})
	require.NotNil(t, got)
	got(1, 3, nil, true)
	assert.Equal(t, 1, calls, "the stored callback must be returned unchanged")
}

func TestWocaMessageKey_AllFields(t *testing.T) {
	t.Parallel()
	base := &engine.Message{Role: "assistant", Content: "text"}
	variants := []*engine.Message{
		{Role: "user", Content: "text"},
		{Role: "assistant", ToolCallID: "c1", Content: "text"},
		{Role: "assistant", Content: "text", ContentBlocks: []engine.ContentBlock{
			{Type: "thinking", Text: "why"},
		}},
		{Role: "assistant", Content: "text", ToolCalls: []engine.ToolCall{
			{ID: "t1", Name: "corpit_read"},
		}},
	}
	baseKey := wocaMessageKey(base)
	for _, v := range variants {
		assert.NotEqual(t, baseKey, wocaMessageKey(v),
			"each message field must change the dedup key")
	}
}

func TestWocaToolObserverPlugin_NilObserver(t *testing.T) {
	t.Parallel()
	p := wocaToolObserverPlugin{}
	post := p.AfterTool(context.Background(), engine.ToolCallInfo{}, engine.ToolResultInfo{})
	assert.Empty(t, post.Feedback, "a nil observer must not inject feedback")
}

func TestNewWoCAProvider_ValidationErrors(t *testing.T) {
	t.Parallel()

	t.Run("nil opts", func(t *testing.T) {
		t.Parallel()
		_, err := NewWoCAProvider(nil, nil)
		require.Error(t, err, "a missing opts must not build an agent")
		assert.Contains(t, err.Error(), "partner field required")
	})

	t.Run("empty partner", func(t *testing.T) {
		t.Parallel()
		_, err := NewWoCAProvider(nil, &QueryOptions{})
		require.Error(t, err, "an empty partner must not reach the model builder")
		assert.Contains(t, err.Error(), "partner field required")
	})

	t.Run("invalid openai api_style", func(t *testing.T) {
		t.Parallel()
		_, err := NewWoCAProvider(nil, &QueryOptions{Partner: PartnerOpenAI, APIStyle: "bogus"})
		require.Error(t, err, "an unknown api_style must be rejected before boot")
		assert.Contains(t, err.Error(), "invalid api_style")
	})

	t.Run("invalid tool definition", func(t *testing.T) {
		t.Parallel()
		_, err := NewWoCAProvider([]ToolDefinition{{Name: ""}}, &QueryOptions{
			Partner: PartnerAnthropic, WorkingDir: t.TempDir(),
		})
		require.Error(t, err, "an unnamed tool must fail conversion")
	})
}

// TestNewWoCAProvider_SkipsMalformedMCPServers proves an unknown stored
// transport is dropped before engine.New: the warn branch runs, but the
// agent still boots with its host-only registry.
func TestNewWoCAProvider_SkipsMalformedMCPServers(t *testing.T) {
	t.Parallel()
	p, err := NewWoCAProvider(nil, &QueryOptions{
		Partner:    PartnerAnthropic,
		WorkingDir: t.TempDir(),
		MCPServers: []MCPServerSpec{
			{Name: "mystery", Transport: "grpc", URL: "grpc://example.test"},
		},
	})
	require.NoError(t, err, "a skipped spec must not abort engine assembly")
	require.NoError(t, p.Close())
}

func TestWocaMCPSpecs_UnknownTransportSkipped(t *testing.T) {
	t.Parallel()
	specs, skipped := wocaMCPSpecs([]MCPServerSpec{
		{Name: "grpc", Transport: "grpc", URL: "grpc://example.test"},
		{Name: "STDIO-UPPER", Transport: "STDIO", Command: "server"},
		{Name: "http-spaces", Transport: "  HTTP  ", URL: "https://example.test/mcp"},
	})
	require.Len(t, specs, 2)
	assert.Equal(t, 1, skipped, "an unknown transport must be dropped")
	assert.Equal(t, "stdio", string(specs[0].Transport))
	assert.Equal(t, "http", string(specs[1].Transport))
}

// TestWoCAProvider_DeniedToolEnd covers the tool-end denied lane: a call the
// permission layer refuses never starts and never reaches AfterTool, so ask()
// must log the refusal and still finish the turn.
func TestWoCAProvider_DeniedToolEnd(t *testing.T) {
	model := language.NewFakeChatModel(
		language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true}),
		language.WithResponses(
			messages.Message{Role: messages.RoleAI, Content: "Working.", ToolCalls: []messages.ToolCall{
				{ID: "call-1", Name: "corpit_denied", Args: map[string]any{"file_path": "x.txt"}},
			}},
			messages.AI("done"),
		))
	decls, err := wocaToolDecls([]ToolDefinition{{
		Name:        "corpit_denied",
		Description: "denied probe",
		Handler: func(context.Context, map[string]any) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		},
	}})
	require.NoError(t, err)
	opts := &QueryOptions{
		Partner: PartnerAnthropic, Model: "m", SystemPrompt: "you are a corp agent",
		WorkingDir: t.TempDir(), MaxTurns: 4,
	}
	o := wocaEngineOptions(model, PartnerAnthropic, decls, opts)
	// Deny outranks the headless allowlist: Rules.Action checks Deny first.
	o = append(o, engine.WithPermissionRules(wocaperm.Rules{Deny: []string{"corpit_denied"}}))
	eng, err := wocaNewEngine(context.Background(), o...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: model, opts: opts}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	msgs, err := p.QuerySync(ctx, "use the tool", nil)
	require.NoError(t, err, "a denied tool call must not fail the turn")
	assert.NotEmpty(t, msgs)
}

// TestWoCAProvider_Ask_SurfacesEngineFailure drives a model that fails on
// every invoke. The engine must reach the caller as an error, either through
// a failed Ask or an error Result, instead of an empty trajectory.
func TestWoCAProvider_Ask_SurfacesEngineFailure(t *testing.T) {
	decls, err := wocaToolDecls(nil)
	require.NoError(t, err)
	opts := &QueryOptions{
		Partner: PartnerAnthropic, Model: "m", WorkingDir: t.TempDir(), MaxTurns: 2,
	}
	fake := &fakeChatModel{} // no responses: every Invoke fails immediately
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(fake, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: fake, opts: opts}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err = p.ask(ctx, "hi", nil, nil)
	require.Error(t, err, "a failing model must surface an error")
	assert.Contains(t, err.Error(), "woca", "the error must keep the runtime prefix")
}

// TestWoCAProvider_Ask_PerCallApprovalOverride proves a per-query approval
// callback is picked up before the session opens, while a text-only turn
// still completes with no interrupt to route.
func TestWoCAProvider_Ask_PerCallApprovalOverride(t *testing.T) {
	fake := &fakeChatModel{
		responses:    []messages.Message{messages.AI("hello from woca")},
		streamChunks: [][]messages.Message{{messages.AI("hello from woca")}},
	}
	decls, err := wocaToolDecls(nil)
	require.NoError(t, err)
	opts := &QueryOptions{Partner: PartnerAnthropic, Model: "m", WorkingDir: t.TempDir()}
	eng, err := wocaNewEngine(context.Background(), wocaEngineOptions(fake, PartnerAnthropic, decls, opts)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: fake, opts: opts}
	defer p.Close()

	perCall := &QueryOptions{
		ToolApprovalCallback: func(string, map[string]any) (bool, error) { return true, nil },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	msgs, err := p.ask(ctx, "hi", perCall, nil)
	require.NoError(t, err, "a per-call approval callback must not break a text-only turn")
	assert.NotEmpty(t, msgs)
}

// --- v0.3.0 explicit provider/model contract -------------------------------

// TestWocaEngineOptions_ModelSpecContract pins the v0.3.0 breaking-change
// adaptation. The engine no longer infers a provider or a model, even when
// the host owns the ChatModel, so every field must be named explicitly.
func TestWocaEngineOptions_ModelSpecContract(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{}
	opts := &QueryOptions{
		Partner:      PartnerOpenAI,
		Model:        "gpt-4o-custom",
		APIKey:       "sk-test",
		BaseURL:      "http://gateway.example/v1",
		SystemPrompt: "you are a corp agent",
		WorkingDir:   t.TempDir(),
	}
	var got engine.Options
	for _, fn := range wocaEngineOptions(model, PartnerOpenAI, nil, opts) {
		fn(&got)
	}

	assert.Equal(t, "gpt-4o-custom", got.Model.Name)
	assert.Equal(t, PartnerOpenAI, got.Model.Provider)
	assert.Equal(t, "sk-test", got.Model.APIKey)
	assert.Equal(t, "http://gateway.example/v1", got.Model.BaseURL)
	assert.Same(t, model, got.Model.Model,
		"the host-owned ChatModel instance must reach the engine unchanged")
	assert.Empty(t, got.Model.FallbackModel,
		"a host-owned model must not trigger a provider-built fallback")
}

// TestWocaEngineOptions_ModelSpecUsesPartnerDefaultWhenUnset covers the
// v0.3.0 consequence of config.Normalize rejecting an empty model name:
// Corpit must resolve the partner default before naming the spec.
func TestWocaEngineOptions_ModelSpecUsesPartnerDefaultWhenUnset(t *testing.T) {
	t.Parallel()
	var got engine.Options
	for _, fn := range wocaEngineOptions(&fakeChatModel{}, PartnerGemini, nil, &QueryOptions{}) {
		fn(&got)
	}
	assert.Equal(t, DefaultModelFor(PartnerGemini), got.Model.Name,
		"an empty Model must resolve to the partner default, not stay empty")
	assert.Equal(t, PartnerGemini, got.Model.Provider)
}

// TestWocaEngineOptions_ExplicitModelSpecRequiredByEngine proves why the
// v0.3.0 adaptation is mandatory: assembly without an explicit provider and
// model is rejected, while wocaEngineOptions supplies both.
func TestWocaEngineOptions_ExplicitModelSpecRequiredByEngine(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err := wocaNewEngine(ctx, engine.WithoutBuiltinTools())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "provider and model are required")

	model := &fakeChatModel{}
	eng, err := wocaNewEngine(ctx, wocaEngineOptions(model, PartnerAnthropic, nil, &QueryOptions{
		WorkingDir: t.TempDir(),
	})...)
	require.NoError(t, err, "wocaEngineOptions must satisfy the v0.3.0 explicit contract")
	require.NoError(t, eng.Close())
}

// TestWocaEngineOptions_ModelPresetsAreExplicit pins the upstream v0.3.0
// preset contract. Corpit names provider and model itself, but the presets
// document the other supported way to satisfy the explicit contract.
func TestWocaEngineOptions_ModelPresetsAreExplicit(t *testing.T) {
	t.Parallel()
	assert.NotEmpty(t, engine.DefaultAnthropic.Provider)
	assert.NotEmpty(t, engine.DefaultAnthropic.Name)
	assert.NotEmpty(t, engine.DefaultOpenAI.Provider)
	assert.NotEmpty(t, engine.DefaultOpenAI.Name)
}

// TestWoCAProvider_GroupChatDecideAndAnswerShareHostModel is the end-to-end
// group-chat decision contract on woca engine v0.3.0. The same host-owned
// ChatModel serves the bare decide call and the engine's answer turn; a
// REPLY verdict must fall through to Session.Ask. This proves the
// WithModelSpec adaptation did not split or replace the host model.
func TestWoCAProvider_GroupChatDecideAndAnswerShareHostModel(t *testing.T) {
	t.Parallel()
	model := &fakeChatModel{
		responses: []messages.Message{
			messages.AI(`{"thinking":"relevant","action":"REPLY","reason":"my domain"}`),
			messages.AI("here is the group-chat answer"),
		},
		streamChunks: [][]messages.Message{
			nil,
			{messages.AI("here is the group-chat answer")},
		},
	}
	opts := &QueryOptions{
		Partner:      PartnerAnthropic,
		Model:        "claude-sonnet-4-5",
		SystemPrompt: "you are a corp agent",
		WorkingDir:   t.TempDir(),
		MaxTurns:     4,
	}
	decls, err := wocaToolDecls(nil)
	require.NoError(t, err)

	base := wocaEngineOptions(model, PartnerAnthropic, decls, opts)
	var spec engine.Options
	for _, fn := range base {
		fn(&spec)
	}
	assert.Same(t, model, spec.Model.Model,
		"the engine must receive the same host-owned model the decide stage uses")

	eng, err := wocaNewEngine(context.Background(), base...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: model, opts: opts}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	dec, err := p.DecideReply(ctx, testDecideContext())
	require.NoError(t, err)
	require.True(t, dec.Reply, "a REPLY verdict must reach the answer stage")

	msgs, err := p.QuerySync(ctx, "please answer the group", nil)
	require.NoError(t, err)
	require.NotEmpty(t, msgs)
	var text strings.Builder
	for _, m := range msgs {
		for _, b := range m.Content {
			text.WriteString(b.Text)
		}
	}
	assert.Contains(t, text.String(), "here is the group-chat answer",
		"the answer stage must run on the same model through Session.Ask")
	assert.GreaterOrEqual(t, len(model.Inputs()), 2,
		"decide and answer must both invoke the model")
}
