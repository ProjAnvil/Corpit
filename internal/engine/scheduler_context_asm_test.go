package engine_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// roomAssemblerSetup is a shared fixture for the byte-equal equivalence
// suite. It captures the chatroom + message history + agent metadata
// needed to drive both prompt paths (legacy vs ContextAssembler) against
// the same inputs.
type roomAssemblerSetup struct {
	roomID    string
	agentID   string
	chatMgr   *engine.ChatRoomManager
	registry  *engine.AgentRegistry
	eventBus  *engine.EventBus
	cfg       engine.RoomConversationConfig
	agentRepo *repository.AgentRepo
}

// setupGroupRoomForByteEqualTest creates a group room with two agents
// and the canonical message list, returning the fixture. Use this when
// the test does not need to customise the room name / purpose / type.
func setupGroupRoomForByteEqualTest(t *testing.T) roomAssemblerSetup {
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

	t0 := time.Date(2026, 7, 12, 9, 30, 0, 0, time.UTC)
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
	_ = t0 // timestamps come from the DB; we don't assert on "[HH:MM]" in the room-scheduler path

	registry := engine.NewAgentRegistry()
	cfg := engine.DefaultConversationConfig()
	return roomAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		registry:  registry,
		eventBus:  eventBus,
		cfg:       cfg,
		agentRepo: agentRepo,
	}
}

// buildLegacyAndAssemblerPrompts is the workhorse for the byte-equal
// suite. It builds TWO RoomScheduler instances over the same fixture:
//
//  1. legacy: created via NewRoomScheduler with no ContextAssembler
//     (feature flag OFF path)
//  2. modern: created via NewRoomScheduler + SetContextAssembler with an
//     assembler configured exactly as Engine.StartConversation would
//     (feature flag ON path)
//
// Both then run buildContextPrompt against the same agentID and return
// the two strings for the caller to assert byte-equal.
func buildLegacyAndAssemblerPrompts(t *testing.T, setup roomAssemblerSetup) (legacy, modern string) {
	t.Helper()
	ctx := context.Background()

	// === Legacy path (feature flag OFF) ===
	legacySched := engine.NewRoomScheduler(setup.roomID, setup.cfg, setup.chatMgr, setup.registry, setup.eventBus)
	require.Nil(t, legacySched.ContextAssemblerFieldForTest(),
		"legacy scheduler must NOT have a context assembler wired")

	legacyPrompt, err := legacySched.BuildContextPromptForTest(ctx, setup.agentID)
	require.NoError(t, err, "legacy buildContextPrompt must not error")

	// === Modern path (feature flag ON) ===
	modernSched := engine.NewRoomScheduler(setup.roomID, setup.cfg, setup.chatMgr, setup.registry, setup.eventBus)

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
	sceneSpec := ctxasm.SceneSpec{
		ResolveSenderNames: true,
		IncludeTimestamp:   false,
		IncludeRoomPurpose: true,
		// RoomType left empty → ContextAssembler derives from room.IsDirect()
	}
	modernSched.SetContextAssemblerForTest(assembler, sceneSpec)
	require.NotNil(t, modernSched.ContextAssemblerFieldForTest(),
		"modern scheduler must have a context assembler wired")

	modernPrompt, err := modernSched.BuildContextPromptForTest(ctx, setup.agentID)
	require.NoError(t, err, "modern buildContextPrompt (via ContextAssembler) must not error")

	return legacyPrompt, modernPrompt
}

// TestRoomScheduler_ContextAssembler_ByteEqual_Group is the canonical
// byte-equal test (DSN_36 §6.3 / §9.2): feature flag ON must produce a
// prompt that is byte-for-byte identical to the legacy inlined builder
// for the group-room path. This is the load-bearing assertion of the
// batch — if it ever fails, the migration is NOT behaviour-preserving.
func TestRoomScheduler_ContextAssembler_ByteEqual_Group(t *testing.T) {
	setup := setupGroupRoomForByteEqualTest(t)

	legacy, modern := buildLegacyAndAssemblerPrompts(t, setup)

	// The load-bearing byte-equal assertion. Not assert.Contains, not
	// assert.Equal on substrings — the entire string must match.
	assert.Equal(t, legacy, modern,
		"ContextAssembler output must be byte-equal to legacy buildContextPrompt (group room)")

	// Sanity: the prompt we agreed on actually has the expected shape.
	// If these fail the byte-equal assertion above is meaningless.
	assert.Contains(t, modern, `[Current Room: "Engineering"`)
	assert.Contains(t, modern, "[Room Purpose: Discuss architecture decisions]")
	assert.Contains(t, modern, "[Chat Room Conversation]")
	assert.Contains(t, modern, "[Alice] Hello team")
	assert.Contains(t, modern, "[Human (CEO/Observer)] Sounds good")
	assert.Contains(t, modern, "[SYSTEM] Room phase changed to execution")
	assert.Contains(t, modern, "respond with exactly: [PASS]")
}

// TestRoomScheduler_ContextAssembler_ByteEqual_DM covers the DM-room
// branch: "[Direct Conversation]" label and the "Do NOT use [PASS]"
// footer. The DM path in RoomScheduler DOES emit the Purpose line
// (unlike AutoChat.generateDirectReply), so the fixture creates a DM
// room with a Purpose to exercise that combination.
//
// RoomScheduler's DM detection is room.IsDirect(), so we mark the room
// as RoomTypeDirect via the storage layer (mirrors
// ChatRoomManager.FindOrCreateDM) before driving the schedulers.
func TestRoomScheduler_ContextAssembler_ByteEqual_DM(t *testing.T) {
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
	// RoomRepo does not expose UpdateRoom; flip room_type directly via
	// SQL on the shared DB handle so subsequent GetRoom calls observe
	// the direct-room flag.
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

	setup := roomAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultConversationConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"ContextAssembler output must be byte-equal to legacy buildContextPrompt (DM room)")

	// Sanity: the DM branch actually executed.
	assert.Contains(t, modern, "[Direct Conversation]")
	assert.Contains(t, modern, "This is a private 1-on-1 conversation")
	assert.Contains(t, modern, "Do NOT use [PASS]")
	// RoomScheduler's DM path DOES print Purpose (IncludeRoomPurpose=true).
	assert.Contains(t, modern, "[Room Purpose: Private career guidance]")
	// Never the group PASS instruction.
	assert.NotContains(t, modern, "respond with exactly: [PASS]")
}

