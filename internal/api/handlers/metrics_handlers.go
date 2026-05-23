package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// MetricsHandler handles performance metrics API endpoints.
type MetricsHandler struct {
	collector *provider.MetricsCollector
}

// NewMetricsHandler creates a new MetricsHandler backed by the given collector.
func NewMetricsHandler(collector *provider.MetricsCollector) *MetricsHandler {
	return &MetricsHandler{collector: collector}
}

// GetMetrics returns a full metrics snapshot as JSON.
func (mh *MetricsHandler) GetMetrics(c fiber.Ctx) error {
	snap := mh.collector.GetSnapshot()
	return c.JSON(snap)
}

// GetProviderMetrics returns metrics for all tracked providers.
func (mh *MetricsHandler) GetProviderMetrics(c fiber.Ctx) error {
	snap := mh.collector.GetSnapshot()
	return c.JSON(fiber.Map{
		"providers": snap.ProviderMetrics,
	})
}

// GetAgentMetrics returns metrics for all tracked agents.
func (mh *MetricsHandler) GetAgentMetrics(c fiber.Ctx) error {
	snap := mh.collector.GetSnapshot()
	return c.JSON(fiber.Map{
		"agents": snap.AgentMetrics,
	})
}
