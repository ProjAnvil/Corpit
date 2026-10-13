package engine

// DSN_41 behavior tests: agent communication flows (onboarding, group
// messages, mentions, replies, silences) must actually update the embedded
// Vectra graph. Assertions deliberately read the live graph through
// Vectra's own public API (EdgesOf on the write-state graph, EdgeByID
// props) — not just the sidecar index — so a regression that stops calling
// UpsertEdge fails here even if the sidecar stays consistent. The sealed
// snapshot polling covers the publisher leg of the same pipeline.

import (
	"context"
	"testing"
	"time"

	"github.com/projanvil/vectra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// liveVectraEdge reads the live (never sealed) Vectra graph under the
// writer lock and returns the (from, to, label) edge if present.
func liveVectraEdge(t *testing.T, sg *SocialGraph, from, to, label string) (vectra.Edge, bool) {
	t.Helper()
	sg.mu.Lock()
	defer sg.mu.Unlock()
	edges, err := sg.live.EdgesOf(from, vectra.DirOut, label)
	if err != nil {
		return vectra.Edge{}, false
	}
	for _, e := range edges {
		dst, ok := sg.live.NodeByID(e.Dst)
		if ok && dst.Key == to {
			return e, true
		}
	}
	return vectra.Edge{}, false
}

func requireLiveVectraEdge(t *testing.T, sg *SocialGraph, from, to, label string, wantWeight float64) {
	t.Helper()
	e, ok := liveVectraEdge(t, sg, from, to, label)
	require.True(t, ok, "live Vectra graph must contain %s -%s-> %s", from, label, to)
	assert.InDelta(t, wantWeight, propFloat(e.Props, "weight"), 1e-9,
		"Vectra edge props must carry the recorded weight")
}

// waitSealedVectraEdge polls the published sealed snapshot until the edge
// appears — the async clone -> seal -> publish leg of the pipeline.
func waitSealedVectraEdge(t *testing.T, sg *SocialGraph, from, to, label string) repository.SocialEdge {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		edges := sg.SnapshotEdges(SnapshotFilter{Types: []string{label}})
		for _, e := range edges {
			if e.FromID == from && e.ToID == to {
				return *e
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("sealed Vectra snapshot never reflected %s -%s-> %s", from, label, to)
	return repository.SocialEdge{}
}

// newBehaviorScheduler wires a real AutoChatScheduler onto the engine's
// real SocialGraph, chat manager and registry — the same wiring
// StartAutoConversation produces in production.
func newBehaviorScheduler(eng *Engine, roomID string) *AutoChatScheduler {
	return NewAutoChatScheduler(
		roomID, DefaultAutoChatConfig(),
		eng.ChatRoomManager, eng.AgentRegistry, eng.EventBus, eng.SocialGraph,
		nil, NewSpeakingCoordinator(DefaultSpeakingCoordinatorConfig(), eng.ChatRoomManager),
		nil, nil,
	)
}

func TestBehavior_OnboardingWritesThroughVectra(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	inviter := ccCreateAgent(t, eng.DB, corp.ID, "Inviter", "Lead", "Manager")
	newbie := ccCreateAgent(t, eng.DB, corp.ID, "Newbie", "Dev", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "onboard-room", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, newbie.ID))

	res, err := eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, inviter.ID)
	require.NoError(t, err)
	require.Equal(t, 2, res.SocialEdges)

	sg := eng.SocialGraph
	// The writes must be visible through Vectra's own API, with the
	// predefined weights, in both directions.
	requireLiveVectraEdge(t, sg, inviter.ID, newbie.ID, "INVITED", 0.80)
	requireLiveVectraEdge(t, sg, newbie.ID, inviter.ID, "INVITED_BY", 0.50)

	// ...and reach the sealed snapshot through the publisher.
	sealed := waitSealedVectraEdge(t, sg, inviter.ID, newbie.ID, "INVITED")
	assert.InDelta(t, 0.80, sealed.Weight, 1e-9)
	waitSealedVectraEdge(t, sg, newbie.ID, inviter.ID, "INVITED_BY")
}

func TestBehavior_GroupMessageDiscussesAllMembersInVectra(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	alice := ccCreateAgent(t, eng.DB, corp.ID, "Alice", "Dev", "IC")
	bob := ccCreateAgent(t, eng.DB, corp.ID, "Bob", "Dev", "IC")
	carol := ccCreateAgent(t, eng.DB, corp.ID, "Carol", "Dev", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "group-room", "p", "human")
	require.NoError(t, err)
	for _, id := range []string{alice.ID, bob.ID, carol.ID} {
		require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, id))
	}

	sched := newBehaviorScheduler(eng, room.ID)
	msg, err := eng.ChatRoomManager.SendMessage(ctx, room.ID, alice.ID, "let's sync on the plan", repository.MessageTypeText)
	require.NoError(t, err)
	sched.onMessage(ctx, Event{RoomID: room.ID, Data: msg})

	sg := eng.SocialGraph
	requireLiveVectraEdge(t, sg, alice.ID, bob.ID, "CO_DISCUSSED", 0.30)
	requireLiveVectraEdge(t, sg, alice.ID, carol.ID, "CO_DISCUSSED", 0.30)
	// No self-edges and none in the reverse direction from one message.
	_, self := liveVectraEdge(t, sg, alice.ID, alice.ID, "CO_DISCUSSED")
	assert.False(t, self, "sender must not get a self CO_DISCUSSED edge")
	_, reverse := liveVectraEdge(t, sg, bob.ID, alice.ID, "CO_DISCUSSED")
	assert.False(t, reverse, "listeners must not get reverse edges from another's message")
	waitSealedVectraEdge(t, sg, alice.ID, bob.ID, "CO_DISCUSSED")
}

