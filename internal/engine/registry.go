package engine

import (
	"fmt"
	"strings"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/agent"
)

// AgentRegistry maintains running agent instances.
type AgentRegistry struct {
	agents map[string]*agent.Runtime
	mu     sync.RWMutex
}

// NewAgentRegistry creates a new registry.
func NewAgentRegistry() *AgentRegistry {
	return &AgentRegistry{
		agents: make(map[string]*agent.Runtime),
	}
}

// Register adds an agent runtime to the registry.
func (r *AgentRegistry) Register(rt *agent.Runtime) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	id := rt.Profile.ID
	if _, exists := r.agents[id]; exists {
		return fmt.Errorf("agent already registered: %s", id)
	}
	r.agents[id] = rt
	return nil
}

// Unregister removes an agent from the registry.
func (r *AgentRegistry) Unregister(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.agents[id]; !exists {
		return fmt.Errorf("agent not found: %s", id)
	}
	delete(r.agents, id)
	return nil
}

// Clear drops every registered runtime and reports how many went.
//
// It empties the map under one write lock, which unregistering in a loop
// cannot do: between List() taking its snapshot and the individual
// Unregister calls, another goroutine can register an agent the caller never
// saw, and it would survive the clear.
func (r *AgentRegistry) Clear() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(r.agents)
	r.agents = make(map[string]*agent.Runtime, n)
	return n
}

// Get returns an agent runtime by ID.
func (r *AgentRegistry) Get(id string) (*agent.Runtime, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rt, ok := r.agents[id]
	return rt, ok
}

// List returns all registered agent runtimes.
func (r *AgentRegistry) List() []*agent.Runtime {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]*agent.Runtime, 0, len(r.agents))
	for _, rt := range r.agents {
		result = append(result, rt)
	}
	return result
}

// FindByRole returns agents matching the given role.
func (r *AgentRegistry) FindByRole(role string) []*agent.Runtime {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var result []*agent.Runtime
	for _, rt := range r.agents {
		if rt.Profile.Role == role {
			result = append(result, rt)
		}
	}
	return result
}

// FindByDepartment returns agents in the given department.
func (r *AgentRegistry) FindByDepartment(dept string) []*agent.Runtime {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var result []*agent.Runtime
	for _, rt := range r.agents {
		if rt.Profile.Department == dept {
			result = append(result, rt)
		}
	}
	return result
}

// FindByPersona returns agents whose role or persona contains the given keyword (case-insensitive).
func (r *AgentRegistry) FindByPersona(keyword string) []*agent.Runtime {
	if keyword == "" {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	lower := strings.ToLower(keyword)
	var result []*agent.Runtime
	for _, rt := range r.agents {
		if strings.Contains(strings.ToLower(rt.Profile.Role+" "+rt.Profile.Personality.Persona), lower) {
			result = append(result, rt)
		}
	}
	return result
}

// Count returns the number of registered agents.
func (r *AgentRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.agents)
}
