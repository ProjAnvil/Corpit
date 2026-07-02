package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// DSN_26 I3: SessionRule.BoundaryKey + matchBoundaryRule + DeriveBoundaryKey
// ---------------------------------------------------------------------------

// newBoundaryTestManager builds a manager with a tiny timeout (so any test that
// accidentally falls through to RequestApproval fails fast rather than hanging).
func newBoundaryTestManager(t *testing.T) *ToolApprovalManager {
	t.Helper()
	m := NewToolApprovalManager(NewEventBus())
	m.SetTimeout(50 * time.Millisecond)
	return m
}

func TestSessionRule_BoundaryKey_ZeroValue_DegradesToToolNameMatch(t *testing.T) {
	m := newBoundaryTestManager(t)

	// Legacy rule: no BoundaryKey.
	m.addSessionRule("agent-1", "Write", DecisionAlwaysAllow)

	// matchBoundaryRule with empty boundaryKey must hit the legacy rule.
	rule := m.matchBoundaryRule("agent-1", "Write", "")
	require.NotNil(t, rule)
	assert.Equal(t, DecisionAlwaysAllow, rule.Decision)
	assert.Empty(t, rule.BoundaryKey, "legacy rule should not have a BoundaryKey")
}

func TestSessionRule_BoundaryKey_ExactMatch(t *testing.T) {
	m := newBoundaryTestManager(t)

	// Create a boundary-scoped "always allow" rule for /outside/A.
	m.addSessionRuleBoundary("agent-1", "Write", "/outside/A", DecisionAlwaysAllow)

	// Same boundary key → match.
	rule := m.matchBoundaryRule("agent-1", "Write", "/outside/A")
	require.NotNil(t, rule)
	assert.Equal(t, DecisionAlwaysAllow, rule.Decision)
	assert.Equal(t, "/outside/A", rule.BoundaryKey)
}

func TestSessionRule_BoundaryKey_DifferentKeyDoesNotMatch(t *testing.T) {
	m := newBoundaryTestManager(t)

	// Rule for /outside/A.
	m.addSessionRuleBoundary("agent-1", "Write", "/outside/A", DecisionAlwaysAllow)

	// /outside/B must NOT match /outside/A's rule (the whole point of
	// BoundaryKey — otherwise a permissive rule on one path leaks to others).
	rule := m.matchBoundaryRule("agent-1", "Write", "/outside/B")
	assert.Nil(t, rule, "different boundary key must not match a boundary-scoped rule")
}

func TestSessionRule_BoundaryKey_LegacyRuleStillMatchesWhenKeyProvided(t *testing.T) {
	m := newBoundaryTestManager(t)
	// Legacy rule (empty BoundaryKey) is intentionally broad; a request that
	// happens to carry a boundary key should still find the legacy rule
	// because the legacy rule has no narrowing constraint.
	m.addSessionRule("agent-1", "Bash", DecisionAlwaysAllow)

	rule := m.matchBoundaryRule("agent-1", "Bash", "/some/path")
	require.NotNil(t, rule)
	assert.Equal(t, DecisionAlwaysAllow, rule.Decision)
}

func TestSessionRule_BoundaryKey_AgentScoping(t *testing.T) {
	m := newBoundaryTestManager(t)

	// agent-1 owns a boundary rule for /shared.
	m.addSessionRuleBoundary("agent-1", "Write", "/shared", DecisionAlwaysAllow)

	// agent-2 querying the same boundary must NOT match agent-1's rule.
	rule := m.matchBoundaryRule("agent-2", "Write", "/shared")
	assert.Nil(t, rule, "boundary rule must be agent-scoped")
}

func TestSessionRule_BoundaryKey_DedupReplacesSameTriple(t *testing.T) {
	m := newBoundaryTestManager(t)

	// Create an allow rule for (agent-1, Write, /outside/A).
	m.addSessionRuleBoundary("agent-1", "Write", "/outside/A", DecisionAlwaysAllow)
	require.Len(t, m.ListSessionRules(), 1)

	// Then create a deny rule for the SAME triple — must replace, not append.
	m.addSessionRuleBoundary("agent-1", "Write", "/outside/A", DecisionAlwaysDeny)
	rules := m.ListSessionRules()
	require.Len(t, rules, 1, "same triple must dedup, not accumulate")
	assert.Equal(t, DecisionAlwaysDeny, rules[0].Decision)

	// A different boundary key does NOT count as the same triple.
	m.addSessionRuleBoundary("agent-1", "Write", "/outside/B", DecisionAlwaysAllow)
	require.Len(t, m.ListSessionRules(), 2, "different boundary key is a distinct rule")
}

// ---------------------------------------------------------------------------
// DeriveBoundaryKey
// ---------------------------------------------------------------------------

func TestDeriveBoundaryKey_OutOfBounds_FileOp(t *testing.T) {
	req := SandboxRequest{Operation: OpFileWrite, Path: "/outside/A/file.txt"}
	key := DeriveBoundaryKey(req, ScopeOutOfBounds, "")
	assert.Equal(t, "/outside/A", key, "out-of-bounds file op should key on the parent directory")
}

func TestDeriveBoundaryKey_OutOfBounds_CommandOp(t *testing.T) {
	req := SandboxRequest{Operation: OpCommand, Command: "git push --force origin main"}
	key := DeriveBoundaryKey(req, ScopeOutOfBounds, "")
	assert.Equal(t, "git", key, "out-of-bounds command op should key on the command base")
}

func TestDeriveBoundaryKey_ZoneScope_UsesZoneOverride(t *testing.T) {
	req := SandboxRequest{Operation: OpFileWrite, Path: "/ws/x.txt"}
	key := DeriveBoundaryKey(req, ScopeZone, "/workspace")
	assert.Equal(t, "/workspace", key, "zone scope should use the zone override as the key")
}

func TestDeriveBoundaryKey_EmptyPath(t *testing.T) {
	req := SandboxRequest{Operation: OpFileWrite, Path: ""}
	key := DeriveBoundaryKey(req, ScopeOutOfBounds, "")
	assert.Empty(t, key, "empty path should yield an empty key")
}
