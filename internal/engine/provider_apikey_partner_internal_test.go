package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newPartnerTestEngine builds a minimal Engine with GlobalDB + corpDB both
// pointing at the same in-memory SQLite, schema migrated, and a freshly
// generated RSA keypair seeded into encryption_keys. This is enough for
// resolveProviderCredentials to exercise its partner-matching branches.
func newPartnerTestEngine(t *testing.T) *Engine {
	t.Helper()
	db, err := storage.OpenMemory()
	require.NoError(t, err)
	require.NoError(t, storage.Migrate(db.DB))
	// Migrate (single-DB mode) creates provider_configs but not encryption_keys,
	// which lives in ddlGlobalV3. Create it directly so resolveProviderCredentials
	// can decrypt keys.
	_, err = db.DB.Exec(`CREATE TABLE IF NOT EXISTS encryption_keys (
		id          TEXT PRIMARY KEY,
		public_key  TEXT NOT NULL,
		private_key TEXT NOT NULL,
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	)`)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })

	t.Setenv("CORPIT_HOME", t.TempDir())
	cfg := &config.Config{
		Server:  config.ServerConfig{Host: "0.0.0.0", Port: 8080},
		Storage: config.StorageConfig{DBPath: ":memory:", WorkspaceDir: config.CorpsDir()},
		Logging: config.LoggingConfig{Level: "info", Format: "json"},
	}
	eng := NewEngine(cfg, db.DB, db.DB)

	// Seed encryption key pair (production does this in `corpit init`).
	ctx := context.Background()
	kp, err := crypto.GenerateKeyPair()
	require.NoError(t, err)
	require.NoError(t, eng.EncryptionKeyRepo.Create(ctx, &repository.EncryptionKey{
		ID:         "test-key",
		PublicKey:  kp.PublicKeyPEM,
		PrivateKey: kp.PrivateKeyPEM,
	}))

	return eng
}

// insertLangchainConfig inserts a type=langchain provider_configs row with the
// given partner. If apiKey is non-empty, it is RSA-encrypted into
// api_key_encrypted; otherwise the row carries no key (ollama-style). If
// baseURL is non-empty it is stored as plaintext base_url (mirrors what
// provider_handlers.go does on save).
func insertLangchainConfig(t *testing.T, db *sql.DB, name, partner, apiKey, baseURL string, enabled bool) {
	t.Helper()
	ctx := context.Background()
	cfgRepo := repository.NewProviderConfigRepo(db)
	ekRepo := repository.NewEncryptionKeyRepo(db)

	configData := map[string]string{"partner": partner}
	if apiKey != "" {
		ek, err := ekRepo.Get(ctx)
		require.NoError(t, err)
		enc, err := crypto.Encrypt(ek.PublicKey, apiKey)
		require.NoError(t, err)
		configData["api_key_encrypted"] = enc
	}
	if baseURL != "" {
		configData["base_url"] = baseURL
	}
	raw, err := json.Marshal(configData)
	require.NoError(t, err)
	require.NoError(t, cfgRepo.Create(ctx, &repository.ProviderConfig{
		Name:    name,
		Type:    "langchain",
		Config:  string(raw),
		Enabled: enabled,
	}))
}

// insertPlainConfig inserts a non-langchain provider_configs row (no partner)
// carrying an encrypted api key and optional plaintext base_url.
func insertPlainConfig(t *testing.T, db *sql.DB, name, ptype, apiKey, baseURL string, enabled bool) {
	t.Helper()
	ctx := context.Background()
	cfgRepo := repository.NewProviderConfigRepo(db)
	ekRepo := repository.NewEncryptionKeyRepo(db)

	ek, err := ekRepo.Get(ctx)
	require.NoError(t, err)
	enc, err := crypto.Encrypt(ek.PublicKey, apiKey)
	require.NoError(t, err)
	configData := map[string]string{"api_key_encrypted": enc}
	if baseURL != "" {
		configData["base_url"] = baseURL
	}
	raw, err := json.Marshal(configData)
	require.NoError(t, err)
	require.NoError(t, cfgRepo.Create(ctx, &repository.ProviderConfig{
		Name:    name,
		Type:    ptype,
		Config:  string(raw),
		Enabled: enabled,
	}))
}

