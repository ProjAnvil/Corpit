package engine_test

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEventDrivenScheduler_InvokeAgentDedup verifies that the CAS slot-claim
// at the invokeAgent entry eliminates for good concurrent duplicate invokes
// of the same agent (TD-B regression).
//
// N=20 goroutines concurrently call InvokeAgentForTest on the same agent; the
// mock provider's Chat has a 200ms delay to open a race window. The CAS
// guarantees exactly 1 goroutine enters Chat (idle→thinking claim succeeds)
// while the other N-1 CAS failures return nil.
//
// Goroutine safety (the coordinator's concern): the delay path of
// mockAIProvider.QuerySync has a `<-ctx.Done()` exit branch (the thinkTimeout
// ctx inherits from the parent ctx), Chat is synchronous, and after wg.Wait()
// every invokeAgent goroutine has exited. The test ends by asserting
// NumGoroutine does not explode.
func TestEventDrivenScheduler_InvokeAgentDedup(t *testing.T) {
	db, corp, chatMgr, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	ag, prov := registerMockAgent(t, db, corp.ID, "DedupAgent", "role", "IC", registry, "ok")
	// The 200ms delay opens a race window: the first goroutine whose CAS
	// succeeds sits inside Chat while the other N-1 goroutines run the CAS
	// path of invokeAgent in the meantime.
	prov.SetDelay(200 * time.Millisecond)

	ctx := context.Background()
	room, err := chatMgr.CreateRoom(ctx, "dedup-room", "test", "system")
	require.NoError(t, err)

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler(room.ID, cfg, chatMgr, taskMgr, registry, eventBus)

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	require.Equal(t, agent.StatusIdle, rt.GetStatus())

	const N = 20
	startGoroutines := runtime.NumGoroutine()

	var wg sync.WaitGroup
	errs := make([]error, N)
	barrier := make(chan struct{})
	for i := range N {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-barrier // synchronized release: all goroutines start together to maximize CAS contention
			errs[idx] = sched.InvokeAgentForTest(ctx, ag.ID)
		}(i)
	}
	close(barrier)
	wg.Wait()

	// Core assertion: CAS dedup guarantees exactly 1 Chat call.
	assert.Equal(t, 1, prov.CallCount(),
		"CAS should dedupe %d concurrent invokes to exactly 1 Chat call", N)

	// Every invokeAgent returns nil (1 completed successfully + N-1 CAS failures returning nil).
	for i, e := range errs {
		assert.NoErrorf(t, e, "invokeAgent[%d] should return nil (CAS-fail is normal dedup, not error)", i)
	}

	// No goroutine leak: after wg.Wait() every invokeAgent goroutine has
	// exited. Give the runtime a moment to reclaim, tolerating a bit of
	// race-detector noise.
	time.Sleep(50 * time.Millisecond)
	delta := runtime.NumGoroutine() - startGoroutines
	assert.Lessf(t, delta, 5,
		"goroutine leak: started with %d, now %d (delta %d)",
		startGoroutines, runtime.NumGoroutine(), delta)

	// The agent ends up back at idle (backstopped by invokeAgent's publishIdle defer).
	assert.Equal(t, agent.StatusIdle, rt.GetStatus())
}

// TestEventDrivenScheduler_InvokeAgentBuildContextRollback verifies that when
// buildContextPrompt fails after a successful CAS, the status is explicitly
// rolled back to idle (not stuck in thinking).
//
// This is the key second-order effect of the TD-B rework: the CAS reordered
// the statements inside invokeAgent (the CAS moved from after
// buildContextPrompt to before it), so when buildContextPrompt fails the
// status is already thinking and the publishIdle defer below is not
// registered yet and cannot backstop — an explicit SetStatus(idle) rollback
// is mandatory, otherwise the agent deadlocks in thinking forever.
//
// Construction: build closedChatMgr from a separately closed DB so that
// chatMgr.GetMessages inside buildContextPrompt errors because the DB is
// closed.
func TestEventDrivenScheduler_InvokeAgentBuildContextRollback(t *testing.T) {
	db, corp, _, taskMgr, registry, eventBus := setupEventSchedulerTest(t)

	ag, _ := registerMockAgent(t, db, corp.ID, "RollbackAgent", "role", "IC", registry, "ok")

	// Build closedChatMgr from a separately closed DB — GetMessages will
	// error because the DB is closed. Do NOT close setupEventSchedulerTest's
	// db (avoiding a double Close from t.Cleanup).
	closedDB, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(closedDB.DB))
	closedChatMgr := engine.NewChatRoomManager(
		repository.NewRoomRepo(closedDB.DB),
		repository.NewMessageRepo(closedDB.DB),
		repository.NewAgentRepo(closedDB.DB),
		eventBus, corp.ID,
	)
	closedDB.Close() // close the DB; subsequent queries return "sql: database is closed"

	cfg := engine.DefaultEventDrivenConfig()
	sched := engine.NewEventDrivenScheduler("rollback-room", cfg, closedChatMgr, taskMgr, registry, eventBus)

	rt, ok := registry.Get(ag.ID)
	require.True(t, ok)
	require.Equal(t, agent.StatusIdle, rt.GetStatus())

	err = sched.InvokeAgentForTest(context.Background(), ag.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "build context")

	// Key assertion: the CAS already set the status to thinking; after
	// buildContextPrompt fails it must be explicitly rolled back to idle,
	// otherwise the agent stays stuck in thinking forever.
	assert.Equal(t, agent.StatusIdle, rt.GetStatus(),
		"buildContextPrompt failure must roll status back to idle (not stuck in thinking)")
}
