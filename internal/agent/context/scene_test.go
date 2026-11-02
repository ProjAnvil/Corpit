package ctxasm

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// helper: build a few messages with deterministic timestamps for use
// across scene tests.
func sampleMsgs() []*repository.Message {
	t0 := time.Date(2026, 7, 12, 9, 30, 0, 0, time.UTC)
	return []*repository.Message{
		{ID: "m1", SenderID: "agent-1", Type: repository.MessageTypeText, Content: "Hello there", CreatedAt: t0},
		{ID: "m2", SenderID: "human", Type: repository.MessageTypeText, Content: "Hi agent", CreatedAt: t0.Add(time.Minute)},
		{ID: "m3", SenderID: "system", Type: repository.MessageTypeSystem, Content: "Room phase changed to execution", CreatedAt: t0.Add(2 * time.Minute)},
	}
}

// stubResolver is a deterministic SenderResolver for tests.
type stubResolver struct {
	names map[string]string
}

func (s stubResolver) ResolveSenderName(_ context.Context, id string) (string, bool) {
	if n, ok := s.names[id]; ok {
		return n, true
	}
	return "", false
}

// sampleRoom returns a group chat room used by the scene tests.
func sampleRoom() *repository.ChatRoom {
	return &repository.ChatRoom{
		ID:      "room-1",
		Name:    "Engineering",
		Purpose: "Discuss architecture",
	}
}

// directRoom returns a DM room.
func directRoom() *repository.ChatRoom {
	return &repository.ChatRoom{
		ID:       "dm-1",
		Name:     "Alice / Bob",
		RoomType: repository.RoomTypeDirect,
	}
}

// TestRenderScene_RoomScheduler_Group pins the RoomScheduler group output
// per DSN §2.1.1: room header → "[Chat Room Conversation]" → resolved
// sender messages → "---" → full PASS instructions.
func TestRenderScene_RoomScheduler_Group(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeGroup,
		ResolveSenderNames: true,
		IncludeRoomPurpose: true,
	}
	opts := RenderOptions{
		Resolver: stubResolver{names: map[string]string{
			"agent-1": "Alice",
			"human":   "Bob",
		}},
	}
	out := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), opts)

	// Header lines.
	assert.Contains(t, out, `[Current Room: "Engineering" (ID: room-1)]`)
	assert.Contains(t, out, "[Room Purpose: Discuss architecture]")
	// Group label, no phase.
	assert.Contains(t, out, "[Chat Room Conversation]")
	assert.NotContains(t, out, "Phase:")
	// Resolved sender names (no raw IDs).
	assert.Contains(t, out, "[Alice] Hello there")
	// human sender resolved even though resolver didn't list it —
	// fallback path from scheduler.go:588-589.
	assert.Contains(t, out, "[Bob] Hi agent")
	// System message rendered verbatim.
	assert.Contains(t, out, "[SYSTEM] Room phase changed to execution")
	// PASS instructions.
	assert.Contains(t, out, "\n---\n")
	assert.Contains(t, out, "Respond to the conversation above as yourself.")
	assert.Contains(t, out, "respond with exactly: [PASS]")
	// Sanity: never emits the DM-only "Do NOT use [PASS]" standalone.
	assert.NotContains(t, out, "This is a private 1-on-1 conversation.")
}

// TestRenderScene_RoomScheduler_DM pins the DM output per DSN §2.1.1:
// "[Direct Conversation]" label + "Do NOT use [PASS]" footer.
func TestRenderScene_RoomScheduler_DM(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeDirect,
		ResolveSenderNames: true,
	}
	opts := RenderOptions{
		Resolver: stubResolver{names: map[string]string{
			"agent-1": "Alice",
			"human":   "Bob",
		}},
	}
	out := renderScene(context.Background(), scene, directRoom(), sampleMsgs(), opts)

	assert.Contains(t, out, "[Direct Conversation]")
	assert.Contains(t, out, "This is a private 1-on-1 conversation. Respond directly and helpfully to every message. Do NOT use [PASS].")
	// DM never emits the group PASS instruction.
	assert.NotContains(t, out, "respond with exactly: [PASS]")
}

