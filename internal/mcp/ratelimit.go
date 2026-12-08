package mcp

import (
	"sync"
	"time"
)

// RateLimiter enforces per-agent rate limits on MCP tool calls.
type RateLimiter struct {
	mu     sync.Mutex
	limits map[string]limitConfig           // category → config
	state  map[string]map[string]*ringEntry // agentID → category → ring
}

type limitConfig struct {
	maxCalls int
	window   time.Duration
}

type ringEntry struct {
	timestamps []time.Time
}

// NewRateLimiter creates a rate limiter with default categories.
func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		limits: map[string]limitConfig{
			"message":     {maxCalls: 30, window: time.Minute},
			"room_create": {maxCalls: 10, window: time.Hour},
			"dm":          {maxCalls: 10, window: time.Minute},
			"memory":      {maxCalls: 20, window: time.Minute},
			"shell":       {maxCalls: 30, window: time.Minute},
			"default":     {maxCalls: 60, window: time.Minute},
		},
		state: make(map[string]map[string]*ringEntry),
	}
}

// Allow checks if an agent is within the rate limit for a given category.
// Returns true if the call is allowed, false if rate-limited.
func (rl *RateLimiter) Allow(agentID, category string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	cfg, ok := rl.limits[category]
	if !ok {
		cfg = rl.limits["default"]
	}

	if rl.state[agentID] == nil {
		rl.state[agentID] = make(map[string]*ringEntry)
	}
	entry, ok := rl.state[agentID][category]
	if !ok {
		entry = &ringEntry{}
		rl.state[agentID][category] = entry
	}

	now := time.Now()
	cutoff := now.Add(-cfg.window)

	// Prune expired timestamps
	valid := entry.timestamps[:0]
	for _, t := range entry.timestamps {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	entry.timestamps = valid

	if len(entry.timestamps) >= cfg.maxCalls {
		return false
	}

	entry.timestamps = append(entry.timestamps, now)
	return true
}
