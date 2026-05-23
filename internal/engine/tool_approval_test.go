package engine_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTestApprovalManager creates a ToolApprovalManager with a short timeout for tests.
func newTestApprovalManager(t *testing.T) (*engine.ToolApprovalManager, *engine.EventBus) {
	t.Helper()
	eb := engine.NewEventBus()
	m := engine.NewToolApprovalManager(eb)
	m.SetTimeout(500 * time.Millisecond) // short timeout for tests
	return m, eb
}

// ---------------------------------------------------------------------------
// Construction
// ---------------------------------------------------------------------------

func TestNewToolApprovalManager(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	assert.NotNil(t, m)
	assert.Empty(t, m.ListPending())
	assert.Empty(t, m.ListSessionRules())
}

// ---------------------------------------------------------------------------
// Allow / Deny one-shot decisions
// ---------------------------------------------------------------------------

func TestRequestApproval_AllowOnce(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", map[string]any{"command": "ls"})
		done <- resp
	}()

	// Wait for the pending approval to appear.
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	require.Len(t, pending, 1)
	assert.Equal(t, "agent-1", pending[0].AgentID)
	assert.Equal(t, "Alice", pending[0].AgentName)
	assert.Equal(t, "Bash", pending[0].ToolName)

	err := m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAllow})
	require.NoError(t, err)

	resp := <-done
	assert.Equal(t, engine.DecisionAllow, resp.Decision)
	assert.Empty(t, m.ListPending(), "pending should be empty after resolve")
	assert.Empty(t, m.ListSessionRules(), "no session rule for one-shot allow")
}

func TestRequestApproval_DenyOnce(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Write", map[string]any{"path": "/etc/passwd"})
		done <- resp
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	err := m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny, Message: "too risky"})
	require.NoError(t, err)

	resp := <-done
	assert.Equal(t, engine.DecisionDeny, resp.Decision)
	assert.Equal(t, "too risky", resp.Message)
	assert.Empty(t, m.ListSessionRules())
}

// ---------------------------------------------------------------------------
// Always Allow / Always Deny → session rules
// ---------------------------------------------------------------------------

func TestRequestApproval_AlwaysAllow_CreatesSessionRule(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", map[string]any{"command": "npm test"})
		done <- resp
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	err := m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow})
	require.NoError(t, err)

	resp := <-done
	assert.Equal(t, engine.DecisionAlwaysAllow, resp.Decision)

	// Session rule should be created.
	rules := m.ListSessionRules()
	require.Len(t, rules, 1)
	assert.Equal(t, "Bash", rules[0].ToolName)
	assert.Equal(t, engine.DecisionAlwaysAllow, rules[0].Decision)
	assert.Equal(t, "agent-1", rules[0].AgentID)
}

func TestRequestApproval_AlwaysDeny_CreatesSessionRule(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Write", nil)
		done <- resp
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	err := m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysDeny})
	require.NoError(t, err)

	<-done

	rules := m.ListSessionRules()
	require.Len(t, rules, 1)
	assert.Equal(t, engine.DecisionAlwaysDeny, rules[0].Decision)
}

// ---------------------------------------------------------------------------
// Session rules → auto-resolve without blocking
// ---------------------------------------------------------------------------

func TestRequestApproval_SessionRuleAutoAllow(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	// First: create a session rule via AlwaysAllow.
	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", nil)
		done <- resp
	}()
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)
	pending := m.ListPending()
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow}))
	<-done

	// Second: same tool should auto-resolve immediately (no pending).
	start := time.Now()
	resp := m.RequestApproval("agent-1", "Alice", "Bash", map[string]any{"command": "go test"})
	elapsed := time.Since(start)

	assert.Equal(t, engine.DecisionAlwaysAllow, resp.Decision)
	assert.Less(t, elapsed, 50*time.Millisecond, "should resolve instantly via session rule")
	assert.Empty(t, m.ListPending())
}

func TestRequestApproval_SessionRuleAutoDeny(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	// Create always_deny rule.
	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Write", nil)
		done <- resp
	}()
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)
	pending := m.ListPending()
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysDeny}))
	<-done

	// Same tool should auto-deny.
	resp := m.RequestApproval("agent-1", "Alice", "Write", nil)
	assert.Equal(t, engine.DecisionAlwaysDeny, resp.Decision)
}

// ---------------------------------------------------------------------------
// Session rule agent scoping
// ---------------------------------------------------------------------------