// TestRenderScene_EventDriven_GroupWithPhase verifies the EventDriven
// variant emits the Phase annotation in the conversation label
// (DSN §2.1.2).
func TestRenderScene_EventDriven_GroupWithPhase(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeGroup,
		Phase:              "execution",
		ResolveSenderNames: true,
		IncludeRoomPurpose: true,
	}
	out := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{
		Resolver: stubResolver{names: map[string]string{"agent-1": "Alice", "human": "Bob"}},
	})

	assert.Contains(t, out, "[Chat Room Conversation — Phase: execution]")
}

// TestRenderScene_AutoChat_Group pins AutoChatScheduler.generateReply
// output per DSN §2.1.3: "Recent conversation:" prefix, timestamp +
// raw senderID + colon-separated content, "Respond naturally..." footer.
func TestRenderScene_AutoChat_Group(t *testing.T) {
	scene := SceneSpec{
		RoomType:         RoomTypeGroup,
		IncludeTimestamp: true,
	}
	out := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{})

	assert.Contains(t, out, "Recent conversation:")
	// Timestamped messages with raw senderID (no resolver).
	assert.Contains(t, out, "[09:30] agent-1: Hello there")
	assert.Contains(t, out, "[09:31] human: Hi agent")
	// System message also gets timestamp+senderID format (AutoChat does
	// not special-case system messages).
	assert.Contains(t, out, "[09:32] system: Room phase changed to execution")
	// AutoChat footer.
	assert.Contains(t, out, "Respond naturally to the conversation. Be concise.")
	// AutoChat does not emit the "---" divider.
	assert.NotContains(t, out, "\n---\n")
}

// TestRenderScene_AutoChat_DM pins generateDirectReply output per
// DSN §2.1.4: "[Direct Conversation]" label + timestamp messages + DM footer.
func TestRenderScene_AutoChat_DM(t *testing.T) {
	scene := SceneSpec{
		RoomType:         RoomTypeDirect,
		IncludeTimestamp: true,
	}
	out := renderScene(context.Background(), scene, directRoom(), sampleMsgs(), RenderOptions{})

	// Direct label takes precedence over "Recent conversation:".
	assert.Contains(t, out, "[Direct Conversation]")
	assert.NotContains(t, out, "Recent conversation:")
	// Still timestamped message format.
	assert.Contains(t, out, "[09:30] agent-1: Hello there")
	// DM footer with [PASS] prohibition.
	assert.Contains(t, out, "This is a private 1-on-1 conversation.")
	assert.Contains(t, out, "Do NOT use [PASS].")
}

// TestRenderScene_Orchestration_Sequential pins OrchestrationScheduler
// output per DSN §2.1.6: extra "[Orchestration Mode: ...]" header line
// and the mode-specific instruction footer.
func TestRenderScene_Orchestration_Sequential(t *testing.T) {
	scene := SceneSpec{
		OrchestrationMode: ModeSequential,
		IncludeTimestamp:  true,
	}
	out := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{})

	assert.Contains(t, out, "[Orchestration Mode: sequential]")
	assert.Contains(t, out, "Recent conversation:")
	assert.Contains(t, out, "[09:30] agent-1: Hello there")
	assert.Contains(t, out, "You are in a strict sequential turn chain (A→B→C). Speak directly to the topic. Do NOT use [PASS].")
}

// TestRenderScene_Orchestration_AllModes sweeps the four orchestration
// modes and asserts each renders its corresponding instruction footer.
func TestRenderScene_Orchestration_AllModes(t *testing.T) {
	cases := []struct {
		mode     string
		contains string
	}{
		{ModeSequential, "strict sequential turn chain"},
		{ModeHandoff, "You are in handoff mode. The current speaker holds the floor."},
		{ModeConcurrent, "This is a concurrent round. All members speak in parallel."},
		{ModeGroupChat, "This is an orchestrated group chat. The orchestrator decides who speaks next."},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			scene := SceneSpec{OrchestrationMode: tc.mode, IncludeTimestamp: true}
			out := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{})
			assert.Contains(t, out, "[Orchestration Mode: "+tc.mode+"]")
			assert.Contains(t, out, tc.contains)
		})
	}
}

