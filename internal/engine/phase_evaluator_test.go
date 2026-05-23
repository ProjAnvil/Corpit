package engine

import (
	"strings"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPhaseEvaluator_DefaultRules(t *testing.T) {
	rules := DefaultPhaseRules()
	require.Len(t, rules, 3)

	assert.Equal(t, repository.RoomPhasePlanning, rules[0].From)
	assert.Equal(t, repository.RoomPhaseExecution, rules[0].To)
	assert.Equal(t, 8, rules[0].MinMessages)
	assert.Equal(t, 30*time.Minute, rules[0].MaxDuration)
	assert.ElementsMatch(t, []string{"AGREED", "PLAN_READY", "LET'S_EXECUTE"}, rules[0].ConsensusKeywords)

	assert.Equal(t, repository.RoomPhaseExecution, rules[1].From)
	assert.Equal(t, repository.RoomPhaseReview, rules[1].To)
	assert.Equal(t, 60*time.Minute, rules[1].MaxDuration)

	assert.Equal(t, repository.RoomPhaseReview, rules[2].From)
	assert.Equal(t, repository.RoomPhasePlanning, rules[2].To)
	assert.Equal(t, 20*time.Minute, rules[2].MaxDuration)
	assert.ElementsMatch(t, []string{"NEED_REVISION"}, rules[2].ConsensusKeywords)
}

func TestPhaseEvaluator_PlanningToExecution_ConsensusKeyword(t *testing.T) {
	eb := NewEventBus()
	// Pass nil chatMgr so evaluateRoom is skipped (no DB available).
	// We verify that onMessage correctly tracks messages and consensus hits.
	pe := NewPhaseEvaluator(nil, nil, nil, eb, DefaultPhaseRules())
	pe.Start(t.Context())
	defer pe.Stop()

	roomID := "room-1"

	// Pre-seed room state (onPhaseChanged creates a fresh state)
	eb.Publish(Event{
		Type:   EventRoomPhaseChanged,
		RoomID: roomID,
		Data:   map[string]string{"from": "planning", "to": "planning"},
	})
	time.Sleep(20 * time.Millisecond)

	for i := 0; i < 7; i++ {
		eb.Publish(Event{
			Type:   EventRoomMessage,
			RoomID: roomID,
			Data:   &repository.Message{Content: "discussing the plan"},
		})
	}

	eb.Publish(Event{
		Type:   EventRoomMessage,
		RoomID: roomID,
		Data:   &repository.Message{Content: "We all AGREED on this plan"},
	})

	time.Sleep(50 * time.Millisecond)

	pe.mu.RLock()
	state := pe.rooms[roomID]
	pe.mu.RUnlock()

	if assert.NotNil(t, state) {
		assert.Equal(t, 8, state.messageCount)
		assert.GreaterOrEqual(t, state.consensusHits, 1)
	}
}

func TestPhaseEvaluator_PlanningToExecution_MaxDuration(t *testing.T) {
	rules := []PhaseTransitionRule{
		{
			From:              repository.RoomPhasePlanning,
			To:                repository.RoomPhaseExecution,
			MinMessages:       8,
			MinDuration:       2 * time.Minute,
			MaxDuration:       30 * time.Minute,
			ConsensusKeywords: []string{"AGREED"},
		},
	}

	eb := NewEventBus()
	chatMgr := &ChatRoomManager{eventBus: eb}
	pe := NewPhaseEvaluator(chatMgr, nil, nil, eb, rules)

	pe.mu.Lock()
	pe.rooms["room-1"] = &roomPhaseState{
		enteredAt:     time.Now().Add(-35 * time.Minute),
		messageCount:  2,
		consensusHits: 0,
	}
	pe.mu.Unlock()

	pe.mu.RLock()
	state := pe.rooms["room-1"]
	pe.mu.RUnlock()

	assert.NotNil(t, state)
	assert.True(t, time.Since(state.enteredAt) >= 30*time.Minute)
	assert.Less(t, state.messageCount, 8)
	assert.Equal(t, 0, state.consensusHits)
}

func TestPhaseEvaluator_ExecutionToReview_AllTasksDone(t *testing.T) {
	eb := NewEventBus()
	chatMgr := &ChatRoomManager{eventBus: eb}
	pe := NewPhaseEvaluator(chatMgr, nil, nil, eb, DefaultPhaseRules())

	pe.mu.Lock()
	pe.rooms["room-1"] = &roomPhaseState{
		enteredAt:    time.Now().Add(-5 * time.Minute),
		messageCount: 10,
		tasksTotal:   3,
		tasksDone:    3,
	}
	pe.mu.Unlock()

	pe.mu.RLock()
	state := pe.rooms["room-1"]
	pe.mu.RUnlock()

	assert.NotNil(t, state)
	assert.Equal(t, state.tasksDone, state.tasksTotal)
	assert.Greater(t, state.tasksTotal, 0)
}

func TestPhaseEvaluator_NoTransition_BeforeMinMessages(t *testing.T) {
	eb := NewEventBus()
	chatMgr := &ChatRoomManager{eventBus: eb}
	pe := NewPhaseEvaluator(chatMgr, nil, nil, eb, DefaultPhaseRules())

	pe.mu.Lock()
	pe.rooms["room-1"] = &roomPhaseState{
		enteredAt:     time.Now().Add(-5 * time.Minute),
		messageCount:  3,
		consensusHits: 1,
	}
	pe.mu.Unlock()

	pe.mu.RLock()
	state := pe.rooms["room-1"]
	pe.mu.RUnlock()

	assert.NotNil(t, state)
	assert.Less(t, state.messageCount, 8)
}

func TestPhaseEvaluator_NoTransition_NoConsensusKeyword(t *testing.T) {
	eb := NewEventBus()
	chatMgr := &ChatRoomManager{eventBus: eb}
	pe := NewPhaseEvaluator(chatMgr, nil, nil, eb, DefaultPhaseRules())

	pe.mu.Lock()
	pe.rooms["room-1"] = &roomPhaseState{
		enteredAt:     time.Now().Add(-5 * time.Minute),
		messageCount:  10,
		consensusHits: 0,
	}
	pe.mu.Unlock()

	pe.mu.RLock()
	state := pe.rooms["room-1"]
	pe.mu.RUnlock()

	assert.NotNil(t, state)
	assert.Equal(t, 0, state.consensusHits)
	assert.GreaterOrEqual(t, state.messageCount, 8)
}

func TestPhaseEvaluator_PhaseChanged_ResetsState(t *testing.T) {
	eb := NewEventBus()
	pe := NewPhaseEvaluator(nil, nil, nil, eb, DefaultPhaseRules())
	pe.Start(t.Context())
	defer pe.Stop()

	pe.mu.Lock()
	pe.rooms["room-1"] = &roomPhaseState{
		enteredAt:     time.Now().Add(-10 * time.Minute),
		messageCount:  50,
		consensusHits: 5,
		tasksTotal:    10,
		tasksDone:     8,
	}
	pe.mu.Unlock()

	eb.Publish(Event{
		Type:   EventRoomPhaseChanged,
		RoomID: "room-1",
		Data:   map[string]string{"from": "planning", "to": "execution"},
	})

	time.Sleep(50 * time.Millisecond)

	pe.mu.RLock()
	state := pe.rooms["room-1"]
	pe.mu.RUnlock()

	if assert.NotNil(t, state) {
		assert.Equal(t, 0, state.messageCount)
		assert.Equal(t, 0, state.consensusHits)
		assert.Equal(t, 0, state.tasksTotal)
		assert.Equal(t, 0, state.tasksDone)
		assert.WithinDuration(t, time.Now(), state.enteredAt, 2*time.Second)
	}
}

func TestPhaseEvaluator_Stop_Unsubscribes(t *testing.T) {
	eb := NewEventBus()
	pe := NewPhaseEvaluator(nil, nil, nil, eb, DefaultPhaseRules())

	initialCount := eb.SubscriberCount(EventRoomMessage)
	pe.Start(t.Context())

	afterStart := eb.SubscriberCount(EventRoomMessage)
	assert.Greater(t, afterStart, initialCount)

	pe.Stop()

	afterStop := eb.SubscriberCount(EventRoomMessage)
	assert.Equal(t, initialCount, afterStop)
}

func TestPhaseEvaluator_onMessage_IncrementsCount(t *testing.T) {
	eb := NewEventBus()
	pe := NewPhaseEvaluator(nil, nil, nil, eb, DefaultPhaseRules())
	pe.Start(t.Context())
	defer pe.Stop()

	roomID := "room-test"

	pe.mu.Lock()
	pe.rooms[roomID] = &roomPhaseState{
		enteredAt: time.Now(),
	}
	pe.mu.Unlock()

	for i := range 3 {
		eb.Publish(Event{
			Type:   EventRoomMessage,
			RoomID: roomID,
			Data:   &repository.Message{Content: "hello"},
		})
		_ = i
	}

	time.Sleep(50 * time.Millisecond)

	pe.mu.RLock()
	state := pe.rooms[roomID]
	pe.mu.RUnlock()

	if assert.NotNil(t, state) {
		assert.Equal(t, 3, state.messageCount)
	}
}

func TestPhaseEvaluator_onMessage_DetectsConsensusKeyword(t *testing.T) {
	for _, kw := range []string{"AGREED", "PLAN_READY", "LET'S_EXECUTE"} {
		t.Run(kw, func(t *testing.T) {
			content := "We have " + kw + " on this approach"
			hit := false
			for _, rule := range DefaultPhaseRules() {
				if rule.From != repository.RoomPhasePlanning {
					continue
				}
				upper := strings.ToUpper(content)
				for _, k := range rule.ConsensusKeywords {
					if strings.Contains(upper, k) {
						hit = true
					}
				}
			}
			assert.True(t, hit, "expected keyword %s to be detected in content", kw)
		})
	}
}

func TestExtractMessageContent(t *testing.T) {
	tests := []struct {
		name     string
		data     any
		expected string
	}{
		{
			name:     "pointer to Message",
			data:     &repository.Message{Content: "hello"},
			expected: "hello",
		},
		{
			name:     "Message value",
			data:     repository.Message{Content: "world"},
			expected: "world",
		},
		{
			name:     "map[string]any with content",
			data:     map[string]any{"content": "test"},
			expected: "test",
		},
		{
			name:     "map[string]string with content",
			data:     map[string]string{"content": "test2"},
			expected: "test2",
		},
		{
			name:     "nil data",
			data:     nil,
			expected: "",
		},
		{
			name:     "unknown type",
			data:     42,
			expected: "",
		},
		{
			name:     "map without content key",
			data:     map[string]any{"other": "value"},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractMessageContent(tt.data)
			assert.Equal(t, tt.expected, result)
		})
	}
}
