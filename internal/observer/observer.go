// Package observer defines injectable trace aspects (AOP-style around
// advice) for component lifecycle points. Components keep ownership of
// their interception concerns (permissions, rate limiting, execution) and
// only broadcast observation data through these interfaces — an observer
// must never modify the observed call.
//
// The package is deliberately dependency-free so engine, mcp, api, and the
// eval harness can all import it without cycles.
package observer

import (
	"sync"
	"time"
)

// Tool-call lifecycle statuses. They mirror the statuses mcp's logToolEvent
// already emits, so slog lines and aspect events stay comparable.
const (
	ToolStatusOK               = "ok"
	ToolStatusError            = "error"
	ToolStatusPermissionDenied = "permission_denied"
	ToolStatusRateLimited      = "rate_limited"
	// ToolStatusIdempotentReplay marks a call served from the idempotency
	// result cache. No tool executes, so it is not an error and carries no
	// execution latency.
	ToolStatusIdempotentReplay = "idempotent_replay"
)

// ToolCallStart is broadcast before a tool invocation is attempted. It fires
// ahead of permission checks so observers see every attempted call, not only
// the ones that reach execution.
type ToolCallStart struct {
	CorpID    string
	AgentID   string
	AgentName string
	Tool      string
	// Args is the redacted copy of the call arguments (sensitive keys are
	// replaced with "[REDACTED]" by the emitting component). Consumers may
	// fan these out to arbitrary sinks and must not need the raw values.
	Args map[string]any
	At   time.Time
}

// ToolCallEnd is broadcast after the invocation settles — success, handler
// error, permission denial, or rate-limit rejection.
type ToolCallEnd struct {
	CorpID    string
	AgentID   string
	AgentName string
	Tool      string
	Args      map[string]any // redacted copy, see ToolCallStart.Args
	// Status is one of the ToolStatus* constants.
	Status string
	// Result is the wrapped production result on ok (what the agent sees),
	// nil for every other status.
	Result map[string]any
	// Err is the handler error text on error, "" otherwise.
	Err string
	// Duration is the time spent inside the tool handler. Pre-execution
	// rejections (permission_denied, rate_limited) report 0.
	Duration time.Duration
	At       time.Time
}

// ToolObserver is an around-aspect over tool invocations. OnToolStart fires
// before interception; OnToolEnd fires exactly once per started call with
// the settled outcome. Implementations must be safe for concurrent use.
type ToolObserver interface {
	OnToolStart(start ToolCallStart)
	OnToolEnd(end ToolCallEnd)
}

// FuncObserver adapts a pair of callbacks into a ToolObserver. Either
// callback may be nil.
type FuncObserver struct {
	OnStart func(ToolCallStart)
	OnEnd   func(ToolCallEnd)
}

// OnToolStart invokes the start callback when set.
func (f FuncObserver) OnToolStart(start ToolCallStart) {
	if f.OnStart != nil {
		f.OnStart(start)
	}
}

// OnToolEnd invokes the end callback when set.
func (f FuncObserver) OnToolEnd(end ToolCallEnd) {
	if f.OnEnd != nil {
		f.OnEnd(end)
	}
}

// Composite fans aspects out to every registered observer. A nil *Composite
// is valid and absorbs all calls, so components can emit without nil checks.
type Composite struct {
	mu        sync.RWMutex
	observers []ToolObserver
}

// NewComposite creates an empty composite.
func NewComposite() *Composite {
	return &Composite{}
}

// Add registers an observer. Nil observers are ignored.
func (c *Composite) Add(o ToolObserver) {
	if c == nil || o == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observers = append(c.observers, o)
}

// OnToolStart broadcasts to all registered observers.
func (c *Composite) OnToolStart(start ToolCallStart) {
	if c == nil {
		return
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, o := range c.observers {
		o.OnToolStart(start)
	}
}

// OnToolEnd broadcasts to all registered observers.
func (c *Composite) OnToolEnd(end ToolCallEnd) {
	if c == nil {
		return
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, o := range c.observers {
		o.OnToolEnd(end)
	}
}

// Len reports how many observers are registered (diagnostics).
func (c *Composite) Len() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.observers)
}
