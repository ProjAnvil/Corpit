package engine

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func membersOf(ids ...string) []*repository.RoomMember {
	out := make([]*repository.RoomMember, 0, len(ids))
	for _, id := range ids {
		out = append(out, &repository.RoomMember{AgentID: id})
	}
	return out
}

func TestConcurrentSelector_Empty(t *testing.T) {
	s := NewConcurrentSelector()
	got := s.SelectNext(context.Background(), &repository.ChatRoom{}, nil, nil)
	assert.Empty(t, got)
}

func TestConcurrentSelector_AllCandidates(t *testing.T) {
	s := NewConcurrentSelector()
	cands := membersOf("a", "b", "c")
	got := s.SelectNext(context.Background(), &repository.ChatRoom{ID: "r1"}, nil, cands)
	require.Len(t, got, 3)
	for _, r := range got {
		assert.InDelta(t, 1.0, r.Score, 1e-9)
		assert.Equal(t, "concurrent_broadcast", r.Reason)
	}
	assert.Equal(t, "concurrent_broadcast", s.Name())
}

func TestRoundRobinSelector_Empty(t *testing.T) {
	s := NewRoundRobinSelector()
	got := s.SelectNext(context.Background(), &repository.ChatRoom{ID: "r1"}, nil, nil)
	assert.Empty(t, got)
}

func TestRoundRobinSelector_Rotates(t *testing.T) {
	s := NewRoundRobinSelector()
	cands := membersOf("a", "b", "c")
	room := &repository.ChatRoom{ID: "r1"}

	r1 := s.SelectNext(context.Background(), room, nil, cands)
	require.Len(t, r1, 1)
	assert.Equal(t, "a", r1[0].AgentID)

	r2 := s.SelectNext(context.Background(), room, nil, cands)
	require.Len(t, r2, 1)
	assert.Equal(t, "b", r2[0].AgentID)

	r3 := s.SelectNext(context.Background(), room, nil, cands)
	require.Len(t, r3, 1)
	assert.Equal(t, "c", r3[0].AgentID)

	// wraps back to index 0
	r4 := s.SelectNext(context.Background(), room, nil, cands)
	require.Len(t, r4, 1)
	assert.Equal(t, "a", r4[0].AgentID)
	assert.Equal(t, "round_robin", s.Name())
}

func TestRoundRobinSelector_PerRoomIsolation(t *testing.T) {
	s := NewRoundRobinSelector()
	cands := membersOf("a", "b")
	rA := &repository.ChatRoom{ID: "A"}
	rB := &repository.ChatRoom{ID: "B"}

	gotA1 := s.SelectNext(context.Background(), rA, nil, cands)
	gotB1 := s.SelectNext(context.Background(), rB, nil, cands)
	require.Equal(t, "a", gotA1[0].AgentID)
	require.Equal(t, "a", gotB1[0].AgentID)

	gotA2 := s.SelectNext(context.Background(), rA, nil, cands)
	require.Equal(t, "b", gotA2[0].AgentID)
}

func TestPerceptionSelector_StubReturnsAll(t *testing.T) {
	s := NewPerceptionSelector(nil, nil, nil)
	cands := membersOf("a", "b")
	got := s.SelectNext(context.Background(), &repository.ChatRoom{ID: "r1"}, nil, cands)
	require.Len(t, got, 2)
	assert.Equal(t, "perception", s.Name())
}

func TestSelectorRegistry_RegisterAndGet(t *testing.T) {
	r := newSelectorRegistry(NewConcurrentSelector(), NewRoundRobinSelector())
	require.NotNil(t, r.Get("concurrent_broadcast"))
	require.NotNil(t, r.Get("round_robin"))
	assert.Nil(t, r.Get("unknown"))
}
