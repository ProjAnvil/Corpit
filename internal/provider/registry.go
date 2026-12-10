package provider

import (
	"context"
	"fmt"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ProviderFactory creates a new AIProvider instance.
type ProviderFactory func(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error)

// Registry is the global provider registry.
type Registry struct {
	factories  map[string]ProviderFactory
	configRepo *repository.ProviderConfigRepo
	mu         sync.RWMutex
}

// NewRegistry creates a Registry with built-in providers registered.
// configRepo is optional; pass nil if provider config persistence is not needed.
func NewRegistry(configRepo *repository.ProviderConfigRepo) *Registry {
	r := &Registry{
		factories:  make(map[string]ProviderFactory),
		configRepo: configRepo,
	}
	// The "langchain" key is the persisted provider name: agent records,
	// provider_configs rows and the corp-level backend setting all use it.
	// The implementation behind it is the woca engine runtime. Keeping the
	// key means credentials, stored records and UI settings need no
	// migration to move onto the new runtime.
	r.Register("langchain", NewWoCAProvider)
	return r
}

// SaveConfig persists a provider configuration record.
func (r *Registry) SaveConfig(ctx context.Context, cfg *repository.ProviderConfig) error {
	if r.configRepo == nil {
		return fmt.Errorf("provider config repo not configured")
	}
	return r.configRepo.Create(ctx, cfg)
}

// Register adds a provider factory.
func (r *Registry) Register(name string, factory ProviderFactory) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.factories[name] = factory
}

// Create instantiates a provider by name.
func (r *Registry) Create(name string, tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	r.mu.RLock()
	factory, ok := r.factories[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown provider: %s", name)
	}
	return factory(tools, opts)
}

// Has checks if a provider is registered.
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.factories[name]
	return ok
}

// ListRegistered returns the names of all registered provider types.
func (r *Registry) ListRegistered() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.factories))
	for name := range r.factories {
		names = append(names, name)
	}
	return names
}

// GetConfig retrieves a provider configuration by name.
func (r *Registry) GetConfig(ctx context.Context, name string) (*repository.ProviderConfig, error) {
	if r.configRepo == nil {
		return nil, fmt.Errorf("provider config repo not configured")
	}
	return r.configRepo.GetByName(ctx, name)
}

// ListConfigs retrieves all provider configurations.
func (r *Registry) ListConfigs(ctx context.Context) ([]*repository.ProviderConfig, error) {
	if r.configRepo == nil {
		return nil, fmt.Errorf("provider config repo not configured")
	}
	return r.configRepo.List(ctx)
}

// UpdateConfig updates an existing provider configuration.
func (r *Registry) UpdateConfig(ctx context.Context, cfg *repository.ProviderConfig) error {
	if r.configRepo == nil {
		return fmt.Errorf("provider config repo not configured")
	}
	return r.configRepo.Update(ctx, cfg)
}

// DeleteConfig removes a provider configuration.
func (r *Registry) DeleteConfig(ctx context.Context, id string) error {
	if r.configRepo == nil {
		return fmt.Errorf("provider config repo not configured")
	}
	return r.configRepo.Delete(ctx, id)
}
