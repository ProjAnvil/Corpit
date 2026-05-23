package provider

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMetricsCollector_RecordRequest_UpdatesCounters(t *testing.T) {
	mc := NewMetricsCollector()

	mc.RecordRequest("openai", 100*time.Millisecond, 50, 100, nil)
	mc.RecordRequest("openai", 200*time.Millisecond, 60, 120, nil)

	pm := mc.GetProviderMetrics("openai")
	require.NotNil(t, pm)
	assert.Equal(t, int64(2), pm.TotalRequests)
}

func TestMetricsCollector_RecordRequest_TracksErrors(t *testing.T) {
	mc := NewMetricsCollector()

	mc.RecordRequest("openai", 100*time.Millisecond, 50, 100, nil)
	mc.RecordRequest("openai", 200*time.Millisecond, 60, 120, errors.New("timeout"))
	mc.RecordRequest("openai", 150*time.Millisecond, 40, 80, errors.New("rate limit"))

	pm := mc.GetProviderMetrics("openai")
	require.NotNil(t, pm)
	assert.Equal(t, int64(3), pm.TotalRequests)
	assert.Equal(t, int64(2), pm.TotalErrors)
}

func TestMetricsCollector_RecordRequest_ComputesPercentiles(t *testing.T) {
	mc := NewMetricsCollector()

	durations := []time.Duration{
		10 * time.Millisecond,
		20 * time.Millisecond,
		30 * time.Millisecond,
		40 * time.Millisecond,
		50 * time.Millisecond,
		60 * time.Millisecond,
		70 * time.Millisecond,
		80 * time.Millisecond,
		90 * time.Millisecond,
		100 * time.Millisecond,
	}
	for _, d := range durations {
		mc.RecordRequest("openai", d, 10, 20, nil)
	}

	pm := mc.GetProviderMetrics("openai")
	require.NotNil(t, pm)

	assert.Equal(t, 55*time.Millisecond, pm.AvgResponseTime)
	assert.Equal(t, 55*time.Millisecond, pm.P50ResponseTime)
	assert.True(t, pm.P95ResponseTime >= 90*time.Millisecond, "P95 should be >= 90ms, got %v", pm.P95ResponseTime)
	assert.True(t, pm.P99ResponseTime >= 95*time.Millisecond, "P99 should be >= 95ms, got %v", pm.P99ResponseTime)
}

func TestMetricsCollector_ErrorRate_Calculated(t *testing.T) {
	tests := []struct {
		name    string
		errors  int
		total   int
		wantErr float64
	}{
		{"no errors", 0, 10, 0.0},
		{"half errors", 5, 10, 0.5},
		{"all errors", 3, 3, 1.0},
		{"no requests", 0, 0, 0.0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mc := NewMetricsCollector()
			for i := 0; i < tc.total; i++ {
				var err error
				if i < tc.errors {
					err = errors.New("fail")
				}
				mc.RecordRequest("test", 50*time.Millisecond, 10, 10, err)
			}

			if tc.total == 0 {
				assert.Nil(t, mc.GetProviderMetrics("test"))
				return
			}

			pm := mc.GetProviderMetrics("test")
			require.NotNil(t, pm)
			assert.InDelta(t, tc.wantErr, pm.ErrorRate, 0.001)
		})
	}
}

func TestMetricsCollector_TokenCounts_Tracked(t *testing.T) {
	mc := NewMetricsCollector()

	mc.RecordRequest("openai", 100*time.Millisecond, 500, 200, nil)
	mc.RecordRequest("openai", 200*time.Millisecond, 300, 150, nil)

	pm := mc.GetProviderMetrics("openai")
	require.NotNil(t, pm)
	assert.Equal(t, int64(800), pm.TotalTokensIn)
	assert.Equal(t, int64(350), pm.TotalTokensOut)
}

func TestMetricsCollector_AgentActivity_Tracked(t *testing.T) {
	mc := NewMetricsCollector()

	mc.RecordAgentActivity("agent-1", "Alice", 2*time.Second, "chat", "idle")
	mc.RecordAgentActivity("agent-1", "Alice", 3*time.Second, "work", "thinking")
	mc.RecordAgentActivity("agent-1", "Alice", 1*time.Second, "chat", "idle")

	am := mc.GetAgentMetrics("agent-1")
	require.NotNil(t, am)
	assert.Equal(t, "agent-1", am.AgentID)
	assert.Equal(t, "Alice", am.AgentName)
	assert.Equal(t, int64(2), am.TotalChats)
	assert.Equal(t, int64(1), am.TotalWorkTasks)
	assert.Equal(t, 6*time.Second, am.TotalThinkTime)
	assert.Equal(t, 2*time.Second, am.AvgThinkTime)
	assert.Equal(t, "idle", am.CurrentStatus)
	assert.False(t, am.LastActiveTime.IsZero())
}