// TestResolveProviderCredentials_PartnerMatching exercises the partner-aware
// credential resolution: langchain matches by partner; non-langchain ignores
// partner. Both apiKey and baseURL are returned from the SAME matched row.
func TestResolveProviderCredentials_PartnerMatching(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	db := eng.GlobalDB

	insertLangchainConfig(t, db, "langchain-anthropic", "anthropic", "sk-ant-real", "https://proxy.ant", true)
	insertLangchainConfig(t, db, "langchain-openai", "openai", "sk-oai-real", "https://proxy.oai", true)
	insertLangchainConfig(t, db, "langchain-ollama", "ollama", "", "https://proxy.ollama", true)
	insertPlainConfig(t, db, "plain-openai", "openai", "sk-plain-real", "https://proxy.plain", true)

	// langchain + anthropic -> the anthropic partner's key AND base_url.
	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "sk-ant-real", key)
	assert.Equal(t, "https://proxy.ant", baseURL)

	// langchain + openai -> the openai partner's key AND base_url.
	key, baseURL, _, _, err = eng.resolveProviderCredentials(ctx, "langchain", "openai")
	require.NoError(t, err)
	assert.Equal(t, "sk-oai-real", key)
	assert.Equal(t, "https://proxy.oai", baseURL)

	// langchain + ollama has no api_key_encrypted but DOES have base_url ->
	// empty key, base_url still wired up (keyless proxy scenario).
	key, baseURL, _, _, err = eng.resolveProviderCredentials(ctx, "langchain", "ollama")
	require.NoError(t, err)
	assert.Empty(t, key)
	assert.Equal(t, "https://proxy.ollama", baseURL)

	// Partner not configured -> empty/empty (no error, callers fall back to env).
	key, baseURL, _, _, err = eng.resolveProviderCredentials(ctx, "langchain", "gemini")
	require.NoError(t, err)
	assert.Empty(t, key)
	assert.Empty(t, baseURL)

	// Non-langchain type ignores the partner argument entirely and returns the
	// first enabled config of that type. Behavior is unchanged from before the
	// partner parameter was introduced (regression guard). base_url is carried.
	key, baseURL, _, _, err = eng.resolveProviderCredentials(ctx, "openai", "")
	require.NoError(t, err)
	assert.Equal(t, "sk-plain-real", key)
	assert.Equal(t, "https://proxy.plain", baseURL)

	// Partner argument for a non-langchain type must not affect resolution.
	key, baseURL, _, _, err = eng.resolveProviderCredentials(ctx, "openai", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "sk-plain-real", key)
	assert.Equal(t, "https://proxy.plain", baseURL)
}

func TestResolveProviderCredentials_DisabledConfigSkipped(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	insertLangchainConfig(t, eng.GlobalDB, "langchain-anthropic-disabled", "anthropic", "sk-disabled", "https://disabled.proxy", false)

	// No enabled match -> empty/empty (no error).
	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Empty(t, key)
	assert.Empty(t, baseURL)
}

func TestResolveProviderCredentials_NilEncryptionRepoReturnsEmpty(t *testing.T) {
	eng := newPartnerTestEngine(t)
	eng.EncryptionKeyRepo = nil
	ctx := context.Background()

	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Empty(t, key)
	assert.Empty(t, baseURL)
}

func TestResolveProviderCredentials_NonLangchain_FirstEnabledConfig(t *testing.T) {
	// Regression guard: for a non-langchain type, the first enabled config wins
	// regardless of partner. Multiple openai rows simulate a proxy-style setup.
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	insertPlainConfig(t, eng.GlobalDB, "openai-primary", "openai", "sk-primary", "https://primary.proxy", true)
	insertPlainConfig(t, eng.GlobalDB, "openai-secondary", "openai", "sk-secondary", "https://secondary.proxy", true)

	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "openai", "")
	require.NoError(t, err)
	assert.Equal(t, "sk-primary", key)
	assert.Equal(t, "https://primary.proxy", baseURL)
}

// TestResolveProviderCredentials_BaseURLPartnerConsistency is the core bug-fix
// regression test: when multiple langchain partner configs exist with different
// base_urls, the returned key+base_url MUST come from the SAME partner row
// (never the key from one and base_url from another).
func TestResolveProviderCredentials_BaseURLPartnerConsistency(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	// Two partners, each with its OWN base_url. If the resolver ever mixed
	// them, this test fails because the key and base_url would not match.
	insertLangchainConfig(t, eng.GlobalDB, "anth-row", "anthropic", "KEY-ANT", "URL-ANT", true)
	insertLangchainConfig(t, eng.GlobalDB, "oai-row", "openai", "KEY-OAI", "URL-OAI", true)

	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "KEY-ANT", key)
	assert.Equal(t, "URL-ANT", baseURL, "base_url must come from the SAME row as the api_key")

	key, baseURL, _, _, err = eng.resolveProviderCredentials(ctx, "langchain", "openai")
	require.NoError(t, err)
	assert.Equal(t, "KEY-OAI", key)
	assert.Equal(t, "URL-OAI", baseURL, "base_url must come from the SAME row as the api_key")
}

// TestResolveProviderCredentials_KeylessWithBaseURL covers the ollama-style
// scenario: a matched partner config carries base_url but NO api_key_encrypted.
// The resolver must still return the base_url (so the proxy endpoint is wired)
// rather than skipping the row entirely.
func TestResolveProviderCredentials_KeylessWithBaseURL(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	insertLangchainConfig(t, eng.GlobalDB, "langchain-ollama", "ollama", "", "https://my-ollama:11434", true)

	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "langchain", "ollama")
	require.NoError(t, err)
	assert.Empty(t, key)
	assert.Equal(t, "https://my-ollama:11434", baseURL)
}

