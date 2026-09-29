package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// AuditLogger provides structured audit logging via event bus subscription and direct calls.
type AuditLogger struct {
	repo     *repository.AuditLogRepo
	corpID   string
	eventBus *EventBus
	subs     []Subscription
	logger   *slog.Logger
}

// NewAuditLogger creates a new AuditLogger and subscribes to relevant events.
func NewAuditLogger(
	repo *repository.AuditLogRepo,
	corpID string,
	eventBus *EventBus,
) *AuditLogger {
	al := &AuditLogger{
		repo:     repo,
		corpID:   corpID,
		eventBus: eventBus,
		logger:   slog.With("component", "audit_logger"),
	}
	al.subscribeEvents()
	return al
}

// Log writes an audit entry directly.
func (al *AuditLogger) Log(ctx context.Context, agentID, action string, detail any) {
	detailJSON, _ := json.Marshal(detail)
	entry := &repository.AuditLog{
		CorpID:  al.corpID,
		AgentID: agentID,
		Action:  action,
		Detail:  string(detailJSON),
	}
	if err := al.repo.Create(ctx, entry); err != nil {
		al.logger.Error("failed to write audit log", "error", err)
	}
}

// ListLogs returns audit logs with filters.
func (al *AuditLogger) ListLogs(ctx context.Context, agentID *string, since *time.Time, action *string, limit int) ([]*repository.AuditLog, error) {
	return al.repo.ListByCorpID(ctx, al.corpID, agentID, since, action, limit)
}

// Stop unsubscribes from all events.
func (al *AuditLogger) Stop() {
	for _, sub := range al.subs {
		al.eventBus.Unsubscribe(sub)
	}
}

func (al *AuditLogger) subscribeEvents() {
	// Task events
	al.subs = append(al.subs, al.eventBus.Subscribe(EventTaskCreated, func(evt Event) {
		al.logEvent("task.created", evt.AgentID, evt.Data)
	}))
	al.subs = append(al.subs, al.eventBus.Subscribe(EventTaskUpdated, func(evt Event) {
		al.logEvent("task.updated", evt.AgentID, evt.Data)
	}))
	al.subs = append(al.subs, al.eventBus.Subscribe(EventTaskCompleted, func(evt Event) {
		al.logEvent("task.completed", evt.AgentID, evt.Data)
	}))
	al.subs = append(al.subs, al.eventBus.Subscribe(EventTaskAssigned, func(evt Event) {
		al.logEvent("task.assigned", evt.AgentID, evt.Data)
	}))

	// Agent lifecycle events
	al.subs = append(al.subs, al.eventBus.Subscribe(EventAgentHired, func(evt Event) {
		al.logEvent("agent.hired", evt.AgentID, evt.Data)
	}))
	al.subs = append(al.subs, al.eventBus.Subscribe(EventAgentFired, func(evt Event) {
		al.logEvent("agent.fired", evt.AgentID, evt.Data)
	}))
	al.subs = append(al.subs, al.eventBus.Subscribe(EventAgentPromoted, func(evt Event) {
		al.logEvent("agent.promoted", evt.AgentID, evt.Data)
	}))
	al.subs = append(al.subs, al.eventBus.Subscribe(EventAgentReassigned, func(evt Event) {
		al.logEvent("agent.reassigned", evt.AgentID, evt.Data)
	}))

	// Permission denied events
	al.subs = append(al.subs, al.eventBus.Subscribe(EventPermissionDenied, func(evt Event) {
		al.logEvent("permission.denied", evt.AgentID, evt.Data)
	}))

	// Room lifecycle events
	al.subs = append(al.subs, al.eventBus.Subscribe(EventRoomCreated, func(evt Event) {
		al.logEvent("room.created", "", map[string]string{"room_id": evt.RoomID})
	}))
	al.subs = append(al.subs, al.eventBus.Subscribe(EventRoomArchived, func(evt Event) {
		al.logEvent("room.archived", "", map[string]string{"room_id": evt.RoomID})
	}))
}

func (al *AuditLogger) logEvent(action, agentID string, data any) {
	detailJSON, _ := json.Marshal(data)
	entry := &repository.AuditLog{
		CorpID:  al.corpID,
		AgentID: agentID,
		Action:  action,
		Detail:  string(detailJSON),
	}
	if err := al.repo.Create(context.Background(), entry); err != nil {
		al.logger.Error("failed to write audit log from event", "action", action, "error", err)
	}
}
