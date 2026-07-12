package engine

import (
	"context"

	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
)

// BuildContextPromptForTest exposes the unexported buildContextPrompt so
// the external test package (package engine_test) can drive the
// RoomScheduler's context-assembly path directly. Used by the DSN_36
// step 1.3 byte-equal equivalence test to compare the legacy inlined
// builder against the ContextAssembler delegation path.
//
// Test-only: not part of any public API contract.
func (s *RoomScheduler) BuildContextPromptForTest(ctx context.Context, agentID string) (string, error) {
	return s.buildContextPrompt(ctx, agentID)
}

// SetContextAssemblerForTest exposes SetContextAssembler to the external
// test package. It is the test-side counterpart of the production setter
// used by Engine.StartConversation. Kept as a separate symbol so tests
// do not depend on the production method being exported.
func (s *RoomScheduler) SetContextAssemblerForTest(a *ctxasm.ContextAssemblerImpl, spec ctxasm.SceneSpec) {
	s.SetContextAssembler(a, spec)
}

// ContextAssemblerFieldForTest returns the wired *ContextAssemblerImpl (nil
// when the feature flag is off). Used by tests to assert wiring.
func (s *RoomScheduler) ContextAssemblerFieldForTest() *ctxasm.ContextAssemblerImpl {
	return s.contextAssembler
}
