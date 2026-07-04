package handlers_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// setupSecurityEnv is setupEnv plus the encryption_keys table, which the
// combined single-DB migration list does not include (it lives in
// ddlGlobalV3). We create it explicitly here so the security handlers can run
// against the same in-memory DB without altering the shared test harness.
func setupSecurityEnv(t *testing.T) *testEnv {
	t.Helper()
	env := setupEnv(t)
	_, err := env.db.Exec(`CREATE TABLE IF NOT EXISTS encryption_keys (
    id          TEXT PRIMARY KEY,
    public_key  TEXT NOT NULL,
    private_key TEXT NOT NULL,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
)`)
	require.NoError(t, err)
	return env
}

// guard against unused-import warnings if the helpers below are removed.
var _ = sql.ErrNoRows

// TestGetEncryptionStatus_NotInitialized reports initialized=false on a fresh
// database with no encryption key row.
func TestGetEncryptionStatus_NotInitialized(t *testing.T) {
	env := setupSecurityEnv(t)

	resp := doGet(t, env.app, "/api/v1/security/encryption-status")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)

	assert.Equal(t, false, body["initialized"])
	assert.Equal(t, false, body["has_encrypted_data"])
	assert.EqualValues(t, 0, body["encrypted_count"])
}

// TestGenerateEncryptionKey_CreatesKey returns 201 and flips the status to
// initialized after the POST succeeds.
func TestGenerateEncryptionKey_CreatesKey(t *testing.T) {
	env := setupSecurityEnv(t)

	// Before: status reports not initialized.
	resp := doGet(t, env.app, "/api/v1/security/encryption-status")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, false, readBody(t, resp)["initialized"])

	// Generate.
	genResp := doPost(t, env.app, http.MethodPost, "/api/v1/security/encryption-key", "")
	require.Equal(t, http.StatusCreated, genResp.StatusCode, "wrong status from generate")

	// After: status reports initialized, still no encrypted provider data.
	resp = doGet(t, env.app, "/api/v1/security/encryption-status")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Equal(t, true, body["initialized"])
	assert.Equal(t, false, body["has_encrypted_data"])
}

// TestGenerateEncryptionKey_BlockedByEncryptedData returns 409 when rotating
// would orphan encrypted provider configs.
func TestGenerateEncryptionKey_BlockedByEncryptedData(t *testing.T) {
	env := setupSecurityEnv(t)
	ctx := context.Background()

	// Seed a key pair directly so the system is "initialized".
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, env.eng.EncryptionKeyRepo.Create(ctx, &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))

	// Seed a provider config that stores an encrypted API key — this is what
	// rotation would break.
	enc, err := crypto.Encrypt(kp.PublicKeyPEM, "sk-test-secret")
	require.NoError(t, err)
	cfgJSON, _ := json.Marshal(map[string]string{"api_key_encrypted": enc})
	require.NoError(t, env.eng.ProviderRegistry.SaveConfig(ctx, &repository.ProviderConfig{
		Name:    "test-openai",
		Type:    "openai",
		Config:  string(cfgJSON),
		Enabled: true,
	}))

	// Attempt to rotate — must be blocked with 409.
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/security/encryption-key", "")
	require.Equal(t, http.StatusConflict, resp.StatusCode)
	body := readBody(t, resp)
	errObj, ok := body["error"].(map[string]any)
	require.True(t, ok, "expected error envelope")
	msg, _ := errObj["message"].(string)
	assert.Contains(t, msg, "1 条加密")
}

// TestGenerateEncryptionKey_RotatesWhenSafe allows re-generation once all
// encrypted provider configs have been removed.
func TestGenerateEncryptionKey_RotatesWhenSafe(t *testing.T) {
	env := setupSecurityEnv(t)
	ctx := context.Background()

	// Seed an initial key pair (initialized, no provider data).
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, env.eng.EncryptionKeyRepo.Create(ctx, &repository.EncryptionKey{
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))

	// Rotate — should succeed (201) because no provider relies on the old key.
	resp := doPost(t, env.app, http.MethodPost, "/api/v1/security/encryption-key", "")
	require.Equal(t, http.StatusCreated, resp.StatusCode)

	// Confirm the key actually changed by comparing the public key PEM.
	newKey, err := env.eng.EncryptionKeyRepo.Get(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, kp.PublicKeyPEM, newKey.PublicKey, "key pair should have rotated")
}
