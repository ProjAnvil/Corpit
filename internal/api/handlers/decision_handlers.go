package handlers

import (
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

type decisionRecordDTO struct {
	ID              string  `json:"id"`
	EventID         string  `json:"event_id"`
	AgentID         string  `json:"agent_id"`
	RoomID          string  `json:"room_id"`
	GraphScore      float64 `json:"graph_score"`
	SemanticScore   float64 `json:"semantic_score"`
	TopicScore      float64 `json:"topic_score"`
	CompositeScore  float64 `json:"composite_score"`
	Decision        string  `json:"decision"`
	MonologueAction string  `json:"monologue_action"`
	FinalAction     string  `json:"final_action"`
	Reasoning       string  `json:"reasoning"`
	ThinkingText    string  `json:"thinking_text"`
	CreatedAt       string  `json:"created_at"`

	// Decision-engine audit (DSN_44 §4.6). Empty engine = legacy paths.
	Engine            string  `json:"engine"`
	EngineProbability float64 `json:"engine_probability"`
	EngineMode        string  `json:"engine_mode"`
	EngineLatencyMs   int64   `json:"engine_latency_ms"`
}

type triggerMessageDTO struct {
	ID        string `json:"id"`
	SenderID  string `json:"sender_id"`
	Content   string `json:"content"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
}

type decisionRecordDetailDTO struct {
	decisionRecordDTO
	TriggerMessage *triggerMessageDTO `json:"trigger_message,omitempty"`
}

type decisionStatsDTO struct {
	Total    int `json:"total"`
	ReplyNow int `json:"reply_now"`
	Consider int `json:"consider"`
	Silence  int `json:"silence"`
}

type decisionListResponse struct {
	Items      []decisionRecordDTO `json:"items"`
	NextCursor string              `json:"next_cursor,omitempty"`
	HasMore    bool                `json:"has_more"`
	Stats      *decisionStatsDTO   `json:"stats,omitempty"`
}

// ListDecisions lists decision records with filters and cursor pagination.
func (h *Handler) ListDecisions(c fiber.Ctx) error {
	repo := h.eng.DecisionRecordRepo()
	if repo == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "decision records not ready")
	}
	filters, err := parseDecisionFilters(c)
	if err != nil {
		return err
	}
	limit := parseDecisionLimit(c)
	cursor := c.Query("cursor")

	records, err := repo.List(c.Context(), filters, limit+1, cursor)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}
	nextCursor := ""
	if hasMore && len(records) > 0 {
		nextCursor = records[len(records)-1].ID
	}

	items := make([]decisionRecordDTO, 0, len(records))
	for _, rec := range records {
		items = append(items, toDecisionRecordDTO(rec))
	}
	res := decisionListResponse{Items: items, NextCursor: nextCursor, HasMore: hasMore}
	if cursor == "" {
		stats, err := repo.CountByDecision(c.Context(), filters)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, err.Error())
		}
		res.Stats = toDecisionStatsDTO(stats)
	}
	return c.JSON(res)
}

// GetDecision returns one decision record with its optional trigger message.
func (h *Handler) GetDecision(c fiber.Ctx) error {
	repo := h.eng.DecisionRecordRepo()
	if repo == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "decision records not ready")
	}
	rec, err := repo.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "decision not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}

	detail := decisionRecordDetailDTO{decisionRecordDTO: toDecisionRecordDTO(rec)}
	if msgRepo := h.eng.MessageRepo(); msgRepo != nil && rec.EventID != "" {
		msg, err := msgRepo.GetByID(c.Context(), rec.EventID)
		if err == nil {
			detail.TriggerMessage = &triggerMessageDTO{
				ID: msg.ID, SenderID: msg.SenderID, Content: msg.Content,
				Type: string(msg.Type), CreatedAt: fmtTime(msg.CreatedAt),
			}
		}
	}
	return c.JSON(detail)
}

func parseDecisionFilters(c fiber.Ctx) (repository.DecisionRecordFilters, error) {
	filters := repository.DecisionRecordFilters{
		AgentID:  c.Query("agent_id"),
		RoomID:   c.Query("room_id"),
		Decision: c.Query("decision"),
	}
	if raw := c.Query("date_from"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return filters, fiber.NewError(fiber.StatusBadRequest, "invalid date_from")
		}
		filters.DateFrom = &parsed
	}
	if raw := c.Query("date_to"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return filters, fiber.NewError(fiber.StatusBadRequest, "invalid date_to")
		}
		filters.DateTo = &parsed
	}
	return filters, nil
}

func parseDecisionLimit(c fiber.Ctx) int {
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func toDecisionRecordDTO(rec *repository.DecisionRecord) decisionRecordDTO {
	return decisionRecordDTO{
		ID: rec.ID, EventID: rec.EventID, AgentID: rec.AgentID, RoomID: rec.RoomID,
		GraphScore: rec.GraphScore, SemanticScore: rec.SemanticScore,
		TopicScore: rec.TopicScore, CompositeScore: rec.CompositeScore,
		Decision: rec.Decision, MonologueAction: rec.MonologueAction,
		FinalAction: rec.FinalAction, Reasoning: rec.Reasoning,
		ThinkingText: rec.ThinkingText, CreatedAt: fmtTime(rec.CreatedAt),
		Engine: rec.Engine, EngineProbability: rec.EngineProbability,
		EngineMode: rec.EngineMode, EngineLatencyMs: rec.EngineLatencyMs,
	}
}

func toDecisionStatsDTO(stats *repository.DecisionRecordStats) *decisionStatsDTO {
	if stats == nil {
		return nil
	}
	return &decisionStatsDTO{
		Total: stats.Total, ReplyNow: stats.ReplyNow,
		Consider: stats.Consider, Silence: stats.Silence,
	}
}
