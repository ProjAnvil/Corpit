package engine_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedMcpService inserts an mcp_services row directly via the repo.
func seedMcpService(t *testing.T, eng *engine.Engine, name, transport string, enabled bool) {
	t.Helper()
	row := &repository.McpServiceRow{
		CorpID: eng.CorpID(), Name: name, Transport: transport,
		ArgsJSON: "[]", Enabled: enabled,
	}
	switch transport {
	case "stdio":
		row.Command = "npx"
		row.ArgsJSON = `["-y","` + name + `"]`
	default:
		row.URL = "https://" + name + ".example"
	}
	require.NoError(t, eng.McpServiceRepo.Create(context.Background(), row))
}

func setAgentMcpConfig(t *testing.T, eng *engine.Engine, name string, services []string, allowAll *bool) {
	t.Helper()
	ctx := context.Background()
	ag := agentByName(t, eng, name)
	var cfg map[string]any
	require.NoError(t, json.Unmarshal([]byte(ag.Config), &cfg))
	if services != nil {
		cfg["mcp_services"] = services
	}
	if allowAll != nil {
		cfg["allow_all_mcp"] = *allowAll
	}
	out, err := json.Marshal(cfg)
	require.NoError(t, err)
	ag.Config = string(out)
	require.NoError(t, eng.OrgManager.UpdateAgent(ctx, ag))
}

func TestResolveAgentMcp_DefaultAllowAll(t *testing.T) {
	eng := startSeededEngine(t)
	ctx := context.Background()
	seedMcpService(t, eng, "github", "stdio", true)
	seedMcpService(t, eng, "hub", "http", true)
	seedMcpService(t, eng, "off-svc", "stdio", false) // disabled → excluded

	specs, err := eng.ResolveAgentMcp(ctx, agentByName(t, eng, "Diana Zhang").ID)
	require.NoError(t, err)
	names := []string{}
	for _, s := range specs {
		names = append(names, s.Name)
	}
	assert.ElementsMatch(t, []string{"github", "hub"}, names,
		"default (absent allow_all_mcp) must mean all ENABLED services")

	// stdio spec carries command/args.
	for _, s := range specs {
		if s.Name == "github" {
			assert.Equal(t, "npx", s.Command)
			assert.Equal(t, []string{"-y", "github"}, s.Args)
		}
	}
}

func TestResolveAgentMcp_Whitelist(t *testing.T) {
	eng := startSeededEngine(t)
	ctx := context.Background()
	seedMcpService(t, eng, "github", "stdio", true)
	seedMcpService(t, eng, "hub", "http", true)
	off := false
	setAgentMcpConfig(t, eng, "Diana Zhang", []string{"hub", "ghost"}, &off)

	specs, err := eng.ResolveAgentMcp(ctx, agentByName(t, eng, "Diana Zhang").ID)
	require.NoError(t, err)
	require.Len(t, specs, 1)
	assert.Equal(t, "hub", specs[0].Name, "whitelist mode: only listed existing services; ghost tolerated")
	assert.Equal(t, "https://hub.example", specs[0].URL)
}

func TestMcpSecretsCodec_Roundtrip(t *testing.T) {
	eng, _ := newTestEngine(t)
	ctx := context.Background()
	codec := engine.NewMcpSecretsCodec(eng.EncryptionKeyRepo)

	// Without a key pair → plaintext JSON (still decryptable).
	blob, err := codec.EncryptBlob(ctx, map[string]string{"TOKEN": "x"})
	require.NoError(t, err)
	assert.Contains(t, blob, "TOKEN")
	assert.Equal(t, map[string]string{"TOKEN": "x"}, codec.DecryptBlob(blob))

	// Generate a key pair → ciphertext round-trips (real crypto covered by
	// the crypto package; here we only pin the no-key fallback + empty map).
	_ = eng.EncryptionKeyRepo.Create(ctx, &repository.EncryptionKey{
		PublicKey: "pub", PrivateKey: "priv", // placeholders; real crypto tested in crypto pkg
	})
	assert.Equal(t, "", mustEncryptEmpty(t, codec, ctx))
}

func mustEncryptEmpty(t *testing.T, c *engine.McpSecretsCodec, ctx context.Context) string {
	t.Helper()
	s, err := c.EncryptBlob(ctx, nil)
	require.NoError(t, err)
	return s
}

func TestPruneMcpServiceFromAgents(t *testing.T) {
	eng := startSeededEngine(t)
	ctx := context.Background()
	seedMcpService(t, eng, "github", "stdio", true)
	off := false
	setAgentMcpConfig(t, eng, "Diana Zhang", []string{"github", "hub"}, &off)

	eng.PruneMcpServiceFromAgents(ctx, "github")

	ag := agentByName(t, eng, "Diana Zhang")
	var cfg struct {
		MCPServices []string `json:"mcp_services"`
	}
	require.NoError(t, json.Unmarshal([]byte(ag.Config), &cfg))
	assert.Equal(t, []string{"hub"}, cfg.MCPServices, "pruned name must be removed, others kept")
}

func TestCountMcpServiceUsage(t *testing.T) {
	eng := startSeededEngine(t)
	ctx := context.Background()
	seedMcpService(t, eng, "github", "stdio", true)
	seedMcpService(t, eng, "hub", "http", true)
	off := false
	setAgentMcpConfig(t, eng, "Charlie Li", []string{"github"}, &off)
	// Diana/Alice/Bob default allow-all → count all enabled services.

	usage, err := eng.CountMcpServiceUsage(ctx)
	require.NoError(t, err)
	assert.Equal(t, 4, usage["github"], "3 allow-all agents + 1 whitelisted")
	assert.Equal(t, 3, usage["hub"], "3 allow-all agents only")
}