// TestRenderScene_InstructionOverride checks the escape hatch: when
// InstructionOverride is set, the auto-generated footer is replaced.
func TestRenderScene_InstructionOverride(t *testing.T) {
	scene := SceneSpec{
		RoomType:            RoomTypeGroup,
		IncludeRoomPurpose:  true,
		InstructionOverride: "CUSTOM FOOTER: do the thing.",
	}
	out := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{})

	assert.Contains(t, out, "CUSTOM FOOTER: do the thing.")
	// Auto-generated group PASS footer must NOT appear.
	assert.NotContains(t, out, "Respond to the conversation above as yourself.")
}

// TestRenderScene_AutoRoomTypeDerivation confirms SceneSpec.RoomType == ""
// causes renderScene to fall back to room.IsDirect() — matching the
// ContextAssemblerImpl behaviour where the scheduler leaves RoomType
// blank and lets the room data decide.
func TestRenderScene_AutoRoomTypeDerivation(t *testing.T) {
	// Empty RoomType + direct room → DM footer.
	sceneDirect := SceneSpec{RoomType: "", IncludeRoomPurpose: true} // blank: derive from room
	out := renderScene(context.Background(), sceneDirect, directRoom(), sampleMsgs(), RenderOptions{})
	assert.Contains(t, out, "[Direct Conversation]")
	assert.Contains(t, out, "This is a private 1-on-1 conversation.")

	// Empty RoomType + group room → group label/footer.
	outGroup := renderScene(context.Background(), sceneDirect, sampleRoom(), sampleMsgs(), RenderOptions{})
	assert.Contains(t, outGroup, "[Chat Room Conversation]")
	assert.Contains(t, outGroup, "Respond to the conversation above as yourself.")
}

// TestRenderScene_NilRoom ensures a missing room is handled gracefully:
// no header, no panic. This covers the GetRoom-failed path in
// ContextAssemblerImpl.Assemble.
func TestRenderScene_NilRoom(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeGroup,
		ResolveSenderNames: true,
	}
	require.NotPanics(t, func() {
		out := renderScene(context.Background(), scene, nil, sampleMsgs(), RenderOptions{
			Resolver: stubResolver{names: map[string]string{"agent-1": "Alice"}},
		})
		// No room header present.
		assert.NotContains(t, out, "[Current Room:")
		// Messages still rendered.
		assert.Contains(t, out, "[Alice] Hello there")
	})
}

// TestRenderScene_SummaryAndMemoryDecorations verifies the optional
// SummaryPrefix and MemoryBlock decorations appear in the right places
// (summary before messages, memory after).
func TestRenderScene_SummaryAndMemoryDecorations(t *testing.T) {
	scene := SceneSpec{RoomType: RoomTypeGroup, ResolveSenderNames: true, IncludeRoomPurpose: true}
	opts := RenderOptions{
		Resolver:      stubResolver{names: map[string]string{"agent-1": "Alice"}},
		SummaryPrefix: "Earlier we agreed to ship on Friday.",
		MemoryBlock:   "Alice prefers concise answers.",
	}
	out := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs()[:1], opts)

	// Summary precedes the message list.
	sumIdx := strings.Index(out, "[Summary of earlier conversation]")
	msgIdx := strings.Index(out, "[Alice] Hello there")
	memIdx := strings.Index(out, "[Relevant memory]")
	require.Greater(t, sumIdx, 0)
	require.Greater(t, msgIdx, sumIdx, "messages must come after summary block")
	require.Greater(t, memIdx, msgIdx, "memory block must come after messages")
}

// TestRenderScene_EmptyMessages verifies the renderer tolerates an empty
// message list (e.g. first turn in a fresh room).
func TestRenderScene_EmptyMessages(t *testing.T) {
	scene := SceneSpec{RoomType: RoomTypeGroup, ResolveSenderNames: true}
	out := renderScene(context.Background(), scene, sampleRoom(), nil, RenderOptions{})
	assert.Contains(t, out, "[Chat Room Conversation]")
	assert.Contains(t, out, "Respond to the conversation above as yourself.")
}

