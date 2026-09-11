package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- ResolveWorkingDir: scope resolution + escape validation ---

func TestResolveWorkingDir_DefaultScopes(t *testing.T) {
	base := t.TempDir()
	wm := engine.NewWorkspaceManager(base)
	corpRoot := wm.GetCorpWorkspacePath("Acme")

	cases := []struct {
		name       string
		corpScope  string
		agentScope string
	}{
		{"both empty", "", ""},
		{"corp empty, agent corp", "", "corp"},
		{"corp corp, agent empty", "corp", ""},
		{"both corp", "corp", "corp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := wm.ResolveWorkingDir("Acme", tc.corpScope, tc.agentScope)
			require.NoError(t, err)
			assert.Equal(t, corpRoot, got)
		})
	}
}

func TestResolveWorkingDir_NarrowsSubpath(t *testing.T) {
	base := t.TempDir()
	wm := engine.NewWorkspaceManager(base)

	// ResolveWorkingDir returns symlink-resolved paths (escape-safe), so
	// expectations resolve through EvalSymlinks too (macOS /var →
	// /private/var).
	mustReal := func(t *testing.T, p string) string {
		t.Helper()
		rp, err := filepath.EvalSymlinks(p)
		require.NoError(t, err)
		return rp
	}

	got, err := wm.ResolveWorkingDir("Acme", "src", "")
	require.NoError(t, err)
	assert.Equal(t, mustReal(t, filepath.Join(wm.GetCorpWorkspacePath("Acme"), "src")), got)
	// The narrowed dir is created so the CLI has a real CWD to chdir into.
	assert.DirExists(t, got)

	// Nested scopes resolve too, and a blank agent scope inherits the corp
	// default ("   " trims to empty).
	got, err = wm.ResolveWorkingDir("Acme", "src", "   ")
	require.NoError(t, err)
	assert.Equal(t, mustReal(t, filepath.Join(wm.GetCorpWorkspacePath("Acme"), "src")), got)

	got, err = wm.ResolveWorkingDir("Acme", "", "apps/web")
	require.NoError(t, err)
	assert.Equal(t, mustReal(t, filepath.Join(wm.GetCorpWorkspacePath("Acme"), "apps", "web")), got)
}

func TestResolveWorkingDir_AgentOverridesCorp(t *testing.T) {
	base := t.TempDir()
	wm := engine.NewWorkspaceManager(base)
	corpRoot := wm.GetCorpWorkspacePath("Acme")

	// Agent-level scope wins over the corp default.
	got, err := wm.ResolveWorkingDir("Acme", "src", "docs")
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(got, filepath.Join("workspace", "docs")),
		"expected a docs dir under the corp workspace, got %s", got)

	// An explicit agent-level "corp" is an intentional opt-back-in to the
	// full corp workspace (the config editor is a trusted admin).
	got, err = wm.ResolveWorkingDir("Acme", "src", "corp")
	require.NoError(t, err)
	assert.Equal(t, corpRoot, got)
}

func TestResolveWorkingDir_RejectsEscape(t *testing.T) {
	base := t.TempDir()
	wm := engine.NewWorkspaceManager(base)

	cases := []struct {
		name  string
		scope string
	}{
		{"absolute path", "/etc"},
		{"home tilde", "~/src"},
		{"parent traversal", "../outside"},
		{"nested traversal", "src/../../outside"},
		{"bare parent", ".."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := wm.ResolveWorkingDir("Acme", "", tc.scope)
			require.Error(t, err, "scope %q must be rejected", tc.scope)
			assert.Contains(t, err.Error(), "workspace_scope")
		})
	}
}

func TestResolveWorkingDir_RejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir() // guaranteed outside the workspace base
	corpRoot := filepath.Join(base, "Acme", "workspace")
	require.NoError(t, os.MkdirAll(corpRoot, 0o755))
	require.NoError(t, os.Symlink(outside, filepath.Join(corpRoot, "link")))

	wm := engine.NewWorkspaceManager(base)
	_, err := wm.ResolveWorkingDir("Acme", "", "link/subdir")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "escapes")
}

// --- AlignSharedZone: reconciling stale corp-root zones with a narrowed scope ---

func TestAlignSharedZone_SwapsAutoCorpZone(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()
	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")

	base := t.TempDir()
	wm := engine.NewWorkspaceManager(base)
	corpRoot := wm.GetCorpWorkspacePath(corp.Name)
	scoped, err := wm.ResolveWorkingDir(corp.Name, "src", "")
	require.NoError(t, err)

	// Agent booted pre-scope: auto zone sits on the corp root.
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, "", corpRoot))

	require.NoError(t, mgr.AlignSharedZone(ctx, ag.ID, corpRoot, scoped))

	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	paths := zonePaths(zones)
	assert.Contains(t, paths, scoped)
	assert.NotContains(t, paths, corpRoot)
}

func TestAlignSharedZone_PreservesUserGrantedZones(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()
	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")

	base := t.TempDir()
	wm := engine.NewWorkspaceManager(base)
	corpRoot := wm.GetCorpWorkspacePath(corp.Name)
	scoped, err := wm.ResolveWorkingDir(corp.Name, "src", "")
	require.NoError(t, err)

	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, "", corpRoot))

	// Replace the auto corp-root zone with a user-granted read-only one
	// (the state DSN_26 ask-and-remember leaves behind: same path, but not
	// InitAgentPolicy's auto description).
	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	for _, z := range zones {
		if z.ZonePath == corpRoot {
			require.NoError(t, mgr.RemoveTrustedZone(ctx, ag.ID, z.ID))
		}
	}
	require.NoError(t, mgr.AddTrustedZone(ctx, ag.ID, corpRoot, engine.ZoneRead, true, "user granted"))

	require.NoError(t, mgr.AlignSharedZone(ctx, ag.ID, corpRoot, scoped))

	zones, err = mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	paths := zonePaths(zones)
	assert.Contains(t, paths, corpRoot) // user zone survives
	assert.Contains(t, paths, scoped)
}

func TestAlignSharedZone_NoOpWhenUnchanged(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()
	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")

	corpRoot := filepath.Join(t.TempDir(), "workspace")
	require.NoError(t, os.MkdirAll(corpRoot, 0o755))
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, "", corpRoot))

	require.NoError(t, mgr.AlignSharedZone(ctx, ag.ID, corpRoot, corpRoot))

	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	assert.Contains(t, zonePaths(zones), corpRoot)
}

func TestInitAgentPolicy_ScopedZoneForFreshAgent(t *testing.T) {
	db, corp, mgr := setupSandboxTest(t)
	ctx := context.Background()
	ag := createTestAgent(t, db, corp.ID, "Dev", "SWE", "IC")

	base := t.TempDir()
	wm := engine.NewWorkspaceManager(base)
	corpRoot := wm.GetCorpWorkspacePath(corp.Name)
	scoped, err := wm.ResolveWorkingDir(corp.Name, "src", "")
	require.NoError(t, err)

	// A fresh agent booted with a narrowed scope never gets a corp-root
	// zone in the first place.
	require.NoError(t, mgr.InitAgentPolicy(ctx, ag.ID, agent.LevelIC, "", scoped))

	zones, err := mgr.ListTrustedZones(ctx, ag.ID)
	require.NoError(t, err)
	paths := zonePaths(zones)
	assert.Contains(t, paths, scoped)
	assert.NotContains(t, paths, corpRoot)
}

func zonePaths(zones []*repository.SandboxZone) []string {
	out := make([]string, 0, len(zones))
	for _, z := range zones {
		out = append(out, z.ZonePath)
	}
	return out
}
