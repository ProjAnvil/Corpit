package engine_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	ctxasm "github.com/ProjAnvil/Corpit/internal/agent/context"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// ---------------------------------------------------------------------------
// Echo providers — return the prompt verbatim as the response so that
// generateReply / generateDirectReply / generateDirectReplyStream echo
// back the *assembled prompt* rather than a canned reply. This lets the
// byte-equal suite compare the ContextAssembler output against the
// legacy inlined builder without calling a real LLM.
// ---------------------------------------------------------------------------

// echoProvider implements provider.AIProvider. QuerySync echoes the
// prompt back as the assistant response.
type echoProvider struct{}

func (echoProvider) Name() string               { return "echo" }
func (echoProvider) Ping(context.Context) error { return nil }
func (echoProvider) SupportsTools() bool        { return false }
func (echoProvider) Close() error               { return nil }
func (echoProvider) QuerySync(_ context.Context, prompt string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{{
			Type: provider.ContentText,
			Text: prompt,
		}},
	}}, nil
}

// echoStreamingProvider implements both AIProvider and StreamingProvider.
// QueryStream echoes the prompt back through the callback and the final
// ProviderMessage — exercising the same delta-event path that
// generateDirectReplyStream wires up in production.
type echoStreamingProvider struct{}

func (echoStreamingProvider) Name() string               { return "echo-stream" }
func (echoStreamingProvider) Ping(context.Context) error { return nil }
func (echoStreamingProvider) SupportsTools() bool        { return false }
func (echoStreamingProvider) Close() error               { return nil }
func (echoStreamingProvider) QuerySync(_ context.Context, prompt string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{{
			Type: provider.ContentText,
			Text: prompt,
		}},
	}}, nil
}
func (echoStreamingProvider) QueryStream(_ context.Context, prompt string, _ *provider.QueryOptions, cb provider.StreamCallback) ([]provider.ProviderMessage, error) {
	if cb != nil {
		cb(prompt)
	}
	return []provider.ProviderMessage{{
		Role: provider.RoleAssistant,
		Content: []provider.ContentBlock{{
			Type: provider.ContentText,
			Text: prompt,
		}},
	}}, nil
}

// ---------------------------------------------------------------------------
// Fixture
// ---------------------------------------------------------------------------

// autoChatByteEqualFixture holds the shared inputs for the AutoChat
// byte-equal suite.
type autoChatByteEqualFixture struct {
	roomID    string
	agentID   string
	agentID2  string
	chatMgr   *engine.ChatRoomManager
	registry  *engine.AgentRegistry
	eventBus  *engine.EventBus
	agentRepo *repository.AgentRepo
}

// setupAutoChatByteEqualTest creates a room (group or DM) with two agents
// and the canonical message list, returning the fixture. When isDM is
// true the room is marked RoomTypeDirect (mirrors ChatRoomManager
// .FindOrCreateDM) so both the legacy branching and the ContextAssembler
// derivation agree it is a 1-on-1 conversation.
func setupAutoChatByteEqualTest(t *testing.T, isDM bool) autoChatByteEqualFixture {
	t.Helper()
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newChatRoomManager(db, corp.ID)
	agentRepo := repository.NewAgentRepo(db.DB)

	agents := []*repository.Agent{
		{CorpID: corp.ID, Name: "Alice", Role: "Engineer", Level: "IC", Provider: "echo", Model: "test", Config: "{}"},
		{CorpID: corp.ID, Name: "Bob", Role: "PM", Level: "Manager", Provider: "echo", Model: "test", Config: "{}"},
	}
	for _, a := range agents {
		require.NoError(t, agentRepo.Create(context.Background(), a))
	}

	room, err := mgr.CreateRoom(context.Background(),
		"Engineering", "Discuss architecture decisions", "system")
	require.NoError(t, err)

	if isDM {
		_, err = db.DB.ExecContext(context.Background(),
			`UPDATE chatrooms SET room_type = ? WHERE id = ?`,
			repository.RoomTypeDirect, room.ID)
		require.NoError(t, err)
	}

	msgs := []struct {
		senderID string
		content  string
		mtype    repository.MessageType
	}{
		{agents[0].ID, "Hello team, let's discuss the architecture.", repository.MessageTypeText},
		{"human", "Sounds good. Alice, please lead.", repository.MessageTypeText},
		{agents[1].ID, "I'll take notes. Also need to confirm the deadline.", repository.MessageTypeText},
	}
	for _, m := range msgs {
		_, err := mgr.SendMessage(context.Background(), room.ID, m.senderID, m.content, m.mtype)
		require.NoError(t, err)
	}

	registry := engine.NewAgentRegistry()
	return autoChatByteEqualFixture{
		roomID:    room.ID,
		agentID:   agents[0].ID,
		agentID2:  agents[1].ID,
		chatMgr:   mgr,
		registry:  registry,
		eventBus:  eventBus,
		agentRepo: agentRepo,
	}
}

