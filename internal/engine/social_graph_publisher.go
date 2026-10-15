package engine

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

)

// graphPublisher maintains the sealed read snapshot of a SocialGraph's live
// Vectra graph and, when a snapshot path is configured, its on-disk
// persistence (DSN_41 §5.2). The publish loop follows Vectra's
// server/fsm.go publishLoop/publishOnce pattern — clone under the writer
// lock, seal outside it, publish under a monotonic version — with two
// deliberate differences: FlushNow is serialized by its own mutex because
// three callers can race (Run loop, DecayAll, Close), and the closed flag
// makes post-Close Wake/FlushNow no-ops instead of touching dead channels.
type graphPublisher struct {
	sg *SocialGraph

	snapshotPath    string
	publishMerge    time.Duration
	persistDebounce time.Duration
	persistInterval time.Duration
	logger          *slog.Logger

	wake      chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
	flushMu   sync.Mutex
}

func newGraphPublisher(sg *SocialGraph, snapshotPath string, merge, debounce, interval time.Duration, logger *slog.Logger) *graphPublisher {
	ctx, cancel := context.WithCancel(context.Background())
	return &graphPublisher{
		sg:              sg,
		snapshotPath:    snapshotPath,
		publishMerge:    merge,
		persistDebounce: debounce,
		persistInterval: interval,
		logger:          logger,
		wake:            make(chan struct{}, 1),
		ctx:             ctx,
		cancel:          cancel,
		done:            make(chan struct{}),
	}
}

// start launches the Run loop. The first publish is done synchronously by
// the constructor (spec R6: no window where published is nil).
func (p *graphPublisher) start() {
	go func() {
		defer close(p.done)
		p.run()
	}()
}

func (p *graphPublisher) run() {
	debounce := time.NewTimer(p.persistDebounce)
	defer debounce.Stop()
	interval := time.NewTicker(p.persistInterval)
	defer interval.Stop()

	for {
		select {
		case <-p.wake:
			p.coalesce()
			p.publishOnce()
			p.resetTimer(debounce, p.persistDebounce)
		case <-debounce.C:
			if p.isDirty() {
				p.flush()
			}
			p.resetTimer(debounce, p.persistDebounce)
		case <-interval.C:
			if p.isDirty() {
				p.flush()
			}
		case <-p.ctx.Done():
			p.flush()
			return
		}
	}
}

// Wake nudges the publisher; non-blocking, no-op after Close.
func (p *graphPublisher) Wake() {
	if p.closed.Load() {
		return
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// coalesce drains pending wakes and waits out the merge window so bursts of
// interactions produce one seal instead of one per write.
func (p *graphPublisher) coalesce() {
	drain := func() {
		for {
			select {
			case <-p.wake:
			default:
				return
			}
		}
	}
	drain()
	time.Sleep(p.publishMerge)
	drain()
}

// publishOnce clones the live graph under the writer lock, seals the clone
// outside it, and stores it as the new published snapshot. Only started
// after the constructor's synchronous first publish; calls are serialized
// (constructor, then the single Run goroutine), so the store needs no CAS.
func (p *graphPublisher) publishOnce() {
	p.sg.mu.Lock()
	if p.sg.live == nil {
		p.sg.mu.Unlock()
		return
	}
	clone := p.sg.live.Clone()
	version := p.sg.version
	p.sg.mu.Unlock()

	if err := clone.Seal(); err != nil {
		p.logger.Error("social graph publish failed (Seal)", "error", err)
		return
	}
	p.sg.published.Store(clone)
	p.sg.notifyPublished(version, clone.NodeCount(), clone.EdgeCount())
}

func (p *graphPublisher) isDirty() bool {
	p.sg.mu.Lock()
	defer p.sg.mu.Unlock()
	return p.sg.dirty
}

// FlushNow persists the live graph synchronously. Serialized by flushMu
// (concurrent callers would otherwise race on the temp file), no-op when
// closed or persistence is disabled.
func (p *graphPublisher) FlushNow() {
	if p.closed.Load() {
		return
	}
	p.flush()
}

// flush is the unsynchronized-guard body of FlushNow; Close calls it
// directly so the final flush survives the closed flag.
func (p *graphPublisher) flush() {
	p.flushMu.Lock()
	defer p.flushMu.Unlock()

	if p.snapshotPath == "" {
		return
	}
	p.sg.mu.Lock()
	if p.sg.live == nil {
		p.sg.mu.Unlock()
		return
	}
	data, err := p.sg.live.ExportSnapshot()
	version := p.sg.version
	p.sg.mu.Unlock()
	if err != nil {
		p.logger.Error("social graph snapshot export failed", "error", err)
		return
	}
	if err := writeSnapshotAtomic(p.snapshotPath, data); err != nil {
		p.logger.Error("social graph snapshot write failed", "path", p.snapshotPath, "error", err)
		return
	}

	// Dirty guard (fsm.go:213-216 analogue): clear dirty only when no new
	// writes landed after the export, otherwise the next tick must retry.
	p.sg.mu.Lock()
	if p.sg.version == version {
		p.sg.dirty = false
	}
	p.sg.mu.Unlock()
}

// Close stops the Run loop and performs a final synchronous flush. Idempotent.
func (p *graphPublisher) Close() {
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		p.cancel()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			p.logger.Warn("social graph publisher stop timed out")
		}
		p.flush()
	})
}

func (p *graphPublisher) resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

// writeSnapshotAtomic writes data via a unique temp file + fsync + rename
// so a crash mid-write never leaves a half-written snapshot.
func writeSnapshotAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "social-graph-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
