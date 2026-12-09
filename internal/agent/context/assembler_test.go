package ctxasm

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- Stubs ---

// stubChatMgr is a configurable ChatManager stub.
type stubChatMgr struct {
	room *repository.ChatRoom
	msgs []*repository.Message

	roomErr error
	msgsErr error
}

func (s stubChatMgr) GetRoom(_ context.Context, _ string) (*repository.ChatRoom, error) {
	if s.roomErr != nil {
		return nil, s.roomErr
	}
	return s.room, nil
}

func (s stubChatMgr) GetMessages(_ context.Context, _ string, _ int) ([]*repository.Message, error) {
	if s.msgsErr != nil {
		return nil, s.msgsErr
	}
	return s.msgs, nil
}

// stubCompactor is a configurable Compactor stub. It records the last
// call so tests can assert the assembler forwarded the right inputs.
type stubCompactor struct {
	lastBudget int
	lastCount  int
	result     *SummaryBufferResult
	err        error
}

func (c *stubCompactor) Compact(_ context.Context, msgs []*repository.Message, budget int) (*SummaryBufferResult, error) {
	c.lastBudget = budget
	c.lastCount = len(msgs)
	if c.err != nil {
		return nil, c.err
	}
	if c.result != nil {
		return c.result, nil
	}
	// Default: pass-through.
	return &SummaryBufferResult{RecentMsgs: msgs, Compacted: false}, nil
}

// stubMemorySelector is a configurable MemorySelector stub.
type stubMemorySelector struct {
	hits []memory.SearchResult
	err  error

	lastReq   MemorySelectRequest
	lastLimit int
}

func (m *stubMemorySelector) Select(_ context.Context, req MemorySelectRequest, limit int) ([]memory.SearchResult, error) {
	m.lastReq = req
	m.lastLimit = limit
	if m.err != nil {
		return nil, m.err
	}
	return m.hits, nil
}

// fixedEstimator returns a fixed token count regardless of input — useful
// for deterministic assertions in the assembler tests.
type fixedEstimator struct{ n int }

func (f fixedEstimator) Estimate(string) int { return f.n }

// --- Tests ---

// newAssembler is a tiny helper to assemble a ContextAssemblerImpl with
// injectable defaults and the given compactor + chatMgr.
func newAssembler(t *testing.T, chatMgr ChatManager, compactor Compactor, opts ...Option) *ContextAssemblerImpl {
	t.Helper()
	return NewContextAssembler(
		chatMgr,
		compactor,
		fixedEstimator{n: 42},
		BuildBudget(1000, DefaultBudgetRatio()),
		opts...,
	)
}

// TestAssemble_GroupScene_NoMemory asserts the happy-path assembly for a
// group scene without memory injection: returns a non-empty message whose
// contents match the room/scene/messages configured in the stubs, and the
// token estimate is non-zero.
func TestAssemble_GroupScene_NoMemory(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "Engineering", Purpose: "Build it"},
		msgs: []*repository.Message{
			{SenderID: "agent-1", Content: "Hello world", Type: repository.MessageTypeText},
		},
	}
	comp := &stubCompactor{}
	a := newAssembler(t, chatMgr, comp,
		WithResolver(stubResolver{names: map[string]string{"agent-1": "Alice"}}),
	)

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "agent-1",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup, ResolveSenderNames: true},
	})
	require.NoError(t, err)
	require.NotNil(t, res)

	assert.Contains(t, res.Message, `[Current Room: "Engineering" (ID: r1)]`)
	assert.Contains(t, res.Message, "[Chat Room Conversation]")
	assert.Contains(t, res.Message, "[Alice] Hello world")
	assert.False(t, res.CompactionTriggered)
	assert.Empty(t, res.MemoryHits)
	assert.Equal(t, 42, res.TokenEstimate)

	// Compactor received the budget.History slice from BuildBudget(1000, default).
	def := BuildBudget(1000, DefaultBudgetRatio())
	assert.Equal(t, def.History, comp.lastBudget)
}

