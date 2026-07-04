package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureLogger builds a *slog.Logger whose records are written as JSON lines
// into the returned buffer, so tests can parse them and assert on fields. This
// mirrors the pattern already used in internal/provider/provider_test.go and
// keeps the test in the engine package's white-box style.
func captureLogger(level slog.Level) (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	handler := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level})
	return slog.New(handler), &buf
}

// parseLogRecords parses the JSON-lines buffer produced by captureLogger into a
// slice of generic maps. Each line is one slog record.
func parseLogRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		require.NoErrorf(t, json.Unmarshal([]byte(line), &rec), "parse log line: %s", line)
		records = append(records, rec)
	}
	return records
}

// findRecord returns the first parsed log record whose msg matches, or nil.
func findRecord(records []map[string]any, msg string) map[string]any {
	for _, r := range records {
		if r["msg"] == msg {
			return r
		}
	}
	return nil
}

// --- Test fixtures ----------------------------------------------------------

// newBootAgentRecord builds a minimal *repository.Agent for a langchain agent
// with the given partner encoded into its config JSON. bootAgent reads
// agentRec.Config / Provider / ID / Name; the other fields are not on the
// credential-resolution code path under test.
func newBootAgentRecord(partner string) *repository.Agent {
	cfg := map[string]any{}
	if partner != "" {
		cfg["partner"] = partner
	}
	raw, _ := json.Marshal(cfg)
	return &repository.Agent{
		ID:       "agent-test-1",
		CorpID:   "corp-test",
		Name:     "TestAgent",
		Provider: "langchain",
		Config:   string(raw),
	}
}

// --- Tests ------------------------------------------------------------------

// TestBootAgent_CredentialResolutionError_IsLoggedAndFailsFast covers the
// previously-swallowed error path: resolveProviderCredentials returns a non-nil
// err (here triggered by an api_key_encrypted that cannot be decrypted because
// it was encrypted with a different key). bootAgent MUST:
//  1. emit an slog.Error record with agent_id / provider / partner / error;
//  2. return a non-nil error whose message mentions the provider and partner;
//  3. NOT proceed to ProviderRegistry.Create (no provider gets registered).
//
// This is the regression guard for the silent-swallow observability bug.
func TestBootAgent_CredentialResolutionError_IsLoggedAndFailsFast(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	// Insert a langchain/anthropic config carrying a ciphertext that cannot be
	// decrypted by the engine's own encryption key (it was encrypted with a
	// throwaway keypair). resolveProviderCredentials will surface a decrypt
	// error, which bootAgent must not swallow.
	insertLangchainConfig(t, eng.GlobalDB, "lc-anth-tampered", "anthropic",
		"sk-tampered-will-not-decrypt", "https://proxy.ant", true)
	// Corrupt the stored ciphertext so decryption is guaranteed to fail even
	// if by coincidence the throwaway key matched.
	_, err := eng.GlobalDB.Exec(
		`UPDATE provider_configs SET config = json_set(config, '$.api_key_encrypted', ?)
		 WHERE name = 'lc-anth-tampered'`,
		"NOT-A-VALID-RSA-CIPHERTEXT-BASE64!!!")
	require.NoError(t, err)

	// Swap in a capturing logger so we can assert on emitted records.
	logLogger, buf := captureLogger(slog.LevelInfo)
	eng.logger = logLogger

	rec := newBootAgentRecord("anthropic")
	bootErr := eng.bootAgent(ctx, rec)

	// (1) boot must fail fast rather than booting an agent with an empty key.
	require.Error(t, bootErr, "bootAgent must fail when credential resolution errors")
	assert.Contains(t, bootErr.Error(), "langchain", "error should name the provider")
	assert.Contains(t, bootErr.Error(), "anthropic", "error should name the partner")
	assert.Contains(t, bootErr.Error(), "resolve provider credentials",
		"error should describe the failing stage")

	// (2) an slog.Error record must have been emitted with the required fields.
	records := parseLogRecords(t, buf)
	errRec := findRecord(records, "resolve provider credentials failed; aborting agent boot "+
		"(decryption failure or DB error while reading provider_configs)")
	require.NotNil(t, errRec, "expected an error-level log record for credential failure; got: %v", records)
	assert.Equal(t, "ERROR", errRec["level"], "must be logged at error level")
	assert.Equal(t, "agent-test-1", errRec["agent_id"])
	assert.Equal(t, "TestAgent", errRec["agent_name"])
	assert.Equal(t, "langchain", errRec["provider"])
	assert.Equal(t, "anthropic", errRec["partner"])
	assert.NotEmpty(t, errRec["error"], "error field must carry the underlying cause")

	// (3) no provider should have been registered (boot aborted before Create).
	_, ok := eng.AgentRegistry.Get(rec.ID)
	assert.False(t, ok, "agent must not be registered when credential resolution fails")
}