// autoChatSceneSpec returns the base SceneSpec that
// Engine.StartAutoConversation wires for the AutoChatScheduler
// (DSN_36 §6.2 B3.0.B): ResolveSenderNames=false, IncludeTimestamp=true,
// IncludeRoomPurpose=true, RoomType="" (derived per-call from
// room.IsDirect()).
func autoChatSceneSpec() ctxasm.SceneSpec {
	return ctxasm.SceneSpec{
		ResolveSenderNames: false,
		IncludeTimestamp:   true,
		IncludeRoomPurpose: true,
		// RoomType left empty → assembler derives group/direct from room.
	}
}

// newAutoChatSchedulerWithAssembler builds an AutoChatScheduler with the
// ContextAssembler wired (feature flag ON). The assembler's fetchLimit
// is 10 — matching the legacy hardcoded limit and the value
// Engine.StartAutoConversation injects (B3.0.C).
func newAutoChatSchedulerWithAssembler(t *testing.T, f autoChatByteEqualFixture) *engine.AutoChatScheduler {
	t.Helper()
	est := ctxasm.NewCharsEstimator()
	budget := ctxasm.TokenBudget{
		Total:   math.MaxInt32,
		History: math.MaxInt32, // disables compaction triggering
	}
	compactor := ctxasm.NewConversationCompactor(est, nil)
	assembler := ctxasm.NewContextAssembler(
		f.chatMgr,
		compactor,
		est,
		budget,
		ctxasm.WithFetchLimit(10),
	)
	sched := engine.NewAutoChatScheduler(
		f.roomID,
		engine.DefaultAutoChatConfig(),
		f.chatMgr,
		f.registry,
		f.eventBus,
		nil, // socialGraph — not used by generate functions
		nil, // topicTracker
		nil, // coordinator
		nil, // memManager
		nil, // decisionRepo
	)
	sched.SetContextAssemblerForTest(assembler, autoChatSceneSpec())
	require.NotNil(t, sched.ContextAssemblerFieldForTest(),
		"modern scheduler must have a context assembler wired")
	return sched
}

// newAutoChatSchedulerLegacy builds an AutoChatScheduler without a
// ContextAssembler (feature flag OFF). The legacy inlined prompt builder
// runs unchanged.
func newAutoChatSchedulerLegacy(t *testing.T, f autoChatByteEqualFixture) *engine.AutoChatScheduler {
	t.Helper()
	sched := engine.NewAutoChatScheduler(
		f.roomID,
		engine.DefaultAutoChatConfig(),
		f.chatMgr,
		f.registry,
		f.eventBus,
		nil, nil, nil, nil, nil,
	)
	assert.Nil(t, sched.ContextAssemblerFieldForTest(),
		"legacy scheduler must NOT have a context assembler wired")
	return sched
}

// makeEchoRuntime builds an agent.Runtime with the given provider for the
// fixture's primary agent. The profile uses the agent's DB-assigned ID
// so rt.Profile.ID matches the senderID stored in the message history.
// Named makeEchoRuntime (not makeRuntime) to avoid clashing with the
// helper in registry_test.go.
func makeEchoRuntime(t *testing.T, f autoChatByteEqualFixture, prov provider.AIProvider) *agent.Runtime {
	t.Helper()
	profile := agent.Profile{
		ID:            f.agentID,
		Name:          "Alice",
		Role:          "Engineer",
		Participation: agent.DefaultParticipationConfig(),
	}
	return agent.NewRuntime(profile, prov, nil)
}