// TestAssemble_DirectRoom_AutoDerived covers the case where the scheduler
// leaves SceneSpec.RoomType blank and the assembler derives it from
// chatMgr.GetRoom.
func TestAssemble_DirectRoom_AutoDerived(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{
			ID:       "dm-1",
			Name:     "Alice / Bob",
			RoomType: repository.RoomTypeDirect,
		},
		msgs: []*repository.Message{
			{SenderID: "x", Content: "hi", Type: repository.MessageTypeText},
		},
	}
	a := newAssembler(t, chatMgr, &stubCompactor{})

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "x",
		RoomID:  "dm-1",
		Scene:   SceneSpec{RoomType: ""}, // blank — derive from room
	})
	require.NoError(t, err)
	assert.Contains(t, res.Message, "[Direct Conversation]")
	// No instruction footer: the decide stage gates speaking.
	assert.NotContains(t, res.Message, "[PASS]")
}

// TestAssemble_CompactionTriggered_InjectsSummary confirms that when the
// compactor returns Compacted=true with a Summary, the summary text is
// injected before the recent message list.
func TestAssemble_CompactionTriggered_InjectsSummary(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: []*repository.Message{
			{SenderID: "a", Content: "old", Type: repository.MessageTypeText},
			{SenderID: "a", Content: "recent", Type: repository.MessageTypeText},
		},
	}
	comp := &stubCompactor{result: &SummaryBufferResult{
		Summary:    "We decided to ship Friday.",
		RecentMsgs: []*repository.Message{{SenderID: "a", Content: "recent", Type: repository.MessageTypeText}},
		Compacted:  true,
	}}
	a := newAssembler(t, chatMgr, comp)

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a", RoomID: "r1", Scene: SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	require.True(t, res.CompactionTriggered)
	assert.Contains(t, res.Message, "[Summary of earlier conversation]")
	assert.Contains(t, res.Message, "We decided to ship Friday.")
	assert.Contains(t, res.Message, "[a] recent")
	// The "old" message was folded into the summary and is no longer
	// present as a raw line.
	assert.NotContains(t, res.Message, "[a] old")
}

// TestAssemble_CompactionFailure_FallsBack verifies that a compactor
// error does not abort Assemble — instead fallbackTruncate is invoked
// and the assembly proceeds.
func TestAssemble_CompactionFailure_FallsBack(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: []*repository.Message{
			{SenderID: "a", Content: "first", Type: repository.MessageTypeText},
			{SenderID: "a", Content: "second", Type: repository.MessageTypeText},
		},
	}
	comp := &stubCompactor{err: errors.New("compactor outage")}
	a := newAssembler(t, chatMgr, comp)

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a", RoomID: "r1", Scene: SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err, "compactor errors must not propagate from Assemble")
	// fallbackTruncate keeps recent messages and sets Compacted=false.
	assert.False(t, res.CompactionTriggered)
	assert.NotEmpty(t, res.Message)
}

// TestAssemble_MemoryFailure_DoesNotBlock verifies that an error from
// MemorySelector is logged and suppressed — assembly continues without
// memory injection.
func TestAssemble_MemoryFailure_DoesNotBlock(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: []*repository.Message{{SenderID: "a", Content: "x", Type: repository.MessageTypeText}},
	}
	sel := &stubMemorySelector{err: errors.New("memory backend unavailable")}
	a := newAssembler(t, chatMgr, &stubCompactor{}, WithMemorySelector(sel))

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a", RoomID: "r1", Scene: SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	assert.Empty(t, res.MemoryHits)
	// Memory selector WAS called (so the budget forwarding works).
	assert.Equal(t, "a", sel.lastReq.AgentID)
}

// TestAssemble_NilMemorySelector_NoInjection covers the Phase-1 default:
// without WithMemorySelector, nilMemorySelector is used and no memory
// block appears in the output.
func TestAssemble_NilMemorySelector_NoInjection(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: []*repository.Message{{SenderID: "a", Content: "x", Type: repository.MessageTypeText}},
	}
	a := newAssembler(t, chatMgr, &stubCompactor{})

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a", RoomID: "r1", Scene: SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	assert.Empty(t, res.MemoryHits)
	assert.NotContains(t, res.Message, "[Relevant memory]")
}

