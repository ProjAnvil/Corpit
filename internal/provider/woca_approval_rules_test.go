package provider

import (
	"context"
	"testing"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	"github.com/projanvil/woca/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func approvalRuleTools() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:             "corpit_create_task",
			ApprovalRequired: true,
			Handler:          func(context.Context, map[string]any) (map[string]any, error) { return nil, nil },
		},
		{
			Name:    "corpit_read",
			Handler: func(context.Context, map[string]any) (map[string]any, error) { return nil, nil },
		},
	}
}

// TestWocaPermissionOptions_AskRulesForSensitiveTools pins the A' semantics:
// only tools derived as non-read from toolPermissionMap become woca ask
// rules, and only in supervised mode.
func TestWocaPermissionOptions_AskRulesForSensitiveTools(t *testing.T) {
	t.Run("supervised asks only sensitive tools", func(t *testing.T) {
		var got engine.Options
		for _, fn := range wocaPermissionOptions(&QueryOptions{PermissionMode: "supervised"}, approvalRuleTools()...) {
			fn(&got)
		}
		assert.Equal(t, "default", string(got.Permission.Mode))
		assert.Equal(t, []string{"corpit_create_task"}, got.Permission.Rules.Ask,
			"only non-read tools must raise a woca approval card")
		assert.Empty(t, got.Permission.Rules.Allow, "an allow rule would short-circuit the permission interrupt")
		assert.Empty(t, got.Permission.Rules.Deny)
		action, ok := got.Permission.Rules.Action("corpit_create_task", nil)
		require.True(t, ok)
		assert.Equal(t, "ask", string(action))
		_, ok = got.Permission.Rules.Action("corpit_read", nil)
		assert.False(t, ok, "a read tool must not be gated twice by woca")
	})

	t.Run("supervised with no sensitive tools installs no rules", func(t *testing.T) {
		var got engine.Options
		for _, fn := range wocaPermissionOptions(&QueryOptions{PermissionMode: "supervised"}, approvalRuleTools()[1]) {
			fn(&got)
		}
		assert.Empty(t, got.Permission.Rules.Ask, "an empty ask list must not add a rules option")
	})

	t.Run("bypass tier is unchanged", func(t *testing.T) {
		var got engine.Options
		for _, fn := range wocaPermissionOptions(&QueryOptions{PermissionMode: "open"}, approvalRuleTools()...) {
			fn(&got)
		}
		assert.Equal(t, "bypassPermissions", string(got.Permission.Mode))
		assert.Equal(t, []string{"corpit_.*", "mcp__.*"}, got.Permission.Rules.Allow)
		assert.Empty(t, got.Permission.Rules.Ask, "the headless tier must never pause")
	})
}

// TestWocaEngineOptions_ForwardsApprovalRequiredTools proves the assembled
// options carry the derived ask rules from the host tool definitions.
func TestWocaEngineOptions_ForwardsApprovalRequiredTools(t *testing.T) {
	tools := approvalRuleTools()
	decls, err := wocaToolDecls(tools)
	require.NoError(t, err)
	opts := &QueryOptions{
		AgentID: "agent-approval-rules", Partner: PartnerAnthropic,
		PermissionMode: "supervised", ConfigRoot: t.TempDir(),
	}

	var got engine.Options
	for _, fn := range wocaEngineOptions(&fakeChatModel{}, PartnerAnthropic, decls, opts, tools...) {
		fn(&got)
	}

	assert.Equal(t, []string{"corpit_create_task"}, got.Permission.Rules.Ask,
		"the assembled engine must carry the sensitive-tool ask rule")
	assert.Equal(t, "agent-approval-rules", got.ThreadID)
	require.NotNil(t, got.Storage.Saver, "the durable saver must still be injected")
}

// approvalRuleModel emits one tool call, then a terminal reply once the
// tool result (allow or denial) is in the conversation.
type approvalRuleModel struct {
	*language.FakeChatModel
	toolName string
}

func newApprovalRuleModel(toolName string) *approvalRuleModel {
	return &approvalRuleModel{
		FakeChatModel: language.NewFakeChatModel(
			language.WithCapabilities(language.ChatModelCapabilities{ToolCalling: true})),
		toolName: toolName,
	}
}

func (m *approvalRuleModel) Invoke(_ context.Context, in []messages.Message, _ ...runnables.Option) (messages.Message, error) {
	for _, msg := range in {
		if msg.Role == messages.RoleTool {
			return messages.AI("turn finished"), nil
		}
	}
	return messages.Message{Role: messages.RoleAI, Content: "Calling.", ToolCalls: []messages.ToolCall{
		{ID: "c1", Name: m.toolName, Args: map[string]any{"path": "x.txt"}},
	}}, nil
}

func (m *approvalRuleModel) Stream(ctx context.Context, in []messages.Message, opts ...runnables.Option) (runnables.Stream[messages.Message], error) {
	msg, err := m.Invoke(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return runnables.NewSliceStream([]messages.Message{msg}), nil
}

func (m *approvalRuleModel) BindTools([]coretools.Tool) (language.ChatModel, error) { return m, nil }

func runApprovalRuleTurn(t *testing.T, toolName string, approvalRequired bool) (calls []string, toolRuns int64) {
	t.Helper()
	const thread = "agent-approval-behavior"
	tools := []ToolDefinition{{
		Name:             toolName,
		ApprovalRequired: approvalRequired,
		Handler: func(context.Context, map[string]any) (map[string]any, error) {
			toolRuns++
			return map[string]any{"ok": true}, nil
		},
	}}
	decls, err := wocaToolDecls(tools)
	require.NoError(t, err)
	opts := &QueryOptions{
		AgentID: thread, Partner: PartnerAnthropic, Model: "m",
		PermissionMode: "supervised", WorkingDir: t.TempDir(),
		ConfigRoot: t.TempDir(), MaxTurns: 6,
		ToolApprovalCallback: func(name string, _ map[string]any) (bool, error) {
			calls = append(calls, name)
			return false, nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	model := newApprovalRuleModel(toolName)
	eng, err := wocaNewEngine(ctx, wocaEngineOptions(model, PartnerAnthropic, decls, opts, tools...)...)
	require.NoError(t, err)
	p := &WoCAProvider{eng: eng, chatModel: model, opts: opts, checkpointDir: wocaCheckpointDir(opts)}
	defer p.Close()
	_, err = p.QuerySync(ctx, "call the tool", nil)
	require.NoError(t, err, "the turn must complete after the deferred interrupt is answered")
	return calls, toolRuns
}

// TestWocaAskRules_OnlySensitiveToolRaisesApprovalCard is the behavioral
// proof: the deferred interrupt reaches the approval callback only for a
// sensitive tool, while a read tool executes without a card.
func TestWocaAskRules_OnlySensitiveToolRaisesApprovalCard(t *testing.T) {
	sensitiveCalls, sensitiveRuns := runApprovalRuleTurn(t, "corpit_create_task", true)
	assert.Equal(t, []string{"corpit_create_task"}, sensitiveCalls,
		"a sensitive tool must raise one approval card")
	assert.Equal(t, int64(0), sensitiveRuns, "a denied tool must not execute")

	readCalls, readRuns := runApprovalRuleTurn(t, "corpit_read", false)
	assert.Empty(t, readCalls, "a read tool must not raise an approval card")
	assert.Equal(t, int64(1), readRuns, "a read tool must execute")
}
