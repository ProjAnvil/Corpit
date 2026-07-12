package engine

import (
	"context"

	"github.com/ProjAnvil/Corpit/internal/agent"
	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// GenerateReplyForTest exposes the unexported generateReply so the
// external test package (package engine_test) can drive the
// AutoChatScheduler's group-reply context-assembly path directly. Used
// by the DSN_36 step 2.2 byte-equal equivalence test to compare the
// legacy inlined prompt builder against the ContextAssembler delegation
// path.
//
// Test-only: not part of any public API contract.
func (s *AutoChatScheduler) GenerateReplyForTest(ctx context.Context, rt *agent.Runtime, msg *repository.Message) (string, error) {
	return s.generateReply(ctx, rt, msg)
}

// GenerateDirectReplyForTest exposes generateDirectReply to the external
// test package. The DM (1-on-1) counterpart of GenerateReplyForTest.
func (s *AutoChatScheduler) GenerateDirectReplyForTest(ctx context.Context, rt *agent.Runtime, msg *repository.Message) (string, error) {
	return s.generateDirectReply(ctx, rt, msg)
}

// GenerateDirectReplyStreamForTest exposes generateDirectReplyStream to
// the external test package. The streaming variant of the DM path —
// included so the byte-equal suite can assert that the stream and
// non-stream DM paths produce identical prompts once both delegate to
// ContextAssembler.
func (s *AutoChatScheduler) GenerateDirectReplyStreamForTest(ctx context.Context, rt *agent.Runtime, msg *repository.Message, agentID, streamMsgID string) (string, error) {
	return s.generateDirectReplyStream(ctx, rt, msg, agentID, streamMsgID)
}

// SetContextAssemblerForTest exposes SetContextAssembler to the external
// test package. It is the test-side counterpart of the production setter
// used by Engine.StartAutoConversation. Kept as a separate symbol so
// tests do not depend on the production method being exported.
func (s *AutoChatScheduler) SetContextAssemblerForTest(a *ctxasm.ContextAssemblerImpl, spec ctxasm.SceneSpec) {
	s.SetContextAssembler(a, spec)
}

// ContextAssemblerFieldForTest returns the wired *ContextAssemblerImpl
// (nil when the feature flag is off). Used by tests to assert wiring.
func (s *AutoChatScheduler) ContextAssemblerFieldForTest() *ctxasm.ContextAssemblerImpl {
	return s.contextAssembler
}
