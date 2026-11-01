package engine

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// graphPublisher maintains the sealed read snapshot of a SocialGraph's live
// Vectra graph (DSN_41 §5.2). The publish loop follows Vectra's
// server/fsm.go publishLoop/publishOnce pattern — clone under the writer
// lock, seal outside it, publish under a monotonic version. Persistence is
// NOT this loop's business since DSN_49 C3: the live graph is a WAL library
// (ModeAlways fsyncs every frame at Batch boundaries; Close checkpoints),
// which is why the flush/debounce/dirty machinery of the single-file era is
// gone. Two deliberate differences from the fsm pattern remain: FlushNow
// serialization is unnecessary (there is no flush), and the closed flag
// makes post-Close Wake a no-op instead of touching dead channels.
type graphPublisher struct {
	sg *SocialGraph

	publishMerge time.Duration
	logger       *slog.Logger

	wake      chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
}

func newGraphPublisher(sg *SocialGraph, merge time.Duration, logger *slog.Logger) *graphPublisher {
	ctx, cancel := context.WithCancel(context.Background())
	return &graphPublisher{
		sg:           sg,
		publishMerge: merge,
		logger:       logger,
		wake:         make(chan struct{}, 1),
		ctx:          ctx,
		cancel:       cancel,
		done:         make(chan struct{}),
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
	for {
		select {
		case <-p.wake:
			p.coalesce()
			p.publishOnce()
		case <-p.ctx.Done():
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

// Close stops the Run loop. The final durability checkpoint of the WAL
// library is SocialGraph.Close's own live.Close() call (DSN_49 C3), which
// runs under sg.mu after this returns. Idempotent.
func (p *graphPublisher) Close() {
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		p.cancel()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			p.logger.Warn("social graph publisher stop timed out")
		}
	})
}
