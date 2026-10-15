package handlers_test

// provider_handlers_cov_test.go — closes statement-coverage gaps in
// provider_handlers.go: GetProviderAPIKey, PingProvider and the validation /
// encryption branches of Create/Update/Delete. Reuses setupSecurityEnv so the
// encryption_keys table exists (see security_handlers_test.go).

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// hcProviderEnv returns a security-enabled env with the provider API-key
// route registered.
func hcProviderEnv(t *testing.T) *testEnv {
	t.Helper()
	env := setupSecurityEnv(t)
	h := handlers.New(env.eng)
	api := env.app.Group("/api/v1")
	api.Get("/providers/:id/api-key", h.GetProviderAPIKey)
	return env
}

// hcCreateProvider inserts a provider config via the API and returns its id.
func hcCreateProvider(t *testing.T, env *testEnv, body string) string {
	t.Helper()
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", body)
	require.Equal(t, http.StatusCreated, resp.StatusCode, "body=%s", body)
	return readBody(t, resp)["id"].(string)
}

func TestHCCreateProvider_Validation(t *testing.T) {
	env := hcProviderEnv(t)
	cases := []struct {
		name   string
		body   string
		status int
	}{
		{"invalid json", `{oops`, http.StatusBadRequest},
		{"missing name", `{"type":"langchain","partner":"ollama"}`, http.StatusBadRequest},
		{"missing type", `{"name":"x"}`, http.StatusBadRequest},
		{"api key without encryption initialized", `{"name":"nokey","type":"langchain","partner":"openai","api_key":"sk-x"}`, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers", tc.body)
			assert.Equal(t, tc.status, resp.StatusCode)
		})
	}
}

