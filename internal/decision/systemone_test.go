package decision

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEngineConfig_NormalizeFillsDefaults(t *testing.T) {
	cfg := &EngineConfig{Type: TypeSystemOne, SystemOne: &SystemOneOptions{Backend: BackendOllama}}
	n := cfg.Normalized()

	assert.Equal(t, ModeActive, n.Mode)
	assert.InDelta(t, DefaultThreshold, n.Threshold, 1e-9)
	assert.Equal(t, DefaultOllamaURL, n.SystemOne.BaseURL)
	assert.Equal(t, DefaultOllamaModel, n.SystemOne.Model)
	assert.InDelta(t, DefaultTimeoutSec, n.SystemOne.TimeoutSec, 0)

	ts := (&EngineConfig{Type: TypeSystemOne, SystemOne: &SystemOneOptions{Backend: BackendTypeSafe}}).Normalized()
	assert.Equal(t, DefaultTypeSafeModel, ts.SystemOne.Model)
	// typesafe has no base-url default — the cloud endpoint must not be guessed.
	assert.Equal(t, "", ts.SystemOne.BaseURL)
}

func TestEngineConfig_Validate(t *testing.T) {
	cases := []struct {
		name string
		cfg  *EngineConfig
		ok   bool
	}{
		{"nil", nil, true},
		{"builtin", &EngineConfig{Type: TypeBuiltin}, true},
		{"systemone ollama", &EngineConfig{Type: TypeSystemOne, SystemOne: &SystemOneOptions{Backend: BackendOllama}}, true},
		{"systemone typesafe with url", &EngineConfig{Type: TypeSystemOne, SystemOne: &SystemOneOptions{Backend: BackendTypeSafe, BaseURL: "https://api.example.com"}}, true},
		{"systemone without section", &EngineConfig{Type: TypeSystemOne}, false},
		{"systemone typesafe without url", &EngineConfig{Type: TypeSystemOne, SystemOne: &SystemOneOptions{Backend: BackendTypeSafe}}, false},
		{"bad backend", &EngineConfig{Type: TypeSystemOne, SystemOne: &SystemOneOptions{Backend: "weird"}}, false},
		{"bad type", &EngineConfig{Type: "magic"}, false},
		{"bad mode", &EngineConfig{Type: TypeBuiltin, Mode: "sometimes"}, false},
		{"threshold low", &EngineConfig{Type: TypeBuiltin, Threshold: 0.05}, false},
		{"threshold high", &EngineConfig{Type: TypeBuiltin, Threshold: 0.95}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestParseSegment(t *testing.T) {
	_, ok := ParseSegment("")
	assert.False(t, ok)

	_, ok = ParseSegment(`{"memory_engine":{"type":"ladym"}}`)
	assert.False(t, ok)

	cfg, ok := ParseSegment(`{"decision_engine":{"type":"systemone","mode":"shadow","threshold":0.7,"systemone":{"backend":"ollama"}}}`)
	require.True(t, ok)
	assert.Equal(t, TypeSystemOne, cfg.Type)
	assert.Equal(t, ModeShadow, cfg.Mode)
	assert.InDelta(t, 0.7, cfg.Threshold, 1e-9)
	require.NotNil(t, cfg.SystemOne)
	assert.Equal(t, BackendOllama, cfg.SystemOne.Backend)
}

func TestBuildState_Truncation(t *testing.T) {
	long := make([]rune, 2000)
	for i := range long {
		long[i] = '长'
	}
	req := &Request{
		AgentName:     "李博士",
		AgentRole:     "DBA",
		Persona:       string(long),
		SenderName:    "王工",
		SenderRole:    "后端",
		Message:       string(long),
		TopicSummary:  string(long),
		GraphScore:    0.72,
		RecentContext: []string{string(long), string(long), string(long), string(long), string(long)},
	}
	state := BuildState(req)

	// 500 (message) + 200 (persona) + 100 (topic) + 3×100 (context) + fixed
	// scaffolding — comfortably below the ~2000-token budget even with CJK
	// expansion.
	assert.Less(t, len([]rune(state)), 1800, "state must stay inside the decision-model context budget")
	assert.Contains(t, state, "李博士（DBA）")
	assert.Contains(t, state, "关系强度: 0.72")
	assert.NotContains(t, state, string(long[:600]))
}

// newSystemOneServer spins up a fake /v1/systemone endpoint.
func newSystemOneServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func TestSystemOneEngine_HighConfidenceReply(t *testing.T) {
	srv := newSystemOneServer(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model     string `json:"model"`
			State     string `json:"state"`
			Questions map[string]struct {
				Type         string `json:"type"`
				Instructions string `json:"instructions"`
			} `json:"questions"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, "tev1-test", body.Model)
		assert.Contains(t, body.State, "消息:")
		_, ok := body.Questions["reply"]
		require.True(t, ok, "request must ask the reply question")

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"tev1-test","answers":{"reply":{"type":"noul","noul":0.97}},"usage":{"input_tokens":10,"output_tokens":0}}`))
	})

	eng := NewSystemOneEngine(&EngineConfig{
		Type:      TypeSystemOne,
		SystemOne: &SystemOneOptions{Backend: BackendOllama, BaseURL: srv.URL, Model: "tev1-test", TimeoutSec: 2},
		Threshold: 0.6,
	}, nil)

	res := eng.Decide(context.Background(), &Request{Message: "数据库查询很慢", AgentRole: "DBA"})
	require.NoError(t, res.Err)
	assert.True(t, res.Reply)
	assert.InDelta(t, 0.97, res.Probability, 1e-9)
	assert.GreaterOrEqual(t, res.LatencyMs, int64(0))
}

