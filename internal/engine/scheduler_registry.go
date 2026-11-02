package engine

import "sync"

// SchedulerRegistry owns the four scheduler maps (RoomScheduler /
// EventDrivenScheduler / AutoChatScheduler / OrchestrationScheduler) and the
// single sync.RWMutex that guards them.
//
// All scheduler map operations that were previously scattered across Engine
// methods — register, stop-all, stop-room, is-running, kind-running,
// lookup-retry, pause, resume — are funnelled through here so Engine no longer
// touches the maps or the lock directly. The single-lock-over-four-maps
// semantics established by DSN_27 is preserved verbatim; this is the
// concurrency-correctness invariant verified by the -race test suite
// (engine_stop_concurrency_test.go, scheduler_registry_test.go).
type SchedulerRegistry struct {
	mu   sync.RWMutex
	room map[string]*RoomScheduler
	ed   map[string]*EventDrivenScheduler
	ac   map[string]*AutoChatScheduler
	orch map[string]*OrchestrationScheduler
}

// NewSchedulerRegistry returns a ready-to-use SchedulerRegistry with all four
// scheduler maps initialised.
func NewSchedulerRegistry() *SchedulerRegistry {
	return &SchedulerRegistry{
		room: make(map[string]*RoomScheduler),
		ed:   make(map[string]*EventDrivenScheduler),
		ac:   make(map[string]*AutoChatScheduler),
		orch: make(map[string]*OrchestrationScheduler),
	}
}

// RegisterRoom stores a legacy RoomScheduler for roomID under the write lock.
func (r *SchedulerRegistry) RegisterRoom(roomID string, sched *RoomScheduler) {
	r.mu.Lock()
	r.room[roomID] = sched
	r.mu.Unlock()
}

// RegisterEventDriven stores an EventDrivenScheduler for roomID under the
// write lock.
func (r *SchedulerRegistry) RegisterEventDriven(roomID string, sched *EventDrivenScheduler) {
	r.mu.Lock()
	r.ed[roomID] = sched
	r.mu.Unlock()
}

// RegisterAutoChat stores an AutoChatScheduler for roomID under the write lock.
func (r *SchedulerRegistry) RegisterAutoChat(roomID string, sched *AutoChatScheduler) {
	r.mu.Lock()
	r.ac[roomID] = sched
	r.mu.Unlock()
}

// RegisterOrchestration stores an OrchestrationScheduler for roomID under the
// write lock.
func (r *SchedulerRegistry) RegisterOrchestration(roomID string, sched *OrchestrationScheduler) {
	r.mu.Lock()
	r.orch[roomID] = sched
	r.mu.Unlock()
}

// StopAll snapshots all four maps under the write lock, clears them, then
// stops each scheduler outside the lock. Snapshotting under the lock and
// stopping outside avoids blocking concurrent readers (RegisterXxx / IsRunning
// / KindRunning / etc.) while a scheduler's Stop channel-waits for its loop
// goroutine to exit. It also eliminates the map iteration/write race between
// range-delete and concurrent register.
func (r *SchedulerRegistry) StopAll() {
	r.mu.Lock()
	roomScheds := make([]*RoomScheduler, 0, len(r.room))
	for id, s := range r.room {
		roomScheds = append(roomScheds, s)
		delete(r.room, id)
	}
	edScheds := make([]*EventDrivenScheduler, 0, len(r.ed))
	for id, s := range r.ed {
		edScheds = append(edScheds, s)
		delete(r.ed, id)
	}
	acScheds := make([]*AutoChatScheduler, 0, len(r.ac))
	for id, s := range r.ac {
		acScheds = append(acScheds, s)
		delete(r.ac, id)
	}
	orchScheds := make([]*OrchestrationScheduler, 0, len(r.orch))
	for id, s := range r.orch {
		orchScheds = append(orchScheds, s)
		delete(r.orch, id)
	}
	r.mu.Unlock()

	// Stop outside the lock — scheduler Stop may block (e.g. RoomScheduler
	// channel-waits on <-done) and holding the lock during that wait would
	// stall all concurrent readers.
	for _, s := range roomScheds {
		s.Stop()
	}
	for _, s := range edScheds {
		s.Stop()
	}
	for _, s := range acScheds {
		s.Stop()
	}
	for _, s := range orchScheds {
		s.Stop()
	}
}

