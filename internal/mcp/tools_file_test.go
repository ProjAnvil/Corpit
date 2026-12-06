package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeViaBridge(t *testing.T, env *mcTestEnv, rel, content string) (map[string]any, error) {
	t.Helper()
	h := env.server.bridgeHandler(env.mcSession("CEO"), "corpit_write_file")
	return h(context.Background(), map[string]any{"path": rel, "content": content})
}

// unwrapBridgeResult decodes the bridge envelope
// {"content":[{"type":"text","text":"<json>"}]} into the handler's map.
func unwrapBridgeResult(t *testing.T, res map[string]any) map[string]any {
	t.Helper()
	content, ok := res["content"].([]map[string]any)
	require.True(t, ok, "bridge result must carry content: %+v", res)
	require.Len(t, content, 1)
	text, _ := content[0]["text"].(string)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(text), &out))
	return out
}

func TestMcWriteReadFileRoundTrip(t *testing.T) {
	env := mcNewEnv(t)

	raw, err := writeViaBridge(t, env, "docs/deploy.md", "# 部署文档\n1. 构建\n")
	require.NoError(t, err)
	res := unwrapBridgeResult(t, raw)
	assert.Equal(t, true, res["written"])
	assert.Equal(t, float64(len("# 部署文档\n1. 构建\n")), res["bytes"])

	// The written file must live inside the agent's resolved working scope
	// (the same dir the Stop-hook artifact validator checks).
	ctx := context.Background()
	scopeDir, err := env.server.engine.ResolveAgentScopeDir(ctx, env.agents["CEO"].ID)
	require.NoError(t, err)
	abs, _ := res["path"].(string)
	require.True(t, abs != "")
	assert.True(t, abs == scopeDir || len(abs) > len(scopeDir) && abs[:len(scopeDir)] == scopeDir,
		"written path %s must be inside scope %s", abs, scopeDir)
	_, err = os.Stat(filepath.Join(scopeDir, "docs", "deploy.md"))
	require.NoError(t, err, "file must exist at scope-relative path")

	// Read it back through the tool.
	h := env.server.bridgeHandler(env.mcSession("CEO"), "corpit_read_file")
	rawRead, err := h(ctx, map[string]any{"path": "docs/deploy.md"})
	require.NoError(t, err)
	read := unwrapBridgeResult(t, rawRead)
	assert.Contains(t, read["content"], "# 部署文档")
	assert.Equal(t, float64(len("# 部署文档\n1. 构建\n")), read["bytes"])
}

func TestMcWriteFileRejectsScopeEscape(t *testing.T) {
	env := mcNewEnv(t)

	for _, rel := range []string{"../escape.txt", "a/../../escape.txt", "/tmp/corpit-escape.txt"} {
		_, err := writeViaBridge(t, env, rel, "nope")
		require.Error(t, err, "path %s must be rejected", rel)
		assert.Contains(t, err.Error(), "escapes the working scope")
	}

	// Nothing may have been created outside the scope.
	_, statErr := os.Stat("/tmp/corpit-escape.txt")
	assert.True(t, os.IsNotExist(statErr))
}

func TestMcReadFileMissingAndDirErrors(t *testing.T) {
	env := mcNewEnv(t)
	ctx := context.Background()

	h := env.server.bridgeHandler(env.mcSession("CEO"), "corpit_read_file")
	_, err := h(ctx, map[string]any{"path": "no-such-file.txt"})
	require.Error(t, err)

	_, werr := writeViaBridge(t, env, "adir/file.txt", "x")
	require.NoError(t, werr)
	_, err = h(ctx, map[string]any{"path": "adir"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "directory")
}

func TestMcFileToolsRegistered(t *testing.T) {
	env := mcNewEnv(t)
	names := map[string]bool{}
	for _, sch := range env.server.tools.List() {
		names[sch.Name] = true
	}
	assert.True(t, names["corpit_write_file"])
	assert.True(t, names["corpit_read_file"])
}
