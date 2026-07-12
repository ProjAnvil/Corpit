package engine

import (
	"context"

	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
)

// BuildCentralLoopPromptForTest exposes the unexported
// buildCentralLoopPrompt so the external test package (package engine_test)
// can drive the OrchestrationScheduler's central-loop context-assembly
// path directly. Used by the DSN_36 step 2.3 byte-equal equivalence test
// to compare the legacy inlined builder against the ContextAssembler
// delegation path.
//
// Test-only: not part of any public API contract.
func (s *OrchestrationScheduler) BuildCentralLoopPromptForTest(ctx context.Context, agentID string) (string, error) {
	return s.buildCentralLoopPrompt(ctx, agentID)
}

// BuildOrchestrationPromptForTest exposes the shared buildOrchestrationPrompt
// so the byte-equal test can drive the fanout path's prompt builder directly.
// This is the same builder that generateFanoutReplyWithMsgID calls after the
// step 2.3 consolidation, so asserting on its output covers both the
// central-loop and fanout prompt paths.
//
// Test-only: not part of any public API contract.
func (s *OrchestrationScheduler) BuildOrchestrationPromptForTest(ctx context.Context, agentID string) (string, error) {
	return s.buildOrchestrationPrompt(ctx, agentID)
}

// SetContextAssemblerForTest exposes SetContextAssembler to the external
// test package. It is the test-side counterpart of the production setter
// used by Engine.startOrchestration. Kept as a separate symbol so tests
// do not depend on the production method being exported.
func (s *OrchestrationScheduler) SetContextAssemblerForTest(a *ctxasm.ContextAssemblerImpl, spec ctxasm.SceneSpec) {
	s.SetContextAssembler(a, spec)
}

// ContextAssemblerFieldForTest returns the wired *ContextAssemblerImpl (nil
// when the feature flag is off). Used by tests to assert wiring state.
func (s *OrchestrationScheduler) ContextAssemblerFieldForTest() *ctxasm.ContextAssemblerImpl {
	return s.contextAssembler
}
