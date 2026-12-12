package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// cancelBlockingProvider blocks until the turn context is cancelled, then
// returns that context's error. It proves CancelTurn reaches the actual LLM
// call boundary instead of only flipping a status flag.
type cancelBlockingProvider struct{}

func (cancelBlockingProvider) Query(context.Context, string, *provider.QueryOptions, provider.StreamCallback) ([]provider.ProviderMessage, error) {
	return nil, nil
}
func (cancelBlockingProvider) Name() string               { return "cancel-blocking" }
func (cancelBlockingProvider) Ping(context.Context) error { return nil }
func (cancelBlockingProvider) QuerySync(ctx context.Context, _ string, _ *provider.QueryOptions) ([]provider.ProviderMessage, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (cancelBlockingProvider) SupportsTools() bool { return false }
func (cancelBlockingProvider) Close() error        { return nil }

func TestRuntime_CancelTurnStopsInFlightChat(t *testing.T) {
	rt := NewRuntime(Profile{ID: "a1", Name: "Alice"}, cancelBlockingProvider{}, nil).
		WithCurrentRoom("room-1")

	done := make(chan error, 1)
	go func() {
		_, err := rt.Chat(context.Background(), "hello")
		done <- err
	}()

	// The registration happens inside ChatWithDetails, so wait for it.
	require.Eventually(t, func() bool { return rt.CancelTurn("room-1") }, time.Second, 5*time.Millisecond,
		"an in-flight turn must be registered for cancellation")

	select {
	case err := <-done:
		require.Error(t, err)
		assert.True(t, errors.Is(err, context.Canceled), "the provider call must see the cancelled turn context")
	case <-time.After(2 * time.Second):
		t.Fatal("chat did not unwind after CancelTurn")
	}
	assert.Equal(t, StatusIdle, rt.GetStatus(), "the runtime must return to idle after cancellation")
	assert.False(t, rt.CancelTurn("room-1"), "a finished turn must not stay registered")
}

func TestRuntime_CancelTurnIsScopedToRoom(t *testing.T) {
	rt := NewRuntime(Profile{ID: "a1"}, cancelBlockingProvider{}, nil).
		WithCurrentRoom("room-1")
	assert.False(t, rt.CancelTurn("other-room"), "no turn is registered for an unrelated room")

	done := make(chan error, 1)
	go func() {
		_, err := rt.Chat(context.Background(), "hello")
		done <- err
	}()
	require.Eventually(t, func() bool {
		rt.turnMu.Lock()
		defer rt.turnMu.Unlock()
		return rt.turnCancels["room-1"] != nil
	}, time.Second, 5*time.Millisecond)

	assert.False(t, rt.CancelTurn("other-room"), "cancelling another room must not stop this turn")
	require.True(t, rt.CancelTurn("room-1"))
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("chat did not unwind")
	}
}

func TestRuntime_ChatStreamFallbackRegistersOneTurn(t *testing.T) {
	rt := NewRuntime(Profile{ID: "a1"}, cancelBlockingProvider{}, nil).
		WithCurrentRoom("room-1")

	done := make(chan error, 1)
	go func() {
		_, err := rt.ChatStream(context.Background(), "hello", nil, nil)
		done <- err
	}()
	require.Eventually(t, func() bool { return rt.CancelTurn("room-1") }, time.Second, 5*time.Millisecond,
		"the non-streaming fallback must register exactly one cancellable turn")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("chat stream fallback did not unwind")
	}
	assert.False(t, rt.CancelTurn("room-1"), "the deferred cleanup must drop the registration")
}
