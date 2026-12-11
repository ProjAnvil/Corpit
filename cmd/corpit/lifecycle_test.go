package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/api"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lcHome pins an isolated CORPIT_HOME and restores the config flag target.
func lcHome(t *testing.T) {
	t.Helper()
	cmTempHome(t)
	cfgFile = config.DefaultConfigPath()
}

// lcSeedCorp runs the real init RunE under the isolated home. It calls RunE
// directly because other suites wire initCmd under rootCmd, which makes
// cobra.Execute resolve the root's stale args instead of this command's.
func lcSeedCorp(t *testing.T) {
	t.Helper()
	initName = "Acme"
	initMission, initProvider, initTemplate = "", "", ""
	require.NoError(t, initCmd.RunE(initCmd, nil))
}

// lcSetCorpConfig writes the memory_engine segment on the stored corp row.
func lcSetCorpConfig(t *testing.T, configJSON string) {
	t.Helper()
	cfg, err := config.Load(cfgFile)
	if err != nil {
		cfg = config.DefaultConfig()
	}
	db, err := storage.Open(cfg.Storage.DBPath)
	require.NoError(t, err)
	defer db.Close()
	repo := repository.NewCorpRepo(db.DB)
	corps, err := repo.List(context.Background())
	require.NoError(t, err)
	require.NotEmpty(t, corps)
	corps[0].Config = configJSON
	require.NoError(t, repo.Update(context.Background(), corps[0]))
}

// lcRun captures the "... ok" interaction and returns the boot-check error.
func lcRun(t *testing.T, addr string) (string, error) {
	t.Helper()
	var err error
	out := cmCaptureStdout(t, func() {
		checks, cleanup := newBootLifecycle(addr)
		defer cleanup()
		err = checks.RunChecks(context.Background())
	})
	return out, err
}

func TestLifecycle_RunChecks_AllPass(t *testing.T) {
	lcHome(t)
	lcSeedCorp(t)

	out, err := lcRun(t, ":0")
	require.NoError(t, err)
	for _, name := range []string{
		"config", "global database", "corp record",
		"corp database", "LadyM embedding", "API listen address",
	} {
		assert.Contains(t, out, fmt.Sprintf("Checking %-24s ... ok", name))
	}
	assert.NotContains(t, out, "FAIL")
}

func TestLifecycle_RunChecks_NoCorp(t *testing.T) {
	lcHome(t)

	out, err := lcRun(t, ":0")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `lifecycle check "corp record" failed`)
	assert.Contains(t, err.Error(), "no corp found")
	assert.Contains(t, out, "FAIL")
	assert.Contains(t, out, "corpit init")
	assert.NotContains(t, out, "API listen address", "checks must stop at the first failure")
}

func TestLifecycle_RunChecks_OllamaUnreachable(t *testing.T) {
	lcHome(t)
	lcSeedCorp(t)

	// Reserve and close a port so the address is guaranteed to refuse
	// connections without depending on the host's Ollama state.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	deadURL := "http://" + ln.Addr().String()
	require.NoError(t, ln.Close())

	lcSetCorpConfig(t, fmt.Sprintf(
		`{"memory_engine":{"type":"ladym","ladym_options":{"embedding":"ollama","embedding_model":"qwen3-embedding:0.6b","embedding_base_url":%q}}}`,
		deadURL))

	out, err := lcRun(t, ":0")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `lifecycle check "LadyM embedding" failed`)
	assert.Contains(t, err.Error(), "unreachable")
	assert.Contains(t, out, "FAIL")
	assert.Contains(t, out, "ollama serve")
	assert.NotContains(t, out, "API listen address", "checks must stop at the first failure")
}

