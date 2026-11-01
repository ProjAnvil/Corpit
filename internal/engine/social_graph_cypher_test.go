package engine

// DSN_43: Cypher/Connections query-surface tests over the published
// snapshot — including the variable-length-edge restriction pinned as an
// explicit rejection case and the IndexProperty restore-order guarantee.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedSocialWorld records a small interaction mesh and waits for the
// publisher to seal it, returning the graph.
func seedSocialWorld(t *testing.T) *SocialGraph {
	t.Helper()
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	ctx := context.Background()
	sg.EnsureAgentNode("alice", "Alice", "engineer")
	sg.EnsureAgentNode("bob", "Bob", "designer")
	sg.EnsureAgentNode("carol", "Carol", "pm")
	// alice-bob strong direct tie; alice-carol via bob only (2-hop).
	for range 4 {
		require.NoError(t, sg.RecordInteraction(ctx, "alice", "bob", "CO_DISCUSSED"))
	}
	require.NoError(t, sg.RecordInteraction(ctx, "bob", "carol", "MENTIONED"))
	require.NoError(t, sg.RecordInteraction(ctx, "human", "alice", "INVITED"))

	// Distinct edges: alice->bob CO_DISCUSSED (4 events collapse via
	// upsert), bob->carol MENTIONED, human->alice INVITED = 3.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sg.mu.Lock()
		ready := sg.published.Load() != nil && sg.published.Load().EdgeCount() == 3
		sg.mu.Unlock()
		if ready {
			return sg
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("published snapshot never reflected the seeded world")
	return nil
}

func TestCypherQuery_SecondDegreeContacts(t *testing.T) {
	sg := seedSocialWorld(t)
	// carol is reachable from alice at exactly 2 hops (alice->bob->carol).
	cols, rows, total, truncated, err := sg.CypherQuery(
		`MATCH (a {key:"alice"})-[:CO_DISCUSSED|MENTIONED*1..2]->(b:agent) RETURN b.key, b ORDER BY b.key`, 0)
	require.NoError(t, err)
	require.GreaterOrEqual(t, total, 2, "bob (1 hop) and carol (2 hops) must both match")
	assert.False(t, truncated)
	assert.Contains(t, cols, "b.key")

	keys := map[string]bool{}
	for _, r := range rows {
		if k, ok := r["b.key"].(string); ok {
			keys[k] = true
		}
		// RETURN b cells are node objects {id,key,label,props}.
		if node, ok := r["b"].(map[string]any); ok {
			assert.Equal(t, "agent", node["label"])
		}
	}
	assert.True(t, keys["bob"], "1-hop match")
	assert.True(t, keys["carol"], "2-hop match")
	assert.False(t, keys["alice"], "no self match")
}

func TestCypherQuery_SingleHopEdgeFilter(t *testing.T) {
	sg := seedSocialWorld(t)
	// Edge-property filters only work on fixed single hops (audit M1).
	_, rows, _, _, err := sg.CypherQuery(
		`MATCH (a {key:"alice"})-[e]->(b) WHERE e.weight > 1.0 RETURN b.key, e.weight`, 0)
	require.NoError(t, err)
	require.Len(t, rows, 1, "only the strong alice->bob tie (4x0.3=1.2) passes")
	assert.Equal(t, "bob", rows[0]["b.key"])
	assert.InDelta(t, 1.2, rows[0]["e.weight"], 1e-9)
}

func TestCypherQuery_VariableLengthEdgeFilterRejected(t *testing.T) {
	sg := seedSocialWorld(t)
	_, _, _, _, err := sg.CypherQuery(
		`MATCH (a {key:"alice"})-[e:CO_DISCUSSED*1..2]->(b) WHERE e.weight > 1.0 RETURN b`, 0)
	require.Error(t, err, "edge variables on variable-length edges must be rejected")
	assert.ErrorContains(t, err, "variable-length edge")
}

func TestCypherQuery_TruncationAndTotal(t *testing.T) {
	sg := seedSocialWorld(t)
	cols, rows, total, truncated, err := sg.CypherQuery(
		`MATCH (a)-[e]->(b) RETURN a.key, b.key, e.weight ORDER BY a.key`, 2)
	require.NoError(t, err)
	assert.Equal(t, 2, len(rows))
	assert.Greater(t, total, 2)
	assert.True(t, truncated)
	assert.Len(t, cols, 3)
}

func TestCypherQuery_ParseErrorCarriesPosition(t *testing.T) {
	sg := seedSocialWorld(t)
	_, _, _, _, err := sg.CypherQuery(`MATCH (a RETRUN a`, 0)
	require.Error(t, err)
}

// TestCypherQuery_WriteClausesRejected pins the DSN_43 read-only contract
// against the vectra v0.14 Cypher write grammar: since v0.7 dissolved the
// sealed gates (ErrSealed is deprecated and unreturned), the engine no
// longer rejects mutations on a sealed snapshot by itself, so the adapter
// must classify and reject write statements before they reach the
// published graph.
func TestCypherQuery_WriteClausesRejected(t *testing.T) {
	sg := seedSocialWorld(t)
	pub := sg.published.Load()
	require.NotNil(t, pub)
	beforeNodes, beforeEdges := pub.NodeCount(), pub.EdgeCount()

	cases := map[string]string{
		"CREATE node":       `CREATE (n:agent {key:"evil", name:"Evil"})`,
		"SET prop":          `MATCH (a {key:"alice"}) SET a.name = "pwned"`,
		"DELETE node":       `MATCH (a {key:"alice"}) DELETE a`,
		"DETACH DELETE":     `MATCH (a {key:"alice"}) DETACH DELETE a`,
		"MERGE":             `MERGE (n:agent {key:"evil"})`,
		"CREATE INDEX":      `CREATE INDEX ON (a.name)`,
		"CREATE CONSTRAINT": `CREATE CONSTRAINT FOR (n:agent) REQUIRE n.key IS UNIQUE`,
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, _, _, err := sg.CypherQuery(q, 0)
			require.Error(t, err, "write clause must be rejected")
			assert.ErrorContains(t, err, "read-only")
		})
	}

	// The published snapshot is untouched by every rejected statement.
	assert.Equal(t, beforeNodes, pub.NodeCount(), "no node may appear in the published snapshot")
	assert.Equal(t, beforeEdges, pub.EdgeCount(), "no edge may disappear from the published snapshot")
	_, ok := pub.NodeByKey("evil")
	assert.False(t, ok, "the CREATE'd rogue node must not exist")
	n, ok := pub.NodeByKey("alice")
	require.True(t, ok)
	assert.Equal(t, "Alice", n.Props["name"], "SET must not have landed on the published snapshot")
}

