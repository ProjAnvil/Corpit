package main

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests drive rootCmd rather than the subcommand directly: cobra's
// Execute() always delegates to the root once a command has a parent, so once
// cmEnsureRootWired has run, calling initCmd.Execute() would run root with
// unrelated arguments.

func TestCmTemplatesCmd_ListsShippedTemplates(t *testing.T) {
	cmTempHome(t)
	cmEnsureRootWired()

	out, err := cmExec(t, rootCmd, "templates")
	require.NoError(t, err)

	for _, id := range []string{"it-studio", "game-studio", "content-studio", "research-lab", "growth-agency"} {
		assert.Contains(t, out, id, "every shipped template must be listed")
	}
	assert.Contains(t, out, "--template", "the listing must tell the user how to pick one")
}

func TestCmTemplatesCmd_RejectsExtraArgs(t *testing.T) {
	cmTempHome(t)
	cmEnsureRootWired()

	_, err := cmExec(t, rootCmd, "templates", "unexpected")
	require.Error(t, err)
}

func TestCmInitCmd_WithTemplate(t *testing.T) {
	cmTempHome(t)
	cmEnsureRootWired()

	out, err := cmExec(t, rootCmd, "init", "--name", "Pixel Forge", "--template", "game-studio")
	require.NoError(t, err)
	assert.Contains(t, out, "initialized successfully")
	assert.Contains(t, out, "独立游戏工作室")

	// With no --mission the template's own mission is used, and the founding
	// team comes from that template rather than the IT studio's four.
	status, err := cmExec(t, rootCmd, "status")
	require.NoError(t, err)
	assert.Contains(t, status, "用一支小而精的团队，做出让人记住的独立游戏")
	assert.Contains(t, status, "Agents (5):")
	assert.Contains(t, status, "Iris Lin")
	assert.NotContains(t, status, "Alice Chen", "an IT studio employee must not appear in a game studio")
}

// TestCmInitCmd_UnknownTemplateFailsCleanly guards the ordering: the template
// is resolved before anything is written, so a typo cannot leave an orphaned
// corp database behind.
func TestCmInitCmd_UnknownTemplateFailsCleanly(t *testing.T) {
	home := cmTempHome(t)
	cmEnsureRootWired()

	_, err := cmExec(t, rootCmd, "init", "--name", "Bad Co", "--template", "law-firm")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown corp template")
	assert.Contains(t, err.Error(), "game-studio", "the error must list what is available")

	assert.NoFileExists(t, filepath.Join(home, "corpit.db"),
		"a rejected template must not create the global database")
}

func TestCmInitCmd_DefaultTemplateIsUnchanged(t *testing.T) {
	cmTempHome(t)
	cmEnsureRootWired()

	out, err := cmExec(t, rootCmd, "init", "--name", "Plain Co")
	require.NoError(t, err)
	assert.Contains(t, out, "软件工作室")

	status, err := cmExec(t, rootCmd, "status")
	require.NoError(t, err)
	assert.Contains(t, status, "Agents (4):")
	assert.Contains(t, status, "Alice Chen")
}
