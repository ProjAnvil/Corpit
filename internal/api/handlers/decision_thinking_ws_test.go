package handlers

import (
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNormalizeEventData_DecisionRecord proves the agent.participation SSE
// payload uses the same snake_case DTO as GET /decisions. Before this case was
// added, a raw repository.DecisionRecord was marshalled with Go field names
// (ThinkingText, CreatedAt, ...), so the thinking page could not read the
// free-form reasoning from a live record.
func TestNormalizeEventData_DecisionRecord(t *testing.T) {
	created := time.Date(2026, time.December, 9, 2, 0, 0, 0, time.UTC)
	rec := &repository.DecisionRecord{
		ID:           "dec-1",
		EventID:      "msg-1",
		AgentID:      "agent-1",
		RoomID:       "room-1",
		Decision:     "CONSIDER",
		FinalAction:  "SILENCE",
		Reasoning:    "not my topic",
		ThinkingText: "I checked the thread. Bob already answered this.",
		CreatedAt:    created,
	}

	got := normalizeEventData(engine.Event{Type: engine.EventParticipation, Data: rec})
	dto, ok := got.(decisionRecordDTO)
	require.True(t, ok, "normalizeEventData must return decisionRecordDTO")
	assert.Equal(t, "dec-1", dto.ID)
	assert.Equal(t, "SILENCE", dto.FinalAction)
	assert.Equal(t, "not my topic", dto.Reasoning)
	assert.Equal(t, "I checked the thread. Bob already answered this.", dto.ThinkingText)
	assert.Equal(t, created.Format(time.RFC3339), dto.CreatedAt)
}

// TestToDecisionRecordDTO_ThinkingText guards the REST shape. Both the list
// and the detail endpoint use this mapper, so a missing field would leave the
// thinking section empty on every reload.
func TestToDecisionRecordDTO_ThinkingText(t *testing.T) {
	rec := &repository.DecisionRecord{
		ID:           "dec-2",
		Decision:     "CONSIDER",
		FinalAction:  "REPLY",
		ThinkingText: "The question names my release checklist, so I answer.",
	}
	assert.Equal(t, rec.ThinkingText, toDecisionRecordDTO(rec).ThinkingText)
}
