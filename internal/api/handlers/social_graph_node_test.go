package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// TestToGraphNodeDTO_ProviderProfile verifies that the relationship graph
// exposes the same model service binding as toAgentDTO. The graph readiness
// dot depends on this field to stay in sync with the sidebar.
func TestToGraphNodeDTO_ProviderProfile(t *testing.T) {
	deptNames := map[string]string{"d1": "Engineering"}

	t.Run("bound profile is surfaced", func(t *testing.T) {
		a := &repository.Agent{
			ID: "a1", Name: "Alice", Role: "Dev", Level: "IC", DeptID: "d1",
			Config: `{"provider_profile":"deepseek","partner":"openai"}`,
		}
		got := toGraphNodeDTO(a, deptNames, "idle")
		assert.Equal(t, "deepseek", got.ProviderProfile)
		assert.Equal(t, "Engineering", got.Department)
		assert.Equal(t, "idle", got.Status)
	})

	t.Run("unassigned agent has an empty profile", func(t *testing.T) {
		a := &repository.Agent{
			ID: "a2", Name: "Bob", Role: "Dev", Level: "IC", DeptID: "",
			Config: `{"partner":"anthropic"}`,
		}
		got := toGraphNodeDTO(a, deptNames, "idle")
		assert.Empty(t, got.ProviderProfile)
		assert.Equal(t, "unassigned", got.Department)
	})

	t.Run("malformed config yields an empty profile", func(t *testing.T) {
		a := &repository.Agent{ID: "a3", Name: "Eve", DeptID: "d1", Config: `{not-json`}
		got := toGraphNodeDTO(a, deptNames, "idle")
		assert.Empty(t, got.ProviderProfile)
	})
}

func TestAgentProviderProfile(t *testing.T) {
	assert.Empty(t, agentProviderProfile(""))
	assert.Empty(t, agentProviderProfile(`{"partner":"openai"}`))
	assert.Empty(t, agentProviderProfile(`{broken`))
	assert.Equal(t, "deepseek", agentProviderProfile(`{"provider_profile":"deepseek"}`))
}