// TestAssemble_MemoryHitsInjected verifies the memory block appears when
// the MemorySelector returns hits.
func TestAssemble_MemoryHitsInjected(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: []*repository.Message{{SenderID: "a", Content: "x", Type: repository.MessageTypeText}},
	}
	sel := &stubMemorySelector{hits: []memory.SearchResult{
		{ID: "mem-1", Category: "preference", Content: "Alice likes brevity.", Importance: 0.8},
	}}
	a := newAssembler(t, chatMgr, &stubCompactor{}, WithMemorySelector(sel))

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup},
		Trigger: &repository.Message{SenderID: "human", Content: "what does alice want?", Type: repository.MessageTypeText},
	})
	require.NoError(t, err)
	require.Len(t, res.MemoryHits, 1)
	assert.Contains(t, res.Message, "[Relevant memory]")
	assert.Contains(t, res.Message, "Alice likes brevity.")
	// MemorySelector received the trigger content as the query.
	assert.Equal(t, "what does alice want?", sel.lastReq.Query)
}

// TestAssemble_GetMessagesFailure_Aborts verifies that a failure to fetch
// the message history is a hard error (no turn can run without it).
func TestAssemble_GetMessagesFailure_Aborts(t *testing.T) {
	chatMgr := stubChatMgr{
		room:    &repository.ChatRoom{ID: "r1", Name: "R"},
		msgsErr: errors.New("db unavailable"),
	}
	a := newAssembler(t, chatMgr, &stubCompactor{})

	_, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a", RoomID: "r1", Scene: SceneSpec{RoomType: RoomTypeGroup},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get messages")
}

// TestAssemble_GetRoomFailure_ContinuesWithoutHeader verifies that a
// GetRoom failure degrades gracefully — no header in the output but the
// rest of the scene still renders.
func TestAssemble_GetRoomFailure_ContinuesWithoutHeader(t *testing.T) {
	chatMgr := stubChatMgr{
		roomErr: errors.New(" transient"),
		msgs:    []*repository.Message{{SenderID: "a", Content: "x", Type: repository.MessageTypeText}},
	}
	a := newAssembler(t, chatMgr, &stubCompactor{})

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup, ResolveSenderNames: true},
	})
	require.NoError(t, err)
	assert.NotContains(t, res.Message, "[Current Room:")
	// Without a room the renderer still produces the scene label.
	assert.Contains(t, res.Message, "[Chat Room Conversation]")
}

// TestAssemble_TriggerNilSafeQuery covers the monologue path where there
// is no trigger message: extractQuery returns "" and the memory selector
// gets an empty query.
func TestAssemble_TriggerNilSafeQuery(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: []*repository.Message{{SenderID: "a", Content: "x", Type: repository.MessageTypeText}},
	}
	sel := &stubMemorySelector{}
	a := newAssembler(t, chatMgr, &stubCompactor{}, WithMemorySelector(sel))

	_, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup},
		Trigger: nil,
	})
	require.NoError(t, err)
	assert.Empty(t, sel.lastReq.Query, "nil trigger must yield empty query")
}

// TestAssemble_FetchLimitForwarded verifies WithFetchLimit propagates to
// chatMgr.GetMessages.
func TestAssemble_FetchLimitForwarded(t *testing.T) {
	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: []*repository.Message{{SenderID: "a", Content: "x", Type: repository.MessageTypeText}},
	}
	// Wrap chatMgr with a recorder that captures the limit arg.
	got := &limitCapturingChatMgr{inner: chatMgr}
	a := newAssembler(t, got, &stubCompactor{}, WithFetchLimit(123))

	_, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "a", RoomID: "r1", Scene: SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	assert.Equal(t, 123, got.limit)
}

type limitCapturingChatMgr struct {
	inner ChatManager
	limit int
}

func (l *limitCapturingChatMgr) GetRoom(ctx context.Context, id string) (*repository.ChatRoom, error) {
	return l.inner.GetRoom(ctx, id)
}

func (l *limitCapturingChatMgr) GetMessages(ctx context.Context, id string, limit int) ([]*repository.Message, error) {
	l.limit = limit
	return l.inner.GetMessages(ctx, id, limit)
}

