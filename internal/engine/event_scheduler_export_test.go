package engine

import "context"

// InvokeAgentForTest exposes the unexported invokeAgent for use by
// external test packages (package engine_test). It exists solely to let
// tests exercise the CAS dedup / buildContextPrompt rollback logic
// directly without going through the full event-driven message loop.
//
// Test-only: not part of any public API contract.
func (s *EventDrivenScheduler) InvokeAgentForTest(ctx context.Context, agentID string) error {
	return s.invokeAgent(ctx, agentID)
}
