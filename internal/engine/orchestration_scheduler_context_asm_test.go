package engine_test

import (
	"context"
	"math"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// orchAssemblerSetup is the shared fixture for the OrchestrationScheduler
// byte-equal equivalence suite. It captures the chatroom + message history
// + agent registry needed to drive both prompt paths (legacy vs
// ContextAssembler) against the same inputs.
type orchAssemblerSetup struct {
	roomID   string
	agentID  string
	chatMgr  *engine.ChatRoomManager
	registry *engine.AgentRegistry
	eventBus *engine.EventBus
}

// setupOrchRoomForByteEqualTest creates a group room with two agents and a
// canonical message list (text + system messages from mixed senders),
// returning the fixture. The messages intentionally include raw agent IDs
// (not display names), a "human" sender, and a system message — so the
// byte-equal assertion exercises the raw-senderID + timestamp format and
// the uniform "[HH:MM] senderID: content" rendering that
// OrchestrationScheduler applies to every message regardless of type.
func setupOrchRoomForByteEqualTest(t *testing.T) orchAssemblerSetup {
	t.Helper()
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agents := []*repository.Agent{
		{CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"},
		{CorpID: corp.ID, Name: "Bob", Role: "PM", Level: "Manager", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"},
	}
	for _, a := range agents {
		require.NoError(t, agentRepo.Create(context.Background(), a))
	}

	room, err := mgr.CreateRoom(context.Background(),
		"Engineering", "Discuss architecture decisions", "system")
	require.NoError(t, err)

	// Seed messages with mixed senders: known agents, human, system.
	msgs := []struct {
		senderID string
		content  string
		mtype    repository.MessageType
	}{
		{agents[0].ID, "Hello team, let's discuss the architecture.", repository.MessageTypeText},
		{"human", "Sounds good. Alice, please lead.", repository.MessageTypeText},
		{agents[1].ID, "I'll take notes. Also need to confirm the deadline.", repository.MessageTypeText},
		{"system", "Room phase changed to execution", repository.MessageTypeSystem},
		{agents[0].ID, "Decision: we ship Friday. Action item @Bob: release notes.", repository.MessageTypeText},
	}
	for _, m := range msgs {
		_, err := mgr.SendMessage(context.Background(), room.ID, m.senderID, m.content, m.mtype)
		require.NoError(t, err)
	}

	return orchAssemblerSetup{
		roomID:   room.ID,
		agentID:  agents[0].ID,
		chatMgr:  mgr,
		registry: engine.NewAgentRegistry(),
		eventBus: eventBus,
	}
}

// newOrchSchedForTest constructs an OrchestrationScheduler for the given mode
// using the minimum dependencies needed for prompt construction. Concurrent
// and groupchat modes receive a SpeakingCoordinator (required by the
// constructor); groupchat uses round_robin selection to avoid needing
// SocialGraph / TopicTracker. The returned scheduler has NO contextAssembler
// wired — callers that want the flag-ON path must call
// SetContextAssemblerForTest themselves.
func newOrchSchedForTest(t *testing.T, setup orchAssemblerSetup, mode engine.ChatOrchestrationMode) *engine.OrchestrationScheduler {
	t.Helper()
	deps := engine.OrchestrationSchedulerDeps{
		RoomID:   setup.roomID,
		Mode:     mode,
		ChatMgr:  setup.chatMgr,
		Registry: setup.registry,
		EventBus: setup.eventBus,
	}
	if mode == engine.ModeConcurrent || mode == engine.ModeGroupChat {
		deps.Coordinator = engine.NewSpeakingCoordinator(
			engine.DefaultSpeakingCoordinatorConfig(), setup.chatMgr)
	}
	if mode == engine.ModeGroupChat {
		deps.Config = engine.ChatOrchestrationConfig{SelectionFunc: "round_robin"}
	}
	sched, err := engine.NewOrchestrationScheduler(deps)
	require.NoError(t, err)
	return sched
}

// buildOrchLegacyAndAssemblerPrompts is the workhorse for the byte-equal
// suite. It builds TWO OrchestrationScheduler instances over the same
// fixture:
//
//  1. legacy: constructed with no ContextAssembler (feature flag OFF path)
//  2. modern: constructed + SetContextAssembler with an assembler configured
//     exactly as Engine.startOrchestration would (feature flag ON path)
//
// Both then run buildCentralLoopPrompt against the same agentID and return
// the two strings for the caller to assert byte-equal.
func buildOrchLegacyAndAssemblerPrompts(
	t *testing.T,
	setup orchAssemblerSetup,
	mode engine.ChatOrchestrationMode,
) (legacy, modern string) {
	t.Helper()
	ctx := context.Background()

	// === Legacy path (feature flag OFF) ===
	legacySched := newOrchSchedForTest(t, setup, mode)
	require.Nil(t, legacySched.ContextAssemblerFieldForTest(),
		"legacy scheduler must NOT have a context assembler wired")

	legacyPrompt, err := legacySched.BuildCentralLoopPromptForTest(ctx, setup.agentID)
	require.NoError(t, err, "legacy buildCentralLoopPrompt must not error")

	// === Modern path (feature flag ON) ===
	modernSched := newOrchSchedForTest(t, setup, mode)

	est := ctxasm.NewCharsEstimator()
	budget := ctxasm.TokenBudget{
		Total:   math.MaxInt32,
		History: math.MaxInt32, // disables compaction triggering
	}
	compactor := ctxasm.NewConversationCompactor(est, nil)
	assembler := ctxasm.NewContextAssembler(
		setup.chatMgr,
		compactor,
		est,
		budget,
		ctxasm.WithFetchLimit(10), // matches the legacy hardcoded GetMessages limit
	)
	sceneSpec := ctxasm.SceneSpec{
		ResolveSenderNames: false,
		IncludeTimestamp:   true,
		IncludeRoomPurpose: true,
		OrchestrationMode:  string(mode),
		// RoomType left empty — orchestration rooms are always group-type;
		// the assembler derives it from room.IsDirect().
	}
	modernSched.SetContextAssemblerForTest(assembler, sceneSpec)
	require.NotNil(t, modernSched.ContextAssemblerFieldForTest(),
		"modern scheduler must have a context assembler wired")

	modernPrompt, err := modernSched.BuildCentralLoopPromptForTest(ctx, setup.agentID)
	require.NoError(t, err, "modern buildCentralLoopPrompt (via ContextAssembler) must not error")

	return legacyPrompt, modernPrompt
}

// expectedOrchModeInstruction mirrors SceneSpec.modeInstruction /
// OrchestrationScheduler.modeSpecificInstruction so the test can assert the
// exact instruction footer text appears in the byte-equal output.
func expectedOrchModeInstruction(mode engine.ChatOrchestrationMode) string {
	switch mode {
	case engine.ModeSequential:
		return "You are in a strict sequential turn chain (A→B→C). Speak directly to the topic. Do NOT use [PASS]."
	case engine.ModeHandoff:
		return "You are in handoff mode. The current speaker holds the floor. To pass the floor, end your reply with '@name'. If you have nothing to add, briefly defer with '@<next>' instead of [PASS]."
	case engine.ModeConcurrent:
		return "This is a concurrent round. All members speak in parallel. Provide your independent perspective. Do NOT use [PASS]."
	case engine.ModeGroupChat:
		return "This is an orchestrated group chat. The orchestrator decides who speaks next."
	}
	return ""
}

// TestOrchScheduler_ContextAssembler_ByteEqual_AllModes is the canonical
// byte-equal test for OrchestrationScheduler (DSN_36 §6.3 / §9.2 step 2.3):
// for every orchestration mode, feature flag ON must produce a prompt that is
// byte-for-byte identical to the legacy inlined builder. It also verifies
// the mode-specific instruction footer, the [Orchestration Mode: {mode}]
// header, the "Recent conversation:" prefix, and the uniform
// "[HH:MM] senderID: content" message format.
func TestOrchScheduler_ContextAssembler_ByteEqual_AllModes(t *testing.T) {
	setup := setupOrchRoomForByteEqualTest(t)

	modes := []engine.ChatOrchestrationMode{
		engine.ModeSequential,
		engine.ModeHandoff,
		engine.ModeConcurrent,
		engine.ModeGroupChat,
	}

	for _, mode := range modes {
		t.Run(string(mode), func(t *testing.T) {
			legacy, modern := buildOrchLegacyAndAssemblerPrompts(t, setup, mode)

			// The load-bearing byte-equal assertion.
			assert.Equal(t, legacy, modern,
				"ContextAssembler output must be byte-equal to legacy buildCentralLoopPrompt (mode=%s)", mode)

			modeStr := string(mode)
			instruction := expectedOrchModeInstruction(mode)

			// Mode-specific instruction footer.
			assert.Contains(t, modern, instruction,
				"prompt must contain the %s mode instruction footer", modeStr)

			// [Orchestration Mode: {mode}] header.
			assert.Contains(t, modern, "[Orchestration Mode: "+modeStr+"]",
				"prompt must contain the [Orchestration Mode: %s] header", modeStr)

			// "Recent conversation:" prefix.
			assert.Contains(t, modern, "Recent conversation:",
				"prompt must contain the 'Recent conversation:' prefix")

			// Room header + purpose.
			assert.Contains(t, modern, `[Current Room: "Engineering"`)
			assert.Contains(t, modern, "[Room Purpose: Discuss architecture decisions]")

			// Uniform [HH:MM] senderID: content format — same for text and system messages.
			assert.Contains(t, modern, ": Hello team, let's discuss the architecture.")
			assert.Contains(t, modern, ": Room phase changed to execution")

			// Instruction from a DIFFERENT mode must NOT leak in.
			for _, other := range modes {
				if other == mode {
					continue
				}
				otherInstr := expectedOrchModeInstruction(other)
				if otherInstr != "" && otherInstr != instruction {
					assert.NotContains(t, modern, otherInstr,
						"%s prompt must not contain %s instruction", modeStr, other)
				}
			}
		})
	}
}

// TestOrchScheduler_ContextAssembler_RawSenderID_TimestampFormat verifies
// that the OrchestrationScheduler prompt uses raw senderIDs (not resolved
// display names) and the "[HH:MM] senderID: content" timestamp format —
// matching ResolveSenderNames=false + IncludeTimestamp=true in the
// SceneSpec. The fixture includes known agents whose display names (e.g.
// "Alice") must NOT appear as senders; only the raw agent IDs and the
// "human" literal may appear.
func TestOrchScheduler_ContextAssembler_RawSenderID_TimestampFormat(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agents := []*repository.Agent{
		{CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"},
		{CorpID: corp.ID, Name: "Bob", Role: "PM", Level: "Manager", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"},
	}
	for _, a := range agents {
		require.NoError(t, agentRepo.Create(context.Background(), a))
	}

	room, err := mgr.CreateRoom(context.Background(), "Eng", "purpose", "system")
	require.NoError(t, err)

	_, err = mgr.SendMessage(context.Background(), room.ID, agents[0].ID,
		"Message from Alice.", repository.MessageTypeText)
	require.NoError(t, err)
	_, err = mgr.SendMessage(context.Background(), room.ID, "human",
		"Message from human.", repository.MessageTypeText)
	require.NoError(t, err)

	setup := orchAssemblerSetup{
		roomID:   room.ID,
		agentID:  agents[0].ID,
		chatMgr:  mgr,
		registry: engine.NewAgentRegistry(),
		eventBus: eventBus,
	}

	legacy, modern := buildOrchLegacyAndAssemblerPrompts(t, setup, engine.ModeSequential)
	assert.Equal(t, legacy, modern,
		"raw-senderID + timestamp format must be byte-equal")

	// Raw agent ID appears as sender — NOT the display name "Alice".
	assert.Contains(t, modern, agents[0].ID+": Message from Alice.")
	assert.NotContains(t, modern, "Alice: Message from Alice.",
		"Orchestration must use raw senderID, not resolved display name")

	// "human" sender appears literally (no resolution to "Human (CEO/Observer)").
	assert.Contains(t, modern, "human: Message from human.")
	assert.NotContains(t, modern, "Human (CEO/Observer)",
		"Orchestration must use raw senderID for 'human', not the room-scheduler label")

	// Timestamp prefix [HH:MM] must be present on every message line.
	// The exact minute depends on DB time, but the format "[NN:NN] " is invariant.
	assert.Regexp(t, `\[\d{2}:\d{2}\] `+regexp.QuoteMeta(agents[0].ID)+`: Message from Alice\.`, modern)
}

// TestOrchScheduler_ContextAssembler_FanoutPath_ByteEqual verifies the
// event-fanout path's prompt builder (generateFanoutReplyWithMsgID's prompt
// construction, now delegated to buildOrchestrationPrompt). Since step 2.3
// consolidated both the central-loop and fanout prompt sites into
// buildOrchestrationPrompt, this test drives the shared builder directly via
// BuildOrchestrationPromptForTest to assert the fanout path also produces
// byte-equal output under flag ON vs OFF.
func TestOrchScheduler_ContextAssembler_FanoutPath_ByteEqual(t *testing.T) {
	setup := setupOrchRoomForByteEqualTest(t)
	ctx := context.Background()

	// Use concurrent mode (a fanout-path mode) to ensure the scheduler
	// constructs successfully with a coordinator.
	mode := engine.ModeConcurrent

	// Legacy.
	legacySched := newOrchSchedForTest(t, setup, mode)
	require.Nil(t, legacySched.ContextAssemblerFieldForTest())
	legacyPrompt, err := legacySched.BuildOrchestrationPromptForTest(ctx, setup.agentID)
	require.NoError(t, err)

	// Modern.
	modernSched := newOrchSchedForTest(t, setup, mode)
	est := ctxasm.NewCharsEstimator()
	budget := ctxasm.TokenBudget{
		Total:   math.MaxInt32,
		History: math.MaxInt32,
	}
	compactor := ctxasm.NewConversationCompactor(est, nil)
	assembler := ctxasm.NewContextAssembler(
		setup.chatMgr, compactor, est, budget,
		ctxasm.WithFetchLimit(10),
	)
	sceneSpec := ctxasm.SceneSpec{
		ResolveSenderNames: false,
		IncludeTimestamp:   true,
		IncludeRoomPurpose: true,
		OrchestrationMode:  string(mode),
	}
	modernSched.SetContextAssemblerForTest(assembler, sceneSpec)
	require.NotNil(t, modernSched.ContextAssemblerFieldForTest())
	modernPrompt, err := modernSched.BuildOrchestrationPromptForTest(ctx, setup.agentID)
	require.NoError(t, err)

	// Core byte-equal assertion for the fanout path.
	assert.Equal(t, legacyPrompt, modernPrompt,
		"fanout prompt (buildOrchestrationPrompt) must be byte-equal between flag ON and OFF")

	// The fanout path and central-loop path share buildOrchestrationPrompt,
	// so both ForTest entry points must return the same string.
	centralLoopPrompt, err := modernSched.BuildCentralLoopPromptForTest(ctx, setup.agentID)
	require.NoError(t, err)
	assert.Equal(t, centralLoopPrompt, modernPrompt,
		"buildCentralLoopPrompt and buildOrchestrationPrompt must return identical output (shared builder)")
}

// TestOrchScheduler_ContextAssembler_FeatureFlagOFF_Default is a regression
// guard: a freshly-constructed OrchestrationScheduler (the production
// default when the feature flag is OFF) must NOT have a context assembler
// wired, so the legacy inlined path runs unchanged.
func TestOrchScheduler_ContextAssembler_FeatureFlagOFF_Default(t *testing.T) {
	setup := setupOrchRoomForByteEqualTest(t)

	for _, mode := range []engine.ChatOrchestrationMode{
		engine.ModeSequential,
		engine.ModeHandoff,
		engine.ModeConcurrent,
		engine.ModeGroupChat,
	} {
		t.Run(string(mode), func(t *testing.T) {
			sched := newOrchSchedForTest(t, setup, mode)
			assert.Nil(t, sched.ContextAssemblerFieldForTest(),
				"freshly-constructed scheduler must have nil contextAssembler (mode=%s)", mode)
		})
	}
}

// TestOrchScheduler_ContextAssembler_EmptyRoom covers the very first turn:
// a freshly-created room with zero messages. Both paths must render the
// same header + empty message list + footer.
func TestOrchScheduler_ContextAssembler_EmptyRoom(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agent := &repository.Agent{
		CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(context.Background(), agent))

	room, err := mgr.CreateRoom(context.Background(), "Empty", "p", "system")
	require.NoError(t, err)

	setup := orchAssemblerSetup{
		roomID:   room.ID,
		agentID:  agent.ID,
		chatMgr:  mgr,
		registry: engine.NewAgentRegistry(),
		eventBus: eventBus,
	}

	legacy, modern := buildOrchLegacyAndAssemblerPrompts(t, setup, engine.ModeSequential)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold for a room with zero messages")
}

// TestOrchScheduler_ContextAssembler_QuotedRoomName exercises the
// literal-escaped `\"%s\"` room-name rendering. Room names with embedded
// quotes must appear with the literal (non-backslash-escaped) form in both
// the legacy and assembler paths, preserving byte-equality.
func TestOrchScheduler_ContextAssembler_QuotedRoomName(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agent := &repository.Agent{
		CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(context.Background(), agent))

	room, err := mgr.CreateRoom(context.Background(),
		`Room "Alpha"`, "Project planning", "system")
	require.NoError(t, err)

	_, err = mgr.SendMessage(context.Background(), room.ID, agent.ID,
		"Decided on the alpha plan.", repository.MessageTypeText)
	require.NoError(t, err)

	setup := orchAssemblerSetup{
		roomID:   room.ID,
		agentID:  agent.ID,
		chatMgr:  mgr,
		registry: engine.NewAgentRegistry(),
		eventBus: eventBus,
	}

	legacy, modern := buildOrchLegacyAndAssemblerPrompts(t, setup, engine.ModeSequential)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold for room names with embedded quotes")

	assert.Contains(t, modern, `[Current Room: "Room "Alpha""`)
	assert.NotContains(t, modern, `\"`,
		"embedded quotes must not be backslash-escaped")
}

// TestOrchScheduler_ContextAssembler_FetchLimitMatch confirms that the
// ContextAssembler path honours the OrchestrationScheduler's hardcoded
// fetchLimit of 10. Since both paths call GetMessages with limit 10, the
// rendered prompts must match even when the room has more than 10 messages.
func TestOrchScheduler_ContextAssembler_FetchLimitMatch(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agent := &repository.Agent{
		CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC",
		Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}",
	}
	require.NoError(t, agentRepo.Create(context.Background(), agent))

	room, err := mgr.CreateRoom(context.Background(), "Eng", "purpose", "system")
	require.NoError(t, err)

	// Seed 12 messages — more than the hardcoded limit of 10.
	for i := range 12 {
		_, err := mgr.SendMessage(context.Background(), room.ID, agent.ID,
			"Message "+string(rune('A'+i)), repository.MessageTypeText)
		require.NoError(t, err)
	}

	setup := orchAssemblerSetup{
		roomID:   room.ID,
		agentID:  agent.ID,
		chatMgr:  mgr,
		registry: engine.NewAgentRegistry(),
		eventBus: eventBus,
	}

	legacy, modern := buildOrchLegacyAndAssemblerPrompts(t, setup, engine.ModeSequential)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold when the room has more messages than the fetchLimit")

	// The last 10 of 12 messages should appear; the first 2 should not.
	assert.Contains(t, modern, "Message L")    // 12th message (index 11)
	assert.NotContains(t, modern, "Message A") // 1st message (index 0)
	assert.NotContains(t, modern, "Message B") // 2nd message (index 1)
}
