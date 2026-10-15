package engine

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestSocialGraph_PublishesUpdatedEvent is the DSN_45 contract: the
// relationship page has no polling path, so a sealed-snapshot advance MUST
// reach the event bus or the graph stays frozen at page-mount time.
func TestSocialGraph_PublishesUpdatedEvent(t *testing.T) {
	bus := NewEventBus()
	sg := NewSocialGraph(SocialGraphDeps{EventBus: bus, Logger: discardLogger()})
	t.Cleanup(sg.Close)

	got := make(chan Event, 4)
	bus.Subscribe(EventSocialGraphUpdated, func(evt Event) {
		select {
		case got <- evt:
		default:
		}
	})

	require.NoError(t, sg.RecordInteraction(t.Context(), "alice", "bob", "MENTIONED"))

	select {
	case evt := <-got:
		require.Equal(t, EventSocialGraphUpdated, evt.Type)
	case <-time.After(2 * time.Second):
		t.Fatal("no social_graph.updated event after RecordInteraction")
	}
}

// TestSocialGraph_SuppressesRedundantUpdatedEvent pins the debounce contract:
// the publisher wakes on every write and flushes on a timer, so repeated
// publishes of an unchanged version must not spam the bus (each one would
// otherwise trigger a full graph refetch in the browser).
func TestSocialGraph_SuppressesRedundantUpdatedEvent(t *testing.T) {
	bus := NewEventBus()
	sg := NewSocialGraph(SocialGraphDeps{EventBus: bus, Logger: discardLogger()})
	t.Cleanup(sg.Close)

	count := make(chan struct{}, 8)
	bus.Subscribe(EventSocialGraphUpdated, func(Event) {
		select {
		case count <- struct{}{}:
		default:
		}
	})

	require.NoError(t, sg.RecordInteraction(t.Context(), "alice", "bob", "MENTIONED"))
	select {
	case <-count:
	case <-time.After(2 * time.Second):
		t.Fatal("first interaction must publish social_graph.updated")
	}

	// Re-publishing the same sealed version is a no-op for the bus.
	sg.pub.publishOnce()
	sg.pub.publishOnce()

	select {
	case <-count:
		t.Fatal("redundant publish of an unchanged version must not notify the bus")
	case <-time.After(200 * time.Millisecond):
	}
}

// TestSocialGraph_NoEventBusIsSafe covers every unit-test construction path,
// which builds the graph without a bus.
func TestSocialGraph_NoEventBusIsSafe(t *testing.T) {
	sg := NewSocialGraph(SocialGraphDeps{Logger: discardLogger()})
	t.Cleanup(sg.Close)

	require.NoError(t, sg.RecordInteraction(t.Context(), "alice", "bob", "MENTIONED"))
	sg.pub.publishOnce()
	require.NotNil(t, sg.published.Load())
}