// TestAgentResolver_WrapsRepo confirms the AgentResolver adaptor maps
// between repository.AgentRepo.GetByID semantics and SenderResolver.
type stubAgentRepo struct {
	agents map[string]*repository.Agent
	err    error
}

func (s stubAgentRepo) GetByID(_ context.Context, id string) (*repository.Agent, error) {
	if s.err != nil {
		return nil, s.err
	}
	if a, ok := s.agents[id]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("not found: %s", id)
}

// TestAgentResolver_Resolve covers both the hit and miss paths.
func TestAgentResolver_Resolve(t *testing.T) {
	repo := stubAgentRepo{agents: map[string]*repository.Agent{
		"a-1": {ID: "a-1", Name: "Alice"},
	}}
	r := NewAgentResolver(repo)

	name, ok := r.ResolveSenderName(context.Background(), "a-1")
	assert.True(t, ok)
	assert.Equal(t, "Alice", name)

	_, ok = r.ResolveSenderName(context.Background(), "missing")
	assert.False(t, ok)

	// Nil receiver → safe no-op.
	var nilResolver *AgentResolver
	_, ok = nilResolver.ResolveSenderName(context.Background(), "a-1")
	assert.False(t, ok)
}

// TestRenderScene_TimestampFormat verifies the "[HH:MM]" timestamp prefix
// uses the Go reference layout "15:04" (DSN §2.1.3 message format).
func TestRenderScene_TimestampFormat(t *testing.T) {
	scene := SceneSpec{RoomType: RoomTypeGroup, IncludeTimestamp: true}
	msgs := []*repository.Message{
		{SenderID: "x", Content: "y", Type: repository.MessageTypeText,
			CreatedAt: time.Date(2026, 7, 12, 14, 7, 0, 0, time.UTC)},
	}
	out := renderScene(context.Background(), scene, sampleRoom(), msgs, RenderOptions{})
	assert.Contains(t, out, "[14:07] x: y")
}

// TestRoomHeader_QuotedNameNoEscaping pins the byte-equal contract for
// room names containing embedded quote characters. The legacy schedulers
// format the room header with `\"%s\"` (literal-escaped quotes around a
// %s substitution), NOT Go's %q verb — %q would backslash-escape embedded
// quotes, diverging from the byte-equal baseline needed by step 1.3's
// scheduler equivalence tests.
//
// Regression case: room name = `Room "Alpha"`.
//
//	Want: [Current Room: "Room "Alpha"" (ID: r-1)]
//	%q would produce: [Current Room: "Room \"Alpha\"" (ID: r-1)]
func TestRoomHeader_QuotedNameNoEscaping(t *testing.T) {
	room := &repository.ChatRoom{
		ID:      "r-1",
		Name:    `Room "Alpha"`,
		Purpose: "anything",
	}
	got := roomHeader(SceneSpec{IncludeRoomPurpose: true}, room)
	want := `[Current Room: "Room "Alpha"" (ID: r-1)]` + "\n[Room Purpose: anything]\n"
	assert.Equal(t, want, got)

	// Negative assertion: the %q-style backslash escape must NOT appear.
	assert.NotContains(t, got, `\"`,
		"embedded quotes must not be backslash-escaped (use literal \"%%s\" form, not %%q)")

	// Also exercise the full renderScene path to catch any future
	// refactoring that bypasses roomHeader.
	out := renderScene(context.Background(),
		SceneSpec{RoomType: RoomTypeGroup, IncludeRoomPurpose: true},
		room,
		nil,
		RenderOptions{},
	)
	assert.Contains(t, out, `[Current Room: "Room "Alpha"" (ID: r-1)]`)
	assert.NotContains(t, out, `\"`)
}

