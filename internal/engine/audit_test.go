package engine_test

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAuditLogger_AutoLogsEvents(t *testing.T) {
	db, corp := setupChatTestDB(t)
	eventBus := engine.NewEventBus()
	auditRepo := repository.NewAuditLogRepo(db.DB)
	auditLogger := engine.NewAuditLogger(auditRepo, corp.ID, eventBus)
	defer auditLogger.Stop()
	ctx := context.Background()

	// Publish an event
	eventBus.Publish(engine.Event{
		Type:    engine.EventAgentHired,
		CorpID:  corp.ID,
		AgentID: "agent-1",
		Data:    map[string]any{"name": "Alice"},
	})

	// Give async publish time to settle
	time.Sleep(50 * time.Millisecond)

	logs, err := auditRepo.ListByCorpID(ctx, corp.ID, nil, nil, nil, 10)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(logs), 1)

	found := false
	for _, l := range logs {
		if l.Action == "agent.hired" {
			found = true
			break
		}
	}
	assert.True(t, found, "should have logged agent.hired event")
}

func TestAuditLogger_DirectLog(t *testing.T) {
	db, corp := setupChatTestDB(t)
	eventBus := engine.NewEventBus()
	auditRepo := repository.NewAuditLogRepo(db.DB)
	auditLogger := engine.NewAuditLogger(auditRepo, corp.ID, eventBus)
	defer auditLogger.Stop()
	ctx := context.Background()

	auditLogger.Log(ctx, "agent-1", "custom.action", map[string]any{"key": "value"})

	logs, err := auditRepo.ListByCorpID(ctx, corp.ID, nil, nil, nil, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 1)
	assert.Equal(t, "custom.action", logs[0].Action)
}

func TestAuditLogger_ListLogs_WithFilters(t *testing.T) {
	db, corp := setupChatTestDB(t)
	eventBus := engine.NewEventBus()
	auditRepo := repository.NewAuditLogRepo(db.DB)
	auditLogger := engine.NewAuditLogger(auditRepo, corp.ID, eventBus)
	defer auditLogger.Stop()
	ctx := context.Background()

	auditLogger.Log(ctx, "agent-1", "task.created", map[string]any{"task": "1"})
	auditLogger.Log(ctx, "agent-2", "agent.hired", map[string]any{"name": "Bob"})
	auditLogger.Log(ctx, "agent-1", "task.updated", map[string]any{"task": "1"})

	// All logs
	logs, err := auditLogger.ListLogs(ctx, nil, nil, nil, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 3)

	// Filter by agent
	agentID := "agent-1"
	logs, err = auditLogger.ListLogs(ctx, &agentID, nil, nil, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 2)

	// Filter by action
	action := "agent.hired"
	logs, err = auditLogger.ListLogs(ctx, nil, nil, &action, 10)
	require.NoError(t, err)
	assert.Len(t, logs, 1)
}

func TestAuditLogger_MultipleEventSubscriptions(t *testing.T) {
	db, corp := setupChatTestDB(t)
	eventBus := engine.NewEventBus()
	auditRepo := repository.NewAuditLogRepo(db.DB)
	auditLogger := engine.NewAuditLogger(auditRepo, corp.ID, eventBus)
	defer auditLogger.Stop()
	ctx := context.Background()

	// Publish different event types
	events := []engine.Event{
		{Type: engine.EventTaskCreated, CorpID: corp.ID, AgentID: "a1", Data: map[string]any{}},
		{Type: engine.EventTaskCompleted, CorpID: corp.ID, AgentID: "a2", Data: map[string]any{}},
		{Type: engine.EventAgentFired, CorpID: corp.ID, AgentID: "a3", Data: map[string]any{}},
	}
	for _, e := range events {
		eventBus.Publish(e)
	}

	time.Sleep(50 * time.Millisecond)

	logs, err := auditRepo.ListByCorpID(ctx, corp.ID, nil, nil, nil, 20)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(logs), 3)
}

func TestAuditLogger_TaskAssignedEvent(t *testing.T) {
	db, corp := setupChatTestDB(t)
	eventBus := engine.NewEventBus()
	auditRepo := repository.NewAuditLogRepo(db.DB)
	auditLogger := engine.NewAuditLogger(auditRepo, corp.ID, eventBus)
	defer auditLogger.Stop()
	ctx := context.Background()

	// Engine-side assignments (WorkCycleScheduler round-robin, orchestrator)
	// surface as task.assigned events; the audit log must carry them with
	// the assignee as the subject.
	eventBus.Publish(engine.Event{
		Type:    engine.EventTaskAssigned,
		CorpID:  corp.ID,
		AgentID: "agent-7",
		Data:    map[string]string{"task_id": "task-1", "agent_id": "agent-7", "action": "assigned"},
	})

	time.Sleep(50 * time.Millisecond)

	logs, err := auditRepo.ListByCorpID(ctx, corp.ID, nil, nil, nil, 10)
	require.NoError(t, err)

	found := false
	for _, l := range logs {
		if l.Action == "task.assigned" {
			found = true
			assert.Equal(t, "agent-7", l.AgentID, "assignee must be the audit subject")
			break
		}
	}
	assert.True(t, found, "task.assigned must be audited")
}
