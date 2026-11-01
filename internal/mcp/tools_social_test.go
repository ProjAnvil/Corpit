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
	assert.True(t, names["corpit_social_search"])
	assert.True(t, names["corpit_social_similar"])

	for _, name := range []string{"corpit_social_query", "corpit_social_connections", "corpit_social_search", "corpit_social_similar"} {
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

// DSN_49 C1: the name-search tool — argument validation and end-to-end
// hits through the handler the way an agent would call it.
func TestSocialSearch_ArgumentValidation(t *testing.T) {
	env := mcNewEnv(t)
	s := env.server
	ensureSocialGraph(t, env)

	_, err := s.handleSocialSearch(context.Background(), nil, map[string]any{})
	assert.ErrorContains(t, err, "query is required")

	_, err = s.handleSocialSearch(context.Background(), nil, map[string]any{
		"query": strings.Repeat("x", socialSearchMaxLength+1),
	})
	assert.ErrorContains(t, err, "query too long")
}

func TestSocialSearch_ReturnsAgentsByName(t *testing.T) {
	env := mcNewEnv(t)
	s := env.server
	sg := ensureSocialGraph(t, env)
	sg.EnsureAgentNode("zhang", "张伟", "工程师")
	sg.EnsureAgentNode("wei", "Wei Chen", "designer")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		out, err := s.handleSocialSearch(context.Background(), nil, map[string]any{"query": "chen"})
		require.NoError(t, err)
		res := out.(map[string]any)
		if res["total"].(int) == 1 {
			results := res["results"].([]engine.AgentCard)
			assert.Equal(t, "wei", results[0].ID)
			assert.Equal(t, "Wei Chen", results[0].Name)
			assert.False(t, res["truncated"].(bool))
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("search never reflected the seeded agents")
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
	return ensureSocialGraphWithEmbed(t, env, nil)
}

// ensureSocialGraphWithEmbed attaches a social graph with an optional
// embedding function (DSN_49 C2 tool tests inject a deterministic one).
func ensureSocialGraphWithEmbed(t *testing.T, env *mcTestEnv, embed func(context.Context, string) ([]float32, error)) *engine.SocialGraph {
	t.Helper()
	if env.eng.SocialGraph == nil {
		// The mcNewEnv harness wires managers directly without
		// StartWithCorpID, so attach a social graph the same way the
		// engine would (no corp name → in-memory, no persistence).
		env.eng.SocialGraph = engine.NewSocialGraph(engine.SocialGraphDeps{Embed: embed})
		t.Cleanup(env.eng.SocialGraph.Close)
	}
	return env.eng.SocialGraph
}

// fakeMCPEmbedder maps keyword text onto orthogonal 8-dim basis vectors.
func fakeMCPEmbedder(_ context.Context, text string) ([]float32, error) {
	vec := make([]float32, 8)
	switch {
	case strings.Contains(strings.ToLower(text), "design"):
		vec[0] = 1
	default:
		vec[2] = 1
	}
	return vec, nil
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

// DSN_49 C2: the semantic-search tool — not-ready passthrough without an
// embedder, nearest hits with one.
func TestSocialSimilar_NotReadyWithoutEmbedder(t *testing.T) {
	env := mcNewEnv(t)
	s := env.server
	ensureSocialGraph(t, env)

	_, err := s.handleSocialSimilar(context.Background(), nil, map[string]any{"query": "design"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "not ready")

	_, err = s.handleSocialSimilar(context.Background(), nil, map[string]any{})
	assert.ErrorContains(t, err, "query is required")
}

func TestSocialSimilar_ReturnsNearestByMeaning(t *testing.T) {
	env := mcNewEnv(t)
	s := env.server
	sg := ensureSocialGraphWithEmbed(t, env, fakeMCPEmbedder)
	sg.EnsureAgentNode("designer", "Dee", "visual design")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out, err := s.handleSocialSimilar(context.Background(), nil, map[string]any{"query": "design partner"})
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		res := out.(map[string]any)
		results := res["results"].([]engine.SimilarAgent)
		require.NotEmpty(t, results)
		assert.Equal(t, "designer", results[0].ID)
		assert.Equal(t, len(results), res["total"].(int))
		return
	}
	t.Fatal("semantic search never served through the tool")
}
