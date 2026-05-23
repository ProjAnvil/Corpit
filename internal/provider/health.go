package provider

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// HealthStatus represents a provider's health state.
type HealthStatus string

const (
	HealthOK       HealthStatus = "ok"
	HealthDegraded HealthStatus = "degraded"
	HealthDown     HealthStatus = "down"
)

// HealthState captures the latest health probe result for a provider.
type HealthState struct {
	Name        string       `json:"name"`
	Status      HealthStatus `json:"status"`
	LastCheck   time.Time    `json:"last_check"`
	LastError   string       `json:"last_error,omitempty"`
	Failures    int          `json:"failures"`
	CircuitOpen bool         `json:"circuit_open"`
}

// HealthChecker periodically probes registered providers and trips a circuit
// breaker after consecutive failures.
type HealthChecker struct {
	registry         *Registry
	states           map[string]*HealthState
	probeInterval    time.Duration
	failureThreshold int
	mu               sync.RWMutex
	cancel           context.CancelFunc
	logger           *slog.Logger
}

// NewHealthChecker creates a health checker with the given probe interval.
func NewHealthChecker(reg *Registry, interval time.Duration, threshold int) *HealthChecker {
	if threshold <= 0 {
		threshold = 3
	}
	return &HealthChecker{
		registry:         reg,
		states:           make(map[string]*HealthState),
		probeInterval:    interval,
		failureThreshold: threshold,
		logger:           slog.With("component", "health_checker"),
	}
}

// Start begins periodic health probing.
func (h *HealthChecker) Start(ctx context.Context) {
	ctx, h.cancel = context.WithCancel(ctx)
	go h.loop(ctx)
}

// Stop halts the health checker.
func (h *HealthChecker) Stop() {
	if h.cancel != nil {
		h.cancel()
	}
}

// State returns the latest health state for a provider.
func (h *HealthChecker) State(name string) *HealthState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, ok := h.states[name]
	if !ok {
		return &HealthState{Name: name, Status: HealthOK}
	}
	cp := *st
	return &cp
}

// AllStates returns all known health states.
func (h *HealthChecker) AllStates() []HealthState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]HealthState, 0, len(h.states))
	for _, st := range h.states {
		out = append(out, *st)
	}
	return out
}

// IsAvailable returns true if the provider is not circuit-open.
func (h *HealthChecker) IsAvailable(name string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	st, ok := h.states[name]
	if !ok {
		return true
	}
	return !st.CircuitOpen
}

func (h *HealthChecker) loop(ctx context.Context) {
	ticker := time.NewTicker(h.probeInterval)
	defer ticker.Stop()

	// Run initial probe.
	h.probeAll(ctx)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.probeAll(ctx)
		}
	}
}

func (h *HealthChecker) probeAll(ctx context.Context) {
	h.registry.mu.RLock()
	names := make([]string, 0, len(h.registry.factories))
	for name := range h.registry.factories {
		names = append(names, name)
	}
	h.registry.mu.RUnlock()

	for _, name := range names {
		h.probeOne(ctx, name)
	}
}

func (h *HealthChecker) probeOne(ctx context.Context, name string) {
	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Try creating a provider instance with minimal options.
	prov, err := h.registry.Create(name, nil, &QueryOptions{
		SystemPrompt: "health check",
		Model:        "gpt-4o-mini", // Cheap probe model.
	})

	h.mu.Lock()
	defer h.mu.Unlock()

	st, ok := h.states[name]
	if !ok {
		st = &HealthState{Name: name}
		h.states[name] = st
	}
	st.LastCheck = time.Now()

	if err != nil {
		st.Failures++
		st.LastError = err.Error()
		if st.Failures >= h.failureThreshold {
			st.Status = HealthDown
			st.CircuitOpen = true
			h.logger.Warn("provider circuit opened", "provider", name, "failures", st.Failures)
		} else {
			st.Status = HealthDegraded
		}
		return
	}
	defer prov.Close()

	// Ping the provider to verify actual connectivity.
	if pingErr := prov.Ping(probeCtx); pingErr != nil {
		st.Failures++
		st.LastError = pingErr.Error()
		if st.Failures >= h.failureThreshold {
			st.Status = HealthDown
			st.CircuitOpen = true
			h.logger.Warn("provider circuit opened", "provider", name, "failures", st.Failures)
		} else {
			st.Status = HealthDegraded
		}
		return
	}

	st.Status = HealthOK
	st.Failures = 0
	st.CircuitOpen = false
	st.LastError = ""
}

// ProbeOnce runs a one-shot health check on the given provider names and
// returns the results. Useful for startup preflight checks.
func (h *HealthChecker) ProbeOnce(ctx context.Context, names []string) []HealthState {
	for _, name := range names {
		h.probeOne(ctx, name)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]HealthState, 0, len(names))
	for _, name := range names {
		if st, ok := h.states[name]; ok {
			out = append(out, *st)
		}
	}
	return out
}
