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

func TestPerceptionSelector_StubReturnsAll(t *testing.T) {
	s := NewPerceptionSelector(nil, nil, nil)
	cands := membersOf("a", "b")
	got := s.SelectNext(context.Background(), &repository.ChatRoom{ID: "r1"}, nil, cands)
	require.Len(t, got, 2)
	assert.Equal(t, "perception", s.Name())
}

func TestSelectorRegistry_RegisterAndGet(t *testing.T) {
	r := newSelectorRegistry(NewConcurrentSelector(), NewPerceptionSelector(nil, nil, nil))
	require.NotNil(t, r.Get("concurrent_broadcast"))
	require.NotNil(t, r.Get("perception"))
	assert.Nil(t, r.Get("unknown"))
}