// TestFallbackTruncate_KeepsRecent covers the in-package fallback used
// when Compact errors out — the most recent messages fitting the budget
// are kept and the result is marked Compacted=false.
func TestFallbackTruncate_KeepsRecent(t *testing.T) {
	est := fixedEstimator{n: 5} // 5 tokens per message
	msgs := []*repository.Message{
		{SenderID: "a", Content: "m1", Type: repository.MessageTypeText},
		{SenderID: "a", Content: "m2", Type: repository.MessageTypeText},
		{SenderID: "a", Content: "m3", Type: repository.MessageTypeText},
		{SenderID: "a", Content: "m4", Type: repository.MessageTypeText},
	}
	res := fallbackTruncate(msgs, 12 /* fits 2 */, est)
	assert.False(t, res.Compacted)
	require.Len(t, res.RecentMsgs, 2)
	assert.Equal(t, "m3", res.RecentMsgs[0].Content)
	assert.Equal(t, "m4", res.RecentMsgs[1].Content)
}

// TestFormatMemoryBlock_Empty is a quick contract check.
func TestFormatMemoryBlock_Empty(t *testing.T) {
	assert.Empty(t, FormatMemoryBlock(nil))
	assert.Empty(t, FormatMemoryBlock([]memory.SearchResult{}))
}

// TestFormatMemoryBlock_SingleHit pins the rendering format.
func TestFormatMemoryBlock_SingleHit(t *testing.T) {
	out := FormatMemoryBlock([]memory.SearchResult{
		{Category: "preference", Content: "Alice likes brevity.", Importance: 0.8},
	})
	assert.Contains(t, out, "[preference] Alice likes brevity. (importance: 0.80)")
}

// TestNilMemorySelector_Contract is a tiny sanity check that the default
// Phase-1 selector returns (nil, nil).
func TestNilMemorySelector_Contract(t *testing.T) {
	hits, err := nilMemorySelector{}.Select(context.Background(), MemorySelectRequest{}, 100)
	require.NoError(t, err)
	assert.Nil(t, hits)
}

// --- ProviderResolver + compaction tests (DSN_36 §1.5) ---

// makeLongMsgs returns n messages of approximately known token weight each
// (using the chars estimator, each message is ~ceil(len/4) tokens).
func makeLongMsgs(n int) []*repository.Message {
	msgs := make([]*repository.Message, n)
	for i := range n {
		// 80 chars → ~20 tokens per message (charsEstimator rounds up).
		content := strings.Repeat("abcdefghij", 8) // exactly 80 chars
		msgs[i] = &repository.Message{
			SenderID: "agent-1",
			Content:  content,
			Type:     repository.MessageTypeText,
		}
	}
	return msgs
}

// TestAssemble_ProviderResolver_CompactionTriggers verifies that when
// budget.Total is small enough to trigger compaction, the ProviderResolver
// is consulted and the per-call compactor backed by the resolved provider
// produces a real LLM summary (DSN_36 §1.5, decision 2).
func TestAssemble_ProviderResolver_CompactionTriggers(t *testing.T) {
	est := NewCharsEstimator()
	// total=200 → History=100 (0.50 ratio). Trigger threshold = 90 (100*0.9).
	// 10 messages × ~20 tokens each = ~200 tokens → well over 90.
	budget := BuildBudget(200, DefaultBudgetRatio())

	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: makeLongMsgs(10),
	}

	fp := &fakeProvider{summary: "Key decisions were made about the roadmap."}

	// The constructor-injected compactor is a stub that would NOT compact.
	// If the ProviderResolver path works, the per-call compactor overrides
	// it and real compaction fires.
	stub := &stubCompactor{}

	a := NewContextAssembler(
		chatMgr,
		stub,
		est,
		budget,
		WithProviderResolver(func(agentID string) provider.AIProvider {
			assert.Equal(t, "agent-1", agentID, "resolver must receive the correct agentID")
			return fp
		}),
	)

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "agent-1",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	require.NotNil(t, res)

	// The per-call compactor (backed by fakeProvider) should have run.
	assert.True(t, res.CompactionTriggered, "compaction must trigger under small budget")
	assert.Contains(t, res.Message, "[Summary of earlier conversation]")
	assert.Contains(t, res.Message, "Key decisions were made about the roadmap.")
	// The fake provider was actually called for summarisation.
	assert.Greater(t, fp.calls, 0, "fakeProvider must have been called for summarisation")
	// The stub compactor was NOT used (per-call compactor overrode it).
	assert.Equal(t, 0, stub.lastCount, "constructor-injected stub must not be used when resolver returns a provider")
}