// ---------------------------------------------------------------------------
// Core byte-equal tests
// ---------------------------------------------------------------------------

// TestAutoChatScheduler_ContextAssembler_ByteEqual_GroupReply is the
// canonical byte-equal test (DSN_36 §6.3 / §9.2) for the group-reply
// path (generateReply): feature flag ON must produce a prompt that is
// byte-for-byte identical to the legacy inlined builder. The echo
// provider returns the prompt verbatim, so generateReply's return value
// IS the assembled prompt string.
func TestAutoChatScheduler_ContextAssembler_ByteEqual_GroupReply(t *testing.T) {
	f := setupAutoChatByteEqualTest(t, false /* group */)
	msg := &repository.Message{RoomID: f.roomID, SenderID: "human", Content: "trigger"}

	// Legacy (flag OFF).
	legacySched := newAutoChatSchedulerLegacy(t, f)
	rtLegacy := makeEchoRuntime(t, f, echoProvider{})
	legacyPrompt, err := legacySched.GenerateReplyForTest(context.Background(), rtLegacy, msg)
	require.NoError(t, err, "legacy generateReply must not error")

	// Modern (flag ON).
	modernSched := newAutoChatSchedulerWithAssembler(t, f)
	rtModern := makeEchoRuntime(t, f, echoProvider{})
	modernPrompt, err := modernSched.GenerateReplyForTest(context.Background(), rtModern, msg)
	require.NoError(t, err, "modern generateReply (via ContextAssembler) must not error")

	// The load-bearing byte-equal assertion.
	assert.Equal(t, legacyPrompt, modernPrompt,
		"ContextAssembler output must be byte-equal to legacy generateReply (group room)")

	// Sanity: the group path actually executed.
	assert.Contains(t, modernPrompt, `[Current Room: "Engineering"`)
	assert.Contains(t, modernPrompt, "[Room Purpose: Discuss architecture decisions]")
	assert.Contains(t, modernPrompt, "Recent conversation:")
	assert.Contains(t, modernPrompt, "Respond naturally to the conversation. Be concise.")
	// Raw senderID (no name resolution).
	assert.Contains(t, modernPrompt, f.agentID+": Hello team")
	assert.Contains(t, modernPrompt, "human: Sounds good")
}

// TestAutoChatScheduler_ContextAssembler_ByteEqual_DirectReply covers the
// DM path (generateDirectReply): "[Direct Conversation]" label, the "Do
// NOT use [PASS]" footer, and suppression of the Purpose line.
func TestAutoChatScheduler_ContextAssembler_ByteEqual_DirectReply(t *testing.T) {
	f := setupAutoChatByteEqualTest(t, true /* DM */)
	msg := &repository.Message{RoomID: f.roomID, SenderID: "human", Content: "trigger"}

	legacySched := newAutoChatSchedulerLegacy(t, f)
	rtLegacy := makeEchoRuntime(t, f, echoProvider{})
	legacyPrompt, err := legacySched.GenerateDirectReplyForTest(context.Background(), rtLegacy, msg)
	require.NoError(t, err)

	modernSched := newAutoChatSchedulerWithAssembler(t, f)
	rtModern := makeEchoRuntime(t, f, echoProvider{})
	modernPrompt, err := modernSched.GenerateDirectReplyForTest(context.Background(), rtModern, msg)
	require.NoError(t, err)

	assert.Equal(t, legacyPrompt, modernPrompt,
		"ContextAssembler output must be byte-equal to legacy generateDirectReply (DM room)")

	// Sanity: the DM branch actually executed.
	assert.Contains(t, modernPrompt, "[Direct Conversation]")
	assert.Contains(t, modernPrompt, "Do NOT use [PASS]")
	// DM path suppresses the Purpose line.
	assert.NotContains(t, modernPrompt, "[Room Purpose:")
	// Never the group PASS instruction or "Respond naturally" footer.
	assert.NotContains(t, modernPrompt, "Respond naturally")
}

