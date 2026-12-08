package mcp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMcOrgTree covers the registration and the handler payload of
// corpit_org_tree: the agent's own position plus the rendered tree.
func TestMcOrgTree(t *testing.T) {
	env := mcNewEnv(t)
	require.True(t, env.server.tools.Has("corpit_org_tree"))

	h := env.server.bridgeHandler(env.mcSession("VP"), "corpit_org_tree")
	raw, err := h(t.Context(), nil)
	require.NoError(t, err)

	res := unwrapBridgeResult(t, raw)
	assert.Equal(t, "Pete", res["name"])
	assert.Equal(t, "VP", res["level"])

	tree, _ := res["tree"].(string)
	assert.Contains(t, tree, "Alice")
	assert.Contains(t, tree, "Pete")
}
