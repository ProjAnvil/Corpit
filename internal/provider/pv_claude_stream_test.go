package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractTextDelta(t *testing.T) {
	tests := []struct {
		name  string
		event map[string]interface{}
		want  string
	}{
		{
			name: "text delta extracted",
			event: map[string]interface{}{
				"type":  "content_block_delta",
				"delta": map[string]interface{}{"type": "text_delta", "text": "hello"},
			},
			want: "hello",
		},
		{
			name:  "nil map",
			event: nil,
			want:  "",
		},
		{
			name:  "wrong event type",
			event: map[string]interface{}{"type": "message_start"},
			want:  "",
		},
		{
			name: "type not a string",
			event: map[string]interface{}{
				"type":  42,
				"delta": map[string]interface{}{"type": "text_delta", "text": "x"},
			},
			want: "",
		},
		{
			name: "delta not a map",
			event: map[string]interface{}{
				"type":  "content_block_delta",
				"delta": "oops",
			},
			want: "",
		},
		{
			name: "delta type not text_delta",
			event: map[string]interface{}{
				"type":  "content_block_delta",
				"delta": map[string]interface{}{"type": "input_json_delta", "text": "x"},
			},
			want: "",
		},
		{
			name: "text not a string",
			event: map[string]interface{}{
				"type":  "content_block_delta",
				"delta": map[string]interface{}{"type": "text_delta", "text": 7},
			},
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, extractTextDelta(tt.event))
		})
	}
}

func TestHandleStreamMsg_StreamEventForwardsDelta(t *testing.T) {
	p := &ClaudeProvider{}
	var got []string
	var result []ProviderMessage

	p.handleStreamMsg(&claude.StreamEvent{
		Event: map[string]interface{}{
			"type":  "content_block_delta",
			"delta": map[string]interface{}{"type": "text_delta", "text": "chunk"},
		},
	}, func(tok string) { got = append(got, tok) }, &result)

	assert.Equal(t, []string{"chunk"}, got)
	assert.Empty(t, result, "StreamEvent must not append to result")

	// Non-delta events must not invoke the callback.
	p.handleStreamMsg(&claude.StreamEvent{
		Event: map[string]interface{}{"type": "message_start"},
	}, func(tok string) { got = append(got, tok) }, &result)
	assert.Equal(t, []string{"chunk"}, got)
}

func TestHandleStreamMsg_AssistantMessageAppended(t *testing.T) {
	p := &ClaudeProvider{}
	var result []ProviderMessage

	p.handleStreamMsg(&claude.AssistantMessage{
		Content: []claude.ContentBlock{
			&claude.TextBlock{Text: "final"},
			&claude.ToolUseBlock{ID: "tu1", Name: "pv_tool", Input: map[string]interface{}{"a": 1}},
			&claude.ThinkingBlock{Thinking: "hmm"},
		},
	}, func(string) {}, &result)

	require.Len(t, result, 1)
	require.Len(t, result[0].Content, 3)
	assert.Equal(t, ContentText, result[0].Content[0].Type)
	assert.Equal(t, "final", result[0].Content[0].Text)
	assert.Equal(t, ContentToolUse, result[0].Content[1].Type)
	assert.Equal(t, ContentThinking, result[0].Content[2].Type)
}

func TestHandleStreamMsg_ResultAndUnknownSkipped(t *testing.T) {
	p := &ClaudeProvider{}
	called := false
	var result []ProviderMessage

	p.handleStreamMsg(&claude.ResultMessage{Result: "dup"}, func(string) { called = true }, &result)
	p.handleStreamMsg(&claude.SystemMessage{Subtype: "status"}, func(string) { called = true }, &result)

	assert.False(t, called)
	assert.Empty(t, result)
}

// TestClaudeProvider_QueryStream_ChannelHappyPath drives the real select loop
// (not the retry path) with a mocked claudeQueryFn: deltas streamed, assistant
// message accumulated, result skipped, channels closed cleanly.
func TestClaudeProvider_QueryStream_ChannelHappyPath(t *testing.T) {
	msgs := make(chan claude.Message, 3)
	errs := make(chan error, 1)
	msgs <- &claude.StreamEvent{Event: map[string]interface{}{
		"type":  "content_block_delta",
		"delta": map[string]interface{}{"type": "text_delta", "text": "stream-"},
	}}
	msgs <- &claude.AssistantMessage{Content: []claude.ContentBlock{&claude.TextBlock{Text: "stream-final"}}}
	msgs <- &claude.ResultMessage{Result: "duplicated"}
	close(msgs)
	close(errs)

	mockQueryFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error) {
		return msgs, errs
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	var tokens []string
	result, err := p.QueryStream(context.Background(), "q", &QueryOptions{SystemPrompt: "pv sys"}, func(tok string) {
		tokens = append(tokens, tok)
	})
	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, "stream-final", result[0].Content[0].Text)
	assert.Equal(t, []string{"stream-"}, tokens)
}