func TestBehavior_RepeatedMessagesUpsertNotAppendInVectra(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	alice := ccCreateAgent(t, eng.DB, corp.ID, "Alice2", "Dev", "IC")
	bob := ccCreateAgent(t, eng.DB, corp.ID, "Bob2", "Dev", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "upsert-room", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, alice.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, bob.ID))

	sched := newBehaviorScheduler(eng, room.ID)
	for range 3 {
		msg, err := eng.ChatRoomManager.SendMessage(ctx, room.ID, alice.ID, "again", repository.MessageTypeText)
		require.NoError(t, err)
		sched.onMessage(ctx, Event{RoomID: room.ID, Data: msg})
	}

	sg := eng.SocialGraph
	sg.mu.Lock()
	edges, err := sg.live.EdgesOf(alice.ID, vectra.DirOut, "CO_DISCUSSED")
	sg.mu.Unlock()
	require.NoError(t, err)
	require.Len(t, edges, 1, "UpsertEdge must keep the triple unique — no parallel edges from repeated messages")

	sg.mu.Lock()
	d := sg.idx[edgeKey{alice.ID, bob.ID, "CO_DISCUSSED"}]
	sg.mu.Unlock()
	require.NotNil(t, d)
	assert.InDelta(t, 0.90, d.weight, 1e-9, "0.30 x 3 must accumulate")
	assert.Equal(t, 3, d.eventCount)
}

func TestBehavior_MentionRecordsMentionedInVectra(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	alice := ccCreateAgent(t, eng.DB, corp.ID, "Alice3", "Dev", "IC")
	bob := ccCreateAgent(t, eng.DB, corp.ID, "Bob3", "Dev", "IC")
	ccRegisterRuntime(t, eng, bob, &ccMockProvider{resp: "ok"}) // registry entry so @Bob3 resolves
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "mention-room", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, alice.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, bob.ID))

	sched := newBehaviorScheduler(eng, room.ID)
	msg, err := eng.ChatRoomManager.SendMessage(ctx, room.ID, alice.ID, "@Bob3 thoughts?", repository.MessageTypeText)
	require.NoError(t, err)
	sched.onMessage(ctx, Event{RoomID: room.ID, Data: msg})

	sg := eng.SocialGraph
	requireLiveVectraEdge(t, sg, alice.ID, bob.ID, "MENTIONED", 0.60)
	waitSealedVectraEdge(t, sg, alice.ID, bob.ID, "MENTIONED")
}

func TestBehavior_ReplyRecordsRepliedToInVectra(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	alice := ccCreateAgent(t, eng.DB, corp.ID, "Alice4", "Dev", "IC")
	bob := ccCreateAgent(t, eng.DB, corp.ID, "Bob4", "Dev", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "reply-room", "p", "human")
	require.NoError(t, err)

	msg, err := eng.ChatRoomManager.SendMessage(ctx, room.ID, alice.ID, "who owns the deploy?", repository.MessageTypeText)
	require.NoError(t, err)

	sched := newBehaviorScheduler(eng, room.ID)
	sched.postReplyMemoryUpdate(ctx, bob.ID, msg, "I do — rolling it out now")

	sg := eng.SocialGraph
	// Direction: the replier records REPLIED_TO towards the original sender.
	requireLiveVectraEdge(t, sg, bob.ID, alice.ID, "REPLIED_TO", 0.40)
	waitSealedVectraEdge(t, sg, bob.ID, alice.ID, "REPLIED_TO")
}