func TestSessionRule_AgentScope(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	// AlwaysAllow Bash for agent-1 only.
	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", nil)
		done <- resp
	}()
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)
	pending := m.ListPending()
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow}))
	<-done

	// agent-1: auto-allow.
	resp := m.RequestApproval("agent-1", "Alice", "Bash", nil)
	assert.Equal(t, engine.DecisionAlwaysAllow, resp.Decision)

	// agent-2: should NOT match, must block → will timeout.
	done2 := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-2", "Bob", "Bash", nil)
		done2 <- resp
	}()
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	// Resolve it manually (would timeout otherwise).
	pending2 := m.ListPending()
	require.Len(t, pending2, 1)
	assert.Equal(t, "agent-2", pending2[0].AgentID)
	require.NoError(t, m.Resolve(pending2[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	resp2 := <-done2
	assert.Equal(t, engine.DecisionDeny, resp2.Decision)
}

// ---------------------------------------------------------------------------
// Timeout
// ---------------------------------------------------------------------------

func TestRequestApproval_Timeout(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	m.SetTimeout(100 * time.Millisecond) // very short for this test

	start := time.Now()
	resp := m.RequestApproval("agent-1", "Alice", "Bash", nil)
	elapsed := time.Since(start)

	assert.Equal(t, engine.DecisionDeny, resp.Decision)
	assert.Contains(t, resp.Message, "timed out")
	assert.GreaterOrEqual(t, elapsed, 80*time.Millisecond, "should have waited near the timeout")
	assert.Less(t, elapsed, 500*time.Millisecond, "should not wait much longer than timeout")
	assert.Empty(t, m.ListPending(), "timed out approval should be cleaned up")
}

// ---------------------------------------------------------------------------
// Resolve errors
// ---------------------------------------------------------------------------

func TestResolve_NotFound(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	err := m.Resolve("nonexistent-id", engine.ApprovalResponse{Decision: engine.DecisionAllow})
	assert.ErrorIs(t, err, engine.ErrApprovalNotFound)
}

func TestResolve_InvalidDecision(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApproval("agent-1", "Alice", "Bash", nil)
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	err := m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: "invalid_decision"})
	assert.ErrorIs(t, err, engine.ErrInvalidDecision)

	// The pending should still be there since resolve failed.
	assert.Len(t, m.ListPending(), 1)

	// Clean up: resolve properly so goroutine exits.
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}

// ---------------------------------------------------------------------------
// Session rules CRUD
// ---------------------------------------------------------------------------

func TestSessionRules_RemoveRule(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	// Create a rule via AlwaysAllow.
	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", nil)
		done <- resp
	}()
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)
	pending := m.ListPending()
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow}))
	<-done

	rules := m.ListSessionRules()
	require.Len(t, rules, 1)

	// Remove it.
	err := m.RemoveSessionRule(rules[0].ID)
	require.NoError(t, err)
	assert.Empty(t, m.ListSessionRules())

	// Remove nonexistent.
	err = m.RemoveSessionRule("nonexistent")
	assert.ErrorIs(t, err, engine.ErrRuleNotFound)
}

func TestClearSessionRules(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	// Create two rules.
	for _, tool := range []string{"Bash", "Write"} {
		done := make(chan engine.ApprovalResponse, 1)
		tool := tool
		go func() {
			resp := m.RequestApproval("agent-1", "Alice", tool, nil)
			done <- resp
		}()
		require.Eventually(t, func() bool {
			return len(m.ListPending()) == 1
		}, time.Second, 10*time.Millisecond)
		pending := m.ListPending()
		require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow}))
		<-done
	}

	require.Len(t, m.ListSessionRules(), 2)

	m.ClearSessionRules()
	assert.Empty(t, m.ListSessionRules())
}

// ---------------------------------------------------------------------------
// Session rule deduplication
// ---------------------------------------------------------------------------

func TestSessionRule_Deduplication(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	// Create AlwaysAllow for Bash.
	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", nil)
		done <- resp
	}()
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)
	require.NoError(t, m.Resolve(m.ListPending()[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysAllow}))
	<-done

	rules := m.ListSessionRules()
	require.Len(t, rules, 1)
	assert.Equal(t, engine.DecisionAlwaysAllow, rules[0].Decision)

	// Remove the rule so we can create a new conflicting one.
	m.ClearSessionRules()

	// Create AlwaysDeny for same tool.
	done = make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", nil)
		done <- resp
	}()
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)
	require.NoError(t, m.Resolve(m.ListPending()[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAlwaysDeny}))
	<-done

	// Should have exactly one rule (the new one), not two.
	rules = m.ListSessionRules()
	require.Len(t, rules, 1)
	assert.Equal(t, engine.DecisionAlwaysDeny, rules[0].Decision)
}

