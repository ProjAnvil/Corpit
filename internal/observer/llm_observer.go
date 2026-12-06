package observer

import (
	"sync"
	"time"
)

// LLM turn purposes: which pipeline stage issued the model call.
const (
	LLMPurposeAnswer = "answer" // the tools-enabled agent turn (draft a reply / work a task)
	LLMPurposeDecide = "decide" // the decide→answer graph's decide node (reply vs silence)
)

// LLM turn statuses, mirroring the tool statuses.
const (
	LLMStatusOK    = "ok"
	LLMStatusError = "error"
)

// LLMTurnStart is broadcast before one LLM call (answer or decide stage).
type LLMTurnStart struct {
	AgentID   string
	AgentName string
	// Purpose is LLMPurposeAnswer or LLMPurposeDecide.
	Purpose string
	At      time.Time
}

// LLMTurnEnd is broadcast after the call settles. Duration covers the whole
// provider round trip (including retries and in-turn tool loops for the
// answer stage — the per-tool slices are ToolObserver's job).
type LLMTurnEnd struct {
	AgentID   string
	AgentName string
	Purpose   string
	Status    string // LLMStatusOK | LLMStatusError
	Err       string
	Duration  time.Duration
	InputLen  int // prompt length in bytes
	// ResponseLen is the extracted answer text length (0 for decide turns,
	// whose output is a structured decision carried by EventAgentDecided).
	ResponseLen int
	At          time.Time
}

// LLMObserver is an around-aspect over LLM calls. Implementations must be
// safe for concurrent use and must never modify the observed call.
type LLMObserver interface {
	OnLLMTurnStart(start LLMTurnStart)
	OnLLMTurnEnd(end LLMTurnEnd)
}

// FuncLLMObserver adapts a pair of callbacks into an LLMObserver. Either
// callback may be nil.
type FuncLLMObserver struct {
	OnTurnStart func(LLMTurnStart)
	OnTurnEnd   func(LLMTurnEnd)
}

// OnLLMTurnStart invokes the start callback when set.
func (f FuncLLMObserver) OnLLMTurnStart(start LLMTurnStart) {
	if f.OnTurnStart != nil {
		f.OnTurnStart(start)
	}
}

// OnLLMTurnEnd invokes the end callback when set.
func (f FuncLLMObserver) OnLLMTurnEnd(end LLMTurnEnd) {
	if f.OnTurnEnd != nil {
		f.OnTurnEnd(end)
	}
}

// LLMComposite fans LLM-turn aspects out to registered observers. A nil
// *LLMComposite absorbs all calls.
type LLMComposite struct {
	mu        sync.RWMutex
	observers []LLMObserver
}

// NewLLMComposite creates an empty composite.
func NewLLMComposite() *LLMComposite {
	return &LLMComposite{}
}

// Add registers an observer. Nil observers are ignored.
func (c *LLMComposite) Add(o LLMObserver) {
	if c == nil || o == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observers = append(c.observers, o)
}

// OnLLMTurnStart broadcasts to all registered observers.
func (c *LLMComposite) OnLLMTurnStart(start LLMTurnStart) {
	if c == nil {
		return
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, o := range c.observers {
		o.OnLLMTurnStart(start)
	}
}

// OnLLMTurnEnd broadcasts to all registered observers.
func (c *LLMComposite) OnLLMTurnEnd(end LLMTurnEnd) {
	if c == nil {
		return
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, o := range c.observers {
		o.OnLLMTurnEnd(end)
	}
}

// Len reports how many observers are registered (diagnostics).
func (c *LLMComposite) Len() int {
	if c == nil {
		return 0
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.observers)
}
