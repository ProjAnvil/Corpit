package api

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3/middleware/healthcheck"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage"
)

func TestHealthRoutes_LivenessAlwaysOK(t *testing.T) {
	srv := NewServer(svNewBareEngine(t), "127.0.0.1:0", nil)

	resp := svDoGet(t, srv.App(), healthcheck.LivenessEndpoint)
	assert.Equal(t, http.StatusOK, resp.StatusCode,
		"a running HTTP listener must report liveness even before engine start")
	assert.Equal(t, "OK", svReadJSON(t, resp)["status"],
		"the probe must return the middleware JSON envelope, not the SPA index")
}

func TestHealthRoutes_HeadProbeReturnsStatus(t *testing.T) {
	srv := NewServer(svNewBareEngine(t), "127.0.0.1:0", nil)

	resp := svDoRequest(t, srv.App(), http.MethodHead, healthcheck.LivenessEndpoint, "")
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode,
		"HEAD must use the same probe result as GET")
}

func TestHealthRoutes_StartupTracksEngineStatus(t *testing.T) {
	t.Run("bare engine reports not started", func(t *testing.T) {
		srv := NewServer(svNewBareEngine(t), "127.0.0.1:0", nil)
		resp := svDoGet(t, srv.App(), healthcheck.StartupEndpoint)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode,
			"startup must fail when engine.Start has not set the running status")
		assert.Equal(t, "Service Unavailable", svReadJSON(t, resp)["status"])
	})

	t.Run("started engine reports complete boot", func(t *testing.T) {
		srv := NewServer(svNewStartedEngine(t), "127.0.0.1:0", nil)
		resp := svDoGet(t, srv.App(), healthcheck.StartupEndpoint)
		assert.Equal(t, http.StatusOK, resp.StatusCode,
			"startup must pass once engine.Start completes")
		assert.Equal(t, "OK", svReadJSON(t, resp)["status"])
	})
}

func TestHealthRoutes_ReadinessTracksEngineAndDatabases(t *testing.T) {
	t.Run("bare engine is not ready", func(t *testing.T) {
		srv := NewServer(svNewBareEngine(t), "127.0.0.1:0", nil)
		resp := svDoGet(t, srv.App(), healthcheck.ReadinessEndpoint)
		assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode,
			"readiness must fail when the engine is stopped")
		assert.Equal(t, "Service Unavailable", svReadJSON(t, resp)["status"])
	})

	t.Run("started engine is ready", func(t *testing.T) {
		srv := NewServer(svNewStartedEngine(t), "127.0.0.1:0", nil)
		resp := svDoGet(t, srv.App(), healthcheck.ReadinessEndpoint)
		assert.Equal(t, http.StatusOK, resp.StatusCode,
			"readiness must pass when the engine runs and both databases answer")
		assert.Equal(t, "OK", svReadJSON(t, resp)["status"])
	})
}

func TestReadinessProbe_RejectsUnreachableCorpDatabase(t *testing.T) {
	eng := svNewStartedEngine(t)
	closed, err := storage.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, closed.Close())

	orig := eng.DB
	eng.DB = closed.DB
	defer func() { eng.DB = orig }()

	srv := &Server{engine: eng}
	assert.False(t, srv.readinessProbe(nil),
		"readiness must fail when the corp database does not answer a ping")
}

func TestStartupProbe_RejectsStoppedEngine(t *testing.T) {
	srv := &Server{engine: svNewBareEngine(t)}
	assert.False(t, srv.startupProbe(nil),
		"startup must fail when the engine status is stopped")
}