func TestLifecycle_RunChecks_PortInUse(t *testing.T) {
	lcHome(t)
	lcSeedCorp(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	out, err := lcRun(t, ln.Addr().String())
	require.Error(t, err)
	assert.Contains(t, err.Error(), `lifecycle check "API listen address" failed`)
	assert.Contains(t, err.Error(), "cannot bind")
	assert.Contains(t, out, "free the port")
}

func TestLifecycle_ShutdownRunsInReverseOrder(t *testing.T) {
	lc := NewLifecycle()
	var order []string
	lc.Add(stopUnit{name: "first", stop: func(context.Context) error {
		order = append(order, "first")
		return nil
	}})
	lc.Add(stopUnit{name: "second", stop: func(context.Context) error {
		order = append(order, "second")
		return nil
	}})
	lc.Add(stopUnit{name: "third", stop: func(context.Context) error {
		order = append(order, "third")
		return nil
	}})

	out := cmCaptureStdout(t, func() {
		require.NoError(t, lc.Shutdown(context.Background()))
	})
	assert.Equal(t, []string{"third", "second", "first"}, order,
		"shutdown must walk the registration list in reverse")
	assert.Contains(t, out, "Stopping third")
}

func TestLifecycle_ShutdownRunsOnlyOnce(t *testing.T) {
	lc := NewLifecycle()
	calls := 0
	lc.Add(stopUnit{name: "counter", stop: func(context.Context) error {
		calls++
		return nil
	}})

	_ = cmCaptureStdout(t, func() {
		require.NoError(t, lc.Shutdown(context.Background()))
		require.NoError(t, lc.Shutdown(context.Background()))
	})
	assert.Equal(t, 1, calls,
		"the signal path and the deferred path must not stop a unit twice")
}

func TestLifecycle_ShutdownReportsFailure(t *testing.T) {
	lc := NewLifecycle()
	want := errors.New("close failed")
	lc.Add(stopUnit{name: "broken", stop: func(context.Context) error { return want }})

	out := cmCaptureStdout(t, func() {
		err := lc.Shutdown(context.Background())
		require.Error(t, err)
		assert.ErrorIs(t, err, want)
	})
	assert.Contains(t, out, "FAIL")
	assert.Contains(t, out, "reason: close failed")
}

func TestLifecycle_RunChecksSkipsUnitsWithoutChecker(t *testing.T) {
	lc := NewLifecycle()
	lc.Add(stopUnit{name: "stop only"})
	lc.Add(checkUnit{name: "probe"})

	out := cmCaptureStdout(t, func() {
		require.NoError(t, lc.RunChecks(context.Background()))
	})
	assert.Contains(t, out, "Checking probe")
	assert.NotContains(t, out, "Checking stop only")
}

func TestWaitForServerReady_LivenessOK(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != api.LivenessPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	require.NoError(t, waitForServerReady(addr, 2*time.Second))
}

func TestWaitForServerReady_NonOKStatusTimesOut(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	err := waitForServerReady(addr, 400*time.Millisecond)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "did not serve",
		"a bound listener that fails the liveness probe must not count as ready")
}

func TestWaitForServerReady_Timeout(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	err = waitForServerReady(addr, 400*time.Millisecond)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "did not serve")
}

func TestWaitForServerReady_NormalizesWildcardAddr(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	require.NoError(t, err)
	require.NoError(t, waitForServerReady("0.0.0.0:"+port, 2*time.Second))
}

func TestWaitForServerStopped_NoServerReturns(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	require.NoError(t, waitForServerStopped(addr, 400*time.Millisecond))
}

func TestWaitForServerStopped_ServerStops(t *testing.T) {
	t.Parallel()
	var live atomic.Bool
	live.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !live.Load() || r.URL.Path != api.LivenessPath {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	go func() {
		time.Sleep(150 * time.Millisecond)
		live.Store(false)
	}()
	addr := strings.TrimPrefix(srv.URL, "http://")
	require.NoError(t, waitForServerStopped(addr, 3*time.Second))
}

func TestWaitForServerStopped_TimesOut(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	err := waitForServerStopped(addr, 400*time.Millisecond)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "still serves")
}

func TestCheckLadyMEmbedding_OfflineProviders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		config string
	}{
		{name: "empty config", config: ""},
		{name: "explicit hashing", config: `{"memory_engine":{"type":"ladym","ladym_options":{"embedding":"hashing"}}}`},
		{name: "openai key resolved later", config: `{"memory_engine":{"type":"ladym","ladym_options":{"embedding":"openai"}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, checkLadyMEmbedding(context.Background(), tt.config))
		})
	}
}

func TestCheckLadyMEmbedding_RemovedEngineType(t *testing.T) {
	t.Parallel()
	err := checkLadyMEmbedding(context.Background(), `{"memory_engine":{"type":"hybrid"}}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no longer supported")
}

func TestCheckLadyMEmbedding_UnknownProvider(t *testing.T) {
	t.Parallel()
	err := checkLadyMEmbedding(context.Background(),
		`{"memory_engine":{"type":"ladym","ladym_options":{"embedding":"bogus"}}}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown ladym embedding provider")
}

func TestCheckLadyMEmbedding_InvalidJSON(t *testing.T) {
	t.Parallel()
	err := checkLadyMEmbedding(context.Background(), `{"memory_engine":`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse memory_engine config")
}
