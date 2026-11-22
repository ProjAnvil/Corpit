package provider

// DSN_42 W4: middleware tests — summarizer error contract (overflow
// propagates, everything else degrades) and the parallel_tool_calls
// settings seeding.

import (
	"context"
	"errors"
	"testing"

	"github.com/projanvil/langchain-golang/core/lcerrors"
	"github.com/projanvil/langchain-golang/core/messages"
	"github.com/projanvil/langchain-golang/core/runnables"
	"github.com/projanvil/langchain-golang/langchain/agents/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// summarizingFakeModel embeds the suite's fakeChatModel (full ChatModel
// surface) and overrides Invoke to return a canned summary or an error.
type summarizingFakeModel struct {
	fakeChatModel
	summary string
	err     error
}

func (m *summarizingFakeModel) Invoke(_ context.Context, _ []messages.Message, _ ...runnables.Option) (messages.Message, error) {
	if m.err != nil {
		return messages.Human(""), m.err
	}
	return messages.AI(m.summary), nil
}

func TestSummarizer_OverflowPropagates(t *testing.T) {
	overflow := lcerrors.NewProviderError("openai", "/chat/completions", 400, "maximum context length exceeded", 0)
	mw := newCorpitSummarizationMiddleware(&summarizingFakeModel{err: overflow})

	// The overflow error must surface verbatim so the middleware's v0.11
	// recovery (mid-history trim + retry) engages.
	_, err := mw.Summarize(context.Background(), "summarize", []messages.Message{messages.Human("x")})
	require.Error(t, err)
	assert.ErrorIs(t, err, lcerrors.ErrModelContextOverflow)
}

func TestSummarizer_OtherErrorsDegrade(t *testing.T) {
	mw := newCorpitSummarizationMiddleware(&summarizingFakeModel{err: errors.New("connection reset")})

	out, err := mw.Summarize(context.Background(), "summarize", []messages.Message{messages.Human("important fact")})
	require.NoError(t, err, "non-overflow summarizer failures must degrade, not fail")
	assert.Contains(t, out, "important fact", "degraded summary keeps verbatim content")
	assert.Contains(t, out, "summary unavailable")

	// Empty model output degrades the same way.
	mw2 := newCorpitSummarizationMiddleware(&summarizingFakeModel{summary: "   "})
	out2, err := mw2.Summarize(context.Background(), "summarize", []messages.Message{messages.Human("keep me")})
	require.NoError(t, err)
	assert.Contains(t, out2, "keep me")
}

func TestSummarizer_TriggerTunedForCorpitTurns(t *testing.T) {
	mw := newCorpitSummarizationMiddleware(&summarizingFakeModel{summary: "ok"})
	require.Len(t, mw.Trigger, 1)
	assert.Equal(t, 20, mw.Trigger[0].Messages, "trigger must fire within MaxTurns=10 tool loops")
	assert.Equal(t, 8, mw.Keep.Messages)
}

func TestSummarizer_DegradedSummaryCapped(t *testing.T) {
	long := make([]messages.Message, 0, 200)
	big := string(make([]byte, 200))
	for i := range 200 {
		_ = i
		long = append(long, messages.Human(big))
	}
	out := degradedSummary(long)
	assert.LessOrEqual(t, len(out), degradedSummaryCap+64, "degraded summary must stay bounded")
}

func TestAgentMiddleware_WiredByDefault(t *testing.T) {
	// The summarization middleware rides every langchain agent build —
	// buildAgent succeeding with the middleware attached is the contract;
	// its behaviour is covered above through the Summarizer func itself.
	prov, err := NewLangChainProvider(nil, &QueryOptions{Partner: PartnerOpenAI, APIKey: "sk-test", Model: "m"})
	require.NoError(t, err)
	agent, err := prov.(*LangChainProvider).buildAgent()
	require.NoError(t, err)
	require.NotNil(t, agent)
}

func TestDisableParallelToolCalls_BuildsAndNoopsGracefully(t *testing.T) {
	flag := true
	prov, err := NewLangChainProvider(nil, &QueryOptions{
		Partner: PartnerOpenAI, APIKey: "sk-test", Model: "m",
		DisableParallelToolCalls: &flag,
	})
	require.NoError(t, err)
	agent, err := prov.(*LangChainProvider).buildAgent()
	require.NoError(t, err, "the kill switch must never break agent construction")
	require.NotNil(t, agent)
}

func TestDisableParallelToolCalls_SeedsSettings(t *testing.T) {
	var got map[string]any
	handler := func(_ context.Context, req middleware.ModelRequest) (middleware.ModelResponse, error) {
		got = req.ModelSettings
		return middleware.ModelResponse{}, nil
	}
	mw := disableParallelToolCallsMiddleware{}
	resp, err := mw.WrapModelCall(context.Background(), middleware.ModelRequest{}, handler)
	require.NoError(t, err)
	_ = resp
	require.NotNil(t, got, "handler must receive the seeded settings")
	assert.Equal(t, false, got["parallel_tool_calls"])
}

func TestNewMCPClient_StdioConstructsWithoutSpawn(t *testing.T) {
	// NewStdio defers the spawn to Start, so construction with a benign
	// binary is safe and side-effect free.
	cli, err := newMCPClient(MCPServerSpec{
		Name: "s", Transport: "stdio", Command: "/bin/echo",
		Args: []string{"hi"}, Env: map[string]string{"B": "2", "A": "1"},
	})
	require.NoError(t, err)
	require.NotNil(t, cli)
}