// TestRoomScheduler_ContextAssembler_ByteEqual_QuotedRoomName exercises
// the Batch-1 fix where room names containing embedded quotes are
// rendered with the literal-escaped `\"%s\"` form rather than Go's %q
// verb (which would backslash-escape the quotes and break byte-equality
// with the legacy schedulers).
func TestRoomScheduler_ContextAssembler_ByteEqual_QuotedRoomName(t *testing.T) {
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

	setup := roomAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultConversationConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"ContextAssembler output must be byte-equal for room names with embedded quotes")

	// The literal-escaped form must appear in BOTH (no backslash escapes).
	assert.Contains(t, modern, `[Current Room: "Room "Alpha""`)
	assert.NotContains(t, modern, `\"`,
		"embedded quotes must not be backslash-escaped")
}

// TestRoomScheduler_ContextAssembler_FeatureFlagOFF_Default is a
// regression guard: a freshly-constructed RoomScheduler (the
// production default when the feature flag is OFF) must NOT have a
// context assembler wired, so the legacy inlined path runs unchanged.
func TestRoomScheduler_ContextAssembler_FeatureFlagOFF_Default(t *testing.T) {
	setup := setupGroupRoomForByteEqualTest(t)

	sched := engine.NewRoomScheduler(setup.roomID, setup.cfg, setup.chatMgr, setup.registry, setup.eventBus)
	assert.Nil(t, sched.ContextAssemblerFieldForTest(),
		"freshly-constructed scheduler must have nil contextAssembler (feature flag OFF default)")
}

// TestRoomScheduler_ContextAssembler_FetchLimitMatch confirms that the
// ContextAssembler path honours the scheduler's ContextLimit setting —
// if it fetches more (or fewer) messages than the legacy path, the
// rendered prompt diverges and byte-equality breaks. This guards against
// a regression where the Engine wires fetchLimit from a different source
// than cfg.ContextLimit.
func TestRoomScheduler_ContextAssembler_FetchLimitMatch(t *testing.T) {
	setup := setupGroupRoomForByteEqualTest(t)

	// Shrink ContextLimit to 2 — only the last 2 of the 5 seeded messages
	// should appear in BOTH paths' output.
	setup.cfg.ContextLimit = 2

	legacy, modern := buildLegacyAndAssemblerPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold when ContextLimit truncates the message list")

	// The last 2 messages are the system message + Alice's "Decision: ship Friday".
	assert.Contains(t, modern, "[SYSTEM] Room phase changed to execution")
	assert.Contains(t, modern, "[Alice] Decision: we ship Friday.")
	// Earlier messages must be absent from BOTH.
	assert.NotContains(t, modern, "Hello team")
	assert.NotContains(t, modern, "Sounds good")
}

// TestRoomScheduler_ContextAssembler_SenderNameResolution verifies that
// the ContextAssembler path resolves senderIDs to agent display names
// (via AgentResolver) the same way the legacy builder does. The fixture
// includes a non-agent sender ("human" → "Human (CEO/Observer)") and an
// unknown sender (no agent row) — both must render identically under
// flag ON and flag OFF.
func TestRoomScheduler_ContextAssembler_SenderNameResolution(t *testing.T) {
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

	setup := roomAssemblerSetup{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		chatMgr:   mgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultConversationConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"sender-name resolution must match between legacy and assembler paths")

	// Known agent resolved to display name.
	assert.Contains(t, modern, "[Alice] Alice speaks.")
	// "human" magic fallback.
	assert.Contains(t, modern, "[Human (CEO/Observer)] Human speaks.")
	// Unknown sender falls back to raw senderID in BOTH paths.
	assert.Contains(t, modern, "[unknown-id] Mystery speaker.")
}

// TestRoomScheduler_ContextAssembler_OnlySystemMessage is the edge case
// where the room contains only a single system message — no real
// conversation yet. Both paths must agree on the rendered output (no
// panic, no empty prompt).
func TestRoomScheduler_ContextAssembler_OnlySystemMessage(t *testing.T) {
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

	setup := roomAssemblerSetup{
		roomID:    room.ID,
		agentID:   agent.ID,
		chatMgr:   mgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultConversationConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold when the room contains only a system message")
	assert.Contains(t, modern, "[SYSTEM] Room initialised.")
}

// TestRoomScheduler_ContextAssembler_EmptyRoom covers the very first
// turn: a freshly-created room with zero messages. Both paths must
// render the same header + empty message list + footer.
func TestRoomScheduler_ContextAssembler_EmptyRoom(t *testing.T) {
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

	setup := roomAssemblerSetup{
		roomID:    room.ID,
		agentID:   agent.ID,
		chatMgr:   mgr,
		registry:  engine.NewAgentRegistry(),
		eventBus:  eventBus,
		cfg:       engine.DefaultConversationConfig(),
		agentRepo: agentRepo,
	}

	legacy, modern := buildLegacyAndAssemblerPrompts(t, setup)
	assert.Equal(t, legacy, modern,
		"byte-equal must hold for a room with zero messages")
}
