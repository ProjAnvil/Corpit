//go:build eval

package eval

import (
	"context"
	"fmt"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// defaultSendAndWaitTimeout is the per-turn timeout for sendAndWait. It is
// deliberately generous to accommodate slow LLM generation (DeepSeek ~22s)
// while still bounding the total multi-turn sequence duration.
const defaultSendAndWaitTimeout = 60 * time.Second

// postReplySettleDelay is a brief pause after observing the first agent
// reply, giving the agent time to finish any additional messages before the
// caller sends the next turn. Without this, a fast follow-up human message
// can arrive while the agent is still composing a second reply, creating
// interleaved conversation that confuses the scheduler.
const postReplySettleDelay = 5 * time.Second

// sendAndWait sends a human message to the room and waits for at least one
// agent reply (via EventBus subscription to EventRoomMessage), or until
// waitTimeout elapses — whichever comes first. If no agent replies within
// the timeout, the function returns nil (not an error) so the multi-turn
// sequence can continue: a silent turn is a valid outcome (the agent's
// decision system may choose SILENCE for off-topic messages).
//
// The subscription is established BEFORE the message is sent so no reply
// event is missed. Human and system messages are filtered out — only agent-
// originated messages signal completion.
//
// This helper is designed for multi-turn cases (e.g. TC-C1 compaction) where
// the When function needs to send many messages with inter-turn waits. It
// does NOT change the runner's control flow: the runner's own EventBus
// subscriptions continue to capture all events for trace evaluation.
func sendAndWait(ctx context.Context, env *EvalEnv, roomID, content string) error {
	return sendAndWaitWithTimeout(ctx, env, roomID, content, defaultSendAndWaitTimeout)
}

// sendAndWaitWithTimeout is the configurable variant of sendAndWait. It is
// exported so cases that need a different per-turn timeout (e.g. shorter for
// pure filler messages) can override the default.
func sendAndWaitWithTimeout(ctx context.Context, env *EvalEnv, roomID, content string, waitTimeout time.Duration) error {
	// Subscribe BEFORE sending so we don't miss the reply event.
	replyCh := make(chan struct{}, 1)
	sub := env.Engine.EventBus.Subscribe(engine.EventRoomMessage, func(evt engine.Event) {
		msg, ok := evt.Data.(*repository.Message)
		if !ok || msg == nil {
			return
		}
		if msg.SenderID == "human" || msg.SenderID == "system" {
			return
		}
		select {
		case replyCh <- struct{}{}:
		default:
		}
	})
	defer env.Engine.EventBus.Unsubscribe(sub)

	// Send the human message.
	if err := sendTrigger(ctx, env, roomID, content); err != nil {
		return fmt.Errorf("sendAndWait: %w", err)
	}

	// Wait for at least one agent reply or timeout.
	select {
	case <-replyCh:
		// Give the agent a brief window to finish additional messages.
		select {
		case <-time.After(postReplySettleDelay):
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	case <-time.After(waitTimeout):
		// No reply within timeout — continue anyway (silent turn is valid).
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
