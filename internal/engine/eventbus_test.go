package engine_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
)

func TestEventBus_SubscribeAndPublish(t *testing.T) {
	eb := engine.NewEventBus()
	var received []engine.Event
	var mu sync.Mutex

	eb.Subscribe(engine.EventRoomCreated, func(e engine.Event) {
		mu.Lock()
		received = append(received, e)
		mu.Unlock()
	})

	eb.Publish(engine.Event{Type: engine.EventRoomCreated, RoomID: "room-1"})
	eb.Publish(engine.Event{Type: engine.EventRoomCreated, RoomID: "room-2"})
	eb.Publish(engine.Event{Type: engine.EventRoomArchived, RoomID: "room-3"}) // different type

	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, received, 2)
	assert.Equal(t, "room-1", received[0].RoomID)
	assert.Equal(t, "room-2", received[1].RoomID)
}

func TestEventBus_MultipleHandlers(t *testing.T) {
	eb := engine.NewEventBus()
	var count int32

	eb.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
		atomic.AddInt32(&count, 1)
	})
	eb.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
		atomic.AddInt32(&count, 1)
	})

	eb.Publish(engine.Event{Type: engine.EventRoomMessage})
	assert.Equal(t, int32(2), atomic.LoadInt32(&count))
}

func TestEventBus_Unsubscribe(t *testing.T) {
	eb := engine.NewEventBus()
	var count int32

	sub := eb.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
		atomic.AddInt32(&count, 1)
	})

	eb.Publish(engine.Event{Type: engine.EventRoomMessage})
	assert.Equal(t, int32(1), atomic.LoadInt32(&count))

	eb.Unsubscribe(sub)
	eb.Publish(engine.Event{Type: engine.EventRoomMessage})
	assert.Equal(t, int32(1), atomic.LoadInt32(&count))
}

func TestEventBus_SubscriberCount(t *testing.T) {
	eb := engine.NewEventBus()
	assert.Equal(t, 0, eb.SubscriberCount(engine.EventRoomCreated))

	s1 := eb.Subscribe(engine.EventRoomCreated, func(e engine.Event) {})
	assert.Equal(t, 1, eb.SubscriberCount(engine.EventRoomCreated))

	eb.Subscribe(engine.EventRoomCreated, func(e engine.Event) {})
	assert.Equal(t, 2, eb.SubscriberCount(engine.EventRoomCreated))

	eb.Unsubscribe(s1)
	assert.Equal(t, 1, eb.SubscriberCount(engine.EventRoomCreated))
}

func TestEventBus_PublishAsync(t *testing.T) {
	eb := engine.NewEventBus()
	var count int32
	var wg sync.WaitGroup
	wg.Add(2)

	eb.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
		atomic.AddInt32(&count, 1)
		wg.Done()
	})
	eb.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
		atomic.AddInt32(&count, 1)
		wg.Done()
	})

	eb.PublishAsync(engine.Event{Type: engine.EventRoomMessage})

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		assert.Equal(t, int32(2), atomic.LoadInt32(&count))
	case <-time.After(2 * time.Second):
		t.Fatal("async publish timed out")
	}
}

func TestEventBus_SubscribeAll(t *testing.T) {
	eb := engine.NewEventBus()
	var received []engine.EventType
	var mu sync.Mutex

	subs := eb.SubscribeAll(func(e engine.Event) {
		mu.Lock()
		received = append(received, e.Type)
		mu.Unlock()
	})
	assert.True(t, len(subs) > 0)

	eb.Publish(engine.Event{Type: engine.EventRoomCreated})
	eb.Publish(engine.Event{Type: engine.EventRoomMessage})

	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, received, 2)
}

func TestEventBus_EventData(t *testing.T) {
	eb := engine.NewEventBus()
	var receivedData any

	eb.Subscribe(engine.EventAgentStatusChange, func(e engine.Event) {
		receivedData = e.Data
	})

	eb.Publish(engine.Event{
		Type:    engine.EventAgentStatusChange,
		AgentID: "agent-1",
		Data:    "idle",
	})
	assert.Equal(t, "idle", receivedData)
}

// --- Boundary case tests ---

func TestEventBus_PublishNoSubscribers(t *testing.T) {
	eb := engine.NewEventBus()
	// Should not panic
	eb.Publish(engine.Event{Type: engine.EventRoomCreated, RoomID: "room-1"})
}

func TestEventBus_PublishAsyncNoSubscribers(t *testing.T) {
	eb := engine.NewEventBus()
	// Should not panic
	eb.PublishAsync(engine.Event{Type: engine.EventRoomCreated, RoomID: "room-1"})
}

func TestEventBus_UnsubscribeInvalidSubscription(t *testing.T) {
	eb := engine.NewEventBus()
	// Unsubscribe with a subscription that was never registered — should not panic
	eb.Unsubscribe(engine.Subscription{})
}

func TestEventBus_SubscriberCount_EmptyType(t *testing.T) {
	eb := engine.NewEventBus()
	assert.Equal(t, 0, eb.SubscriberCount(engine.EventType("nonexistent")))
}

func TestEventBus_UnsubscribeCleanupLastHandler(t *testing.T) {
	eb := engine.NewEventBus()
	sub := eb.Subscribe(engine.EventRoomCreated, func(e engine.Event) {})
	assert.Equal(t, 1, eb.SubscriberCount(engine.EventRoomCreated))

	eb.Unsubscribe(sub)
	assert.Equal(t, 0, eb.SubscriberCount(engine.EventRoomCreated))

	// Publish after unsubscribing all — should not panic
	eb.Publish(engine.Event{Type: engine.EventRoomCreated})
}

func TestEventBus_ConcurrentSubscribePublish(t *testing.T) {
	eb := engine.NewEventBus()
	var count int32
	var wg sync.WaitGroup

	// Concurrent subscribe
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			eb.Subscribe(engine.EventRoomMessage, func(e engine.Event) {
				atomic.AddInt32(&count, 1)
			})
		}()
	}
	wg.Wait()

	assert.Equal(t, 10, eb.SubscriberCount(engine.EventRoomMessage))

	// Concurrent publish
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			eb.Publish(engine.Event{Type: engine.EventRoomMessage})
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(50), atomic.LoadInt32(&count))
}

func TestEventBus_SubscribeAll_CoversAllTypes(t *testing.T) {
	eb := engine.NewEventBus()
	subs := eb.SubscribeAll(func(e engine.Event) {})
	// SubscribeAll should register for many event types
	assert.Greater(t, len(subs), 10)
}

func TestEventBus_UnsubscribeIdempotent(t *testing.T) {
	eb := engine.NewEventBus()
	sub := eb.Subscribe(engine.EventRoomCreated, func(e engine.Event) {})
	eb.Unsubscribe(sub)
	// Second unsubscribe should not panic
	eb.Unsubscribe(sub)
	assert.Equal(t, 0, eb.SubscriberCount(engine.EventRoomCreated))
}
