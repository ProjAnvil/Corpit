package agent_test

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/stretchr/testify/assert"
)

func newTestRuntime() *agent.Runtime {
	profile := agent.Profile{
		ID:            "test-agent",
		Name:          "TestAgent",
		Role:          "engineer",
		Participation: agent.DefaultParticipationConfig(),
	}
	return agent.NewRuntime(profile, nil, nil)
}

func TestPerceive_ReplyNow(t *testing.T) {
	rt := newTestRuntime()
	result := rt.Perceive(0.9, 0.8, 0.7, false)
	assert.Equal(t, agent.DecisionReplyNow, result.Decision)
	assert.GreaterOrEqual(t, result.CompositeScore, 0.75)
}

func TestPerceive_Consider(t *testing.T) {
	rt := newTestRuntime()
	result := rt.Perceive(0.5, 0.5, 0.5, false)
	assert.Equal(t, agent.DecisionConsider, result.Decision)
	assert.GreaterOrEqual(t, result.CompositeScore, 0.40)
	assert.Less(t, result.CompositeScore, 0.75)
}

func TestPerceive_Silence(t *testing.T) {
	rt := newTestRuntime()
	result := rt.Perceive(0.1, 0.1, 0.1, false)
	assert.Equal(t, agent.DecisionSilence, result.Decision)
	assert.Less(t, result.CompositeScore, 0.40)
}

func TestPerceive_MentionOverride(t *testing.T) {
	rt := newTestRuntime()
	result := rt.Perceive(0.1, 0.1, 0.1, true)
	assert.Equal(t, agent.DecisionReplyNow, result.Decision)
	assert.GreaterOrEqual(t, result.CompositeScore, 0.85)
	assert.True(t, result.WasMentioned)
}

func TestRoleMatch(t *testing.T) {
	// Full match
	assert.Greater(t, agent.RoleMatch("I need help with golang testing", "engineer", "我是工程师，主要写 golang，喜欢写 testing 测试"), 0.0)
	// Partial match
	assert.Greater(t, agent.RoleMatch("Let's discuss golang performance", "engineer", "我写 golang 和 docker 相关的后端服务"), 0.0)
	// No match
	assert.InDelta(t, 0.0, agent.RoleMatch("How is the weather today?", "engineer", "我写 golang，喜欢简洁的代码"), 0.001)
	// Empty persona
	assert.InDelta(t, 0.0, agent.RoleMatch("anything", "", ""), 0.001)
}

func TestDefaultParticipationConfig(t *testing.T) {
	cfg := agent.DefaultParticipationConfig()
	assert.InDelta(t, 0.75, cfg.ReplyNowThreshold, 0.001)
	// 0.30 keeps the fresh-room semantic-only ceiling (.35) above the
	// CONSIDER threshold — the decide stage stays reachable on cold start.
	assert.InDelta(t, 0.30, cfg.ConsiderThreshold, 0.001)
	assert.True(t, cfg.MentionOverride)
	assert.Equal(t, 3, cfg.MaxRepliesPerMinute)
	assert.True(t, cfg.ProactiveEnabled)
	assert.Equal(t, 30, cfg.SilenceTriggerMins)
}

func TestPerceive_WeightSum(t *testing.T) {
	cfg := agent.DefaultParticipationConfig()
	sum := cfg.GraphWeight + cfg.SemanticWeight + cfg.TopicWeight
	assert.InDelta(t, 1.0, sum, 0.001)
}

func TestJaccardSimilarity(t *testing.T) {
	// Identical strings
	assert.InDelta(t, 1.0, agent.JaccardSimilarity("hello world", "hello world"), 0.001)
	// Completely different
	assert.InDelta(t, 0.0, agent.JaccardSimilarity("hello world", "foo bar"), 0.001)
	// Partial overlap
	sim := agent.JaccardSimilarity("hello world foo", "hello world bar")
	assert.Greater(t, sim, 0.0)
	assert.Less(t, sim, 1.0)
	// Empty strings
	assert.InDelta(t, 0.0, agent.JaccardSimilarity("", ""), 0.001)
	assert.InDelta(t, 0.0, agent.JaccardSimilarity("", "hello"), 0.001)
	// CJK text
	sim = agent.JaccardSimilarity("我们讨论一下系统架构", "系统架构设计方案")
	assert.Greater(t, sim, 0.0)
}

// --- Boundary case tests ---

