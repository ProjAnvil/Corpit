package mcp

// DSN_43: social-query MCP tool tests — registration/RBAC, argument
// clamps, nil guards, and an agent-perspective behaviour test driving the
// bridge the way a real agent would (2nd-degree contact lookup).

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

func TestSocialTools_RegisteredWithRBAC(t *testing.T) {
	s := newTestMCPServer(t)
	names := make(map[string]bool)
	for _, tool := range s.ListTools() {
		names[tool.Name] = true
	}
	assert.True(t, names["corpit_social_query"])
	assert.True(t, names["corpit_social_connections"])

	for _, name := range []string{"corpit_social_query", "corpit_social_connections"} {
		perm, ok := toolPermissionMap[name]
		require.True(t, ok, "%s must carry an explicit RBAC entry", name)
		assert.Equal(t, engine.ResourceAgent, perm.Resource)
		assert.Equal(t, engine.ActionRead, perm.Action)
	}
}

func TestSocialQuery_ArgumentValidation(t *testing.T) {
	env := mcNewEnv(t)
	s := env.server
	ensureSocialGraph(t, env)
	ctx := context.Background()

	_, err := s.handleSocialQuery(ctx, nil, map[string]any{})
	assert.ErrorContains(t, err, "query is required")

	_, err = s.handleSocialQuery(ctx, nil, map[string]any{"query": strings.Repeat("x", socialQueryMaxLength+1)})
	assert.ErrorContains(t, err, "query too long")

	// Limit clamped to the maximum.
	out, err := s.handleSocialQuery(ctx, nil, map[string]any{
		"query": "MATCH (a) RETURN a", "limit": float64(10_000),
	})
	require.NoError(t, err)
	require.Len(t, out.(map[string]any)["rows"], 0, "empty graph yields zero rows")
}

// vectra v0.14 grew a Cypher write grammar and dissolved the sealed
// mutation gates; the adapter's read-only gate (engine.ErrSocialQueryReadOnly)
// must surface verbatim through the tool so agents get a self-correctable
// error instead of a mutation.
func TestSocialQuery_WriteClausesRejectedAtToolLayer(t *testing.T) {
	env := mcNewEnv(t)
	s := env.server
	ensureSocialGraph(t, env)

	for _, q := range []string{
		`CREATE (n:agent {key:"evil"})`,
		`MATCH (a) DELETE a`,
		`MERGE (n:agent {key:"evil"})`,
		`CREATE INDEX ON (a.name)`,
	} {
		_, err := s.handleSocialQuery(context.Background(), nil, map[string]any{"query": q})
		require.Error(t, err, "write statement must be rejected: %s", q)
		assert.ErrorContains(t, err, "read-only")
	}
}

func TestSocialConnections_SessionFallbackAndUnknown(t *testing.T) {
	env := mcNewEnv(t)
	s := env.server
	ensureSocialGraph(t, env)
	ctx := context.Background()

	// No agent_id and no session → explicit error.
	_, err := s.handleSocialConnections(ctx, nil, map[string]any{})
	assert.ErrorContains(t, err, "agent_id is required")

	// Session fallback answers for the caller.
	out, err := s.handleSocialConnections(ctx, &Session{AgentID: "ghost"}, nil)
	require.NoError(t, err)
	res := out.(map[string]any)
	assert.Equal(t, "ghost", res["agent_id"])
	assert.Empty(t, res["connections"], "unknown endpoints yield empty lists")
}

// TestSocialTools_AgentQueriesSecondDegree drives the bridge handler the
// way an agent would: seed interactions through the engine's own social
// graph, then issue a 2nd-degree-contact Cypher query as the agent.
func ensureSocialGraph(t *testing.T, env *mcTestEnv) *engine.SocialGraph {
	t.Helper()
	if env.eng.SocialGraph == nil {
		// The mcNewEnv harness wires managers directly without
		// StartWithCorpID, so attach a social graph the same way the
		// engine would (no corp name → in-memory, no persistence).
		env.eng.SocialGraph = engine.NewSocialGraph(engine.SocialGraphDeps{})
		t.Cleanup(env.eng.SocialGraph.Close)
	}
	return env.eng.SocialGraph
}

func TestSocialTools_AgentQueriesSecondDegree(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()

	me, colleague := env.agents["CEO"], env.agents["IC1"]
	require.NotNil(t, me)
	require.NotNil(t, colleague)

	// me <-> colleague strong tie; colleague -> third seed for the 2-hop
	// match (the human endpoint closes the mesh as an external node).
	sg := ensureSocialGraph(t, env)
	for range 3 {
		require.NoError(t, sg.RecordInteraction(ctx, me.ID, colleague.ID, "CO_DISCUSSED"))
	}
	require.NoError(t, sg.RecordInteraction(ctx, colleague.ID, "human", "MENTIONED"))
	require.NoError(t, sg.RecordInteraction(ctx, "human", me.ID, "INVITED"))

	// Drive the bridge handler bound to the calling agent's session. The
	// query reads the published snapshot, which refreshes within the
	// ~100ms publish window — poll until the seeded mesh is visible.
	sess := &Session{AgentID: me.ID}
	query := fmt.Sprintf(`MATCH (a {key:%q})-[:CO_DISCUSSED|MENTIONED|INVITED*1..2]->(b) RETURN b.key`, me.ID)

	var keys map[string]bool
	for range 200 {
		out, err := env.server.handleSocialQuery(ctx, sess, map[string]any{"query": query})
		require.NoError(t, err)
		rows := out.(map[string]any)["rows"].([]map[string]any)
		keys = map[string]bool{}
		for _, r := range rows {
			if k, ok := r["b.key"].(string); ok {
				keys[k] = true
			}
		}
		if keys[colleague.ID] && keys["human"] {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	assert.True(t, keys[colleague.ID], "direct colleague must appear (1 hop)")
	assert.True(t, keys["human"], "human must appear via colleague (2 hops)")
}

func TestSocialConnections_ReflectsRecordedInteractions(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()
	me, colleague := env.agents["CEO"], env.agents["IC1"]
	require.NotNil(t, me)
	require.NotNil(t, colleague)

	sg := ensureSocialGraph(t, env)
	require.NoError(t, sg.RecordInteraction(ctx, me.ID, colleague.ID, "REPLIED_TO"))

	// Poll until the published snapshot reflects the write (bounded by the
	// ~100ms publish window).
	for range 200 {
		out, err := env.server.handleSocialConnections(ctx, &Session{AgentID: me.ID}, nil)
		require.NoError(t, err)
		conns := out.(map[string]any)["connections"].([]engine.SocialConnection)
		for _, c := range conns {
			if c.PeerID == colleague.ID && c.EdgeType == "REPLIED_TO" {
				assert.NotEmpty(t, c.PeerName, "agent peers resolve their name")
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("recorded interaction never reached the published snapshot")
}
