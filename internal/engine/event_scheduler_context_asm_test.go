package engine_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// eventAssemblerSetup is a shared fixture for the EventDrivenScheduler
// byte-equal equivalence suite (DSN_36 §6.2 step 2.1). It captures the
// chatroom + message history + agent metadata needed to drive both prompt
// paths (legacy vs ContextAssembler) against the same inputs.
type eventAssemblerSetup struct {
	roomID    string
	agentID   string
	chatMgr   *engine.ChatRoomManager
	taskMgr   *engine.TaskManager
	registry  *engine.AgentRegistry
	eventBus  *engine.EventBus
	cfg       engine.EventDrivenConfig
	agentRepo *repository.AgentRepo
}

// setupGroupRoomForEventByteEqualTest creates a group room with two agents
// and the canonical message list, returning the fixture. Use this when the
// test does not need to customise the room name / purpose / type.
func setupGroupRoomForEventByteEqualTest(t *testing.T) eventAssemblerSetup {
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

	// Confirm the DB-level invariant that guarantees byte-equal: phase is
	// never empty for a valid room (NOT NULL DEFAULT 'planning' CHECK).
	phase, err := mgr.GetRoomPhase(context.Background(), room.ID)
	require.NoError(t, err)
	require.NotEmpty(t, string(phase),
		"phase must never be empty — byte-equal contract depends on it (DB CHECK constraint enforces this)")

	taskMgr := engine.NewTaskManager(
		repository.NewTaskRepo(db.DB),
		repository.NewArtifactRepo(db.DB),
		mgr, eventBus, corp.ID,
	)
	registry := engine.NewAgentRegistry()
	cfg := engine.DefaultEventDrivenConfig()
	return eventAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		taskMgr:   taskMgr,
		registry:  registry,
		eventBus:  eventBus,
		cfg:       cfg,
		agentRepo: agentRepo,
	}
}

// buildLegacyAndAssemblerEventPrompts is the workhorse for the
// EventDrivenScheduler byte-equal suite. It builds TWO scheduler instances
// over the same fixture:
//
//  1. legacy: created via NewEventDrivenScheduler with no ContextAssembler
//     (feature flag OFF path)
//  2. modern: created via NewEventDrivenScheduler + SetContextAssembler
//     with an assembler configured exactly as
//     Engine.StartEventDrivenConversation would (feature flag ON path)
//
// Both then run buildContextPrompt against the same agentID and return
// the two strings for the caller to assert byte-equal.
func buildLegacyAndAssemblerEventPrompts(t *testing.T, setup eventAssemblerSetup) (legacy, modern string) {
	t.Helper()
	ctx := context.Background()

	// === Legacy path (feature flag OFF) ===
	legacySched := engine.NewEventDrivenScheduler(setup.roomID, setup.cfg, setup.chatMgr, setup.taskMgr, setup.registry, setup.eventBus)
	require.Nil(t, legacySched.ContextAssemblerFieldForTest(),
		"legacy scheduler must NOT have a context assembler wired")

	legacyPrompt, err := legacySched.BuildContextPromptForTest(ctx, setup.agentID)
	require.NoError(t, err, "legacy buildContextPrompt must not error")

	// === Modern path (feature flag ON) ===
	modernSched := engine.NewEventDrivenScheduler(setup.roomID, setup.cfg, setup.chatMgr, setup.taskMgr, setup.registry, setup.eventBus)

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
		ctxasm.WithResolver(ctxasm.NewAgentResolver(setup.agentRepo)),
		ctxasm.WithFetchLimit(setup.cfg.ContextLimit),
	)
	// SceneSpec mirrors what Engine.StartEventDrivenConversation wires
	// (engine.go:1309-1315): ResolveSenderNames=true, IncludeTimestamp=false,
	// IncludeRoomPurpose=true, RoomType="" (derived per-call), Phase left
	// empty (overridden per-call by buildContextPrompt from GetRoomPhase).
	sceneSpec := ctxasm.SceneSpec{
		ResolveSenderNames: true,
		IncludeTimestamp:   false,
		IncludeRoomPurpose: true,
	}
	modernSched.SetContextAssemblerForTest(assembler, sceneSpec)
	require.NotNil(t, modernSched.ContextAssemblerFieldForTest(),
		"modern scheduler must have a context assembler wired")

	modernPrompt, err := modernSched.BuildContextPromptForTest(ctx, setup.agentID)
	require.NoError(t, err, "modern buildContextPrompt (via ContextAssembler) must not error")

	return legacyPrompt, modernPrompt
}

