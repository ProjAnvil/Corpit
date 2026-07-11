//go:build eval

package eval

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/tests/share"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestResolveReportDir_RelativeBecomesRepoRootAbsolute verifies Bug #4 fix:
// a relative ReportDir (the default "tests/eval/report") must be resolved to
// an absolute path anchored at the repository root, NOT at the test CWD.
// This prevents the double-nesting bug (tests/eval/tests/eval/report/).
func TestResolveReportDir_RelativeBecomesRepoRootAbsolute(t *testing.T) {
	cfg := &EvalConfig{
		ReportDir: filepath.Join("tests", "eval", "report"),
	}
	cfg.resolveReportDir()

	if !filepath.IsAbs(cfg.ReportDir) {
		t.Errorf("ReportDir should be absolute after resolveReportDir, got %q", cfg.ReportDir)
	}
	if filepath.Separator != 0 {
		// The resolved path must contain the "tests/eval/report" suffix
		// but must NOT contain "tests/eval/tests/eval" (double nesting).
		rel, err := filepath.Rel(findRepoRoot(), cfg.ReportDir)
		if err != nil {
			t.Fatalf("filepath.Rel: %v", err)
		}
		expected := filepath.Join("tests", "eval", "report")
		if rel != expected {
			t.Errorf("ReportDir relative to repo root = %q, want %q", rel, expected)
		}
		doubleNested := filepath.Join("tests", "eval", "tests", "eval", "report")
		if rel == doubleNested {
			t.Errorf("double-nesting bug detected: ReportDir = %q", cfg.ReportDir)
		}
	}
}

// TestResolveReportDir_AbsolutePreserved verifies that an absolute ReportDir
// (e.g. from EVAL_REPORT_DIR) is left untouched.
func TestResolveReportDir_AbsolutePreserved(t *testing.T) {
	absDir := filepath.Join(os.TempDir(), "my-eval-report")
	cfg := &EvalConfig{ReportDir: absDir}
	cfg.resolveReportDir()

	if cfg.ReportDir != absDir {
		t.Errorf("absolute ReportDir should be preserved, got %q want %q", cfg.ReportDir, absDir)
	}
}