func TestHCCreateProvider_WithAPIKeyAndDisabled(t *testing.T) {
	env := hcProviderEnv(t)

	// Initialize encryption so API keys can be stored.
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, env.eng.EncryptionKeyRepo.Create(context.Background(), &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))

	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers",
		`{"name":"keyed","type":"langchain","partner":"openai","api_key":"sk-secret-123","model":"gpt-4o","enabled":false}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	created := readBody(t, resp)
	assert.Equal(t, true, created["has_api_key"])
	assert.Equal(t, false, created["enabled"])
	assert.Empty(t, created["api_key"], "API key must never be echoed by create")

	// The listing masks the key but reports has_api_key.
	id := created["id"].(string)
	list := doGet(t, env.app, "/api/v1/providers/"+id)
	require.Equal(t, http.StatusOK, list.StatusCode)
	assert.Equal(t, true, readBody(t, list)["has_api_key"])
}

func TestHCGetProviderAPIKey_MaskAndReveal(t *testing.T) {
	env := hcProviderEnv(t)

	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, env.eng.EncryptionKeyRepo.Create(context.Background(), &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))
	id := hcCreateProvider(t, env, `{"name":"revealme","type":"langchain","partner":"openai","api_key":"sk-abcd1234efgh5678"}`)

	t.Run("unknown provider 404", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/providers/nonexistent/api-key")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("masked by default", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/providers/"+id+"/api-key")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, true, body["masked"])
		masked, _ := body["api_key"].(string)
		assert.NotEqual(t, "sk-abcd1234efgh5678", masked, "default response must mask the key")
		assert.NotEmpty(t, masked)
	})
	t.Run("reveal=true returns full key", func(t *testing.T) {
		resp := doGet(t, env.app, "/api/v1/providers/"+id+"/api-key?reveal=true")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, false, body["masked"])
		assert.Equal(t, "sk-abcd1234efgh5678", body["api_key"])
	})
	t.Run("provider without key returns empty masked", func(t *testing.T) {
		bare := hcCreateProvider(t, env, `{"name":"nokey-here","type":"langchain","partner":"ollama","model":"llama3"}`)
		resp := doGet(t, env.app, "/api/v1/providers/"+bare+"/api-key")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, true, body["masked"])
		assert.Empty(t, body["api_key"])
	})
}

func TestHCUpdateProvider_TableDriven(t *testing.T) {
	env := hcProviderEnv(t)

	t.Run("invalid json", func(t *testing.T) {
		id := hcCreateProvider(t, env, `{"name":"upd-bad","type":"langchain","partner":"ollama","model":"llama3"}`)
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{oops`)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	})
	t.Run("unknown provider 404", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/nonexistent", `{"model":"m"}`)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("update fields", func(t *testing.T) {
		id := hcCreateProvider(t, env, `{"name":"upd-ok","type":"langchain","partner":"ollama","model":"llama3","base_url":"http://old:11434"}`)
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id,
			`{"model":"qwen2","base_url":"http://new:11434","enabled":false}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, "qwen2", body["model"])
		assert.Equal(t, "http://new:11434", body["base_url"])
		assert.Equal(t, false, body["enabled"])
	})
	t.Run("clear optional fields with empty strings", func(t *testing.T) {
		id := hcCreateProvider(t, env, `{"name":"upd-clear","type":"langchain","partner":"ollama","model":"llama3","base_url":"http://x:11434"}`)
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id,
			`{"model":"","base_url":""}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Empty(t, body["model"])
		assert.Empty(t, body["base_url"])
	})
	t.Run("api key without encryption initialized 500", func(t *testing.T) {
		id := hcCreateProvider(t, env, `{"name":"upd-noenc","type":"langchain","partner":"openai"}`)
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"api_key":"sk-zzz"}`)
		assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	})
	t.Run("api key rotation round trip", func(t *testing.T) {
		kp, err := crypto.GenerateKeyPair()
		require.NoError(t, err)
		require.NoError(t, env.eng.EncryptionKeyRepo.Create(context.Background(), &repository.EncryptionKey{
			PublicKey:  kp.PublicKeyPEM,
			PrivateKey: kp.PrivateKeyPEM,
		}))
		id := hcCreateProvider(t, env, `{"name":"upd-rot","type":"langchain","partner":"openai"}`)
		resp := doPost(t, env.app, http.MethodPut, "/api/v1/providers/"+id, `{"api_key":"sk-rotated"}`)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, true, readBody(t, resp)["has_api_key"])
	})
}

func TestHCDeleteProvider_UnknownIDIsIdempotent(t *testing.T) {
	env := hcProviderEnv(t)
	// DeleteConfig is idempotent at the DB layer (DELETE affecting 0 rows is
	// not an error), so an unknown id still returns 200 + ok.
	resp := doPost(t, env.app, http.MethodDelete, "/api/v1/providers/nonexistent", "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, true, readBody(t, resp)["ok"])
}

func TestHCPingProvider_TableDriven(t *testing.T) {
	env := hcProviderEnv(t)

	t.Run("unknown provider 404", func(t *testing.T) {
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/nonexistent/ping", "")
		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})
	t.Run("unreachable ollama reports ok=false", func(t *testing.T) {
		id := hcCreateProvider(t, env,
			`{"name":"ping-dead","type":"langchain","partner":"ollama","model":"llama3","base_url":"http://127.0.0.1:1"}`)
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/"+id+"/ping", "")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		body := readBody(t, resp)
		assert.Equal(t, false, body["ok"])
		assert.NotEmpty(t, body["error"])
	})
	t.Run("with encrypted api key", func(t *testing.T) {
		kp, err := crypto.GenerateKeyPair()
		require.NoError(t, err)
		require.NoError(t, env.eng.EncryptionKeyRepo.Create(context.Background(), &repository.EncryptionKey{
			PublicKey:  kp.PublicKeyPEM,
			PrivateKey: kp.PrivateKeyPEM,
		}))
		// Key decryption path is exercised; the ping itself fails fast
		// against the unreachable endpoint (ollama rejects instantly instead
		// of timing out like the openai HTTP client). No explicit model:
		// this also covers providerDefaultModel("langchain", "ollama").
		id := hcCreateProvider(t, env,
			`{"name":"ping-keyed","type":"langchain","partner":"ollama","api_key":"sk-ping","base_url":"http://127.0.0.1:1"}`)
		resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/"+id+"/ping", "")
		require.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, false, readBody(t, resp)["ok"])
	})
}

func TestHCPingTestProvider_UnreachableOllama(t *testing.T) {
	env := hcProviderEnv(t)
	// No explicit model: exercises providerDefaultModel("langchain", "ollama").
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/providers/ping-test",
		`{"type":"langchain","partner":"ollama","base_url":"http://127.0.0.1:1"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, false, body["ok"])
	assert.NotEmpty(t, body["error"])
}