// TestRoomHeader_IncludeRoomPurpose_Gated pins the QA-found dimension
// (DSN_36 batch 2 block A): the "[Room Purpose: ...]" line must be emitted
// ONLY when SceneSpec.IncludeRoomPurpose is true AND room.Purpose is
// non-empty. AutoChat's DM path (generateDirectReply /
// generateDirectReplyStream — auto_chat_scheduler.go:802-805) does NOT
// emit the Purpose line even when Purpose is set, whereas the group
// paths and the Room/EventDriven schedulers always do.
func TestRoomHeader_IncludeRoomPurpose_Gated(t *testing.T) {
	roomWithPurpose := &repository.ChatRoom{
		ID:       "dm-1",
		Name:     "Alice / Bob",
		Purpose:  "Private mentorship", // non-empty — exercises the gate
		RoomType: repository.RoomTypeDirect,
	}

	// DM scene + Purpose non-empty + IncludeRoomPurpose=false → suppress
	// the Purpose line (mirrors AutoChat.generateDirectReply).
	dmOut := renderScene(context.Background(),
		SceneSpec{RoomType: RoomTypeDirect, IncludeRoomPurpose: false},
		roomWithPurpose,
		sampleMsgs(),
		RenderOptions{},
	)
	assert.Contains(t, dmOut, `[Current Room: "Alice / Bob" (ID: dm-1)]`)
	assert.NotContains(t, dmOut, "[Room Purpose:",
		"DM scene with IncludeRoomPurpose=false must NOT emit the Purpose line")

	// group scene + IncludeRoomPurpose=true → emit the Purpose line.
	grpOut := renderScene(context.Background(),
		SceneSpec{RoomType: RoomTypeGroup, IncludeRoomPurpose: true},
		roomWithPurpose,
		sampleMsgs(),
		RenderOptions{},
	)
	assert.Contains(t, grpOut, "[Room Purpose: Private mentorship]",
		"group scene with IncludeRoomPurpose=true must emit the Purpose line")

	// Direct roomHeader call: IncludeRoomPurpose=false produces only the
	// room-name line even when Purpose is set.
	hdrOnly := roomHeader(SceneSpec{IncludeRoomPurpose: false}, roomWithPurpose)
	assert.Equal(t, `[Current Room: "Alice / Bob" (ID: dm-1)]`+"\n", hdrOnly,
		"roomHeader must omit Purpose line when IncludeRoomPurpose=false")

	// And IncludeRoomPurpose=true produces both lines.
	hdrBoth := roomHeader(SceneSpec{IncludeRoomPurpose: true}, roomWithPurpose)
	assert.Equal(t,
		`[Current Room: "Alice / Bob" (ID: dm-1)]`+"\n"+
			"[Room Purpose: Private mentorship]\n", hdrBoth)
}

// TestRoomHeader_IncludeRoomPurpose_EmptyPurpose ensures the Purpose line
// is suppressed when room.Purpose is empty even if IncludeRoomPurpose=true
// — matching every scheduler's `if room.Purpose != ""` guard.
func TestRoomHeader_IncludeRoomPurpose_EmptyPurpose(t *testing.T) {
	emptyPurposeRoom := &repository.ChatRoom{
		ID:      "r-x",
		Name:    "NoPurpose",
		Purpose: "",
	}
	hdr := roomHeader(SceneSpec{IncludeRoomPurpose: true}, emptyPurposeRoom)
	assert.Equal(t, `[Current Room: "NoPurpose" (ID: r-x)]`+"\n", hdr,
		"empty Purpose must suppress the Purpose line regardless of IncludeRoomPurpose")
}

// ---------------------------------------------------------------------------
// B3.0.A byte-equal pinning tests (DSN_36 Phase 2 B3.0)
//
// The tests above use assert.Contains to check individual elements. The tests
// below use assert.Equal to lock the *entire* output string byte-for-byte
// against the exact format the legacy inlined prompt builders in
// event_scheduler.go / auto_chat_scheduler.go / orchestration_scheduler.go
// produce. If renderScene ever diverges by a single byte, these fail.
//
// The expected strings were derived by hand from the scheduler source:
//   - event_scheduler.go:830-881     (buildContextPrompt)
//   - auto_chat_scheduler.go:764-791 (generateReply)
//   - auto_chat_scheduler.go:796-819 (generateDirectReply)
//   - orchestration_scheduler.go:515-536 (buildCentralLoopPrompt)
// ---------------------------------------------------------------------------