// TestWriteReports_LandsAtCorrectPathAndContainsAgentMessages is the
// end-to-end test for both Bug #4 (path) and the agent-messages feature.
// It constructs a synthetic SuiteReport with agent reply content, calls
// writeReports into a temp dir, then verifies:
//  1. The JSON file exists at the expected path (not double-nested).
//  2. The JSON contains the agent_messages field with the expected content.
func TestWriteReports_LandsAtCorrectPathAndContainsAgentMessages(t *testing.T) {
	tmpDir := t.TempDir()
	reportDir := filepath.Join(tmpDir, "report")

	runner := &Runner{
		cfg:    &EvalConfig{ReportDir: reportDir},
		logger: slog.Default(),
	}

	report := &SuiteReport{
		Suite:     "DSN_35 Agent Eval",
		Timestamp: "2026-07-10T12:00:00Z",
		Provider:  "mock",
		Model:     "mock-model",
		Cases: []CaseReport{
			{
				Name:      "test-case-1",
				Category:  CategoryToolCalling,
				Repeats:   1,
				Threshold: 0.8,
				Result:    "FAIL",
				Metrics: []MetricReport{
					{
						Name:     "tool_called:corpit_create_room",
						Passes:   0,
						Total:    1,
						PassRate: 0,
						Result:   "FAIL",
						Runs: []MetricRunResult{
							{
								Passed: false,
								Reason: "no room created — tool likely not called",
								Score:  0,
								AgentMessages: []string{
									"我来帮你创建一个新房间。",
									"让我先看看现有的房间情况。",
								},
							},
						},
					},
				},
			},
		},
		Summary: SuiteSummary{
			TotalCases: 1,
			Passed:     0,
			Failed:     1,
		},
	}

	runner.writeReports(report)

	// ── Assert JSON file exists at the expected (non-nested) path ──
	jsonPath := filepath.Join(reportDir, "eval_report.json")
	if _, err := os.Stat(jsonPath); err != nil {
		t.Fatalf("JSON report not found at expected path %s: %v", jsonPath, err)
	}

	// Verify the path does NOT contain double-nesting.
	doubleNestedMarker := filepath.Join("report", "tests", "eval", "report")
	if contains(reportDir, doubleNestedMarker) {
		t.Errorf("double-nesting detected in report path: %s", reportDir)
	}

	// ── Assert JSON contains agent_messages ──
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read JSON report: %v", err)
	}

	var parsed SuiteReport
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal JSON report: %v", err)
	}

	if len(parsed.Cases) != 1 {
		t.Fatalf("expected 1 case, got %d", len(parsed.Cases))
	}
	cr := parsed.Cases[0]
	if len(cr.Metrics) != 1 {
		t.Fatalf("expected 1 metric, got %d", len(cr.Metrics))
	}
	mr := cr.Metrics[0]
	if len(mr.Runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(mr.Runs))
	}
	run := mr.Runs[0]
	if len(run.AgentMessages) != 2 {
		t.Fatalf("expected 2 agent messages, got %d", len(run.AgentMessages))
	}
	if run.AgentMessages[0] != "我来帮你创建一个新房间。" {
		t.Errorf("agent message[0] = %q, want %q", run.AgentMessages[0], "我来帮你创建一个新房间。")
	}

	// ── Assert Markdown file exists and contains agent messages ──
	mdPath := filepath.Join(reportDir, "eval_report.md")
	mdData, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("read Markdown report: %v", err)
	}
	mdContent := string(mdData)
	if !contains(mdContent, "Agent messages") {
		t.Errorf("Markdown report should contain an 'Agent messages' section")
	}
	if !contains(mdContent, "我来帮你创建一个新房间。") {
		t.Errorf("Markdown report should contain the agent reply text")
	}
}

// TestExtractAgentMessages_TruncatesAndLimits verifies volume control:
// more than maxAgentMessagesPerRun messages are capped, and each message is
// truncated to maxAgentMessageChars runes.
func TestExtractAgentMessages_TruncatesAndLimits(t *testing.T) {
	// Build maxAgentMessagesPerRun + 2 messages, each longer than maxAgentMessageChars.
	excessCount := maxAgentMessagesPerRun + 2
	msgs := make([]*repository.Message, 0, excessCount)
	longContent := ""
	for i := 0; i < maxAgentMessageChars+100; i++ {
		longContent += "x"
	}
	for i := 0; i < excessCount; i++ {
		msgs = append(msgs, &repository.Message{
			ID:       "msg-" + string(rune('a'+i)),
			Content:  longContent,
			SenderID: "agent-alice",
		})
	}
	trace := &EvalTrace{AgentMessages: msgs}

	result := extractAgentMessages(trace)

	if len(result) != maxAgentMessagesPerRun {
		t.Errorf("expected %d messages (capped), got %d", maxAgentMessagesPerRun, len(result))
	}
	for i, msg := range result {
		// Each message should be truncated: maxAgentMessageChars runes + "..."
		runes := []rune(msg)
		if len(runes) != maxAgentMessageChars+3 { // +3 for "..."
			t.Errorf("message %d: expected %d chars + ..., got %d total", i, maxAgentMessageChars, len(runes))
		}
	}
}

// TestExtractAgentMessages_NilTrace returns nil for empty traces.
func TestExtractAgentMessages_NilTrace(t *testing.T) {
	result := extractAgentMessages(nil)
	if result != nil {
		t.Errorf("expected nil for nil trace, got %v", result)
	}

	result = extractAgentMessages(&EvalTrace{})
	if result != nil {
		t.Errorf("expected nil for empty trace, got %v", result)
	}
}

