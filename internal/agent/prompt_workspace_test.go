package agent_test

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/stretchr/testify/assert"
)

func promptWithWorkspace(c agent.WorkspaceContract) string {
	return agent.NewPromptBuilder(sampleProfile()).
		WithCorp("Acme", "ship it").
		WithPermissionTier("restricted").
		WithWorkspaceContract(c).
		Build()
}

func TestPromptBuilder_WorkspaceLayer_Included(t *testing.T) {
	prompt := promptWithWorkspace(agent.WorkspaceContract{
		ScopeDir:   "/ws/acme/src",
		PrivateDir: "/agents/bob/output",
		Narrowed:   true,
	})

	assert.Contains(t, prompt, "工作范围契约")
	assert.Contains(t, prompt, "/ws/acme/src")
	assert.Contains(t, prompt, "/agents/bob/output")
	assert.Contains(t, prompt, "workspace_scope")
	// The guidelines layer must still be present after the new layer.
	assert.Contains(t, prompt, "Behavioral Guidelines")
}

func TestPromptBuilder_WorkspaceLayer_WithoutPrivateDir(t *testing.T) {
	prompt := promptWithWorkspace(agent.WorkspaceContract{ScopeDir: "/ws/acme"})
	assert.Contains(t, prompt, "/ws/acme")
	assert.NotContains(t, prompt, "私有目录", "private dir line should be omitted when empty")
}

func TestPromptBuilder_WorkspaceLayer_OmittedWithoutContract(t *testing.T) {
	prompt := agent.NewPromptBuilder(sampleProfile()).
		WithCorp("Acme", "").
		WithPermissionTier("open").
		Build()
	assert.NotContains(t, prompt, "工作范围契约", "workspace layer must not render without a contract")
}