// ---------------------------------------------------------------------------
// Concurrent approvals
// ---------------------------------------------------------------------------

func TestConcurrentApprovals(t *testing.T) {
	m, _ := newTestApprovalManager(t)
	const n = 10

	var wg sync.WaitGroup
	results := make([]engine.ApprovalResponse, n)

	// Launch n concurrent approval requests.
	for i := 0; i < n; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = m.RequestApproval("agent-1", "Alice", "Bash", map[string]any{"i": i})
		}()
	}

	// Wait for all pending to appear.
	require.Eventually(t, func() bool {
		return len(m.ListPending()) == n
	}, 2*time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	require.Len(t, pending, n)

	// Resolve all.
	for _, p := range pending {
		require.NoError(t, m.Resolve(p.ID, engine.ApprovalResponse{Decision: engine.DecisionAllow}))
	}

	wg.Wait()

	for i := 0; i < n; i++ {
		assert.Equal(t, engine.DecisionAllow, results[i].Decision, "result[%d]", i)
	}
	assert.Empty(t, m.ListPending())
}

// ---------------------------------------------------------------------------
// EventBus integration
// ---------------------------------------------------------------------------

func TestEventPublished_ApprovalNeeded(t *testing.T) {
	m, eb := newTestApprovalManager(t)

	var received int32
	eb.Subscribe(engine.EventToolApprovalNeeded, func(e engine.Event) {
		atomic.AddInt32(&received, 1)
		data, ok := e.Data.(map[string]any)
		assert.True(t, ok)
		assert.Equal(t, "Bash", data["tool_name"])
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApproval("agent-1", "Alice", "Bash", nil)
	}()

	require.Eventually(t, func() bool {
		return atomic.LoadInt32(&received) == 1
	}, time.Second, 10*time.Millisecond)

	// Clean up.
	pending := m.ListPending()
	require.Len(t, pending, 1)
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}

func TestEventPublished_ApprovalResolved(t *testing.T) {
	m, eb := newTestApprovalManager(t)

	var received int32
	var resolvedDecision string
	eb.Subscribe(engine.EventToolApprovalResolved, func(e engine.Event) {
		atomic.AddInt32(&received, 1)
		data, ok := e.Data.(map[string]any)
		if ok {
			resolvedDecision, _ = data["decision"].(string)
		}
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApproval("agent-1", "Alice", "Bash", nil)
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionAllow}))
	<-done

	assert.Equal(t, int32(1), atomic.LoadInt32(&received))
	assert.Equal(t, "allow", resolvedDecision)
}

// ---------------------------------------------------------------------------
// Input sanitization
// ---------------------------------------------------------------------------

func TestSanitizeInput(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan engine.ApprovalResponse, 1)
	go func() {
		resp := m.RequestApproval("agent-1", "Alice", "Bash", map[string]any{
			"command":  "curl -H 'Authorization: xxx'",
			"password": "secret123",
			"token":    "abc-def",
			"ok_field": "visible",
		})
		done <- resp
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	pending := m.ListPending()
	require.Len(t, pending, 1)
	input := pending[0].Input

	assert.Equal(t, "curl -H 'Authorization: xxx'", input["command"], "non-sensitive should be visible")
	assert.Equal(t, "[REDACTED]", input["password"])
	assert.Equal(t, "[REDACTED]", input["token"])
	assert.Equal(t, "visible", input["ok_field"])

	// Clean up.
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}

// ---------------------------------------------------------------------------
// ListPending returns copies, not internal references
// ---------------------------------------------------------------------------

func TestListPending_ReturnsCopies(t *testing.T) {
	m, _ := newTestApprovalManager(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.RequestApproval("agent-1", "Alice", "Bash", nil)
	}()

	require.Eventually(t, func() bool {
		return len(m.ListPending()) == 1
	}, time.Second, 10*time.Millisecond)

	list1 := m.ListPending()
	list2 := m.ListPending()
	// Modifying one should not affect the other.
	list1[0].ToolName = "modified"
	assert.Equal(t, "Bash", list2[0].ToolName)

	// Clean up.
	pending := m.ListPending()
	require.NoError(t, m.Resolve(pending[0].ID, engine.ApprovalResponse{Decision: engine.DecisionDeny}))
	<-done
}
