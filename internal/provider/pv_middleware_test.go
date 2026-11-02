package provider

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pvStubProvider is an AIProvider-only stub (no QueryStream), used to verify
// the middleware streaming fallback paths.
type pvStubProvider struct {
	name       string
	tools      bool
	syncMsgs   []ProviderMessage
	syncErr    error
	pingErr    error
	closeErr   error
	syncCalls  int
	lastPrompt string
	lastOpts   *QueryOptions
}

func (p *pvStubProvider) Name() string        { return p.name }
func (p *pvStubProvider) SupportsTools() bool { return p.tools }
func (p *pvStubProvider) Close() error        { return p.closeErr }

func (p *pvStubProvider) Ping(_ context.Context) error { return p.pingErr }

func (p *pvStubProvider) QuerySync(_ context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	p.syncCalls++
	p.lastPrompt = prompt
	p.lastOpts = opts
	return p.syncMsgs, p.syncErr
}

// pvStreamStub extends pvStubProvider with QueryStream support.
type pvStreamStub struct {
	pvStubProvider
	streamMsgs  []ProviderMessage
	streamErr   error
	streamCalls int
	lastCB      StreamCallback
}

func (s *pvStreamStub) QueryStream(_ context.Context, prompt string, opts *QueryOptions, cb StreamCallback) ([]ProviderMessage, error) {
	s.streamCalls++
	s.lastPrompt = prompt
	s.lastOpts = opts
	s.lastCB = cb
	return s.streamMsgs, s.streamErr
}

var (
	_ AIProvider        = (*pvStubProvider)(nil)
	_ AIProvider        = (*pvStreamStub)(nil)
	_ StreamingProvider = (*pvStreamStub)(nil)
)

func pvDiscardLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: level}))
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		in   string
		n    int
		want string
	}{
		{"short", 200, "short"},
		{"exactly200chars!!", 8, "exactly2..."},
		{"12345678", 8, "12345678"},
		{"", 10, ""},
	}
	for _, tt := range tests {
		got := truncate(tt.in, tt.n)
		assert.Equal(t, tt.want, got, "truncate(%q,%d)", tt.in, tt.n)
	}
}

func TestEstimateTokens(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"", 0},
		{"abc", 1},                     // <4 chars → 0 words → clamp to 1
		{"abcd", 1},                    // 1 word × 1.3 = 1.3 → 1
		{"abcdefgh", 2},                // 2 words × 1.3 = 2.6 → 2
		{string(make([]byte, 40)), 13}, // 10 words × 1.3
	}
	for _, tt := range tests {
		got := estimateTokens(tt.text)
		assert.Equal(t, tt.want, got, "estimateTokens(%q)", tt.text)
	}
}

func TestLoggingProvider_Delegation(t *testing.T) {
	inner := &pvStubProvider{name: "pv-inner", tools: true, pingErr: nil}
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	assert.Equal(t, "pv-inner", lp.Name())
	assert.True(t, lp.SupportsTools())
	require.NoError(t, lp.Close())
	require.NoError(t, lp.Ping(context.Background()))

	inner.pingErr = errors.New("pv: ping fail")
	assert.ErrorIs(t, lp.Ping(context.Background()), inner.pingErr)

	inner.closeErr = errors.New("pv: close fail")
	assert.ErrorIs(t, lp.Close(), inner.closeErr)
}

func TestLoggingProvider_QuerySync_Success(t *testing.T) {
	inner := &pvStubProvider{
		name:  "pv-inner",
		tools: false,
		syncMsgs: []ProviderMessage{
			{
				Role: RoleAssistant,
				Content: []ContentBlock{
					{Type: ContentText, Text: "hello world"},
					{Type: ContentToolUse, ToolName: "pv_tool"},
					{Type: ContentThinking, Text: "hmm"},
				},
			},
		},
	}
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	msgs, err := lp.QuerySync(context.Background(), "hi there", &QueryOptions{Model: "pv-model"})
	require.NoError(t, err)
	assert.Equal(t, inner.syncMsgs, msgs)
	assert.Equal(t, 1, inner.syncCalls)
	assert.Equal(t, "hi there", inner.lastPrompt)
	assert.Equal(t, "pv-model", inner.lastOpts.Model)
}

