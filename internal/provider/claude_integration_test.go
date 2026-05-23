package provider_test

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/provider"
	claude "github.com/ProjAnvil/claude-agent-sdk-golang"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestClaudeProvider_Integration_Hello is a real integration test that sends
// "hello" to the Claude CLI via the SDK and verifies we get a non-empty response.
//
// Skipped when the `claude` CLI is not installed.
func TestClaudeProvider_Integration_Hello(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI not found in PATH, skipping integration test")
	}

	p, err := provider.NewClaudeProvider(nil, &provider.QueryOptions{
		SystemPrompt: "You are a helpful assistant. Keep your reply very short (one sentence).",
		Model:        "sonnet",
		MaxTurns:     1,
	})
	require.NoError(t, err)
	defer p.Close()

	// Ping first to make sure the CLI is responsive
	require.NoError(t, p.Ping(context.Background()), "claude CLI ping failed")

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	t.Log("sending 'hello' to Claude CLI via provider...")
	msgs, err := p.QuerySync(ctx, "hello", nil)
	require.NoError(t, err, "QuerySync should not return error")
	require.NotEmpty(t, msgs, "should get at least one message back")

	// Find the first text content block
	var responseText string
	for _, msg := range msgs {
		for _, block := range msg.Content {
			if block.Type == provider.ContentText && block.Text != "" {
				responseText = block.Text
				break
			}
		}
		if responseText != "" {
			break
		}
	}

	t.Logf("Claude response: %s", responseText)
	assert.NotEmpty(t, responseText, "should get a non-empty text response from Claude")
}

// TestClaudeSDK_Integration_RawQuery directly calls the Claude SDK's Query
// function to diagnose where messages get stuck. This bypasses the provider
// layer entirely.
func TestClaudeSDK_Integration_RawQuery(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude CLI not found in PATH, skipping integration test")
	}

	opts := &claude.ClaudeAgentOptions{
		SystemPrompt:   "Reply in one short sentence.",
		Model:          "sonnet",
		MaxTurns:       1,
		PermissionMode: claude.PermissionModeDontAsk,
		SettingSources: []claude.SettingSource{
			claude.SettingSourceUser,
			claude.SettingSourceProject,
			claude.SettingSourceLocal,
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	t.Log("calling claude.Query (streaming) with 'hello'...")
	msgCh, errCh := claude.Query(ctx, "hello", opts)

	var allMsgs []claude.Message
	deadline := time.After(60 * time.Second)

	for {
		select {
		case msg, ok := <-msgCh:
			if !ok {
				msgCh = nil
				break
			}
			t.Logf("received message type: %T", msg)
			allMsgs = append(allMsgs, msg)
		case err, ok := <-errCh:
			if !ok {
				errCh = nil
				break
			}
			if err != nil {
				t.Logf("received error: %v", err)
			}
		case <-deadline:
			t.Fatal("timeout waiting for Claude SDK response")
		}

		if msgCh == nil && errCh == nil {
			break
		}
	}

	t.Logf("total messages received: %d", len(allMsgs))
	require.NotEmpty(t, allMsgs, "should receive at least one message from SDK")

	// Check for a result or assistant message with text
	var foundText string
	for _, msg := range allMsgs {
		switch m := msg.(type) {
		case *claude.AssistantMessage:
			for _, block := range m.Content {
				if tb, ok := block.(*claude.TextBlock); ok && tb.Text != "" {
					foundText = tb.Text
				}
			}
		case *claude.ResultMessage:
			if m.Result != "" {
				foundText = m.Result
			}
		}
	}

	t.Logf("final text: %s", foundText)
	assert.NotEmpty(t, foundText, "should get text response from Claude SDK")
}