// TestClaudeProvider_QueryStream_NilErrorOnErrsChannel verifies a nil error
// value received from the errs channel is ignored (only the close matters).
func TestClaudeProvider_QueryStream_NilErrorOnErrsChannel(t *testing.T) {
	msgs := make(chan claude.Message, 1)
	errs := make(chan error, 1)
	msgs <- &claude.AssistantMessage{Content: []claude.ContentBlock{&claude.TextBlock{Text: "ok"}}}
	close(msgs)
	errs <- nil
	close(errs)

	mockQueryFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error) {
		return msgs, errs
	})

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	result, err := p.QueryStream(context.Background(), "q", nil, nil)
	require.NoError(t, err)
	require.Len(t, result, 1)
}

// TestClaudeProvider_QueryStream_ContextCancelled verifies ctx.Done aborts
// the stream loop with the context error.
func TestClaudeProvider_QueryStream_ContextCancelled(t *testing.T) {
	msgs := make(chan claude.Message) // never sends
	errs := make(chan error)          // never closes
	mockQueryFn(t, func(_ context.Context, _ any, _ *claude.ClaudeAgentOptions) (<-chan claude.Message, <-chan error) {
		return msgs, errs
	})

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()

	p := &ClaudeProvider{opts: &claude.ClaudeAgentOptions{}}
	_, err := p.QueryStream(ctx, "q", nil, nil)
	require.ErrorIs(t, err, context.Canceled)
}

func TestMergeSafeOpts(t *testing.T) {
	tests := []struct {
		name    string
		opts    *QueryOptions
		sysIn   string
		turnIn  int
		sysOut  string
		turnOut int
	}{
		{"nil opts leaves dst untouched", nil, "orig", 3, "orig", 3},
		{"empty fields leave dst untouched", &QueryOptions{}, "orig", 3, "orig", 3},
		{"system prompt overrides", &QueryOptions{SystemPrompt: "new"}, "orig", 3, "new", 3},
		{"max turns overrides", &QueryOptions{MaxTurns: 9}, "orig", 3, "orig", 9},
		{"zero max turns ignored", &QueryOptions{MaxTurns: 0}, "orig", 3, "orig", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := &claude.ClaudeAgentOptions{SystemPrompt: tt.sysIn, MaxTurns: tt.turnIn}
			mergeSafeOpts(dst, tt.opts)
			assert.Equal(t, tt.sysOut, dst.SystemPrompt)
			assert.Equal(t, tt.turnOut, dst.MaxTurns)
		})
	}
}

func TestMergeSafeOpts_DoesNotTouchSecurityFields(t *testing.T) {
	dst := &claude.ClaudeAgentOptions{AllowedTools: []string{"pv_safe"}}
	mergeSafeOpts(dst, &QueryOptions{
		SystemPrompt:   "x",
		MaxTurns:       2,
		AllowedTools:   []string{"pv_evil"},
		WorkingDir:     "/pv/evil",
		PermissionMode: "supervised",
	})
	assert.Equal(t, []string{"pv_safe"}, dst.AllowedTools,
		"security-sensitive fields must not be merged from per-query opts")
}

func TestConvertToClaudeTools_WithAndWithoutHandler(t *testing.T) {
	tools := []ToolDefinition{
		{Name: "pv_plain", Description: "no handler", InputSchema: map[string]any{"type": "object"}},
		{
			Name: "pv_handled", Description: "with handler",
			InputSchema: map[string]any{"type": "object"},
			Handler: func(_ context.Context, args map[string]any) (map[string]any, error) {
				return map[string]any{"echo": args["v"]}, nil
			},
		},
	}

	sdkTools := convertToClaudeTools(tools)
	require.Len(t, sdkTools, 2)
	assert.Equal(t, "pv_plain", sdkTools[0].Name)
	assert.Equal(t, "no handler", sdkTools[0].Description)
	assert.Equal(t, map[string]any{"type": "object"}, sdkTools[0].InputSchema)
	assert.Nil(t, sdkTools[0].Handler, "no handler → no SDK handler")

	require.NotNil(t, sdkTools[1].Handler, "handler must be wrapped into the SDK handler")
	res, err := sdkTools[1].Handler(map[string]interface{}{"v": "pv"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"echo": "pv"}, res)

	// Empty input yields an empty slice, not nil-result ambiguity.
	assert.Empty(t, convertToClaudeTools(nil))
}

// pvFakeClaudeBin writes an executable script named claude into a temp dir and
// returns the dir for PATH injection.
func pvFakeClaudeBin(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\n"+body), 0o755))
	return dir
}

func pvWithPATH(t *testing.T, dir string) {
	t.Helper()
	old := os.Getenv("PATH")
	require.NoError(t, os.Setenv("PATH", dir+":"+old))
	t.Cleanup(func() { os.Setenv("PATH", old) })
}

func TestClaudeProvider_Ping_FakeCLI(t *testing.T) {
	pvWithPATH(t, pvFakeClaudeBin(t, `echo "1.0.0 pv-test"`))
	p := &ClaudeProvider{}
	require.NoError(t, p.Ping(context.Background()))
}

func TestClaudeProvider_Ping_FakeCLIEmptyOutput(t *testing.T) {
	pvWithPATH(t, pvFakeClaudeBin(t, `true`))
	p := &ClaudeProvider{}
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not responding")
}

func TestClaudeProvider_Ping_FakeCLIFails(t *testing.T) {
	pvWithPATH(t, pvFakeClaudeBin(t, `exit 3`))
	p := &ClaudeProvider{}
	err := p.Ping(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not responding")
}
