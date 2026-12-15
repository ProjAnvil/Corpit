package engine

import (
	"context"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// Boot phases carried by the agent.boot_state event and the boot status API.
const (
	BootPhaseBooting  = "booting"
	BootPhaseReady    = "ready"
	BootPhaseFailed   = "failed"
	BootPhaseComplete = "complete"
)

const (
	// maxConcurrentBoots caps parallel woca engine assemblies. v0.4.1 makes
	// engine.New concurrency-safe, so this is a resource cap, not a lock.
	maxConcurrentBoots = 6
	maxBootEvents      = 100
)

// BootEvent is one agent's runtime-assembly transition.
type BootEvent struct {
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Phase     string `json:"phase"`
	Error     string `json:"error,omitempty"`
	Timestamp string `json:"timestamp"`
}

// BootStatus is the point-in-time view of asynchronous agent boot.
type BootStatus struct {
	Running bool        `json:"running"`
	Total   int         `json:"total"`
	Pending int         `json:"pending"`
	Booted  int         `json:"booted"`
	Failed  int         `json:"failed"`
	Events  []BootEvent `json:"events"`
}

// startAgentBoots assembles agent runtimes off the start path. Engine.Start
// returns as soon as status is running; a client that needs agents waits on
// the agent.boot_state SSE event or polls the boot status endpoint.
func (e *Engine) startAgentBoots(agents []*repository.Agent) {
	bootable := make([]*repository.Agent, 0, len(agents))
	for _, a := range agents {
		// A fired agent keeps its row but must never re-enter the registry on
		// restart. ExtractMentions resolves against registry.List(), so booting
		// an offline agent lets @mentions pull it back into a conversation.
		if a.Status == string(agent.StatusOffline) {
			e.logger.Info("skip offline agent at boot", "agent", a.Name, "id", a.ID)
			continue
		}
		bootable = append(bootable, a)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	e.bootMu.Lock()
	if e.bootCancel != nil {
		e.bootCancel()
	}
	e.bootCancel = cancel
	e.bootTotal = len(bootable)
	e.bootPending = make(map[string]string, len(bootable))
	e.booted = 0
	e.bootFailed = 0
	e.bootEvents = nil
	e.bootRunning = len(bootable) > 0
	e.bootDone = done
	for _, a := range bootable {
		e.bootPending[a.ID] = a.Name
	}
	e.bootMu.Unlock()

	if len(bootable) == 0 {
		cancel()
		close(done)
		e.publishBootState("", "", BootPhaseComplete, "")
		return
	}

	// Publish the booting phase before the goroutine starts so a client that
	// reads the event history sees the full transition, not only the tail.
	for _, a := range bootable {
		e.publishBootState(a.ID, a.Name, BootPhaseBooting, "")
	}

	go func() {
		defer cancel()
		defer close(done)
		g := new(errgroup.Group)
		g.SetLimit(maxConcurrentBoots)
		for _, rec := range bootable {
			rec := rec
			g.Go(func() error {
				err := e.bootAgent(ctx, rec)
				if err == nil {
					// DSN_55 §4.2: a successful boot attaches the agent's
					// durable checkpoint thread. Register any pause the
					// previous process left behind as an approval card;
					// RecoverInterruptedRuns still owns task_runs cleanup.
					e.recoverAgentCheckpoints(rec)
				}
				e.finishAgentBoot(rec, err)
				return nil
			})
		}
		_ = g.Wait()

		e.bootMu.Lock()
		e.bootRunning = false
		e.bootCancel = nil
		pending := len(e.bootPending)
		booted, failed := e.booted, e.bootFailed
		e.bootMu.Unlock()
		e.publishBootState("", "", BootPhaseComplete, "")
		e.logger.Info("agent boot finished", "booted", booted, "failed", failed, "pending", pending)
	}()
}

// finishAgentBoot records one assembly result and publishes its event.
func (e *Engine) finishAgentBoot(rec *repository.Agent, err error) {
	phase := BootPhaseReady
	reason := ""
	if err != nil {
		phase = BootPhaseFailed
		reason = err.Error()
		e.logger.Error("failed to boot agent", "name", rec.Name, "error", err)
	}

	e.bootMu.Lock()
	delete(e.bootPending, rec.ID)
	if phase == BootPhaseReady {
		e.booted++
	} else {
		e.bootFailed++
	}
	e.bootMu.Unlock()

	// TopicTracker starts with no provider because no runtime exists yet.
	// Attach the first booted agent's provider for LLM topic extraction.
	if phase == BootPhaseReady && e.TopicTracker != nil {
		if rt, ok := e.AgentRegistry.Get(rec.ID); ok {
			e.TopicTracker.SetProvider(rt.GetProvider())
		}
	}
	e.publishBootState(rec.ID, rec.Name, phase, reason)
}

// recoverAgentCheckpoints rehydrates cross-process deferred interrupts for
// one booted agent and publishes them on the existing approval-card SSE
// channel (EventToolApprovalNeeded, forwarded alongside task.review_requested
// in the SSE whitelist). This does not replace RecoverInterruptedRuns, which
// still sweeps interrupted task_runs; here we only make paused runs
// approvable again. Providers without the checkpoint capability are ignored.
func (e *Engine) recoverAgentCheckpoints(rec *repository.Agent) []PendingApproval {
	if e.ToolApproval == nil || e.AgentRegistry == nil || rec == nil {
		return nil
	}
	rt, ok := e.AgentRegistry.Get(rec.ID)
	if !ok || rt == nil || rt.GetProvider() == nil {
		return nil
	}
	cp, ok := CheckpointResumeProviderFor(rt.GetProvider())
	if !ok {
		return nil
	}
	cards := e.ToolApproval.RegisterCheckpointProvider(rec.ID, rec.Name, cp)
	if len(cards) > 0 {
		e.logger.Info("recovered checkpoint pauses as approval cards",
			"agent", rec.Name, "agent_id", rec.ID, "count", len(cards))
	}
	return cards
}

// publishBootState appends the event to the bounded history and emits it on
// the event bus. Data is a flat map so SSE clients can read progress counters
// without a second request.
func (e *Engine) publishBootState(agentID, name, phase, reason string) {
	e.bootMu.Lock()
	e.bootEvents = append(e.bootEvents, BootEvent{
		AgentID:   agentID,
		AgentName: name,
		Phase:     phase,
		Error:     reason,
		Timestamp: time.Now().Format(time.RFC3339),
	})
	if len(e.bootEvents) > maxBootEvents {
		e.bootEvents = e.bootEvents[len(e.bootEvents)-maxBootEvents:]
	}
	data := map[string]any{
		"agent_id":   agentID,
		"agent_name": name,
		"phase":      phase,
		"error":      reason,
		"total":      e.bootTotal,
		"pending":    len(e.bootPending),
		"booted":     e.booted,
		"failed":     e.bootFailed,
		"running":    e.bootRunning,
	}
	e.bootMu.Unlock()

	e.EventBus.Publish(Event{
		Type:    EventAgentBootState,
		AgentID: agentID,
		Data:    data,
	})
}

// AgentBooting reports whether one agent's runtime is still assembling.
// Handlers use it to expose the booting status instead of a stale DB row.
func (e *Engine) AgentBooting(agentID string) bool {
	e.bootMu.Lock()
	defer e.bootMu.Unlock()
	_, ok := e.bootPending[agentID]
	return ok
}

// WaitForAgentBoots blocks until the assembly goroutine returns. Test hosts
// use it to reach the same state the old synchronous boot loop produced.
func (e *Engine) WaitForAgentBoots(ctx context.Context) error {
	e.bootMu.Lock()
	done := e.bootDone
	e.bootMu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// BootStatus returns a snapshot of the asynchronous boot progress.
func (e *Engine) BootStatus() BootStatus {
	e.bootMu.Lock()
	defer e.bootMu.Unlock()
	events := make([]BootEvent, len(e.bootEvents))
	copy(events, e.bootEvents)
	return BootStatus{
		Running: e.bootRunning,
		Total:   e.bootTotal,
		Pending: len(e.bootPending),
		Booted:  e.booted,
		Failed:  e.bootFailed,
		Events:  events,
	}
}

// cancelAgentBoots stops a boot still in flight during engine shutdown.
func (e *Engine) cancelAgentBoots() {
	e.bootMu.Lock()
	cancel := e.bootCancel
	e.bootCancel = nil
	e.bootRunning = false
	e.bootPending = map[string]string{}
	e.bootMu.Unlock()
	if cancel != nil {
		cancel()
	}
}
