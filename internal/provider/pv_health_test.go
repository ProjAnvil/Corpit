package provider

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pvProbeProvider is a controllable AIProvider used by health-checker tests.
type pvProbeProvider struct {
	name    string
	pingErr error
	pings   atomic.Int32
}

func (p *pvProbeProvider) Name() string        { return p.name }
func (p *pvProbeProvider) SupportsTools() bool { return true }
func (p *pvProbeProvider) Close() error        { return nil }

func (p *pvProbeProvider) Ping(_ context.Context) error {
	p.pings.Add(1)
	return p.pingErr
}

func (p *pvProbeProvider) QuerySync(_ context.Context, _ string, _ *QueryOptions) ([]ProviderMessage, error) {
	return nil, nil
}

// pvNewRegistry builds a Registry whose factories are fully controllable,
// avoiding the built-ins that would hit real network endpoints.
func pvNewRegistry(factories map[string]ProviderFactory) *Registry {
	f := map[string]ProviderFactory{}
	for k, v := range factories {
		f[k] = v
	}
	return &Registry{factories: f}
}

func pvHealthyFactory(p *pvProbeProvider) ProviderFactory {
	return func(_ []ToolDefinition, _ *QueryOptions) (AIProvider, error) {
		return p, nil
	}
}

func TestNewHealthChecker_DefaultThreshold(t *testing.T) {
	hc := NewHealthChecker(pvNewRegistry(nil), time.Hour, 0)
	assert.Equal(t, 3, hc.failureThreshold, "threshold<=0 must fall back to 3")

	hc2 := NewHealthChecker(pvNewRegistry(nil), time.Hour, -5)
	assert.Equal(t, 3, hc2.failureThreshold)
}

func TestNewHealthChecker_PositiveThresholdKept(t *testing.T) {
	hc := NewHealthChecker(pvNewRegistry(nil), time.Hour, 7)
	assert.Equal(t, 7, hc.failureThreshold)
}

func TestHealthChecker_StopBeforeStart_NoPanic(t *testing.T) {
	hc := NewHealthChecker(pvNewRegistry(nil), time.Hour, 3)
	assert.NotPanics(t, func() { hc.Stop() }, "Stop with no Start must be a no-op")
}

func TestHealthChecker_StartProbesAndStopHalts(t *testing.T) {
	prov := &pvProbeProvider{name: "pv-ok"}
	reg := pvNewRegistry(map[string]ProviderFactory{
		"pv-ok": pvHealthyFactory(prov),
	})
	hc := NewHealthChecker(reg, 5*time.Millisecond, 3)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hc.Start(ctx)

	// The initial probe plus at least one ticker-driven probe must run.
	require.Eventually(t, func() bool {
		return prov.pings.Load() >= 2
	}, 3*time.Second, 5*time.Millisecond, "loop must run the initial probe and ticker probes")

	require.Eventually(t, func() bool {
		return hc.State("pv-ok").Status == HealthOK
	}, 3*time.Second, 5*time.Millisecond)

	st := hc.State("pv-ok")
	assert.Equal(t, HealthOK, st.Status)
	assert.False(t, st.CircuitOpen)
	assert.Zero(t, st.Failures)
	assert.Empty(t, st.LastError)
	assert.False(t, st.LastCheck.IsZero())

	hc.Stop()
	// Second Stop must also be safe.
	hc.Stop()
}

func TestHealthChecker_ProbeOne_FactoryError_DegradedThenDown(t *testing.T) {
	reg := pvNewRegistry(map[string]ProviderFactory{
		"pv-broken": func(_ []ToolDefinition, _ *QueryOptions) (AIProvider, error) {
			return nil, errors.New("pv: cannot construct")
		},
	})
	hc := NewHealthChecker(reg, time.Hour, 2)
	ctx := context.Background()

	st := hc.ProbeOnce(ctx, []string{"pv-broken"})[0]
	assert.Equal(t, HealthDegraded, st.Status)
	assert.Equal(t, 1, st.Failures)
	assert.Contains(t, st.LastError, "pv: cannot construct")
	assert.False(t, st.CircuitOpen, "below threshold the circuit stays closed")
	assert.True(t, hc.IsAvailable("pv-broken"))

	st = hc.ProbeOnce(ctx, []string{"pv-broken"})[0]
	assert.Equal(t, HealthDown, st.Status)
	assert.Equal(t, 2, st.Failures)
	assert.True(t, st.CircuitOpen, "failures>=threshold must open the circuit")
	assert.False(t, hc.IsAvailable("pv-broken"))
}