func TestLoggingProvider_QuerySync_NilOpts_DebugDetail(t *testing.T) {
	inner := &pvStubProvider{
		name:     "pv-inner",
		syncMsgs: []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{{Type: ContentText, Text: "ok"}}}},
	}
	// Debug-level logger exercises the provider_response_detail branch.
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelDebug))

	msgs, err := lp.QuerySync(context.Background(), "q", nil)
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Nil(t, inner.lastOpts, "nil opts must be forwarded as nil")
}

func TestLoggingProvider_QuerySync_Error(t *testing.T) {
	innerErr := errors.New("pv: upstream boom")
	inner := &pvStubProvider{
		name:     "pv-inner",
		syncMsgs: []ProviderMessage{{Role: RoleAssistant}},
		syncErr:  innerErr,
	}
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	msgs, err := lp.QuerySync(context.Background(), "q", &QueryOptions{})
	assert.ErrorIs(t, err, innerErr)
	assert.Len(t, msgs, 1, "partial messages must be returned with the error")
}

func TestLoggingProvider_QueryStream_FallbackToSync(t *testing.T) {
	// pvStubProvider does NOT implement StreamingProvider.
	inner := &pvStubProvider{
		name:     "pv-inner",
		syncMsgs: []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{{Type: ContentText, Text: "synced"}}}},
	}
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	msgs, err := lp.QueryStream(context.Background(), "hi", nil, func(string) {})
	require.NoError(t, err)
	assert.Equal(t, "synced", msgs[0].Content[0].Text)
	assert.Equal(t, 1, inner.syncCalls, "fallback must delegate to QuerySync")
}

func TestLoggingProvider_QueryStream_DelegatesToStream(t *testing.T) {
	inner := &pvStreamStub{}
	inner.name = "pv-inner"
	inner.streamMsgs = []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{{Type: ContentText, Text: "streamed"}}}}
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	var tokens []string
	msgs, err := lp.QueryStream(context.Background(), "hi", &QueryOptions{Model: "m"}, func(tok string) { tokens = append(tokens, tok) })
	require.NoError(t, err)
	assert.Equal(t, "streamed", msgs[0].Content[0].Text)
	assert.Equal(t, 1, inner.streamCalls)
	require.NotNil(t, inner.lastCB, "callback must be forwarded")
	inner.lastCB("tok")
	assert.Equal(t, []string{"tok"}, tokens)
}

func TestLoggingProvider_QueryStream_StreamError(t *testing.T) {
	streamErr := errors.New("pv: stream boom")
	inner := &pvStreamStub{}
	inner.name = "pv-inner"
	inner.streamErr = streamErr
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	msgs, err := lp.QueryStream(context.Background(), "hi", nil, nil)
	assert.ErrorIs(t, err, streamErr)
	assert.Nil(t, msgs)
}

func TestMetricsProvider_Delegation(t *testing.T) {
	inner := &pvStubProvider{name: "pv-inner", tools: true}
	mp := NewMetricsProvider(inner, NewMetricsCollector())

	assert.Equal(t, "pv-inner", mp.Name())
	assert.True(t, mp.SupportsTools())
	require.NoError(t, mp.Close())
	require.NoError(t, mp.Ping(context.Background()))

	inner.pingErr = errors.New("pv: ping fail")
	assert.ErrorIs(t, mp.Ping(context.Background()), inner.pingErr)
}