// TestResolveProviderCredentials_KeylessNoBaseURLSkipped ensures that a
// keyless, base_url-less row is skipped (not treated as a match) so the search
// can continue to a later row that does carry a key.
func TestResolveProviderCredentials_KeylessNoBaseURLSkipped(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()
	db := eng.GlobalDB

	// First row: partner=anthropic, no key, no base_url -> must be skipped.
	insertLangchainConfig(t, db, "anth-empty", "anthropic", "", "", true)
	// Second row: same partner WITH key+base_url -> must be matched.
	insertLangchainConfig(t, db, "anth-real", "anthropic", "sk-real", "https://real.proxy", true)

	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "sk-real", key)
	assert.Equal(t, "https://real.proxy", baseURL)
}

// TestResolveProviderCredentials_APIStyleSurfaced is the DSN_47 T3 guard:
// the resolver must surface the optional "api_style" key from the SAME
// matched config row as key/base_url, from BOTH in-loop return points —
// the keyless+base_url early return and the keyed return. Absent key → ""
// (callers treat "" as "auto").
func TestResolveProviderCredentials_APIStyleSurfaced(t *testing.T) {
	// insertRaw seeds a type=langchain provider_configs row from an arbitrary
	// config map, so tests can carry keys beyond partner/api_key/base_url
	// (e.g. api_style).
	insertRaw := func(t *testing.T, eng *Engine, name string, configData map[string]string) {
		t.Helper()
		raw, err := json.Marshal(configData)
		require.NoError(t, err)
		require.NoError(t, repository.NewProviderConfigRepo(eng.GlobalDB).Create(
			context.Background(), &repository.ProviderConfig{
				Name: name, Type: "langchain", Config: string(raw), Enabled: true,
			}))
	}
	encryptedKey := func(t *testing.T, eng *Engine, key string) string {
		t.Helper()
		ek, err := repository.NewEncryptionKeyRepo(eng.GlobalDB).Get(context.Background())
		require.NoError(t, err)
		enc, err := crypto.Encrypt(ek.PublicKey, key)
		require.NoError(t, err)
		return enc
	}

	t.Run("keyed row surfaces api_style from same row", func(t *testing.T) {
		eng := newPartnerTestEngine(t)
		insertRaw(t, eng, "oai-styled", map[string]string{
			"partner":           "openai",
			"api_key_encrypted": encryptedKey(t, eng, "sk-oai-style"),
			"base_url":          "https://proxy.oai",
			"api_style":         "responses",
		})

		key, baseURL, apiStyle, _, err := eng.resolveProviderCredentials(context.Background(), "langchain", "openai")
		require.NoError(t, err)
		assert.Equal(t, "sk-oai-style", key)
		assert.Equal(t, "https://proxy.oai", baseURL)
		assert.Equal(t, "responses", apiStyle)
	})

	t.Run("keyless row with base_url surfaces api_style", func(t *testing.T) {
		eng := newPartnerTestEngine(t)
		// Keyless early-return point: the row carries base_url + api_style
		// but no api_key_encrypted — api_style must still come out.
		insertRaw(t, eng, "oai-keyless-styled", map[string]string{
			"partner":   "openai",
			"base_url":  "https://proxy2.oai",
			"api_style": "chat_completions",
		})

		key, baseURL, apiStyle, _, err := eng.resolveProviderCredentials(context.Background(), "langchain", "openai")
		require.NoError(t, err)
		assert.Empty(t, key)
		assert.Equal(t, "https://proxy2.oai", baseURL)
		assert.Equal(t, "chat_completions", apiStyle)
	})

	t.Run("absent api_style yields empty string", func(t *testing.T) {
		eng := newPartnerTestEngine(t)
		insertRaw(t, eng, "oai-unstyled", map[string]string{
			"partner":           "openai",
			"api_key_encrypted": encryptedKey(t, eng, "sk-oai-plain"),
		})

		key, baseURL, apiStyle, _, err := eng.resolveProviderCredentials(context.Background(), "langchain", "openai")
		require.NoError(t, err)
		assert.Equal(t, "sk-oai-plain", key)
		assert.Empty(t, baseURL)
		assert.Empty(t, apiStyle)
	})
}

// TestResolveProviderCredentials_NoBaseURLStored verifies that when a config
// has an api_key but no base_url, the returned base_url is empty (callers fall
// back to the SDK default endpoint).
func TestResolveProviderCredentials_NoBaseURLStored(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	insertLangchainConfig(t, eng.GlobalDB, "anth-no-baseurl", "anthropic", "sk-ant", "", true)

	key, baseURL, _, _, err := eng.resolveProviderCredentials(ctx, "langchain", "anthropic")
	require.NoError(t, err)
	assert.Equal(t, "sk-ant", key)
	assert.Empty(t, baseURL)
}