func TestPerceive_AllZeroScores(t *testing.T) {
	rt := newTestRuntime()
	result := rt.Perceive(0.0, 0.0, 0.0, false)
	assert.Equal(t, agent.DecisionSilence, result.Decision)
	assert.InDelta(t, 0.0, result.CompositeScore, 0.001)
}

func TestPerceive_AllMaxScores(t *testing.T) {
	rt := newTestRuntime()
	result := rt.Perceive(1.0, 1.0, 1.0, false)
	assert.Equal(t, agent.DecisionReplyNow, result.Decision)
	// composite = 0.45*1 + 0.35*1 + 0.20*1 = 1.0
	assert.InDelta(t, 1.0, result.CompositeScore, 0.001)
}

func TestPerceive_MentionAlreadyAboveThreshold(t *testing.T) {
	rt := newTestRuntime()
	// Already above 0.85 without mention
	result := rt.Perceive(1.0, 1.0, 1.0, true)
	assert.Equal(t, agent.DecisionReplyNow, result.Decision)
	// composite should stay at 1.0 since it's already above 0.85
	assert.InDelta(t, 1.0, result.CompositeScore, 0.001)
	assert.True(t, result.WasMentioned)
}

func TestPerceive_ExactThresholdBoundary(t *testing.T) {
	// Test exact boundary of ConsiderThreshold (0.40)
	rt := newTestRuntime()
	cfg := agent.DefaultParticipationConfig()
	// Need composite = exactly 0.40: 0.45*g + 0.35*s + 0.20*t = 0.40
	// Let g=0.40, s=0.40, t=0.40 → composite = 0.45*0.4+0.35*0.4+0.20*0.4 = 0.40
	result := rt.Perceive(0.40, 0.40, 0.40, false)
	assert.Equal(t, agent.DecisionConsider, result.Decision)
	assert.InDelta(t, cfg.GraphWeight*0.4+cfg.SemanticWeight*0.4+cfg.TopicWeight*0.4, result.CompositeScore, 0.001)
}

func TestPerceive_NegativeScores(t *testing.T) {
	rt := newTestRuntime()
	result := rt.Perceive(-0.5, -0.5, -0.5, false)
	assert.Equal(t, agent.DecisionSilence, result.Decision)
	assert.Less(t, result.CompositeScore, 0.0)
}

func TestPerceive_MentionOverrideDisabled(t *testing.T) {
	profile := agent.Profile{
		ID:   "test",
		Name: "TestAgent",
		Role: "engineer",
		Participation: agent.ParticipationConfig{
			ReplyNowThreshold: 0.75,
			ConsiderThreshold: 0.40,
			MentionOverride:   false, // disabled
			GraphWeight:       0.45,
			SemanticWeight:    0.35,
			TopicWeight:       0.20,
		},
	}
	rt := agent.NewRuntime(profile, nil, nil)
	result := rt.Perceive(0.1, 0.1, 0.1, true)
	// Mention override disabled; composite stays at 0.1, should be SILENCE
	assert.Equal(t, agent.DecisionSilence, result.Decision)
	assert.Less(t, result.CompositeScore, 0.40)
}

func TestRoleMatch_CaseInsensitive(t *testing.T) {
	assert.Greater(t, agent.RoleMatch("I use golang and docker", "engineer", "我写 GoLang，熟悉 Docker 部署"), 0.0)
}

func TestRoleMatch_SubstringNoMatch(t *testing.T) {
	// "go" is too short (< 3 chars), won't match
	assert.InDelta(t, 0.0, agent.RoleMatch("I love golang", "dev", "我写 go"), 0.001)
}

func TestRoleMatch_EmptyContent(t *testing.T) {
	assert.InDelta(t, 0.0, agent.RoleMatch("", "engineer", "我写 golang，熟悉 docker 部署"), 0.001)
}

func TestJaccardSimilarity_SingleWord(t *testing.T) {
	sim := agent.JaccardSimilarity("hello", "hello")
	assert.InDelta(t, 1.0, sim, 0.001)
}

func TestJaccardSimilarity_WhitespaceOnly(t *testing.T) {
	sim := agent.JaccardSimilarity("   ", "   ")
	assert.InDelta(t, 0.0, sim, 0.001)
}

func TestJaccardSimilarity_MixedCJKLatin(t *testing.T) {
	sim := agent.JaccardSimilarity("golang系统架构", "golang系统架构设计")
	assert.Greater(t, sim, 0.0)
	assert.LessOrEqual(t, sim, 1.0)
}