func TestMetricsProvider_QuerySync_RecordsMetrics(t *testing.T) {
	inner := &pvStubProvider{
		name: "pv-inner",
		syncMsgs: []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{
			{Type: ContentText, Text: "0123456789abcdef"}, // 16 chars → 4 words → 5 tokens
		}}},
	}
	coll := NewMetricsCollector()
	mp := NewMetricsProvider(inner, coll)

	msgs, err := mp.QuerySync(context.Background(), "0123456789abcdef", nil) // 5 tokens in
	require.NoError(t, err)
	assert.Len(t, msgs, 1)

	snap := coll.GetSnapshot()
	pm := snap.ProviderMetrics["pv-inner"]
	require.NotNil(t, pm)
	assert.Equal(t, int64(1), pm.TotalRequests)
	assert.Equal(t, int64(0), pm.TotalErrors)
	assert.Equal(t, int64(5), pm.TotalTokensIn)
	assert.Equal(t, int64(5), pm.TotalTokensOut)
}

func TestMetricsProvider_QuerySync_ErrorCounted(t *testing.T) {
	inner := &pvStubProvider{name: "pv-inner", syncErr: errors.New("pv: fail")}
	coll := NewMetricsCollector()
	mp := NewMetricsProvider(inner, coll)

	_, err := mp.QuerySync(context.Background(), "q", nil)
	require.Error(t, err)

	pm := coll.GetProviderMetrics("pv-inner")
	require.NotNil(t, pm)
	assert.Equal(t, int64(1), pm.TotalRequests)
	assert.Equal(t, int64(1), pm.TotalErrors)
	assert.InDelta(t, 1.0, pm.ErrorRate, 1e-9)
	assert.Equal(t, int64(1), pm.TotalTokensIn, "input tokens are still estimated on error")
	assert.Zero(t, pm.TotalTokensOut, "error responses must not count output tokens")
}

func TestMetricsProvider_QueryStream_RecordsMetrics(t *testing.T) {
	inner := &pvStreamStub{}
	inner.name = "pv-inner"
	inner.streamMsgs = []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{
		{Type: ContentText, Text: "0123456789abcdef"},
	}}}
	coll := NewMetricsCollector()
	mp := NewMetricsProvider(inner, coll)

	var tokens []string
	msgs, err := mp.QueryStream(context.Background(), "0123456789abcdef", nil, func(tok string) { tokens = append(tokens, tok) })
	require.NoError(t, err)
	assert.Len(t, msgs, 1)

	pm := coll.GetProviderMetrics("pv-inner")
	require.NotNil(t, pm)
	assert.Equal(t, int64(1), pm.TotalRequests)
	assert.Equal(t, int64(0), pm.TotalErrors)
	assert.Equal(t, int64(5), pm.TotalTokensIn)
	assert.Equal(t, int64(5), pm.TotalTokensOut)
}

func TestMetricsProvider_QueryStream_FallbackToSync(t *testing.T) {
	inner := &pvStubProvider{
		name:     "pv-inner",
		syncMsgs: []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{{Type: ContentText, Text: "via-sync"}}}},
	}
	coll := NewMetricsCollector()
	mp := NewMetricsProvider(inner, coll)

	msgs, err := mp.QueryStream(context.Background(), "hi", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "via-sync", msgs[0].Content[0].Text)
	assert.Equal(t, 1, inner.syncCalls, "fallback must delegate to QuerySync")

	pm := coll.GetProviderMetrics("pv-inner")
	require.NotNil(t, pm, "fallback path must still record metrics")
	assert.Equal(t, int64(1), pm.TotalRequests)
}

func TestMetricsProvider_QueryStream_StreamErrorCounted(t *testing.T) {
	inner := &pvStreamStub{}
	inner.name = "pv-inner"
	inner.streamErr = errors.New("pv: stream fail")
	coll := NewMetricsCollector()
	mp := NewMetricsProvider(inner, coll)

	_, err := mp.QueryStream(context.Background(), "q", nil, nil)
	require.Error(t, err)

	pm := coll.GetProviderMetrics("pv-inner")
	require.NotNil(t, pm)
	assert.Equal(t, int64(1), pm.TotalErrors)
}

func TestMetricsCollector_StartTime_AndErrorRateZero(t *testing.T) {
	before := time.Now()
	coll := NewMetricsCollector()
	assert.False(t, coll.StartTime().Before(before))
	assert.False(t, coll.StartTime().After(time.Now()))

	// errorRate with zero denominator must not divide by zero.
	assert.Zero(t, errorRate(0, 3))
	assert.InDelta(t, 0.5, errorRate(4, 2), 1e-9)
}

