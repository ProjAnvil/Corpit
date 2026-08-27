package provider

import (
	"sort"
	"sync"
	"time"
)

// ProviderMetrics tracks performance for a single AI provider.
type ProviderMetrics struct {
	Name            string        `json:"name"`
	TotalRequests   int64         `json:"total_requests"`
	TotalErrors     int64         `json:"total_errors"`
	ErrorRate       float64       `json:"error_rate"`
	AvgResponseTime time.Duration `json:"avg_response_time_ms"`
	P50ResponseTime time.Duration `json:"p50_response_time_ms"`
	P95ResponseTime time.Duration `json:"p95_response_time_ms"`
	P99ResponseTime time.Duration `json:"p99_response_time_ms"`
	TotalTokensIn   int64         `json:"total_tokens_in"`
	TotalTokensOut  int64         `json:"total_tokens_out"`
	LastRequestTime time.Time     `json:"last_request_time"`
}

// AgentMetrics tracks utilization for a single agent.
type AgentMetrics struct {
	AgentID        string        `json:"agent_id"`
	AgentName      string        `json:"agent_name"`
	TotalChats     int64         `json:"total_chats"`
	TotalWorkTasks int64         `json:"total_work_tasks"`
	TotalThinkTime time.Duration `json:"total_think_time_ms"`
	AvgThinkTime   time.Duration `json:"avg_think_time_ms"`
	LastActiveTime time.Time     `json:"last_active_time"`
	CurrentStatus  string        `json:"current_status"`
}

// SystemMetrics captures overall system health.
type SystemMetrics struct {
	ActiveSchedulers int           `json:"active_schedulers"`
	TotalMessages    int64         `json:"total_messages"`
	TotalTasks       int64         `json:"total_tasks"`
	Uptime           time.Duration `json:"uptime_ms"`
}

// MetricsSnapshot is a point-in-time view of all metrics.
type MetricsSnapshot struct {
	Timestamp       time.Time                   `json:"timestamp"`
	ProviderMetrics map[string]*ProviderMetrics `json:"provider_metrics"`
	AgentMetrics    map[string]*AgentMetrics    `json:"agent_metrics"`
	SystemMetrics   *SystemMetrics              `json:"system_metrics"`
}

// MetricsCollector collects and aggregates provider performance metrics.
type MetricsCollector struct {
	providerTimings map[string]*rollingWindow
	providerTotal   map[string]int64
	providerErrors  map[string]int64
	providerTokens  map[string]*tokenCount
	agentActivity   map[string]*AgentMetrics
	startTime       time.Time
	mu              sync.RWMutex
}

type rollingWindow struct {
	times    []time.Duration
	capacity int
	mu       sync.Mutex
}

type tokenCount struct {
	in  int64
	out int64
}

// NewMetricsCollector creates a new MetricsCollector with rolling window capacity
// of 1000 entries per provider.
func NewMetricsCollector() *MetricsCollector {
	return &MetricsCollector{
		providerTimings: make(map[string]*rollingWindow),
		providerTotal:   make(map[string]int64),
		providerErrors:  make(map[string]int64),
		providerTokens:  make(map[string]*tokenCount),
		agentActivity:   make(map[string]*AgentMetrics),
		startTime:       time.Now(),
	}
}

// RecordRequest records a single provider request with timing and token usage.
func (mc *MetricsCollector) RecordRequest(providerName string, duration time.Duration, tokensIn, tokensOut int, err error) {
	mc.mu.Lock()

	window, ok := mc.providerTimings[providerName]
	if !ok {
		window = &rollingWindow{capacity: 1000}
		mc.providerTimings[providerName] = window
	}

	tokens, ok := mc.providerTokens[providerName]
	if !ok {
		tokens = &tokenCount{}
		mc.providerTokens[providerName] = tokens
	}

	mc.providerTotal[providerName]++
	tokens.in += int64(tokensIn)
	tokens.out += int64(tokensOut)

	if err != nil {
		mc.providerErrors[providerName]++
	}

	mc.mu.Unlock()

	window.add(duration)
}

// RecordAgentActivity records an agent activity event with timing information.
func (mc *MetricsCollector) RecordAgentActivity(agentID, agentName string, duration time.Duration, activityType string, status string) {
	mc.mu.Lock()
	defer mc.mu.Unlock()

	m, ok := mc.agentActivity[agentID]
	if !ok {
		m = &AgentMetrics{
			AgentID:   agentID,
			AgentName: agentName,
		}
		mc.agentActivity[agentID] = m
	}

	switch activityType {
	case "chat":
		m.TotalChats++
	case "work":
		m.TotalWorkTasks++
	}

	m.TotalThinkTime += duration
	totalActivities := m.TotalChats + m.TotalWorkTasks
	if totalActivities > 0 {
		m.AvgThinkTime = time.Duration(int64(m.TotalThinkTime) / totalActivities)
	}
	m.LastActiveTime = time.Now()
	m.CurrentStatus = status
}