// TestAssemble_BudgetMaxInt32_CompactionNotTriggered verifies the
// byte-equal invariant: when budget.History is MaxInt32, compaction never
// fires even with a ProviderResolver injected. The provider must NOT be
// called (DSN_36 §1.5 byte-equal guarantee).
func TestAssemble_BudgetMaxInt32_CompactionNotTriggered(t *testing.T) {
	est := NewCharsEstimator()
	budget := TokenBudget{
		Total:   math.MaxInt32,
		History: math.MaxInt32,
	}

	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: makeLongMsgs(10),
	}

	fp := &fakeProvider{summary: "SHOULD NOT BE CALLED"}

	a := NewContextAssembler(
		chatMgr,
		&stubCompactor{},
		est,
		budget,
		WithProviderResolver(func(agentID string) provider.AIProvider {
			return fp
		}),
	)

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "agent-1",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	require.NotNil(t, res)

	// Compaction must not trigger under MaxInt32 budget.
	assert.False(t, res.CompactionTriggered, "compaction must not trigger when budget is MaxInt32")
	// The provider must not be called — the compactor short-circuits before
	// any LLM call when the token total is under the (huge) threshold.
	assert.Equal(t, 0, fp.calls, "fakeProvider must not be called when budget is MaxInt32")
	// No summary block in the output.
	assert.NotContains(t, res.Message, "[Summary of earlier conversation]")
}

// TestAssemble_ProviderResolverReturnsNil_FallbackCompactor verifies that
// when the ProviderResolver returns nil for a given agent, the
// constructor-injected compactor is used as fallback.
func TestAssemble_ProviderResolverReturnsNil_FallbackCompactor(t *testing.T) {
	est := NewCharsEstimator()
	budget := BuildBudget(200, DefaultBudgetRatio())

	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: makeLongMsgs(10),
	}

	// The stub records that it was called and returns a known result.
	stub := &stubCompactor{result: &SummaryBufferResult{
		Summary:    "Fallback summary from stub.",
		RecentMsgs: []*repository.Message{{SenderID: "agent-1", Content: "recent", Type: repository.MessageTypeText}},
		Compacted:  true,
	}}

	a := NewContextAssembler(
		chatMgr,
		stub,
		est,
		budget,
		WithProviderResolver(func(agentID string) provider.AIProvider {
			return nil // simulate agent not found / no provider
		}),
	)

	res, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "agent-1",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	require.NotNil(t, res)

	// The stub compactor was used (not a per-call one).
	assert.Greater(t, stub.lastCount, 0, "fallback stub compactor must be called when resolver returns nil")
	assert.True(t, res.CompactionTriggered, "result reflects the stub's Compacted=true")
	assert.Contains(t, res.Message, "Fallback summary from stub.")
}

// TestAssemble_NoProviderResolver_ConstructorCompactorUsed verifies that
// without WithProviderResolver, the constructor-injected compactor handles
// all Compact calls (backward compatibility with the pre-1.5 wiring).
func TestAssemble_NoProviderResolver_ConstructorCompactorUsed(t *testing.T) {
	est := NewCharsEstimator()
	budget := BuildBudget(200, DefaultBudgetRatio())

	chatMgr := stubChatMgr{
		room: &repository.ChatRoom{ID: "r1", Name: "R"},
		msgs: makeLongMsgs(10),
	}

	stub := &stubCompactor{}

	a := NewContextAssembler(
		chatMgr,
		stub,
		est,
		budget,
		// No WithProviderResolver — backward compatible.
	)

	_, err := a.Assemble(context.Background(), AssembleRequest{
		AgentID: "agent-1",
		RoomID:  "r1",
		Scene:   SceneSpec{RoomType: RoomTypeGroup},
	})
	require.NoError(t, err)
	assert.Greater(t, stub.lastCount, 0, "constructor compactor must be used when no resolver is set")
}