// pvThinkingStub extends pvStreamStub with the tagged-delta stream.
type pvThinkingStub struct {
	pvStreamStub
	blocksMsgs   []ProviderMessage
	blocksErr    error
	blocksCalls  int
	lastBlocksCB BlockStreamCallback
}

func (s *pvThinkingStub) QueryStreamWithBlocks(_ context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	s.blocksCalls++
	s.lastPrompt = prompt
	s.lastOpts = opts
	s.lastBlocksCB = cb
	return s.blocksMsgs, s.blocksErr
}

var _ ThinkingStreamProvider = (*pvThinkingStub)(nil)

// TestLoggingProvider_ImplementsThinkingStream verifies the logging wrapper
// preserves the ThinkingStreamProvider capability (Runtime.ChatStream probes
// the wrapped provider; dropping the interface would silently lose live
// thinking deltas) and delegates QueryStreamWithBlocks to the inner provider.
func TestLoggingProvider_ImplementsThinkingStream(t *testing.T) {
	inner := &pvThinkingStub{}
	inner.blocksMsgs = []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{{Type: ContentText, Text: "hi"}}}}
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	tsp, ok := any(lp).(ThinkingStreamProvider)
	require.True(t, ok, "LoggingProvider must preserve ThinkingStreamProvider")

	msgs, err := tsp.QueryStreamWithBlocks(context.Background(), "p", nil, func(string, string) {})
	require.NoError(t, err)
	assert.Equal(t, inner.blocksMsgs, msgs)
	assert.Equal(t, 1, inner.blocksCalls)
	assert.NotNil(t, inner.lastBlocksCB, "callback must be passed through")
}

// TestLoggingProvider_ThinkingStream_TextOnlyInner degrades to the inner
// provider's plain QueryStream when it has no tagged-delta support: deltas
// are re-tagged as text blocks so the block callback contract still holds.
func TestLoggingProvider_ThinkingStream_TextOnlyInner(t *testing.T) {
	inner := &pvStreamStub{}
	inner.streamMsgs = []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{{Type: ContentText, Text: "hi"}}}}
	lp := NewLoggingProvider(inner, pvDiscardLogger(slog.LevelInfo))

	tsp, ok := any(lp).(ThinkingStreamProvider)
	require.True(t, ok, "LoggingProvider always implements ThinkingStreamProvider")

	var saw []string
	var sawTypes []string
	msgs, err := tsp.QueryStreamWithBlocks(context.Background(), "p", nil, func(delta string, blockType string) {
		saw = append(saw, delta)
		sawTypes = append(sawTypes, blockType)
	})
	require.NoError(t, err)
	assert.Equal(t, inner.streamMsgs, msgs)
	assert.Equal(t, 1, inner.streamCalls, "inner QueryStream must serve the block stream")
	assert.Empty(t, saw, "no deltas expected (stub invokes none)")
	assert.Empty(t, sawTypes)
}

// TestMetricsProvider_ImplementsThinkingStream mirrors the logging-wrapper
// checks for the metrics wrapper: capability preserved, delegation intact.
func TestMetricsProvider_ImplementsThinkingStream(t *testing.T) {
	inner := &pvThinkingStub{}
	inner.blocksMsgs = []ProviderMessage{{Role: RoleAssistant, Content: []ContentBlock{{Type: ContentText, Text: "hi"}}}}
	mp := NewMetricsProvider(inner, NewMetricsCollector())

	tsp, ok := any(mp).(ThinkingStreamProvider)
	require.True(t, ok, "MetricsProvider must preserve ThinkingStreamProvider")

	msgs, err := tsp.QueryStreamWithBlocks(context.Background(), "p", nil, func(string, string) {})
	require.NoError(t, err)
	assert.Equal(t, inner.blocksMsgs, msgs)
	assert.Equal(t, 1, inner.blocksCalls)
}