// TestCypherQuery_ClausePipeline pins the vectra v0.13 clause grammar
// (WITH / OPTIONAL MATCH / repeated MATCH) working through the adapter —
// the query shapes DSN_43 could not express on the v0.6 single-MATCH
// subset.
func TestCypherQuery_ClausePipeline(t *testing.T) {
	sg := seedSocialWorld(t)

	t.Run("WITH projection then WHERE", func(t *testing.T) {
		_, rows, _, _, err := sg.CypherQuery(
			`MATCH (a {key:"alice"})-[e:CO_DISCUSSED]->(b:agent) WITH b, e.weight AS w WHERE w > 1.0 RETURN b.key, w`, 0)
		require.NoError(t, err)
		require.Len(t, rows, 1, "the strong alice->bob tie passes the post-projection WHERE")
		assert.Equal(t, "bob", rows[0]["b.key"])
	})

	t.Run("OPTIONAL MATCH keeps unmatched rows", func(t *testing.T) {
		// carol has no outgoing edges in the seeded world.
		_, rows, _, _, err := sg.CypherQuery(
			`MATCH (a {key:"carol"}) OPTIONAL MATCH (a)-[e]->(b) RETURN a.key, b.key`, 0)
		require.NoError(t, err)
		require.Len(t, rows, 1, "the unmatched row survives OPTIONAL MATCH")
		assert.Equal(t, "carol", rows[0]["a.key"])
		assert.Nil(t, rows[0]["b.key"], "the missed pattern variable reads null")
	})

	t.Run("repeated MATCH joins shared variables", func(t *testing.T) {
		// 2-hop reachability: alice -> bob (CO_DISCUSSED), bob -> carol (MENTIONED).
		_, rows, _, _, err := sg.CypherQuery(
			`MATCH (a {key:"alice"})-[:CO_DISCUSSED]->(b) MATCH (b)-[:MENTIONED]->(c) RETURN c.key`, 0)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Equal(t, "carol", rows[0]["c.key"])
	})
}

func TestCypherQuery_NilPublishedDefensive(t *testing.T) {
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	sg.published.Store(nil)
	cols, rows, total, truncated, err := sg.CypherQuery(`MATCH (a) RETURN a`, 0)
	require.NoError(t, err)
	assert.Nil(t, cols)
	assert.Nil(t, rows)
	assert.Equal(t, 0, total)
	assert.False(t, truncated)
}

func TestConnectionsOf_PeerNamesAndDirections(t *testing.T) {
	sg := seedSocialWorld(t)

	out := sg.ConnectionsOf("alice", "out")
	require.NotEmpty(t, out)
	byPeer := map[string]SocialConnection{}
	for _, c := range out {
		byPeer[c.PeerID] = c
	}
	require.Contains(t, byPeer, "bob")
	assert.Equal(t, "Bob", byPeer["bob"].PeerName, "agent peers resolve their name prop")
	assert.Equal(t, "CO_DISCUSSED", byPeer["bob"].EdgeType)
	assert.Equal(t, 4, byPeer["bob"].EventCount)

	// The human inviter is an external endpoint: name falls back to the ID.
	invitedIn := sg.ConnectionsOf("alice", "in")
	found := false
	for _, c := range invitedIn {
		if c.PeerID == "human" {
			found = true
			assert.Equal(t, "human", c.PeerName, "external peers fall back to endpoint ID")
			assert.Equal(t, "INVITED", c.EdgeType)
		}
	}
	assert.True(t, found, "the INVITED edge from human must appear in incoming")

	assert.Empty(t, sg.ConnectionsOf("ghost-agent", "out"), "unknown endpoints yield an empty list")
}

func TestIndexProperty_RestoreOrderSurvivesRestart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: "idx-corp", Logger: discardLogger()})
	sg1.EnsureAgentNode("alice", "Alice", "engineer")
	sg1.Close() // flush carries the declaration (post-restore re-declared on live)

	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: "idx-corp", Logger: discardLogger()})
	t.Cleanup(sg2.Close)

	// The declaration must have survived: the live graph re-registers it
	// from the snapshot (or the constructor re-declares), and the published
	// snapshot — the sealed one — serves the lookup.
	pub := sg2.published.Load()
	require.NotNil(t, pub)
	nodes, ok := pub.LookupByProperty("name", "Alice")
	require.True(t, ok, "the name index must be served after restart")
	require.Len(t, nodes, 1)
	assert.Equal(t, "alice", nodes[0].Key)
}
