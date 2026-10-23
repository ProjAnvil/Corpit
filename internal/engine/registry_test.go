package engine_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeRuntime(id, name, role, dept string, level agent.OrgLevel) *agent.Runtime {
	profile := agent.Profile{
		ID:         id,
		Name:       name,
		Role:       role,
		Department: dept,
		Level:      level,
	}
	return agent.NewRuntime(profile, nil, nil)
}

func TestAgentRegistry_RegisterAndGet(t *testing.T) {
	reg := engine.NewAgentRegistry()
	rt := makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP)

	require.NoError(t, reg.Register(rt))
	assert.Equal(t, 1, reg.Count())

	got, ok := reg.Get("a1")
	assert.True(t, ok)
	assert.Equal(t, "Alice", got.Profile.Name)
}

func TestAgentRegistry_DuplicateRegister(t *testing.T) {
	reg := engine.NewAgentRegistry()
	rt := makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP)

	require.NoError(t, reg.Register(rt))
	err := reg.Register(rt)
	assert.Error(t, err)
}

func TestAgentRegistry_Unregister(t *testing.T) {
	reg := engine.NewAgentRegistry()
	rt := makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP)

	require.NoError(t, reg.Register(rt))
	reg.Unregister("a1")
	assert.Equal(t, 0, reg.Count())

	_, ok := reg.Get("a1")
	assert.False(t, ok)
}

func TestAgentRegistry_List(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP))
	reg.Register(makeRuntime("a2", "Bob", "Dev", "eng", agent.LevelIC))

	list := reg.List()
	assert.Len(t, list, 2)
}

func TestAgentRegistry_FindByRole(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP))
	reg.Register(makeRuntime("a2", "Bob", "Dev", "eng", agent.LevelIC))

	found := reg.FindByRole("CTO")
	assert.Len(t, found, 1)
	assert.Equal(t, "Alice", found[0].Profile.Name)
}

func TestAgentRegistry_FindByDepartment(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP))
	reg.Register(makeRuntime("a2", "Bob", "PM", "product", agent.LevelManager))

	found := reg.FindByDepartment("eng")
	assert.Len(t, found, 1)
	assert.Equal(t, "Alice", found[0].Profile.Name)
}

func TestAgentRegistry_FindByPersona(t *testing.T) {
	reg := engine.NewAgentRegistry()
	// Alice has "golang" and "python" in persona
	p1 := agent.Profile{ID: "a1", Name: "Alice", Role: "CTO", Personality: agent.PersonalityConfig{Persona: "我是 CTO，日常写 golang 和 python，关注团队技术方向。"}}
	reg.Register(agent.NewRuntime(p1, nil, nil))
	// Bob has "java" in persona
	p2 := agent.Profile{ID: "a2", Name: "Bob", Role: "Dev", Personality: agent.PersonalityConfig{Persona: "我是 Java 开发者，专注后端服务开发。"}}
	reg.Register(agent.NewRuntime(p2, nil, nil))

	found := reg.FindByPersona("golang")
	assert.Len(t, found, 1)
	assert.Equal(t, "Alice", found[0].Profile.Name)

	found = reg.FindByPersona("rust")
	assert.Len(t, found, 0)
}

// --- Boundary case tests ---

func TestAgentRegistry_UnregisterNonExistent(t *testing.T) {
	reg := engine.NewAgentRegistry()
	err := reg.Unregister("nonexistent")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "agent not found")
}

func TestAgentRegistry_GetNonExistent(t *testing.T) {
	reg := engine.NewAgentRegistry()
	_, ok := reg.Get("nonexistent")
	assert.False(t, ok)
}

func TestAgentRegistry_FindByRole_NoMatch(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP))
	found := reg.FindByRole("nonexistent-role")
	assert.Len(t, found, 0)
}

func TestAgentRegistry_FindByRole_EmptyString(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP))
	found := reg.FindByRole("")
	assert.Len(t, found, 0)
}

func TestAgentRegistry_FindByDepartment_EmptyString(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP))
	found := reg.FindByDepartment("")
	assert.Len(t, found, 0)
}

