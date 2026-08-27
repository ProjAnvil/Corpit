package engine

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRoomScheduler_RecordEpisodicMemory pins the human-conversation memory
// hook (PROD memory roadmap task A P1): after an agent replies in a room, a
// first-person episodic memory is stored with chat:/speaker: attribution
// tags; self-triggered turns store nothing; a nil memory manager is a no-op.
func TestRoomScheduler_RecordEpisodicMemory(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	corp := &repository.Corp{Name: "MemHookCorp", Mission: "testing", Config: "{}"}
	require.NoError(t, repository.NewCorpRepo(db.DB).Create(context.Background(), corp))

	memDB, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(memDB.DB))
	t.Cleanup(func() { memDB.Close() })

	memMgr, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:        memDB.DB,
		CorpID:    corp.ID,
		CorpName:  corp.ID,
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.Join(t.TempDir(), "ladym.db") + `"}}}`,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = memMgr.Close() })

	chatMgr := NewChatRoomManager(
		repository.NewRoomRepo(db.DB),
		repository.NewMessageRepo(db.DB),
		repository.NewAgentRepo(db.DB),
		NewEventBus(),
		corp.ID,
	)
	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "memhook", "MemHook", "system")
	require.NoError(t, err)

	sched := NewRoomScheduler(room.ID, DefaultConversationConfig(), chatMgr, NewAgentRegistry(), NewEventBus())

	// Human trigger message, then the agent's reply is recorded.
	_, err = chatMgr.SendMessage(ctx, room.ID, "human", "聊聊部署方案", repository.MessageTypeText)
	require.NoError(t, err)

	sched.SetMemoryManager(nil) // no-op path
	sched.recordEpisodicMemory(ctx, "agent-1", "我的建议是蓝绿部署")

	mgr := memory.NewManagerWithEngine(memMgr, memDB.DB)
	sched.SetMemoryManager(mgr)
	sched.recordEpisodicMemory(ctx, "agent-1", "我的建议是蓝绿部署")

	hits, err := mgr.Search(ctx, "agent-1", memory.ScopeAgent, "部署", 5)
	require.NoError(t, err)
	require.NotEmpty(t, hits, "episodic memory with chat attribution must be recallable")
	assert.Contains(t, hits[0].Content, "蓝绿部署")

	// Attribution tags landed on the authoritative row.
	rows, err := mgr.ListByOwner(ctx, "agent-1", memory.ScopeAgent, 5)
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	assert.Contains(t, rows[0].Tags, memory.TagPrefixChat+room.ID)
	assert.Contains(t, rows[0].Tags, memory.TagPrefixSpeaker+"human")

	// Self-triggered turn (last message is the agent's own): no new memory.
	before := len(rows)
	_, err = chatMgr.SendMessage(ctx, room.ID, "agent-1", "自己补充一句", repository.MessageTypeText)
	require.NoError(t, err)
	sched.recordEpisodicMemory(ctx, "agent-1", "又一句")
	rowsAfter, err := mgr.ListByOwner(ctx, "agent-1", memory.ScopeAgent, 50)
	require.NoError(t, err)
	assert.Equal(t, before, len(rowsAfter), "self-triggered turns must not record memory")
}