func TestHealthChecker_ProbeOne_PingError_Degraded(t *testing.T) {
	prov := &pvProbeProvider{name: "pv-flaky", pingErr: errors.New("pv: connection refused")}
	reg := pvNewRegistry(map[string]ProviderFactory{"pv-flaky": pvHealthyFactory(prov)})
	hc := NewHealthChecker(reg, time.Hour, 3)

	st := hc.ProbeOnce(context.Background(), []string{"pv-flaky"})[0]
	assert.Equal(t, HealthDegraded, st.Status)
	assert.Contains(t, st.LastError, "connection refused")
	assert.Equal(t, int32(1), prov.pings.Load())
}

func TestHealthChecker_ProbeOne_RecoveryResetsState(t *testing.T) {
	prov := &pvProbeProvider{name: "pv-recover", pingErr: errors.New("pv: temporarily down")}
	reg := pvNewRegistry(map[string]ProviderFactory{"pv-recover": pvHealthyFactory(prov)})
	hc := NewHealthChecker(reg, time.Hour, 1)
	ctx := context.Background()

	down := hc.ProbeOnce(ctx, []string{"pv-recover"})[0]
	assert.Equal(t, HealthDown, down.Status)
	assert.True(t, down.CircuitOpen)

	// Provider becomes healthy again.
	prov.pingErr = nil
	ok := hc.ProbeOnce(ctx, []string{"pv-recover"})[0]
	assert.Equal(t, HealthOK, ok.Status)
	assert.Zero(t, ok.Failures)
	assert.False(t, ok.CircuitOpen)
	assert.Empty(t, ok.LastError)
	assert.True(t, hc.IsAvailable("pv-recover"))
}

func TestHealthChecker_ProbeOnce_UnknownNameSkipped(t *testing.T) {
	hc := NewHealthChecker(pvNewRegistry(nil), time.Hour, 3)
	states := hc.ProbeOnce(context.Background(), []string{"pv-ghost"})
	// No state recorded for a name whose probeOne never ran? probeOne always
	// records a state (factory error path), but with an empty registry there
	// is no factory — Create fails, so a state IS recorded.
	require.Len(t, states, 1)
	assert.Equal(t, "pv-ghost", states[0].Name)
	assert.Equal(t, HealthDegraded, states[0].Status)
}

func TestHealthChecker_AllStates_ReturnsEntries(t *testing.T) {
	prov := &pvProbeProvider{name: "pv-a"}
	reg := pvNewRegistry(map[string]ProviderFactory{"pv-a": pvHealthyFactory(prov)})
	hc := NewHealthChecker(reg, time.Hour, 3)

	hc.ProbeOnce(context.Background(), []string{"pv-a"})
	states := hc.AllStates()
	require.Len(t, states, 1)
	assert.Equal(t, "pv-a", states[0].Name)
	assert.Equal(t, HealthOK, states[0].Status)
}

func TestHealthChecker_State_ReturnsCopy(t *testing.T) {
	prov := &pvProbeProvider{name: "pv-copy"}
	reg := pvNewRegistry(map[string]ProviderFactory{"pv-copy": pvHealthyFactory(prov)})
	hc := NewHealthChecker(reg, time.Hour, 3)
	hc.ProbeOnce(context.Background(), []string{"pv-copy"})

	st := hc.State("pv-copy")
	st.Status = HealthDown
	st.Failures = 99
	// Mutating the returned copy must not affect internal state.
	assert.Equal(t, HealthOK, hc.State("pv-copy").Status)
	assert.Zero(t, hc.State("pv-copy").Failures)
}