// TestBootAgent_LangchainEmptyPartner_LogsWarning covers today's real-world
// footgun: an agent created by an older binary lacks the "partner" key in its
// config JSON. bootAgent must emit a dedicated warning so the downstream
// "partner field required" error from NewLangChainProvider is diagnosable.
//
// We pass a config that selects no partner config row, so resolver returns
// ("", "", nil) — the legitimate-empty path — and boot proceeds until
// ProviderRegistry.Create rejects the empty partner. The warning must be
// emitted regardless of whether Create later fails.
func TestBootAgent_LangchainEmptyPartner_LogsWarning(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	// No provider_configs row is inserted; resolver returns empty/nil, which
	// is the legitimate "no config stored, fall back to env" case and must not
	// itself error or be misreported as a credential failure.

	logLogger, buf := captureLogger(slog.LevelInfo)
	eng.logger = logLogger

	// Agent config JSON has NO "partner" key — mirrors the field left absent
	// by the legacy binary that triggered the original incident.
	rec := newBootAgentRecord("")

	// bootAgent is expected to fail here because NewLangChainProvider rejects
	// an empty partner. We care about the warning, not the boot outcome.
	_ = eng.bootAgent(ctx, rec)

	records := parseLogRecords(t, buf)
	warnRec := findRecord(records, "langchain agent config has empty partner; boot will fail unless partner is set "+
		"(agent may have been created by an older binary that did not write the \"partner\" key)")
	require.NotNil(t, warnRec, "expected a warning record for empty langchain partner; got: %v", records)
	assert.Equal(t, "WARN", warnRec["level"], "missing-partner hint must be a warning, not error")
	assert.Equal(t, "agent-test-1", warnRec["agent_id"])
	assert.Equal(t, "langchain", warnRec["provider"])

	// No error-level record about credential resolution should fire: the
	// empty resolution is legitimate (no config stored), not a decrypt error.
	errRec := findRecord(records, "resolve provider credentials failed; aborting agent boot "+
		"(decryption failure or DB error while reading provider_configs)")
	assert.Nil(t, errRec,
		"legitimate empty resolution (keyless/env fallback) must NOT be reported as a credential error")
}

// TestBootAgent_KeylessLangchain_NoSpuriousErrorOrWarning ensures the fix does
// not regress the legitimate keyless path: a langchain/ollama config with a
// base_url but no api_key must boot-path through cleanly without emitting the
// credential-error log or the empty-partner warning (partner IS set to ollama).
//
// We only assert the log surface here — the full boot is not exercised because
// bootAgent requires heavier wiring to fully succeed; what matters is that the
// NEW observability code does not misfire on the legitimate keyless case.
func TestBootAgent_KeylessLangchain_NoSpuriousErrorOrWarning(t *testing.T) {
	eng := newPartnerTestEngine(t)
	ctx := context.Background()

	// ollama partner: no api_key, just a base_url (keyless proxy scenario).
	insertLangchainConfig(t, eng.GlobalDB, "lc-ollama", "ollama", "",
		"https://my-ollama:11434", true)

	logLogger, buf := captureLogger(slog.LevelInfo)
	eng.logger = logLogger

	rec := newBootAgentRecord("ollama")
	// bootAgent may still fail later for unrelated reasons (heavy deps not
	// wired in this unit harness); we only assert the log surface here.
	_ = eng.bootAgent(ctx, rec)

	records := parseLogRecords(t, buf)

	// No empty-partner warning: partner IS "ollama".
	assert.Nil(t, findRecord(records, "langchain agent config has empty partner; boot will fail unless partner is set "+
		"(agent may have been created by an older binary that did not write the \"partner\" key)"),
		"must not warn about empty partner when partner is set")

	// No credential-error record: resolver returned ("", baseURL, nil).
	assert.Nil(t, findRecord(records, "resolve provider credentials failed; aborting agent boot "+
		"(decryption failure or DB error while reading provider_configs)"),
		"keyless resolution (no err) must not be reported as a credential error")
}