// contains is a minimal helper to avoid importing strings just for Contains.
func contains(s, substr string) bool {
	return len(s) >= len(substr) && searchString(s, substr)
}

func searchString(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// TestMergeAgentMessages_LivePrimaryDedupByID verifies that live-captured
// messages take priority, snapshot messages fill gaps, and duplicates by ID
// are removed.  This is the core fix for DSN_35 TC-T3 where the snapshot
// timing race caused trace.AgentMessages to be empty.
func TestMergeAgentMessages_LivePrimaryDedupByID(t *testing.T) {
	// Live has msg-A and msg-B; snapshot has msg-B (dup) and msg-C.
	// Result should be [A, B, C] — live order preserved, snapshot fills C.
	live := []*repository.Message{
		{ID: "msg-A", Content: "hello @Bob", SenderID: "alice"},
		{ID: "msg-B", Content: "second", SenderID: "alice"},
	}
	snapshot := []*repository.Message{
		{ID: "msg-B", Content: "second (snapshot)", SenderID: "alice"},
		{ID: "msg-C", Content: "only in snapshot", SenderID: "bob"},
	}

	result := mergeAgentMessages(live, snapshot)

	if len(result) != 3 {
		t.Fatalf("expected 3 merged messages, got %d", len(result))
	}
	assert.Equal(t, "msg-A", result[0].ID, "live msg-A should be first")
	assert.Equal(t, "msg-B", result[1].ID, "live msg-B should be second")
	assert.Equal(t, "second", result[1].Content, "live msg-B content should win over snapshot dup")
	assert.Equal(t, "msg-C", result[2].ID, "snapshot msg-C should be third")
}

// TestMergeAgentMessages_LiveOnlyNoSnapshot verifies that when the snapshot
// is empty (the TC-T3 bug scenario), live messages still populate the result.
func TestMergeAgentMessages_LiveOnlyNoSnapshot(t *testing.T) {
	live := []*repository.Message{
		{ID: "msg-1", Content: "agent reply", SenderID: "alice"},
	}

	result := mergeAgentMessages(live, nil)

	if len(result) != 1 {
		t.Fatalf("expected 1 message from live-only, got %d", len(result))
	}
	assert.Equal(t, "msg-1", result[0].ID)
}

// TestMergeAgentMessages_SnapshotOnlyNoLive verifies that when no live
// messages were captured (subscription missed), snapshot still provides data.
func TestMergeAgentMessages_SnapshotOnlyNoLive(t *testing.T) {
	snapshot := []*repository.Message{
		{ID: "msg-1", Content: "from snapshot", SenderID: "bob"},
	}

	result := mergeAgentMessages(nil, snapshot)

	if len(result) != 1 {
		t.Fatalf("expected 1 message from snapshot-only, got %d", len(result))
	}
	assert.Equal(t, "msg-1", result[0].ID)
}

// TestMergeAgentMessages_EmptyIDNotDeduped verifies that messages with empty
// IDs are all kept (no dedup possible when ID is absent).
func TestMergeAgentMessages_EmptyIDNotDeduped(t *testing.T) {
	live := []*repository.Message{
		{ID: "", Content: "no-id-1", SenderID: "alice"},
	}
	snapshot := []*repository.Message{
		{ID: "", Content: "no-id-2", SenderID: "alice"},
	}

	result := mergeAgentMessages(live, snapshot)

	if len(result) != 2 {
		t.Fatalf("expected 2 messages with empty IDs (no dedup), got %d", len(result))
	}
}

// TestMergeAgentMessages_NilEntriesFiltered verifies that nil pointers in
// either slice are safely skipped.
func TestMergeAgentMessages_NilEntriesFiltered(t *testing.T) {
	live := []*repository.Message{
		nil,
		{ID: "msg-1", Content: "valid", SenderID: "alice"},
		nil,
	}
	snapshot := []*repository.Message{
		nil,
		{ID: "msg-2", Content: "valid-snap", SenderID: "bob"},
	}

	result := mergeAgentMessages(live, snapshot)

	if len(result) != 2 {
		t.Fatalf("expected 2 messages after filtering nils, got %d", len(result))
	}
}

// TestIsAgentInFlight_AllStatuses verifies that the in-flight predicate
// correctly classifies every AgentStatus value.  This is the core logic
// that prevents waitForAgentActivity from prematurely settling during
// long LLM generation (the root cause of "context canceled" eval failures).
func TestIsAgentInFlight_AllStatuses(t *testing.T) {
	inFlight := []agent.AgentStatus{
		agent.StatusThinking,
		agent.StatusSpeaking,
		agent.StatusWorking,
		agent.StatusReporting,
	}
	idle := []agent.AgentStatus{
		agent.StatusIdle,
		agent.StatusOffline,
	}

	for _, s := range inFlight {
		assert.True(t, isAgentInFlight(s),
			"status %q should be in-flight (prevents premature settle)", s)
	}
	for _, s := range idle {
		assert.False(t, isAgentInFlight(s),
			"status %q should NOT be in-flight (allows settle)", s)
	}
}

// TestAnyAgentInFlight_DetectsThinkingAgent builds a real AgentRegistry +
// ChatRoomManager backed by an in-memory SQLite DB, registers agents with
// different statuses, and verifies that anyAgentInFlight returns true when any
// member is thinking and false when all are idle.  This exercises the full
// read path (ListMembers → AgentRegistry.Get → GetStatus) that
// waitForAgentActivity relies on during live eval runs.
func TestAnyAgentInFlight_DetectsThinkingAgent(t *testing.T) {
	// ── Arrange: build a minimal engine environment ──
	env, roomID := setupInFlightTestEnv(t)

	runner := &Runner{
		cfg:    &EvalConfig{SettleDelay: defaultSettleDelay},
		env:    env,
		logger: slog.Default(),
	}

	ctx := t.Context()

	// ── Initially all agents idle → not in-flight ──
	assert.False(t, runner.anyAgentInFlight(ctx, roomID),
		"all agents idle → should not be in-flight")

	// ── Set one agent to thinking → in-flight ──
	alice, ok := env.Engine.AgentRegistry.Get("alice")
	assert.True(t, ok, "alice should be in registry")
	alice.SetStatus(agent.StatusThinking)

	assert.True(t, runner.anyAgentInFlight(ctx, roomID),
		"alice thinking → should be in-flight")

	// ── Alice idle, Bob speaking → still in-flight ──
	alice.SetStatus(agent.StatusIdle)
	bob, ok := env.Engine.AgentRegistry.Get("bob")
	assert.True(t, ok, "bob should be in registry")
	bob.SetStatus(agent.StatusSpeaking)

	assert.True(t, runner.anyAgentInFlight(ctx, roomID),
		"bob speaking → should be in-flight")

	// ── All idle again → not in-flight ──
	bob.SetStatus(agent.StatusIdle)
	assert.False(t, runner.anyAgentInFlight(ctx, roomID),
		"all agents idle again → should not be in-flight")
}

// TestAnyAgentInFlight_NonExistentRoom returns false (does not block) when
// the room has no members or does not exist.  This is the safe fallback — if
// we can't check in-flight status, don't prevent settling.
func TestAnyAgentInFlight_NonExistentRoom(t *testing.T) {
	env, _ := setupInFlightTestEnv(t)

	runner := &Runner{
		cfg:    &EvalConfig{SettleDelay: defaultSettleDelay},
		env:    env,
		logger: slog.Default(),
	}

	assert.False(t, runner.anyAgentInFlight(t.Context(), "nonexistent-room"),
		"nonexistent room → should return false (safe fallback)")
}

// TestSettleDelay_DefaultAndOverride verifies that EVAL_SETTLE_DELAY is
// parsed correctly and that the default is 45s.
func TestSettleDelay_DefaultAndOverride(t *testing.T) {
	// Default value when EVAL_SETTLE_DELAY is absent.
	cfg := &EvalConfig{}
	cfg.applyValues(map[string]string{})
	assert.Equal(t, time.Duration(0), cfg.SettleDelay,
		"SettleDelay should be zero before LoadEvalConfig sets default")

	// The default is set in LoadEvalConfig, not applyValues.  Verify it.
	cfg2 := &EvalConfig{SettleDelay: defaultSettleDelay}
	assert.Equal(t, 45*time.Second, cfg2.SettleDelay,
		"defaultSettleDelay should be 45s")

	// Override via EVAL_SETTLE_DELAY.
	cfg3 := &EvalConfig{SettleDelay: defaultSettleDelay}
	cfg3.applyValues(map[string]string{"EVAL_SETTLE_DELAY": "60s"})
	assert.Equal(t, 60*time.Second, cfg3.SettleDelay,
		"EVAL_SETTLE_DELAY=60s should override to 60s")
}

// setupInFlightTestEnv builds a minimal EvalEnv with two agents (alice, bob)
// registered in an AgentRegistry and joined to a room, backed by an in-memory
// SQLite DB.  It returns the env and the room ID so the caller can reference
// the room in anyAgentInFlight calls.
//
// This is a lightweight alternative to share.SetupEngineEnv: it only wires
// the two components anyAgentInFlight reads (AgentRegistry +
// ChatRoomManager), avoiding the full provider/agent bootstrap.  The DB is
// cleaned up via t.Cleanup.
func setupInFlightTestEnv(t *testing.T) (*EvalEnv, string) {
	t.Helper()

	db, err := storage.OpenMemory()
	require.NoError(t, err, "open memory db")
	t.Cleanup(func() { db.Close() })

	require.NoError(t, storage.MigrateCorp(db.DB), "migrate corp db")

	roomRepo := repository.NewRoomRepo(db.DB)
	msgRepo := repository.NewMessageRepo(db.DB)
	agentRepo := repository.NewAgentRepo(db.DB)
	eventBus := engine.NewEventBus()
	chatMgr := engine.NewChatRoomManager(roomRepo, msgRepo, agentRepo, eventBus, "test-corp")

	ctx := context.Background()

	// Insert agent records into the DB first — room_members has a FK to
	// agents, so AddMember will fail with a constraint violation if the
	// agent row doesn't exist.
	for _, name := range []string{"alice", "bob"} {
		require.NoError(t, agentRepo.Create(ctx, &repository.Agent{
			ID:     name,
			CorpID: "test-corp",
			Name:   name,
			Role:   "test-role",
			Level:  "IC",
		}), "create agent %s", name)
	}

	// Create a room and add two agents as members.
	room := &repository.ChatRoom{
		ID:     "room-inflight-test",
		CorpID: "test-corp",
		Name:   "In-Flight Test Room",
	}
	require.NoError(t, roomRepo.CreateRoom(ctx, room), "create room")
	require.NoError(t, roomRepo.AddMember(ctx, room.ID, "alice"), "add alice")
	require.NoError(t, roomRepo.AddMember(ctx, room.ID, "bob"), "add bob")

	// Register agent Runtime instances (no provider needed — we only test
	// status reads).
	registry := engine.NewAgentRegistry()
	require.NoError(t, registry.Register(agent.NewRuntime(
		agent.Profile{ID: "alice", Name: "Alice"}, nil, nil,
	)), "register alice")
	require.NoError(t, registry.Register(agent.NewRuntime(
		agent.Profile{ID: "bob", Name: "Bob"}, nil, nil,
	)), "register bob")

	eng := &engine.Engine{
		AgentRegistry:   registry,
		ChatRoomManager: chatMgr,
	}

	return &EvalEnv{
		EngineEnv: &share.EngineEnv{Engine: eng, DB: db.DB, CorpID: "test-corp"},
	}, room.ID
}