func TestSystemOneEngine_LowConfidencePass(t *testing.T) {
	srv := newSystemOneServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"answers":{"reply":{"type":"noul","noul":0.14}}}`))
	})

	eng := NewSystemOneEngine(&EngineConfig{
		Type:      TypeSystemOne,
		SystemOne: &SystemOneOptions{Backend: BackendOllama, BaseURL: srv.URL, TimeoutSec: 2},
		Threshold: 0.6,
	}, nil)

	res := eng.Decide(context.Background(), &Request{Message: "海报配色"})
	require.NoError(t, res.Err)
	assert.False(t, res.Reply)
	assert.InDelta(t, 0.14, res.Probability, 1e-9)
}

func TestSystemOneEngine_ServerError(t *testing.T) {
	srv := newSystemOneServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"error":"unsupported decision encoding"}`))
	})

	eng := NewSystemOneEngine(&EngineConfig{
		Type:      TypeSystemOne,
		SystemOne: &SystemOneOptions{Backend: BackendOllama, BaseURL: srv.URL, TimeoutSec: 2},
	}, nil)

	res := eng.Decide(context.Background(), &Request{Message: "x"})
	require.Error(t, res.Err)
	assert.Contains(t, res.Err.Error(), "unsupported decision encoding")
}

func TestSystemOneEngine_Timeout(t *testing.T) {
	srv := newSystemOneServer(t, func(w http.ResponseWriter, r *http.Request) {
		// Slower than the 1s per-call budget; the retry (after its 200ms
		// backoff) runs against the same deadline and also fails.
		time.Sleep(3 * time.Second)
		_, _ = w.Write([]byte(`{"answers":{"reply":{"type":"noul","noul":0.9}}}`))
	})

	eng := NewSystemOneEngine(&EngineConfig{
		Type:      TypeSystemOne,
		SystemOne: &SystemOneOptions{Backend: BackendOllama, BaseURL: srv.URL, TimeoutSec: 1},
	}, nil)

	start := time.Now()
	res := eng.Decide(context.Background(), &Request{Message: "x"})
	require.Error(t, res.Err)
	assert.Less(t, time.Since(start), 5*time.Second, "timeout must bound the call")
}

func TestSystemOneEngine_TypeSafeKeyRequired(t *testing.T) {
	eng := NewSystemOneEngine(&EngineConfig{
		Type:      TypeSystemOne,
		SystemOne: &SystemOneOptions{Backend: BackendTypeSafe, BaseURL: "https://typesafe.example.com", TimeoutSec: 2},
	}, nil)

	// No key resolver at all.
	res := eng.Decide(context.Background(), &Request{Message: "x"})
	require.Error(t, res.Err)
	assert.Contains(t, res.Err.Error(), "key resolver")

	// Resolver present but empty key.
	eng = NewSystemOneEngine(&EngineConfig{
		Type:      TypeSystemOne,
		SystemOne: &SystemOneOptions{Backend: BackendTypeSafe, BaseURL: "https://typesafe.example.com", TimeoutSec: 2},
	}, func(context.Context) (string, error) { return "", nil })
	res = eng.Decide(context.Background(), &Request{Message: "x"})
	require.Error(t, res.Err)
	assert.Contains(t, res.Err.Error(), "not configured")
}

func TestSystemOneEngine_TypeSafeSendsBearer(t *testing.T) {
	var gotAuth string
	srv := newSystemOneServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"answers":{"reply":{"type":"noul","noul":0.8}}}`))
	})

	eng := NewSystemOneEngine(&EngineConfig{
		Type:      TypeSystemOne,
		SystemOne: &SystemOneOptions{Backend: BackendTypeSafe, BaseURL: srv.URL, TimeoutSec: 2},
		Threshold: 0.6,
	}, func(context.Context) (string, error) { return "sk-test", nil })

	res := eng.Decide(context.Background(), &Request{Message: "x"})
	require.NoError(t, res.Err)
	assert.Equal(t, "Bearer sk-test", gotAuth)
	assert.True(t, res.Reply)
}

func TestBuiltinEngine_NoInterception(t *testing.T) {
	var eng Engine = BuiltinEngine{}
	assert.Equal(t, TypeBuiltin, eng.Name())
	assert.Nil(t, eng.Decide(context.Background(), &Request{}))
}