// dmRoomWithPurpose returns a DM room that has a non-empty Purpose. Used to
// verify the AutoChat DM path suppresses the Purpose line
// (IncludeRoomPurpose=false) even when Purpose is set — distinguishing the
// IncludeRoomPurpose gate from the empty-Purpose guard.
func dmRoomWithPurpose() *repository.ChatRoom {
	return &repository.ChatRoom{
		ID:       "dm-1",
		Name:     "Alice / Bob",
		Purpose:  "Private mentorship",
		RoomType: repository.RoomTypeDirect,
	}
}

// TestByteEqual_EventDriven_Group pins the EventDrivenScheduler group path
// output (event_scheduler.go:830-881, Phase non-empty) to the byte.
func TestByteEqual_EventDriven_Group(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeGroup,
		Phase:              "execution",
		ResolveSenderNames: true,
		IncludeRoomPurpose: true,
	}
	opts := RenderOptions{
		Resolver: stubResolver{names: map[string]string{
			"agent-1": "Alice",
			"human":   "Bob",
		}},
	}
	got := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), opts)

	want := `[Current Room: "Engineering" (ID: room-1)]` + "\n" +
		"[Room Purpose: Discuss architecture]\n" +
		"\n" +
		"[Chat Room Conversation — Phase: execution]\n" +
		"\n" +
		"[Alice] Hello there\n" +
		"[Bob] Hi agent\n" +
		"[SYSTEM] Room phase changed to execution\n" +
		"\n---\n" +
		"Respond to the conversation above as yourself. Keep your response focused and relevant.\n" +
		"If you have nothing new or meaningful to add — for example, the topic has been fully discussed, " +
		"a consensus has been reached, or your expertise is not relevant — respond with exactly: [PASS]\n" +
		`Do NOT repeat what others already said. Do NOT add filler like "I agree" unless you have a substantive point.`
	assert.Equal(t, want, got,
		"EventDriven group path must be byte-equal to event_scheduler.go:830-881")
}

// TestByteEqual_EventDriven_DM pins the EventDrivenScheduler DM path
// (isDirect=true → "[Direct Conversation]" + DM footer).
func TestByteEqual_EventDriven_DM(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeDirect,
		Phase:              "execution",
		ResolveSenderNames: true,
		IncludeRoomPurpose: true,
	}
	opts := RenderOptions{
		Resolver: stubResolver{names: map[string]string{
			"agent-1": "Alice",
			"human":   "Bob",
		}},
	}
	got := renderScene(context.Background(), scene, directRoom(), sampleMsgs(), opts)

	want := `[Current Room: "Alice / Bob" (ID: dm-1)]` + "\n" +
		"\n" +
		"[Direct Conversation]\n" +
		"\n" +
		"[Alice] Hello there\n" +
		"[Bob] Hi agent\n" +
		"[SYSTEM] Room phase changed to execution\n" +
		"\n---\n" +
		"This is a private 1-on-1 conversation. Respond directly and helpfully to every message. Do NOT use [PASS].\n"
	assert.Equal(t, want, got,
		"EventDriven DM path must be byte-equal to event_scheduler.go:851-873 (isDirect branch)")
}

// TestByteEqual_AutoChat_Group pins the AutoChatScheduler.generateReply
// output (auto_chat_scheduler.go:764-791) to the byte.
func TestByteEqual_AutoChat_Group(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeGroup,
		IncludeTimestamp:   true,
		IncludeRoomPurpose: true,
	}
	got := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{})

	want := `[Current Room: "Engineering" (ID: room-1)]` + "\n" +
		"[Room Purpose: Discuss architecture]\n" +
		"\n" +
		"Recent conversation:\n" +
		"[09:30] agent-1: Hello there\n" +
		"[09:31] human: Hi agent\n" +
		"[09:32] system: Room phase changed to execution\n" +
		"\nRespond naturally to the conversation. Be concise.\n"
	assert.Equal(t, want, got,
		"AutoChat group path must be byte-equal to auto_chat_scheduler.go:764-791")
}

