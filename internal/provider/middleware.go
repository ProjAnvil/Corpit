package provider

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"
)

// Compile-time interface assertions — if a new method is added to
// AIProvider or StreamingProvider, a missing implementation on a middleware
// will cause a build error here instead of a silent runtime fallback.
var (
	_ AIProvider             = (*LoggingProvider)(nil)
	_ StreamingProvider      = (*LoggingProvider)(nil)
	_ ThinkingStreamProvider = (*LoggingProvider)(nil)
	_ AIProvider             = (*MetricsProvider)(nil)
	_ StreamingProvider      = (*MetricsProvider)(nil)
	_ ThinkingStreamProvider = (*MetricsProvider)(nil)
)

// LoggingProvider wraps an AIProvider and logs every request/response interaction.
// It implements both AIProvider and StreamingProvider so that wrapping a streaming
// provider does not silently degrade to synchronous mode.
type LoggingProvider struct {
	inner  AIProvider
	logger *slog.Logger
}

// NewLoggingProvider wraps the given provider with structured logging.
func NewLoggingProvider(inner AIProvider, logger *slog.Logger) *LoggingProvider {
	return &LoggingProvider{
		inner:  inner,
		logger: logger.With("provider", inner.Name()),
	}
}

func (l *LoggingProvider) Name() string        { return l.inner.Name() }
func (l *LoggingProvider) SupportsTools() bool { return l.inner.SupportsTools() }
func (l *LoggingProvider) Close() error        { return l.inner.Close() }

// Unwrap exposes the wrapped provider so capability probes (ReplyDecider,
// future optional interfaces) see through the middleware chain instead of
// silently dropping the inner provider's capabilities.
func (l *LoggingProvider) Unwrap() AIProvider { return l.inner }

func (l *LoggingProvider) Ping(ctx context.Context) error {
	return l.inner.Ping(ctx)
}

func (l *LoggingProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	start := time.Now()

	model := ""
	if opts != nil {
		model = opts.Model
	}

	l.logger.Info("provider_request",
		"model", model,
		"prompt_len", len(prompt),
		"prompt_preview", truncate(prompt, 200),
	)

	msgs, err := l.inner.QuerySync(ctx, prompt, opts)
	elapsed := time.Since(start)

	if err != nil {
		l.logger.Error("provider_response_error",
			"model", model,
			"elapsed_ms", elapsed.Milliseconds(),
			"error", err.Error(),
		)
		return msgs, err
	}

	// Log response summary
	var textLen int
	var toolCalls []string
	var hasThinking bool
	for _, m := range msgs {
		for _, b := range m.Content {
			switch b.Type {
			case ContentText:
				textLen += len(b.Text)
			case ContentToolUse:
				toolCalls = append(toolCalls, b.ToolName)
			case ContentThinking:
				hasThinking = true
			}
		}
	}

	l.logger.Info("provider_response",
		"model", model,
		"elapsed_ms", elapsed.Milliseconds(),
		"messages", len(msgs),
		"text_len", textLen,
		"tool_calls", toolCalls,
		"has_thinking", hasThinking,
	)

	// Log detailed message content at debug level
	if l.logger.Enabled(ctx, slog.LevelDebug) {
		for i, m := range msgs {
			raw, _ := json.Marshal(m)
			l.logger.Debug("provider_response_detail",
				"index", i,
				"role", m.Role,
				"body", string(raw),
			)
		}
	}

	return msgs, nil
}

// QueryStream delegates to the inner provider's QueryStream if it supports
// streaming; otherwise it falls back to QuerySync with no streaming.
// This ensures that wrapping a StreamingProvider with LoggingProvider does
// not silently break the streaming type assertion in Runtime.ChatStream.
func (l *LoggingProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error) {
	sp, ok := l.inner.(StreamingProvider)
	if !ok {
		// Inner provider doesn't support streaming — fall back to sync.
		l.logger.Info("provider_stream_fallback", "reason", "inner provider does not implement StreamingProvider")
		msgs, err := l.QuerySync(ctx, prompt, opts)
		return msgs, err
	}

	start := time.Now()
	l.logger.Info("provider_stream_request",
		"prompt_len", len(prompt),
		"prompt_preview", truncate(prompt, 200),
	)

	msgs, err := sp.QueryStream(ctx, prompt, opts, callback)
	elapsed := time.Since(start)

	if err != nil {
		l.logger.Error("provider_stream_error",
			"elapsed_ms", elapsed.Milliseconds(),
			"error", err.Error(),
		)
		return msgs, err
	}

	l.logger.Info("provider_stream_response",
		"elapsed_ms", elapsed.Milliseconds(),
		"messages", len(msgs),
	)
	return msgs, nil
}