// GetSnapshot returns a point-in-time view of all collected metrics.
func (mc *MetricsCollector) GetSnapshot() *MetricsSnapshot {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	providerMetrics := make(map[string]*ProviderMetrics, len(mc.providerTimings))
	for name, window := range mc.providerTimings {
		window.mu.Lock()
		total := mc.providerTotal[name]
		errors := mc.providerErrors[name]
		tokens := mc.providerTokens[name]

		pm := &ProviderMetrics{
			Name:            name,
			TotalRequests:   total,
			TotalErrors:     errors,
			ErrorRate:       errorRate(total, errors),
			AvgResponseTime: window.average(),
			P50ResponseTime: window.percentile(0.50),
			P95ResponseTime: window.percentile(0.95),
			P99ResponseTime: window.percentile(0.99),
		}
		if tokens != nil {
			pm.TotalTokensIn = tokens.in
			pm.TotalTokensOut = tokens.out
		}
		providerMetrics[name] = pm
		window.mu.Unlock()
	}

	agentMetrics := make(map[string]*AgentMetrics, len(mc.agentActivity))
	for id, am := range mc.agentActivity {
		cp := *am
		agentMetrics[id] = &cp
	}

	return &MetricsSnapshot{
		Timestamp:       time.Now(),
		ProviderMetrics: providerMetrics,
		AgentMetrics:    agentMetrics,
		SystemMetrics: &SystemMetrics{
			Uptime: time.Since(mc.startTime),
		},
	}
}

// GetProviderMetrics returns metrics for a specific provider.
func (mc *MetricsCollector) GetProviderMetrics(providerName string) *ProviderMetrics {
	mc.mu.RLock()
	window, ok := mc.providerTimings[providerName]
	if !ok {
		mc.mu.RUnlock()
		return nil
	}
	total := mc.providerTotal[providerName]
	errors := mc.providerErrors[providerName]
	tokens := mc.providerTokens[providerName]
	mc.mu.RUnlock()

	window.mu.Lock()
	defer window.mu.Unlock()

	pm := &ProviderMetrics{
		Name:            providerName,
		TotalRequests:   total,
		TotalErrors:     errors,
		ErrorRate:       errorRate(total, errors),
		AvgResponseTime: window.average(),
		P50ResponseTime: window.percentile(0.50),
		P95ResponseTime: window.percentile(0.95),
		P99ResponseTime: window.percentile(0.99),
	}
	if tokens != nil {
		pm.TotalTokensIn = tokens.in
		pm.TotalTokensOut = tokens.out
	}
	return pm
}

// GetAgentMetrics returns metrics for a specific agent.
func (mc *MetricsCollector) GetAgentMetrics(agentID string) *AgentMetrics {
	mc.mu.RLock()
	defer mc.mu.RUnlock()

	am, ok := mc.agentActivity[agentID]
	if !ok {
		return nil
	}
	cp := *am
	return &cp
}

// StartTime returns the time when the collector was created.
func (mc *MetricsCollector) StartTime() time.Time {
	return mc.startTime
}

func errorRate(total, errors int64) float64 {
	if total == 0 {
		return 0
	}
	return float64(errors) / float64(total)
}

// --- rollingWindow ---

func (rw *rollingWindow) add(d time.Duration) {
	rw.mu.Lock()
	defer rw.mu.Unlock()

	rw.times = append(rw.times, d)
	if len(rw.times) > rw.capacity {
		rw.times = rw.times[len(rw.times)-rw.capacity:]
	}
}

func (rw *rollingWindow) percentile(p float64) time.Duration {
	n := len(rw.times)
	if n == 0 {
		return 0
	}

	sorted := make([]time.Duration, n)
	copy(sorted, rw.times)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	idx := float64(n-1) * p
	lo := int(idx)
	hi := lo + 1
	if hi >= n {
		return sorted[n-1]
	}
	frac := idx - float64(lo)
	return time.Duration(float64(sorted[lo]) + frac*float64(sorted[hi]-sorted[lo]))
}

func (rw *rollingWindow) average() time.Duration {
	if len(rw.times) == 0 {
		return 0
	}
	var sum time.Duration
	for _, d := range rw.times {
		sum += d
	}
	return sum / time.Duration(len(rw.times))
}