// TestByteEqual_AutoChat_DM pins the AutoChatScheduler.generateDirectReply
// output (auto_chat_scheduler.go:796-819). The DM path suppresses the
// Purpose line (IncludeRoomPurpose=false) even when Purpose is non-empty.
// The same prompt is used by generateDirectReplyStream
// (auto_chat_scheduler.go:824-840).
func TestByteEqual_AutoChat_DM(t *testing.T) {
	scene := SceneSpec{
		RoomType:           RoomTypeDirect,
		IncludeTimestamp:   true,
		IncludeRoomPurpose: false, // DM path suppresses Purpose
	}
	got := renderScene(context.Background(), scene, dmRoomWithPurpose(), sampleMsgs(), RenderOptions{})

	want := `[Current Room: "Alice / Bob" (ID: dm-1)]` + "\n" +
		"\n" +
		"[Direct Conversation]\n" +
		"\n" +
		"[09:30] agent-1: Hello there\n" +
		"[09:31] human: Hi agent\n" +
		"[09:32] system: Room phase changed to execution\n" +
		"\n---\n" +
		"This is a private 1-on-1 conversation. Respond directly and helpfully to every message. Do NOT use [PASS].\n"
	assert.Equal(t, want, got,
		"AutoChat DM path must be byte-equal to auto_chat_scheduler.go:796-819")
	// Verify the Purpose line is absent despite Purpose being set.
	assert.NotContains(t, got, "[Room Purpose:",
		"DM path must suppress Purpose line even when Purpose is non-empty")
}

// TestByteEqual_Orchestration_Sequential pins the
// OrchestrationScheduler.buildCentralLoopPrompt /
// generateFanoutReplyWithMsgID output
// (orchestration_scheduler.go:515-536 / 765-803) for mode=sequential.
func TestByteEqual_Orchestration_Sequential(t *testing.T) {
	scene := SceneSpec{
		OrchestrationMode:  ModeSequential,
		IncludeTimestamp:   true,
		IncludeRoomPurpose: true,
	}
	got := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{})

	want := `[Current Room: "Engineering" (ID: room-1)]` + "\n" +
		"[Room Purpose: Discuss architecture]\n" +
		"[Orchestration Mode: sequential]\n" +
		"\n" +
		"Recent conversation:\n" +
		"[09:30] agent-1: Hello there\n" +
		"[09:31] human: Hi agent\n" +
		"[09:32] system: Room phase changed to execution\n" +
		"\n" +
		"You are in a strict sequential turn chain (A→B→C). Speak directly to the topic. Do NOT use [PASS].\n"
	assert.Equal(t, want, got,
		"Orchestration sequential path must be byte-equal to orchestration_scheduler.go:515-536")
}

// TestByteEqual_Orchestration_AllModes sweeps the four orchestration modes
// and asserts each produces its exact instruction footer
// (orchestration_scheduler.go:539-551 modeSpecificInstruction).
func TestByteEqual_Orchestration_AllModes(t *testing.T) {
	cases := []struct {
		mode        string
		instruction string
	}{
		{ModeSequential, "You are in a strict sequential turn chain (A→B→C). Speak directly to the topic. Do NOT use [PASS]."},
		{ModeHandoff, "You are in handoff mode. The current speaker holds the floor. To pass the floor, end your reply with '@name'. If you have nothing to add, briefly defer with '@<next>' instead of [PASS]."},
		{ModeConcurrent, "This is a concurrent round. All members speak in parallel. Provide your independent perspective. Do NOT use [PASS]."},
		{ModeGroupChat, "This is an orchestrated group chat. The orchestrator decides who speaks next."},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			scene := SceneSpec{
				OrchestrationMode:  tc.mode,
				IncludeTimestamp:   true,
				IncludeRoomPurpose: true,
			}
			got := renderScene(context.Background(), scene, sampleRoom(), sampleMsgs(), RenderOptions{})

			want := `[Current Room: "Engineering" (ID: room-1)]` + "\n" +
				"[Room Purpose: Discuss architecture]\n" +
				"[Orchestration Mode: " + tc.mode + "]\n" +
				"\n" +
				"Recent conversation:\n" +
				"[09:30] agent-1: Hello there\n" +
				"[09:31] human: Hi agent\n" +
				"[09:32] system: Room phase changed to execution\n" +
				"\n" +
				tc.instruction + "\n"
			assert.Equal(t, want, got,
				"Orchestration %s mode must be byte-equal", tc.mode)
		})
	}
}