// TestAutoChatScheduler_ContextAssembler_ByteEqual_DirectReplyStream
// covers the streaming DM path (generateDirectReplyStream). Uses an
// echoStreamingProvider so the prompt is returned through both the delta
// callback and the final ChatResult.Response.
func TestAutoChatScheduler_ContextAssembler_ByteEqual_DirectReplyStream(t *testing.T) {
	f := setupAutoChatByteEqualTest(t, true /* DM */)
	msg := &repository.Message{RoomID: f.roomID, SenderID: "human", Content: "trigger"}

	legacySched := newAutoChatSchedulerLegacy(t, f)
	rtLegacy := makeEchoRuntime(t, f, echoStreamingProvider{})
	legacyPrompt, err := legacySched.GenerateDirectReplyStreamForTest(
		context.Background(), rtLegacy, msg, f.agentID, "stream-legacy")
	require.NoError(t, err)

	modernSched := newAutoChatSchedulerWithAssembler(t, f)
	rtModern := makeEchoRuntime(t, f, echoStreamingProvider{})
	modernPrompt, err := modernSched.GenerateDirectReplyStreamForTest(
		context.Background(), rtModern, msg, f.agentID, "stream-modern")
	require.NoError(t, err)

	assert.Equal(t, legacyPrompt, modernPrompt,
		"ContextAssembler output must be byte-equal to legacy generateDirectReplyStream (DM room)")
}

// ---------------------------------------------------------------------------
// Prompt-unification test
// ---------------------------------------------------------------------------

// TestAutoChatScheduler_DirectReplyStream_Matches_DirectReply verifies
// that after step 2.2 the stream and non-stream DM paths produce
// IDENTICAL prompts — the core benefit of unifying the three generate
// functions onto a single ContextAssembler delegation. Before the
// migration, generateDirectReply and generateDirectReplyStream each
// maintained their own copy of the prompt string; any divergence was
// invisible until production. Now both derive from the same SceneSpec
// + ContextAssembler, so a byte-equal comparison between the two paths
// is possible and must hold.
func TestAutoChatScheduler_DirectReplyStream_Matches_DirectReply(t *testing.T) {
	f := setupAutoChatByteEqualTest(t, true /* DM */)
	msg := &repository.Message{RoomID: f.roomID, SenderID: "human", Content: "trigger"}

	sched := newAutoChatSchedulerWithAssembler(t, f)

	rtSync := makeEchoRuntime(t, f, echoProvider{})
	directPrompt, err := sched.GenerateDirectReplyForTest(context.Background(), rtSync, msg)
	require.NoError(t, err)

	rtStream := makeEchoRuntime(t, f, echoStreamingProvider{})
	streamPrompt, err := sched.GenerateDirectReplyStreamForTest(
		context.Background(), rtStream, msg, f.agentID, "stream-test")
	require.NoError(t, err)

	assert.Equal(t, directPrompt, streamPrompt,
		"generateDirectReply and generateDirectReplyStream must produce identical prompts (flag ON)")
}

// ---------------------------------------------------------------------------
// Format and behaviour verification
// ---------------------------------------------------------------------------

// TestAutoChatScheduler_ContextAssembler_RawSenderID verifies that the
// AutoChat path does NOT resolve senderIDs to agent display names
// (ResolveSenderNames=false). The raw agent ID and the literal "human"
// string appear in the prompt as-is, matching the legacy behaviour.
func TestAutoChatScheduler_ContextAssembler_RawSenderID(t *testing.T) {
	f := setupAutoChatByteEqualTest(t, false /* group */)
	msg := &repository.Message{RoomID: f.roomID, SenderID: "human", Content: "trigger"}

	sched := newAutoChatSchedulerWithAssembler(t, f)
	rt := makeEchoRuntime(t, f, echoProvider{})
	prompt, err := sched.GenerateReplyForTest(context.Background(), rt, msg)
	require.NoError(t, err)

	// Raw agent ID — NOT "Alice" (the agent's display name).
	assert.Contains(t, prompt, f.agentID+": Hello team")
	assert.NotContains(t, prompt, "Alice: Hello team")
	// Raw "human" — NOT "Human (CEO/Observer)".
	assert.Contains(t, prompt, "human: Sounds good")
	assert.NotContains(t, prompt, "Human (CEO/Observer)")
}