func TestAgentRegistry_FindByPersona_EmptyString(t *testing.T) {
	reg := engine.NewAgentRegistry()
	p1 := agent.Profile{ID: "a1", Name: "Alice", Role: "CTO", Personality: agent.PersonalityConfig{Persona: "我喜欢写 golang，关注系统架构。"}}
	reg.Register(agent.NewRuntime(p1, nil, nil))
	found := reg.FindByPersona("")
	assert.Len(t, found, 0)
}

func TestAgentRegistry_FindByPersona_EmptyPersona(t *testing.T) {
	reg := engine.NewAgentRegistry()
	reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP))
	found := reg.FindByPersona("golang")
	assert.Len(t, found, 0)
}

func TestAgentRegistry_ListEmpty(t *testing.T) {
	reg := engine.NewAgentRegistry()
	list := reg.List()
	assert.Len(t, list, 0)
}

func TestAgentRegistry_CountEmpty(t *testing.T) {
	reg := engine.NewAgentRegistry()
	assert.Equal(t, 0, reg.Count())
}

func TestAgentRegistry_RegisterUnregisterReRegister(t *testing.T) {
	reg := engine.NewAgentRegistry()
	rt := makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP)

	require.NoError(t, reg.Register(rt))
	require.NoError(t, reg.Unregister("a1"))
	// Should be able to re-register after unregister
	require.NoError(t, reg.Register(rt))
	assert.Equal(t, 1, reg.Count())
}

func TestAgentRegistry_Clear(t *testing.T) {
	reg := engine.NewAgentRegistry()
	require.NoError(t, reg.Register(makeRuntime("a1", "Alice", "CTO", "eng", agent.LevelVP)))
	require.NoError(t, reg.Register(makeRuntime("a2", "Bob", "Dev", "eng", agent.LevelIC)))

	dropped := reg.Clear()
	assert.Equal(t, 2, dropped, "Clear reports how many runtimes it dropped")
	assert.Equal(t, 0, reg.Count())

	// The registry has to stay usable afterwards — a corp switch clears it
	// and then boots the next corp's agents into it.
	require.NoError(t, reg.Register(makeRuntime("a3", "Carol", "Dev", "eng", agent.LevelIC)))
	assert.Equal(t, 1, reg.Count())
}

// TestAgentRegistry_Clear_ConcurrentWithRegister is primarily a -race case:
// it pins that Clear and Register do not race on the map. It cannot prove the
// TOCTOU fix on its own — which registrations land before which clear is not
// deterministic — so the correctness half below uses a seeded, deterministic
// clear. Do not read this test as "TOCTOU is verified".
func TestAgentRegistry_Clear_ConcurrentWithRegister(t *testing.T) {
	reg := engine.NewAgentRegistry()

	// Seed before any concurrency so the final assertion has something
	// definite to check.
	for i := range 20 {
		id := fmt.Sprintf("seed-%d", i)
		require.NoError(t, reg.Register(makeRuntime(id, "Seed"+id, "Dev", "eng", agent.LevelIC)))
	}
	require.Equal(t, 20, reg.Count())

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("agent-%d", i)
			_ = reg.Register(makeRuntime(id, "Agent"+id, "Dev", "eng", agent.LevelIC))
		}(i)
	}
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reg.Clear()
		}()
	}
	wg.Wait()

	// Deterministic clear: everything registered before it must be gone.
	// A Clear that did nothing, or that only dropped part of the map, fails
	// here — the previous version of this test asserted things that were true
	// even then.
	reg.Clear()
	assert.Equal(t, 0, reg.Count())
	for i := range 20 {
		id := fmt.Sprintf("seed-%d", i)
		_, ok := reg.Get(id)
		assert.False(t, ok, "runtime %s was registered before Clear and must not survive it", id)
	}
}

func TestAgentRegistry_ConcurrentAccess(t *testing.T) {
	reg := engine.NewAgentRegistry()
	var wg sync.WaitGroup

	// Concurrent register
	for i := range 20 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("agent-%d", i)
			rt := makeRuntime(id, "Agent"+id, "Dev", "eng", agent.LevelIC)
			reg.Register(rt)
		}(i)
	}
	wg.Wait()

	assert.Equal(t, 20, reg.Count())

	// Concurrent read
	for i := range 20 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("agent-%d", i)
			_, ok := reg.Get(id)
			assert.True(t, ok)
		}(i)
	}
	wg.Wait()
}
