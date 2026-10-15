package mcp

import (
	"context"
	"log/slog"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newResolveAgentTestServer builds a Server wired with a real in-memory SQLite
// OrgManager so that resolveAgentID's existence check hits an actual (tiny)
// database. Agents provided in seedAgents are persisted before the server is
// returned. The ChatRoomManager / AgentRegistry are intentionally left nil
// because resolveAgentID only touches OrgManager.
func newResolveAgentTestServer(t *testing.T, seedAgents ...*repository.Agent) (*Server, *engine.OrgManager) {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corpRepo := repository.NewCorpRepo(db.DB)
	corp := &repository.Corp{Name: "TestCorp", Mission: "Testing", Config: "{}"}
	require.NoError(t, corpRepo.Create(context.Background(), corp))

	agentRepo := repository.NewAgentRepo(db.DB)
	for _, a := range seedAgents {
		if a.CorpID == "" {
			a.CorpID = corp.ID
		}
		require.NoError(t, agentRepo.Create(context.Background(), a))
	}

	orgMgr := engine.NewOrgManager(
		agentRepo,
		repository.NewDeptRepo(db.DB),
		corp.ID,
		engine.NewEventBus(),
	)

	s := &Server{
		sessions:        NewSessionManager(),
		tools:           NewToolRegistry(),
		limiter:         NewRateLimiter(),
		logger:          slog.With("component", "test-mcp"),
		lastCreatedRoom: make(map[string]lastRoomEntry),
		engine:          &engine.Engine{OrgManager: orgMgr},
	}
	return s, orgMgr
}

// TestResolveAgentID_ValidIDReturnsID covers the normal path: when the caller
// passes an agent_id that exists in the DB, resolveAgentID must return that
// same ID unchanged. The existence check must not alter the value on the happy
// path.
func TestResolveAgentID_ValidIDReturnsID(t *testing.T) {
	alice := &repository.Agent{Name: "Alice", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	bob := &repository.Agent{Name: "Bob", Role: "SWE", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	s, _ := newResolveAgentTestServer(t, alice, bob)

	sess := &Session{AgentID: alice.ID}
	got, err := s.resolveAgentID(context.Background(), sess, bob.ID, "")
	require.NoError(t, err)
	assert.Equal(t, bob.ID, got)
}

// TestResolveAgentID_InvalidIDReturnsNotFound covers the bug fix: when the
// caller passes a fake agent_id that does not exist, resolveAgentID must
// reject it with a clear "not found" error instead of letting the phantom ID
// through to the DB layer (where it would surface as a FOREIGN KEY constraint
// failure). This is the exact failure mode exposed by the eval suite when an
// LLM hallucinated an agent_id.
func TestResolveAgentID_InvalidIDReturnsNotFound(t *testing.T) {
	alice := &repository.Agent{Name: "Alice", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	s, _ := newResolveAgentTestServer(t, alice)

	sess := &Session{AgentID: alice.ID}
	got, err := s.resolveAgentID(context.Background(), sess, "01HXXFAKEULIDTHATNEVEREXISTS", "")
	require.Error(t, err)
	assert.Equal(t, "", got, "on error resolveAgentID must return empty ID")
	assert.Contains(t, err.Error(), "not found", "error must be a clear not-found message")
}

// TestResolveAgentID_ValidNameResolves confirms the agent_name branch is
// unchanged by the fix: passing an agent_name that matches exactly one agent
// must still resolve to that agent's ID.
func TestResolveAgentID_ValidNameResolves(t *testing.T) {
	alice := &repository.Agent{Name: "Alice", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	bob := &repository.Agent{Name: "Bob", Role: "SWE", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	s, _ := newResolveAgentTestServer(t, alice, bob)

	sess := &Session{AgentID: alice.ID}
	got, err := s.resolveAgentID(context.Background(), sess, "", "Bob")
	require.NoError(t, err)
	assert.Equal(t, bob.ID, got)
}

// TestResolveAgentID_IDPreferredOverName verifies that when both agent_id and
// agent_name are supplied, agent_id wins (and is still validated for existence).
func TestResolveAgentID_IDPreferredOverName(t *testing.T) {
	alice := &repository.Agent{Name: "Alice", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	bob := &repository.Agent{Name: "Bob", Role: "SWE", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"}
	s, _ := newResolveAgentTestServer(t, alice, bob)

	sess := &Session{AgentID: alice.ID}
	// Both fields set; agent_id must be authoritative.
	got, err := s.resolveAgentID(context.Background(), sess, bob.ID, "Alice")
	require.NoError(t, err)
	assert.Equal(t, bob.ID, got, "agent_id must win over agent_name")
}