func TestBehavior_SilenceRecordsIgnoredNegativeEdgeInVectra(t *testing.T) {
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	alice := ccCreateAgent(t, eng.DB, corp.ID, "Alice5", "Dev", "IC")
	bob := ccCreateAgent(t, eng.DB, corp.ID, "Bob5", "Dev", "IC")
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "ignore-room", "p", "human")
	require.NoError(t, err)

	_, err = eng.ChatRoomManager.SendMessage(ctx, room.ID, bob.ID, "flagging a blocker here", repository.MessageTypeText)
	require.NoError(t, err)
	// Alice speaks next without acknowledging Bob in any form.
	aliceMsg, err := eng.ChatRoomManager.SendMessage(ctx, room.ID, alice.ID, "moving on to the next topic", repository.MessageTypeText)
	require.NoError(t, err)

	sched := newBehaviorScheduler(eng, room.ID)
	sched.detectIgnored(ctx, aliceMsg)

	sg := eng.SocialGraph
	requireLiveVectraEdge(t, sg, alice.ID, bob.ID, "IGNORED", -0.10)
	sealed := waitSealedVectraEdge(t, sg, alice.ID, bob.ID, "IGNORED")
	assert.Negative(t, sealed.Weight)
}

func TestBehavior_FullConversationReachesSealedSnapshot(t *testing.T) {
	// One room lifecycle exercising every interaction type; every edge
	// must end up in the sealed snapshot — the published artifact the API
	// and future agent-facing traversal queries read.
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	inviter := ccCreateAgent(t, eng.DB, corp.ID, "Inviter6", "Lead", "Manager")
	newbie := ccCreateAgent(t, eng.DB, corp.ID, "Newbie6", "Dev", "IC")
	peer := ccCreateAgent(t, eng.DB, corp.ID, "Peer6", "Dev", "IC")
	ccRegisterRuntime(t, eng, newbie, &ccMockProvider{resp: "ok"})
	ccRegisterRuntime(t, eng, peer, &ccMockProvider{resp: "ok"})
	room, err := eng.ChatRoomManager.CreateRoom(ctx, "lifecycle-room", "p", "human")
	require.NoError(t, err)
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, newbie.ID))
	require.NoError(t, eng.ChatRoomManager.JoinRoom(ctx, room.ID, peer.ID))

	sched := newBehaviorScheduler(eng, room.ID)

	// 1. Onboarding: INVITED / INVITED_BY (+ CO_DISCUSSED with the peer).
	_, err = eng.Onboarder.Onboard(ctx, room.ID, newbie.ID, inviter.ID)
	require.NoError(t, err)

	// 2. Group message from the peer (mentions the newbie by name).
	msg, err := eng.ChatRoomManager.SendMessage(ctx, room.ID, peer.ID, "@Newbie6 welcome aboard", repository.MessageTypeText)
	require.NoError(t, err)
	sched.onMessage(ctx, Event{RoomID: room.ID, Data: msg})

	// 3. The newbie replies to the peer's message.
	sched.postReplyMemoryUpdate(ctx, newbie.ID, msg, "thanks!")

	// 4. The newbie then speaks without acknowledging the peer — the
	// peer's earlier @mention lives in the peer's own messages, so it
	// cannot rescue the newbie from the IGNORED detection (responses are
	// scanned per sender).
	newbieMsg, err := eng.ChatRoomManager.SendMessage(ctx, room.ID, newbie.ID, "anyone free to review?", repository.MessageTypeText)
	require.NoError(t, err)
	sched.detectIgnored(ctx, newbieMsg)

	sg := eng.SocialGraph
	waitSealedVectraEdge(t, sg, inviter.ID, newbie.ID, "INVITED")
	waitSealedVectraEdge(t, sg, newbie.ID, inviter.ID, "INVITED_BY")
	waitSealedVectraEdge(t, sg, newbie.ID, peer.ID, "CO_DISCUSSED")
	waitSealedVectraEdge(t, sg, peer.ID, newbie.ID, "MENTIONED")
	waitSealedVectraEdge(t, sg, newbie.ID, peer.ID, "REPLIED_TO")
	waitSealedVectraEdge(t, sg, newbie.ID, peer.ID, "IGNORED")
}

func TestBehavior_RelationScoreReadsCommunicationHistory(t *testing.T) {
	// Round-trip: communication writes through Vectra, and the perception
	// path (GetRelationScore, fed to evaluateAgent) reads those writes
	// back — with the direction asymmetry the legacy engine had.
	eng, corp, _ := ccReadyEngine(t)
	ctx := context.Background()
	alice := ccCreateAgent(t, eng.DB, corp.ID, "Alice7", "Dev", "IC")
	bob := ccCreateAgent(t, eng.DB, corp.ID, "Bob7", "Dev", "IC")

	require.NoError(t, eng.SocialGraph.RecordInteraction(ctx, alice.ID, bob.ID, "MENTIONED"))
	require.NoError(t, eng.SocialGraph.RecordInteraction(ctx, alice.ID, bob.ID, "CO_DISCUSSED"))

	score, err := eng.SocialGraph.GetRelationScore(ctx, alice.ID, bob.ID)
	require.NoError(t, err)
	assert.Greater(t, score, 0.5, "alice→bob must score high after direct interactions")

	reverse, err := eng.SocialGraph.GetRelationScore(ctx, bob.ID, alice.ID)
	require.NoError(t, err)
	assert.InDelta(t, 0.05, reverse, 1e-9, "bob→alice stays at baseline — edges are directed")
}