func TestMetricsCollector_Snapshot_AggregatesAll(t *testing.T) {
	mc := NewMetricsCollector()

	mc.RecordRequest("openai", 100*time.Millisecond, 50, 100, nil)
	mc.RecordRequest("claude-api", 200*time.Millisecond, 80, 200, errors.New("fail"))
	mc.RecordAgentActivity("agent-1", "Alice", 1*time.Second, "chat", "idle")
	mc.RecordAgentActivity("agent-2", "Bob", 2*time.Second, "work", "thinking")

	snap := mc.GetSnapshot()
	assert.False(t, snap.Timestamp.IsZero())
	assert.Len(t, snap.ProviderMetrics, 2)
	assert.Len(t, snap.AgentMetrics, 2)
	require.NotNil(t, snap.SystemMetrics)
	assert.True(t, snap.SystemMetrics.Uptime > 0)

	_, hasOpenAI := snap.ProviderMetrics["openai"]
	assert.True(t, hasOpenAI)
	_, hasClaude := snap.ProviderMetrics["claude-api"]
	assert.True(t, hasClaude)

	_, hasAgent1 := snap.AgentMetrics["agent-1"]
	assert.True(t, hasAgent1)
	_, hasAgent2 := snap.AgentMetrics["agent-2"]
	assert.True(t, hasAgent2)
}

func TestMetricsCollector_GetProviderMetrics_NotFound(t *testing.T) {
	mc := NewMetricsCollector()
	assert.Nil(t, mc.GetProviderMetrics("nonexistent"))
}

func TestMetricsCollector_GetAgentMetrics_NotFound(t *testing.T) {
	mc := NewMetricsCollector()
	assert.Nil(t, mc.GetAgentMetrics("nonexistent"))
}

func TestRollingWindow_Percentile(t *testing.T) {
	tests := []struct {
		name       string
		times      []time.Duration
		percentile float64
		want       time.Duration
	}{
		{
			name:       "empty window returns zero",
			times:      nil,
			percentile: 0.50,
			want:       0,
		},
		{
			name:       "single element P50",
			times:      []time.Duration{100 * time.Millisecond},
			percentile: 0.50,
			want:       100 * time.Millisecond,
		},
		{
			name:       "single element P99",
			times:      []time.Duration{100 * time.Millisecond},
			percentile: 0.99,
			want:       100 * time.Millisecond,
		},
		{
			name:       "even count P50",
			times:      []time.Duration{10, 20, 30, 40},
			percentile: 0.50,
			want:       25,
		},
		{
			name:       "odd count P50",
			times:      []time.Duration{10, 20, 30},
			percentile: 0.50,
			want:       20,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rw := &rollingWindow{capacity: 1000}
			for _, d := range tc.times {
				rw.add(d)
			}

			rw.mu.Lock()
			got := rw.percentile(tc.percentile)
			rw.mu.Unlock()
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestRollingWindow_Eviction(t *testing.T) {
	rw := &rollingWindow{capacity: 5}

	for i := 0; i < 10; i++ {
		rw.add(time.Duration(i+1) * time.Millisecond)
	}

	rw.mu.Lock()
	assert.Len(t, rw.times, 5)
	assert.Equal(t, 6*time.Millisecond, rw.times[0])
	assert.Equal(t, 10*time.Millisecond, rw.times[4])
	rw.mu.Unlock()
}

func TestRollingWindow_Average(t *testing.T) {
	tests := []struct {
		name  string
		times []time.Duration
		want  time.Duration
	}{
		{"empty", nil, 0},
		{"single", []time.Duration{100 * time.Millisecond}, 100 * time.Millisecond},
		{"three values", []time.Duration{100 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond}, 200 * time.Millisecond},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rw := &rollingWindow{capacity: 1000}
			for _, d := range tc.times {
				rw.add(d)
			}

			rw.mu.Lock()
			got := rw.average()
			rw.mu.Unlock()
			assert.Equal(t, tc.want, got)
		})
	}
}