// TestEventDrivenScheduler_ContextAssembler_ByteEqual_Group is the
// canonical byte-equal test (DSN_36 §6.3 / §9.2): feature flag ON must
// produce a prompt that is byte-for-byte identical to the legacy inlined
// builder for the group-room path — including the Phase label that is
// unique to EventDrivenScheduler (vs RoomScheduler which omits it).
func TestEventDrivenScheduler_ContextAssembler_ByteEqual_Group(t *testing.T) {
	setup := setupGroupRoomForEventByteEqualTest(t)

	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)

	// The load-bearing byte-equal assertion.
	assert.Equal(t, legacy, modern,
		"ContextAssembler output must be byte-equal to legacy buildContextPrompt (group room)")

	// Sanity: the prompt has the expected EventDriven shape — especially
	// the Phase label which is the key difference from RoomScheduler.
	assert.Contains(t, modern, `[Current Room: "Engineering"`)
	assert.Contains(t, modern, "[Room Purpose: Discuss architecture decisions]")
	// Phase label with the actual phase value ("planning" is the default).
	assert.Contains(t, modern, "[Chat Room Conversation — Phase: planning]")
	assert.Contains(t, modern, "[Alice] Hello team")
	assert.Contains(t, modern, "[Human (CEO/Observer)] Sounds good")
	assert.Contains(t, modern, "[SYSTEM] Room phase changed to execution")
	assert.Contains(t, modern, "respond with exactly: [PASS]")
}

// TestEventDrivenScheduler_ContextAssembler_ByteEqual_DM covers the DM-room
// branch: "[Direct Conversation]" label and the "Do NOT use [PASS]" footer.
// The DM path does not render a Phase label in either legacy or assembler
// path, so byte-equal holds trivially for the scene label.
func TestEventDrivenScheduler_ContextAssembler_ByteEqual_DM(t *testing.T) {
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
		"Mentorship", "Private career guidance", "system")
	require.NoError(t, err)

	// Mark the room as DM (mirrors ChatRoomManager.FindOrCreateDM).
	_, err = db.DB.ExecContext(context.Background(),
		`UPDATE chatrooms SET room_type = ? WHERE id = ?`,
		repository.RoomTypeDirect, room.ID)
	require.NoError(t, err)

	msgs := []struct {
		senderID string
		content  string
		mtype    repository.MessageType
	}{
		{agents[0].ID, "Let's talk about your career goals.", repository.MessageTypeText},
		{"human", "I'd like to grow into a tech lead role.", repository.MessageTypeText},
	}
	for _, m := range msgs {
		_, err := mgr.SendMessage(context.Background(), room.ID, m.senderID, m.content, m.mtype)
		require.NoError(t, err)
	}

	taskMgr := engine.NewTaskManager(
		repository.NewTaskRepo(db.DB),
		repository.NewArtifactRepo(db.DB),
		mgr, eventBus, corp.ID,
	)
	setup := eventAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		taskMgr:   taskMgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultEventDrivenConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"ContextAssembler output must be byte-equal to legacy buildContextPrompt (DM room)")

	// Sanity: the DM branch actually executed.
	assert.Contains(t, modern, "[Direct Conversation]")
	assert.Contains(t, modern, "This is a private 1-on-1 conversation")
	assert.Contains(t, modern, "Do NOT use [PASS]")
	// EventDrivenScheduler DM path DOES print Purpose (IncludeRoomPurpose=true).
	assert.Contains(t, modern, "[Room Purpose: Private career guidance]")
	// Never the group Phase label or PASS instruction.
	assert.NotContains(t, modern, "[Chat Room Conversation — Phase:")
	assert.NotContains(t, modern, "respond with exactly: [PASS]")
}

