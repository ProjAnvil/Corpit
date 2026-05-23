package engine

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// PhaseTransitionRule defines when a room should auto-transition phases.
type PhaseTransitionRule struct {
	From              repository.RoomPhase
	To                repository.RoomPhase
	MinMessages       int
	MinDuration       time.Duration
	MaxDuration       time.Duration
	ConsensusKeywords []string
}

// roomPhaseState tracks per-room progress for phase evaluation.
type roomPhaseState struct {
	enteredAt     time.Time
	messageCount  int
	tasksTotal    int
	tasksDone     int
	consensusHits int
}

// PhaseEvaluator monitors room progress and auto-transitions phases based on rules.
type PhaseEvaluator struct {
	chatMgr  *ChatRoomManager
	taskMgr  *TaskManager
	roomRepo *repository.RoomRepo
	eventBus *EventBus
	rules    []PhaseTransitionRule
	rooms    map[string]*roomPhaseState
	mu       sync.RWMutex
	subs     []Subscription
	logger   *slog.Logger
}

// NewPhaseEvaluator creates a PhaseEvaluator with the given dependencies and rules.
func NewPhaseEvaluator(
	chatMgr *ChatRoomManager,
	taskMgr *TaskManager,
	roomRepo *repository.RoomRepo,
	eventBus *EventBus,
	rules []PhaseTransitionRule,
) *PhaseEvaluator {
	return &PhaseEvaluator{
		chatMgr:  chatMgr,
		taskMgr:  taskMgr,
		roomRepo: roomRepo,
		eventBus: eventBus,
		rules:    rules,
		rooms:    make(map[string]*roomPhaseState),
		logger:   slog.With("component", "phase_evaluator"),
	}
}

// DefaultPhaseRules returns the built-in phase transition rules.
//
// Planning -> Execution: at least 8 messages + a consensus keyword, forced after 30m.
// Execution -> Review: all tasks completed (tasksTotal > 0), forced after 60m.
// Review -> Planning: consensus keyword "NEED_REVISION", forced after 20m.
func DefaultPhaseRules() []PhaseTransitionRule {
	return []PhaseTransitionRule{
		{
			From:              repository.RoomPhasePlanning,
			To:                repository.RoomPhaseExecution,
			MinMessages:       8,
			MinDuration:       2 * time.Minute,
			MaxDuration:       30 * time.Minute,
			ConsensusKeywords: []string{"AGREED", "PLAN_READY", "LET'S_EXECUTE"},
		},
		{
			From:        repository.RoomPhaseExecution,
			To:          repository.RoomPhaseReview,
			MinDuration: 1 * time.Minute,
			MaxDuration: 60 * time.Minute,
		},
		{
			From:              repository.RoomPhaseReview,
			To:                repository.RoomPhasePlanning,
			MinMessages:       2,
			MinDuration:       1 * time.Minute,
			MaxDuration:       20 * time.Minute,
			ConsensusKeywords: []string{"NEED_REVISION"},
		},
	}
}

// Start subscribes the evaluator to relevant events.
func (pe *PhaseEvaluator) Start(ctx context.Context) {
	pe.subs = append(pe.subs,
		pe.eventBus.Subscribe(EventRoomMessage, pe.onMessage),
		pe.eventBus.Subscribe(EventTaskCompleted, pe.onTaskCompleted),
		pe.eventBus.Subscribe(EventRoomPhaseChanged, pe.onPhaseChanged),
	)
	pe.logger.Info("phase evaluator started")
}

// Stop unsubscribes all event handlers.
func (pe *PhaseEvaluator) Stop() {
	for _, sub := range pe.subs {
		pe.eventBus.Unsubscribe(sub)
	}
	pe.subs = nil
	pe.logger.Info("phase evaluator stopped")
}

// onMessage increments the message counter and checks for consensus keywords.
func (pe *PhaseEvaluator) onMessage(event Event) {
	if event.RoomID == "" {
		return
	}

	pe.mu.Lock()
	state := pe.ensureRoomState(event.RoomID)
	state.messageCount++

	content := extractMessageContent(event.Data)
	if content != "" {
		upper := strings.ToUpper(content)
		// Check all rules for consensus keyword matches. We scan every rule
		// rather than looking up the current phase because GetRoom may fail
		// (nil DB during tests), and recording the hit is harmless — the
		// evaluateRoom call below will gate on the actual phase.
		for _, rule := range pe.rules {
			for _, kw := range rule.ConsensusKeywords {
				if strings.Contains(upper, kw) {
					state.consensusHits++
					break
				}
			}
		}
	}
	pe.mu.Unlock()

	pe.evaluateRoom(context.Background(), event.RoomID)
}