// TestAutoChatScheduler_ContextAssembler_TimestampFormat verifies the
// "[HH:MM] {senderID}: {content}" message format. The timestamp is
// derived from msg.CreatedAt (set by the DB on SendMessage), formatted
// as "15:04" — matching the legacy `m.CreatedAt.Format("15:04")` call.
func TestAutoChatScheduler_ContextAssembler_TimestampFormat(t *testing.T) {
	f := setupAutoChatByteEqualTest(t, false /* group */)
	msg := &repository.Message{RoomID: f.roomID, SenderID: "human", Content: "trigger"}

	legacySched := newAutoChatSchedulerLegacy(t, f)
	rtLegacy := makeEchoRuntime(t, f, echoProvider{})
	legacyPrompt, err := legacySched.GenerateReplyForTest(context.Background(), rtLegacy, msg)
	require.NoError(t, err)

	modernSched := newAutoChatSchedulerWithAssembler(t, f)
	rtModern := makeEchoRuntime(t, f, echoProvider{})
	modernPrompt, err := modernSched.GenerateReplyForTest(context.Background(), rtModern, msg)
	require.NoError(t, err)

	// The byte-equal assertion guarantees timestamp format matches, but
	// verify the "[HH:MM]" shape is actually present so a failure points
	// at the timestamp rather than a generic mismatch.
	//
	// The exact [HH:MM] value depends on when SendMessage ran, so we
	// can't assert a literal time. But the format is always [NN:NN].
	assert.Regexp(t, `\[\d{2}:\d{2}\] `+f.agentID+": Hello team", modernPrompt,
		"timestamp must be in [HH:MM] format")
	assert.Equal(t, legacyPrompt, modernPrompt,
		"timestamp rendering must be byte-equal between legacy and assembler")
}

// TestAutoChatScheduler_ContextAssembler_DM_SuppressPurpose verifies
// that the DM path suppresses the "[Room Purpose: ...]" line while the
// group path includes it — the core SceneSpec.IncludeRoomPurpose
// difference between the two AutoChat paths.
func TestAutoChatScheduler_ContextAssembler_DM_SuppressPurpose(t *testing.T) {
	msg := &repository.Message{SenderID: "human", Content: "trigger"}

	// Group path: IncludeRoomPurpose=true → Purpose line present.
	groupFix := setupAutoChatByteEqualTest(t, false)
	groupSched := newAutoChatSchedulerWithAssembler(t, groupFix)
	groupRT := makeEchoRuntime(t, groupFix, echoProvider{})
	groupPrompt, err := groupSched.GenerateReplyForTest(context.Background(), groupRT, msg)
	require.NoError(t, err)
	assert.Contains(t, groupPrompt, "[Room Purpose: Discuss architecture decisions]",
		"group path must include Room Purpose line")

	// DM path: IncludeRoomPurpose=false (per-call override) → no Purpose.
	dmFix := setupAutoChatByteEqualTest(t, true)
	dmSched := newAutoChatSchedulerWithAssembler(t, dmFix)
	dmRT := makeEchoRuntime(t, dmFix, echoProvider{})
	dmPrompt, err := dmSched.GenerateDirectReplyForTest(context.Background(), dmRT, msg)
	require.NoError(t, err)
	assert.NotContains(t, dmPrompt, "[Room Purpose:",
		"DM path must suppress Room Purpose line")
}

// ---------------------------------------------------------------------------
// Feature-flag-OFF regression guard
// ---------------------------------------------------------------------------

// TestAutoChatScheduler_ContextAssembler_FeatureFlagOFF_Default is a
// regression guard: a freshly-constructed AutoChatScheduler (the
// production default when the feature flag is OFF) must NOT have a
// context assembler wired, so the legacy inlined path runs unchanged.
func TestAutoChatScheduler_ContextAssembler_FeatureFlagOFF_Default(t *testing.T) {
	f := setupAutoChatByteEqualTest(t, false /* group */)
	sched := engine.NewAutoChatScheduler(
		f.roomID,
		engine.DefaultAutoChatConfig(),
		f.chatMgr,
		f.registry,
		f.eventBus,
		nil, nil, nil, nil, nil,
	)
	assert.Nil(t, sched.ContextAssemblerFieldForTest(),
		"freshly-constructed scheduler must have nil contextAssembler (feature flag OFF default)")
}