// StopRoom removes any scheduler registered for roomID across all four
// families and stops it outside the write lock. Snapshotting under the lock
// and stopping outside matches StopAll's discipline: scheduler Stop may
// block (e.g. event-bus unsubscribe, channel waits), and holding the lock
// through that would stall every Register/IsRunning reader (audit C2).
func (r *SchedulerRegistry) StopRoom(roomID string) {
	r.mu.Lock()
	roomSched := r.room[roomID]
	delete(r.room, roomID)
	edSched := r.ed[roomID]
	delete(r.ed, roomID)
	acSched := r.ac[roomID]
	delete(r.ac, roomID)
	orchSched := r.orch[roomID]
	delete(r.orch, roomID)
	r.mu.Unlock()

	if roomSched != nil {
		roomSched.Stop()
	}
	if edSched != nil {
		edSched.Stop()
	}
	if acSched != nil {
		acSched.Stop()
	}
	if orchSched != nil {
		orchSched.Stop()
	}
}

// LookupRetry returns the running scheduler for roomID that implements
// retryCapableScheduler, or nil if none. Priority matches KindRunning:
// orchestration > autochat > event_driven. The legacy RoomScheduler does not
// implement retryCapableScheduler and therefore yields nil.
func (r *SchedulerRegistry) LookupRetry(roomID string) retryCapableScheduler {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if s, ok := r.orch[roomID]; ok {
		return s
	}
	if s, ok := r.ac[roomID]; ok {
		return s
	}
	if s, ok := r.ed[roomID]; ok {
		return s
	}
	// Legacy RoomScheduler (pre-DSN_27 freeform) does not implement
	// retryCapableScheduler; nil signals the caller to error out.
	return nil
}

// KindRunning returns a short label describing which scheduler family is
// running for roomID, or "" if none.
//
// Possible values: SchedKindOrchestration, SchedKindAutoChat,
// SchedKindEventDriven. The legacy RoomScheduler is reported as
// SchedKindAutoChat (it behaves like AutoChat). Used by tests and operational
// dashboards; dispatch logic must not consult it — use
// Engine.ResolveSchedulerForRoom for decisions.
func (r *SchedulerRegistry) KindRunning(roomID string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.orch[roomID]; ok {
		return SchedKindOrchestration
	}
	if _, ok := r.ac[roomID]; ok {
		return SchedKindAutoChat
	}
	if _, ok := r.ed[roomID]; ok {
		return SchedKindEventDriven
	}
	if _, ok := r.room[roomID]; ok {
		// Legacy RoomScheduler (pre-DSN_27 freeform path) behaves like AutoChat.
		return SchedKindAutoChat
	}
	return ""
}

// IsRunning reports whether any scheduler is active for roomID.
func (r *SchedulerRegistry) IsRunning(roomID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.room[roomID]; ok {
		return true
	}
	if _, ok := r.ed[roomID]; ok {
		return true
	}
	if _, ok := r.ac[roomID]; ok {
		return true
	}
	if _, ok := r.orch[roomID]; ok {
		return true
	}
	return false
}

// PauseRoom pauses the legacy RoomScheduler for roomID, if one is running.
// Other scheduler families have no pause semantics; for them this is a no-op.
func (r *SchedulerRegistry) PauseRoom(roomID string) {
	r.mu.RLock()
	sched, ok := r.room[roomID]
	r.mu.RUnlock()
	if ok {
		sched.Pause()
	}
}

// ResumeRoom resumes the legacy RoomScheduler for roomID, if one is paused.
// Other scheduler families have no resume semantics; for them this is a
// no-op.
func (r *SchedulerRegistry) ResumeRoom(roomID string) {
	r.mu.RLock()
	sched, ok := r.room[roomID]
	r.mu.RUnlock()
	if ok {
		sched.Resume()
	}
}