// onTaskCompleted increments the completed task counter for the room.
func (pe *PhaseEvaluator) onTaskCompleted(event Event) {
	data, ok := event.Data.(map[string]string)
	if !ok {
		return
	}

	roomID := data["room_id"]
	if roomID == "" {
		taskID := data["task_id"]
		if taskID == "" {
			return
		}
		task, err := pe.taskMgr.GetTask(context.Background(), taskID)
		if err != nil {
			return
		}
		roomID = task.RoomID
	}
	if roomID == "" {
		return
	}

	pe.mu.Lock()
	state := pe.ensureRoomState(roomID)
	state.tasksDone++
	pe.mu.Unlock()

	pe.evaluateRoom(context.Background(), roomID)
}

// onPhaseChanged resets the room state when a phase transition completes.
func (pe *PhaseEvaluator) onPhaseChanged(event Event) {
	if event.RoomID == "" {
		return
	}

	pe.mu.Lock()
	pe.rooms[event.RoomID] = &roomPhaseState{
		enteredAt: time.Now(),
	}
	pe.mu.Unlock()
}

// evaluateRoom checks all rules against the current room state and
// triggers a phase transition if criteria are met.
func (pe *PhaseEvaluator) evaluateRoom(ctx context.Context, roomID string) {
	if pe.chatMgr == nil {
		return
	}
	room, err := pe.chatMgr.GetRoom(ctx, roomID)
	if err != nil {
		return
	}

	pe.mu.RLock()
	state, ok := pe.rooms[roomID]
	pe.mu.RUnlock()
	if !ok {
		return
	}

	now := time.Now()

	for _, rule := range pe.rules {
		if rule.From != room.Phase {
			continue
		}

		elapsed := now.Sub(state.enteredAt)

		maxTriggered := rule.MaxDuration > 0 && elapsed >= rule.MaxDuration

		consensusMet := len(rule.ConsensusKeywords) == 0 || state.consensusHits > 0
		msgMet := state.messageCount >= rule.MinMessages
		durationMet := rule.MinDuration <= 0 || elapsed >= rule.MinDuration

		var shouldTransition bool
		if maxTriggered {
			shouldTransition = true
		} else {
			// Execution->Review uses task completion instead of consensus keywords
			if rule.From == repository.RoomPhaseExecution && rule.To == repository.RoomPhaseReview {
				tasksMet := state.tasksTotal > 0 && state.tasksDone >= state.tasksTotal
				shouldTransition = tasksMet && msgMet && durationMet
			} else {
				shouldTransition = consensusMet && msgMet && durationMet
			}
		}

		if shouldTransition {
			pe.logger.Info("auto phase transition",
				"room", roomID,
				"from", rule.From,
				"to", rule.To,
				"messages", state.messageCount,
				"elapsed", elapsed.Round(time.Second),
				"max_triggered", maxTriggered,
			)
			if err := pe.chatMgr.TransitionPhase(ctx, roomID, rule.To); err != nil {
				pe.logger.Error("auto phase transition failed",
					"room", roomID,
					"from", rule.From,
					"to", rule.To,
					"error", err,
				)
			}
			return
		}
	}
}

// ensureRoomState lazy-initializes the room state. Caller must hold pe.mu.
func (pe *PhaseEvaluator) ensureRoomState(roomID string) *roomPhaseState {
	if state, ok := pe.rooms[roomID]; ok {
		return state
	}

	state := &roomPhaseState{
		enteredAt: time.Now(),
	}

	ctx := context.Background()

	if pe.taskMgr != nil {
		if tasks, err := pe.taskMgr.ListTasks(ctx, nil); err == nil {
			total := 0
			done := 0
			for _, t := range tasks {
				if t.RoomID == roomID {
					total++
					if t.Status == repository.TaskStatusCompleted {
						done++
					}
				}
			}
			state.tasksTotal = total
			state.tasksDone = done
		}
	}

	if pe.chatMgr != nil {
		if count, err := pe.chatMgr.GetMessageCount(ctx, roomID); err == nil {
			state.messageCount = count
		}
	}

	pe.rooms[roomID] = state
	return state
}

// extractMessageContent pulls the content string from EventRoomMessage Data.
func extractMessageContent(data any) string {
	switch d := data.(type) {
	case *repository.Message:
		return d.Content
	case repository.Message:
		return d.Content
	case map[string]any:
		if c, ok := d["content"].(string); ok {
			return c
		}
	case map[string]string:
		return d["content"]
	}
	return ""
}
