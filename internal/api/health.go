package api

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/healthcheck"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// LivenessPath is the HTTP path of the liveness probe. The CLI startup
// check polls this path after it forks the daemon.
const LivenessPath = healthcheck.LivenessEndpoint

// healthProbeTimeout bounds the database pings inside the readiness probe.
const healthProbeTimeout = 2 * time.Second

// setupHealthRoutes adds the three probe routes. Call it before the SPA
// catch-all route so the wildcard cannot shadow the probes.
func (s *Server) setupHealthRoutes() {
	s.app.Get(healthcheck.LivenessEndpoint, healthcheck.New(healthcheck.Config{
		ResponseFormat: healthcheck.FormatJSON,
	}))
	s.app.Get(healthcheck.ReadinessEndpoint, healthcheck.New(healthcheck.Config{
		ResponseFormat: healthcheck.FormatJSON,
		Probe:          s.readinessProbe,
	}))
	s.app.Get(healthcheck.StartupEndpoint, healthcheck.New(healthcheck.Config{
		ResponseFormat: healthcheck.FormatJSON,
		Probe:          s.startupProbe,
	}))
}

// readinessProbe returns true when the engine runs and both databases answer.
// Keep external network calls out of this path. A slow Ollama host would make
// the readiness endpoint flap. Use the admin embedding probe instead.
func (s *Server) readinessProbe(_ fiber.Ctx) bool {
	if s.engine.Status() != engine.EngineStatusRunning {
		return false
	}
	if s.engine.GlobalDB == nil || s.engine.DB == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthProbeTimeout)
	defer cancel()
	if err := s.engine.GlobalDB.PingContext(ctx); err != nil {
		return false
	}
	return s.engine.DB.PingContext(ctx) == nil
}

// startupProbe returns true after engine.Start sets the running status.
// api.NewServer runs after engine.Start, so a reachable startup route
// already proves a completed boot.
func (s *Server) startupProbe(_ fiber.Ctx) bool {
	return s.engine.Status() == engine.EngineStatusRunning
}