// QueryStreamWithBlocks preserves the ThinkingStreamProvider capability
// through the logging wrapper: tagged deltas (live thinking + text) keep
// flowing so Runtime.ChatStream's capability probe succeeds on the wrapped
// provider. Inner providers without the capability degrade to their plain
// QueryStream with every delta re-tagged as text.
func (l *LoggingProvider) QueryStreamWithBlocks(ctx context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	if tsp, ok := l.inner.(ThinkingStreamProvider); ok {
		start := time.Now()
		l.logger.Info("provider_stream_request",
			"prompt_len", len(prompt),
			"prompt_preview", truncate(prompt, 200),
		)

		msgs, err := tsp.QueryStreamWithBlocks(ctx, prompt, opts, cb)
		elapsed := time.Since(start)

		if err != nil {
			l.logger.Error("provider_stream_error",
				"elapsed_ms", elapsed.Milliseconds(),
				"error", err.Error(),
			)
			return msgs, err
		}

		l.logger.Info("provider_stream_response",
			"elapsed_ms", elapsed.Milliseconds(),
			"messages", len(msgs),
		)
		return msgs, nil
	}
	return l.QueryStream(ctx, prompt, opts, func(token string) {
		if cb != nil {
			cb(token, BlockTypeText)
		}
	})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// --- MetricsProvider ---

// MetricsProvider wraps an AIProvider and records performance metrics for every
// request. It implements both AIProvider and StreamingProvider so that wrapping
// a streaming provider does not silently degrade to synchronous mode.
type MetricsProvider struct {
	inner     AIProvider
	collector *MetricsCollector
}

// NewMetricsProvider wraps the given provider with metrics collection.
func NewMetricsProvider(inner AIProvider, collector *MetricsCollector) *MetricsProvider {
	return &MetricsProvider{
		inner:     inner,
		collector: collector,
	}
}

func (mp *MetricsProvider) Name() string        { return mp.inner.Name() }
func (mp *MetricsProvider) SupportsTools() bool { return mp.inner.SupportsTools() }
func (mp *MetricsProvider) Close() error        { return mp.inner.Close() }

// Unwrap exposes the wrapped provider so capability probes (ReplyDecider,
// future optional interfaces) see through the middleware chain instead of
// silently dropping the inner provider's capabilities.
func (mp *MetricsProvider) Unwrap() AIProvider { return mp.inner }

func (mp *MetricsProvider) Ping(ctx context.Context) error {
	return mp.inner.Ping(ctx)
}

func (mp *MetricsProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	start := time.Now()
	msgs, err := mp.inner.QuerySync(ctx, prompt, opts)
	elapsed := time.Since(start)

	tokensIn := estimateTokens(prompt)
	tokensOut := 0
	if err == nil {
		for _, m := range msgs {
			for _, b := range m.Content {
				if b.Type == ContentText {
					tokensOut += estimateTokens(b.Text)
				}
			}
		}
	}

	mp.collector.RecordRequest(mp.inner.Name(), elapsed, tokensIn, tokensOut, err)
	return msgs, err
}

// QueryStream delegates to the inner provider's QueryStream if it supports
// streaming; otherwise it falls back to QuerySync with no streaming.
func (mp *MetricsProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error) {
	sp, ok := mp.inner.(StreamingProvider)
	if !ok {
		return mp.QuerySync(ctx, prompt, opts)
	}

	start := time.Now()
	msgs, err := sp.QueryStream(ctx, prompt, opts, callback)
	elapsed := time.Since(start)

	tokensIn := estimateTokens(prompt)
	tokensOut := 0
	if err == nil {
		for _, m := range msgs {
			for _, b := range m.Content {
				if b.Type == ContentText {
					tokensOut += estimateTokens(b.Text)
				}
			}
		}
	}

	mp.collector.RecordRequest(mp.inner.Name(), elapsed, tokensIn, tokensOut, err)
	return msgs, err
}

// QueryStreamWithBlocks preserves the ThinkingStreamProvider capability
// through the metrics wrapper (same degradation contract as
// LoggingProvider.QueryStreamWithBlocks).
func (mp *MetricsProvider) QueryStreamWithBlocks(ctx context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	if tsp, ok := mp.inner.(ThinkingStreamProvider); ok {
		start := time.Now()
		msgs, err := tsp.QueryStreamWithBlocks(ctx, prompt, opts, cb)
		elapsed := time.Since(start)

		tokensIn := estimateTokens(prompt)
		tokensOut := 0
		if err == nil {
			for _, m := range msgs {
				for _, b := range m.Content {
					if b.Type == ContentText {
						tokensOut += estimateTokens(b.Text)
					}
				}
			}
		}

		mp.collector.RecordRequest(mp.inner.Name(), elapsed, tokensIn, tokensOut, err)
		return msgs, err
	}
	return mp.QueryStream(ctx, prompt, opts, func(token string) {
		if cb != nil {
			cb(token, BlockTypeText)
		}
	})
}

// estimateTokens provides a rough token estimate from text length.
// Uses ~1.3 tokens per word (4 chars per word) as a heuristic.
func estimateTokens(text string) int {
	if text == "" {
		return 0
	}
	words := len(text) / 4
	if words == 0 {
		return 1
	}
	return int(float64(words) * 1.3)
}
