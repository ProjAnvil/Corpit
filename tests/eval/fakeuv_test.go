//go:build eval

package eval

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFakeUv_RunScript_HelloWorldExecutesRealPython pins the FakeUv contract
// (TC-S1 execution surface): RunScript must invoke the REAL hello_world.py
// under internal/mcp/pyscripts with the system python3, delivering args via
// --json-args and mirroring uvbridge.UvManager.RunScript's ScriptResult
// semantics (stdout capture + stdout-JSON parsing into Result on exit 0).
//
// This is the "really ran python" guarantee — no canned output.
func TestFakeUv_RunScript_HelloWorldExecutesRealPython(t *testing.T) {
	uv := NewFakeUv(t)

	res, err := uv.RunScript(context.Background(), "hello_world", `{"name":"World"}`)
	require.NoError(t, err)
	require.NotNil(t, res)

	assert.Equal(t, 0, res.ExitCode, "stderr: %s", res.Stderr)
	assert.Contains(t, res.Stdout, "Hello, World!",
		"the real hello_world.py stdout must carry the greeting")
	require.NotNil(t, res.Result, "exit 0 + JSON stdout must populate Result")
	assert.Equal(t, "Hello, World!", res.Result["message"])
}

// TestFakeUv_RunScript_ScriptResultParsing verifies the stdout JSON lands in
// Result with exit-code semantics mirrored from production: exit 0 + JSON
// stdout → Result populated.
func TestFakeUv_RunScript_ScriptResultParsing(t *testing.T) {
	uv := NewFakeUv(t)

	res, err := uv.RunScript(context.Background(), "hello_world", `{}`)
	require.NoError(t, err)
	require.NotNil(t, res.Result)
	assert.Equal(t, "Hello, World!", res.Result["message"])
	assert.Nil(t, res.Result["error"])
}

// TestFakeUv_RunScript_MissingScriptSurfacesError verifies FakeUv mirrors the
// production existence pre-check: an unknown script name errors instead of
// silently succeeding.
func TestFakeUv_RunScript_MissingScriptSurfacesError(t *testing.T) {
	uv := NewFakeUv(t)

	_, err := uv.RunScript(context.Background(), "definitely_not_a_script", `{}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "script not found")
}
