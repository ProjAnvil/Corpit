package engine_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCrossRoomTest(t *testing.T) (*engine.Engine, *memory.Manager, func()) {
	t.Helper()

	globalDB, err := storage.OpenMemory()
	require.NoError(t, err)
	globalDB.SetMaxOpenConns(1)
	require.NoError(t, storage.MigrateGlobal(globalDB.DB))

	corpDB, err := storage.OpenMemory()
	require.NoError(t, err)
	corpDB.SetMaxOpenConns(1)
	require.NoError(t, storage.MigrateCorp(corpDB.DB))

	eng := engine.NewEngine(nil, globalDB.DB, corpDB.DB)

	corp := &repository.Corp{Name: "TestCorp", Mission: "test", Config: "{}"}
	require.NoError(t, eng.CorpManager.CreateCorpRecord(context.Background(), corp))
	eng.SetCorpID(corp.ID)
	eng.SetCorpInfo(corp.Name, corp.Mission)
	eng.InitManagers()

	// LadyM-backed manager (DSN_38): hermetic hashing embedding + temp-dir
	// SQLite file.
	ladymEng, err := memory.NewMemoryEngineWithDeps(memory.EngineDeps{
		DB:        corpDB.DB,
		CorpID:    corp.ID,
		CorpName:  corp.Name,
		ConfigJSON: `{"memory_engine":{"ladym_options":{"db_path":"` +
			filepath.ToSlash(filepath.Join(t.TempDir(), "ladym.db")) + `"}}}`,
	})
	require.NoError(t, err)
	memMgr := memory.NewManagerWithEngine(ladymEng, corpDB.DB)

	cleanup := func() {
		eng.Stop()
		_ = ladymEng.Close()
		corpDB.Close()
		globalDB.Close()
	}
	return eng, memMgr, cleanup
}

func TestCrossRoomContext_NoOtherRooms(t *testing.T) {
	eng, memMgr, cleanup := setupCrossRoomTest(t)
	defer cleanup()

	ctx := context.Background()

	// Create a room
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "room-a", "planning discussion", "human")
	require.NoError(t, err)

	crc := engine.NewCrossRoomContext(eng.ChatRoomManager, memMgr)
	summary, err := crc.BuildCrossRoomSummary(ctx, "agent-1", room.ID)
	require.NoError(t, err)
	assert.Empty(t, summary, "should be empty when agent has no other rooms")
}

func TestCrossRoomContext_WithOtherRooms(t *testing.T) {
	eng, memMgr, cleanup := setupCrossRoomTest(t)
	defer cleanup()

	ctx := context.Background()

	// Create agent record in DB
	agentRepo := repository.NewAgentRepo(eng.DB)
	agentRec := &repository.Agent{
		CorpID:   eng.CorpID(),
		Name:     "Alice",
		Role:     "Engineer",
		Level:    "IC",
		Provider: "test",
		Status:   "idle",
		Config:   "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, agentRec))

	// Create two rooms, agent in both
	roomA, err := eng.ChatRoomManager.CreateRoom(ctx, "room-a", "database design", "human")
	require.NoError(t, err)
	roomB, err := eng.ChatRoomManager.CreateRoom(ctx, "room-b", "API implementation", "human")
	require.NoError(t, err)

	// Agent joins both rooms
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, roomA.ID, agentRec.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, roomB.ID, agentRec.ID))

	// Store high-importance memories from room A
	_, err = memMgr.Store(ctx, agentRec.ID, memory.ScopeAgent, "decision",
		"Decided to use PostgreSQL for the database. All tables should use UUIDs as primary keys.", 0.8, nil)
	require.NoError(t, err)
	_, err = memMgr.Store(ctx, agentRec.ID, memory.ScopeAgent, "fact",
		"The database schema follows 3NF normalization rules.", 0.6, nil)
	require.NoError(t, err)
	// Low-importance memory should be excluded
	_, err = memMgr.Store(ctx, agentRec.ID, memory.ScopeAgent, "note",
		"Lunch break at noon.", 0.2, nil)
	require.NoError(t, err)

	crc := engine.NewCrossRoomContext(eng.ChatRoomManager, memMgr)

	// Build summary when entering room B
	summary, err := crc.BuildCrossRoomSummary(ctx, agentRec.ID, roomB.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, summary, "should contain cross-room context")

	// Should mention room A
	assert.Contains(t, summary, "room-a", "should reference room-a")
	// Should include the high-importance decisions
	assert.Contains(t, summary, "PostgreSQL", "should include database decision from room A")
	assert.Contains(t, summary, "UUIDs", "should include primary key decision from room A")
	// Should NOT include low-importance notes
	assert.NotContains(t, summary, "Lunch", "should not include low-importance memory")
}

func TestCrossRoomContext_InjectIntoPrompt(t *testing.T) {
	eng, memMgr, cleanup := setupCrossRoomTest(t)
	defer cleanup()

	ctx := context.Background()

	// Create agent record in DB
	agentRepo := repository.NewAgentRepo(eng.DB)
	agentRec := &repository.Agent{
		CorpID:   eng.CorpID(),
		Name:     "Bob",
		Role:     "Designer",
		Level:    "IC",
		Provider: "test",
		Status:   "idle",
		Config:   "{}",
	}
	require.NoError(t, agentRepo.Create(ctx, agentRec))

	roomA, err := eng.ChatRoomManager.CreateRoom(ctx, "design-room", "UI design discussion", "human")
	require.NoError(t, err)
	roomB, err := eng.ChatRoomManager.CreateRoom(ctx, "impl-room", "frontend implementation", "human")
	require.NoError(t, err)

	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, roomA.ID, agentRec.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, roomB.ID, agentRec.ID))

	// Store a decision memory
	_, err = memMgr.Store(ctx, agentRec.ID, memory.ScopeAgent, "decision",
		"Use Tailwind CSS with DaisyUI component library for the design system.", 0.9, nil)
	require.NoError(t, err)

	crc := engine.NewCrossRoomContext(eng.ChatRoomManager, memMgr)

	// Test inject into prompt
	basePrompt := "You are Bob, a UI designer. Respond to the conversation."
	enhanced := crc.InjectCrossRoomContext(ctx, agentRec.ID, roomB.ID, basePrompt)

	assert.Contains(t, enhanced, basePrompt, "should preserve original prompt")
	assert.Contains(t, enhanced, "Cross-Room Context", "should include cross-room context section")
	assert.Contains(t, enhanced, "Tailwind CSS", "should include design decision from room A")
}