// TestEventDrivenScheduler_ContextAssembler_ByteEqual_QuotedRoomName
// exercises the case where room names contain embedded quotes — rendered
// with the literal-escaped `\"%s\"` form in both paths.
func TestEventDrivenScheduler_ContextAssembler_ByteEqual_QuotedRoomName(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agents := []*repository.Agent{
		{CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"},
	}
	for _, a := range agents {
		require.NoError(t, agentRepo.Create(context.Background(), a))
	}

	room, err := mgr.CreateRoom(context.Background(),
		`Room "Alpha"`, "Project planning", "system")
	require.NoError(t, err)

	_, err = mgr.SendMessage(context.Background(), room.ID, agents[0].ID,
		"Decided on the alpha plan.", repository.MessageTypeText)
	require.NoError(t, err)

	taskMgr := engine.NewTaskManager(
		repository.NewTaskRepo(db.DB),
		repository.NewArtifactRepo(db.DB),
		mgr, eventBus, corp.ID,
	)
	setup := eventAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		taskMgr:   taskMgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultEventDrivenConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"ContextAssembler output must be byte-equal for room names with embedded quotes")
	assert.Contains(t, modern, `[Current Room: "Room "Alpha""`)
	assert.NotContains(t, modern, `\"`,
		"embedded quotes must not be backslash-escaped")
}

// TestEventDrivenScheduler_ContextAssembler_FeatureFlagOFF_Default is a
// regression guard: a freshly-constructed EventDrivenScheduler (the
// production default when the feature flag is OFF) must NOT have a
// context assembler wired, so the legacy inlined path runs unchanged.
func TestEventDrivenScheduler_ContextAssembler_FeatureFlagOFF_Default(t *testing.T) {
	setup := setupGroupRoomForEventByteEqualTest(t)

	sched := engine.NewEventDrivenScheduler(setup.roomID, setup.cfg, setup.chatMgr, setup.taskMgr, setup.registry, setup.eventBus)
	assert.Nil(t, sched.ContextAssemblerFieldForTest(),
		"freshly-constructed scheduler must have nil contextAssembler (feature flag OFF default)")
}

// TestEventDrivenScheduler_ContextAssembler_FetchLimitMatch confirms that
// the ContextAssembler path honours the scheduler's ContextLimit setting.
func TestEventDrivenScheduler_ContextAssembler_FetchLimitMatch(t *testing.T) {
	setup := setupGroupRoomForEventByteEqualTest(t)

	// Shrink ContextLimit to 2 — only the last 2 of the 5 seeded messages
	// should appear in BOTH paths' output.
	setup.cfg.ContextLimit = 2

	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold when ContextLimit truncates the message list")

	// The last 2 messages are the system message + Alice's "Decision: ship Friday".
	assert.Contains(t, modern, "[SYSTEM] Room phase changed to execution")
	assert.Contains(t, modern, "[Alice] Decision: we ship Friday.")
	// Earlier messages must be absent from BOTH.
	assert.NotContains(t, modern, "Hello team")
	assert.NotContains(t, modern, "Sounds good")
}

// TestEventDrivenScheduler_ContextAssembler_SenderNameResolution verifies
// that the ContextAssembler path resolves senderIDs to agent display names
// the same way the legacy builder does — including the "human" magic
// fallback and unknown sender IDs.
func TestEventDrivenScheduler_ContextAssembler_SenderNameResolution(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agents := []*repository.Agent{
		{CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5", Config: "{}"},
	}
	for _, a := range agents {
		require.NoError(t, agentRepo.Create(context.Background(), a))
	}

	room, err := mgr.CreateRoom(context.Background(), "Eng", "purpose", "system")
	require.NoError(t, err)

	// Mix of senders: known agent, "human" (magic fallback), unknown id.
	msgs := []struct {
		senderID string
		content  string
	}{
		{agents[0].ID, "Alice speaks."},
		{"human", "Human speaks."},
		{"unknown-id", "Mystery speaker."},
	}
	for _, m := range msgs {
		_, err := mgr.SendMessage(context.Background(), room.ID, m.senderID, m.content, repository.MessageTypeText)
		require.NoError(t, err)
	}

	taskMgr := engine.NewTaskManager(
		repository.NewTaskRepo(db.DB),
		repository.NewArtifactRepo(db.DB),
		mgr, eventBus, corp.ID,
	)
	setup := eventAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		taskMgr:   taskMgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultEventDrivenConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"sender-name resolution must match between legacy and assembler paths")

	// Known agent resolved to display name.
	assert.Contains(t, modern, "[Alice] Alice speaks.")
	// "human" magic fallback.
	assert.Contains(t, modern, "[Human (CEO/Observer)] Human speaks.")
	// Unknown sender falls back to raw senderID in BOTH paths.
	assert.Contains(t, modern, "[unknown-id] Mystery speaker.")
}

