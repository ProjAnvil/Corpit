package agent_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/observer"
	"github.com/ProjAnvil/Corpit/internal/provider"
)

type recordingLLMObserver struct {
	mu    sync.Mutex
	start []observer.LLMTurnStart
	ends  []observer.LLMTurnEnd
}

func (r *recordingLLMObserver) OnLLMTurnStart(s observer.LLMTurnStart) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.start = append(r.start, s)
}

func (r *recordingLLMObserver) OnLLMTurnEnd(e observer.LLMTurnEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ends = append(r.ends, e)
}

func TestRuntimeChatEmitsLLMTurnAspects(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{{
			Role:    provider.RoleAssistant,
			Content: []provider.ContentBlock{{Type: provider.ContentText, Text: "Hello!"}},
		}},
	}
	rec := &recordingLLMObserver{}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)
	rt.WithLLMObserver(rec)

	_, err := rt.Chat(context.Background(), "hi there")
	require.NoError(t, err)

	require.Len(t, rec.start, 1)
	require.Len(t, rec.ends, 1)
	start := rec.start[0]
	end := rec.ends[0]
	profile := makeTestProfile()
	assert.Equal(t, profile.ID, start.AgentID)
	assert.Equal(t, profile.Name, start.AgentName)
	assert.Equal(t, observer.LLMPurposeAnswer, start.Purpose)

	assert.Equal(t, observer.LLMStatusOK, end.Status)
	assert.Empty(t, end.Err)
	assert.Equal(t, len("hi there"), end.InputLen)
	assert.Equal(t, len("Hello!"), end.ResponseLen)
	assert.GreaterOrEqual(t, end.Duration, time.Duration(0))
}

func TestRuntimeChatErrorEmitsErrorAspect(t *testing.T) {
	prov := &mockProvider{err: errors.New("boom")}
	rec := &recordingLLMObserver{}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)
	rt.WithLLMObserver(rec)

	_, err := rt.Chat(context.Background(), "hi")
	require.Error(t, err)

	require.Len(t, rec.ends, 1)
	assert.Equal(t, observer.LLMStatusError, rec.ends[0].Status)
	assert.Contains(t, rec.ends[0].Err, "boom")
	assert.Equal(t, 0, rec.ends[0].ResponseLen)
}

func TestRuntimeWithoutObserverIsSilent(t *testing.T) {
	prov := &mockProvider{
		messages: []provider.ProviderMessage{{
			Role:    provider.RoleAssistant,
			Content: []provider.ContentBlock{{Type: provider.ContentText, Text: "ok"}},
		}},
	}
	rt := agent.NewRuntime(makeTestProfile(), prov, nil)
	rt.WithLLMObserver(nil) // nil must be a no-op, not a panic

	_, err := rt.Chat(context.Background(), "hi")
	require.NoError(t, err)
}
