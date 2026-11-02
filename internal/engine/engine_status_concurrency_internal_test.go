package engine

import (
	"sync"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestEngine_StatusAtomic_NewEngineNoPanic verifies that the
// status.Store(EngineStatusStopped) at the end of NewEngine takes effect —
// loading a zero atomic.Value panics, so if the NewEngine literal ever omits
// the Store, the first Status() call panics. Key TD-A regression point.
func TestEngine_StatusAtomic_NewEngineNoPanic(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	// Status() right after NewEngine must not panic and returns stopped.
	assert.Equal(t, EngineStatusStopped, eng.Status())
}

// TestEngine_StatusConcurrent verifies that Engine.status (atomic.Value) is
// data-race-free under concurrent Status() reads and concurrent status
// writes. TD-A regression test; run with
// `go test -race -count=3 ./internal/engine/`.
func TestEngine_StatusConcurrent(t *testing.T) {
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{}
	eng := NewEngine(cfg, db.DB, db.DB)

	require.Equal(t, EngineStatusStopped, eng.Status())

	const readers = 10
	const writes = 2000

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// reader pool: keeps calling Status() (the Load path)
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = eng.Status()
				}
			}
		}()
	}

	// writer: Stores repeatedly (mimicking the write path of Start/Stop toggling)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range writes {
			eng.status.Store(EngineStatusRunning)
			eng.status.Store(EngineStatusStopped)
		}
		close(stop)
	}()

	wg.Wait()

	// The final status settles on stopped
	assert.Equal(t, EngineStatusStopped, eng.Status())
}
