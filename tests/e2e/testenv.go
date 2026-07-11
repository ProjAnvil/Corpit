//go:build e2e

package e2e

import (
	"testing"

	"github.com/ProjAnvil/Corpit/tests/share"
)

// E2EEnv wraps a full engine environment for end-to-end testing.
// It embeds share.EngineEnv for the common bootstrap fields and adds
// the e2e-specific mock provider handle.
type E2EEnv struct {
	*share.EngineEnv
	Mock *E2EMockProvider
}

// SetupE2EEnv creates a fully-initialized E2E test environment with
// an in-memory SQLite database, migrated schema, a corp, 4 agents,
// and a started engine.  All agents use the e2e-mock provider.
func SetupE2EEnv(t *testing.T) *E2EEnv {
	t.Helper()

	// Create shared mock provider
	mock := NewE2EMockProvider()

	env := &E2EEnv{
		EngineEnv: share.SetupEngineEnv(t, share.BootstrapOptions{
			ProviderFactory:    mockProviderFactory(mock),
			ProviderName:       "e2e-mock",
			ProviderConfigJSON: "{}",
			ProviderModel:      "",
		}),
		Mock: mock,
	}

	return env
}