// TestEventDrivenScheduler_ContextAssembler_PhaseNeverEmpty is the
// invariant guard for the byte-equal contract: the DB schema guarantees
// phase is never empty (NOT NULL DEFAULT 'planning' CHECK(phase IN
// ('planning','execution','review'))). If this invariant ever breaks, the
// legacy path would render "[Chat Room Conversation — Phase: ]" (trailing
// colon) while the assembler path renders "[Chat Room Conversation]" (no
// Phase tag) — breaking byte-equal. This test will fail loudly in that case.
func TestEventDrivenScheduler_ContextAssembler_PhaseNeverEmpty(t *testing.T) {
	setup := setupGroupRoomForEventByteEqualTest(t)
	ctx := context.Background()

	// Default phase after CreateRoom.
	phase, err := setup.chatMgr.GetRoomPhase(ctx, setup.roomID)
	require.NoError(t, err)
	assert.NotEmpty(t, string(phase), "default phase must be non-empty (planning)")
	assert.Equal(t, repository.RoomPhasePlanning, phase)

	// Transition to execution and verify.
	require.NoError(t, setup.chatMgr.TransitionPhase(ctx, setup.roomID, repository.RoomPhaseExecution))
	phase, err = setup.chatMgr.GetRoomPhase(ctx, setup.roomID)
	require.NoError(t, err)
	assert.NotEmpty(t, string(phase), "execution phase must be non-empty")
	assert.Equal(t, repository.RoomPhaseExecution, phase)

	// Byte-equal must still hold after phase transition (phase label changes
	// but both paths render the same new phase value).
	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold after phase transition to execution")
	assert.Contains(t, modern, "[Chat Room Conversation — Phase: execution]")
}

// TestEventDrivenScheduler_ContextAssembler_OnlySystemMessage is the edge
// case where the room contains only a single system message.
func TestEventDrivenScheduler_ContextAssembler_OnlySystemMessage(t *testing.T) {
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

	_, err = mgr.SendMessage(context.Background(), room.ID, "system",
		"Room initialised.", repository.MessageTypeSystem)
	require.NoError(t, err)

	taskMgr := engine.NewTaskManager(
		repository.NewTaskRepo(db.DB),
		repository.NewArtifactRepo(db.DB),
		mgr, eventBus, corp.ID,
	)
	setup := eventAssemblerSetup{
		roomID:    room.ID,
		agentID:   agent.ID,
		chatMgr:   mgr,
		taskMgr:   taskMgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultEventDrivenConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold when the room contains only a system message")
	assert.Contains(t, modern, "[SYSTEM] Room initialised.")
}

// TestEventDrivenScheduler_ContextAssembler_EmptyRoom covers the very first
// turn: a freshly-created room with zero messages.
func TestEventDrivenScheduler_ContextAssembler_EmptyRoom(t *testing.T) {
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

	taskMgr := engine.NewTaskManager(
		repository.NewTaskRepo(db.DB),
		repository.NewArtifactRepo(db.DB),
		mgr, eventBus, corp.ID,
	)
	setup := eventAssemblerSetup{
		roomID:    room.ID,
		agentID:   agent.ID,
		chatMgr:   mgr,
		taskMgr:   taskMgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultEventDrivenConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerEventPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold for a room with zero messages")
}
