package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// --- DSN_40 §5: MCP service assembly ---

// McpSecretsCodec encrypts/decrypts the env & headers blobs of mcp_services
// rows at rest. It reuses the global encryption_keys pair (the provider
// api_key mechanism): when no key pair exists yet it degrades to plaintext
// with a warning rather than blocking service creation; DecryptBlob accepts
// both forms so rows written before a key pair existed keep loading.
type McpSecretsCodec struct {
	keyRepo *repository.EncryptionKeyRepo
	logger  *slog.Logger
}

// NewMcpSecretsCodec builds a codec over the global key repo.
func NewMcpSecretsCodec(keyRepo *repository.EncryptionKeyRepo) *McpSecretsCodec {
	return &McpSecretsCodec{
		keyRepo: keyRepo,
		logger:  slog.With("component", "mcp_secrets_codec"),
	}
}

// EncryptBlob serializes m (stable JSON) and encrypts it. Empty/nil maps
// return "" (not configured). Missing key pair → plaintext JSON + warn.
func (c *McpSecretsCodec) EncryptBlob(ctx context.Context, m map[string]string) (string, error) {
	if len(m) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("marshal secrets: %w", err)
	}
	key, err := c.keyRepo.Get(ctx)
	if err != nil {
		c.logger.Warn("no global encryption key; storing MCP secrets plaintext",
			"error", err)
		return string(raw), nil
	}
	return crypto.Encrypt(key.PublicKey, string(raw))
}

// DecryptBlob reverses EncryptBlob for both encrypted and legacy plaintext
// rows. "" returns nil.
func (c *McpSecretsCodec) DecryptBlob(blob string) map[string]string {
	if blob == "" {
		return nil
	}
	key, err := c.keyRepo.Get(context.Background())
	if err == nil {
		if plain, err := crypto.Decrypt(key.PrivateKey, blob); err == nil {
			var m map[string]string
			if json.Unmarshal([]byte(plain), &m) == nil {
				return m
			}
		}
	}
	// Plaintext fallback (rows written without a key pair).
	var m map[string]string
	if json.Unmarshal([]byte(blob), &m) == nil {
		return m
	}
	return nil
}

// ResolveAgentMcp computes the agent's effective MCP service set (DSN_40
// §4.2): allow_all (nil/true) → every enabled service; explicit false → the
// whitelist intersected with existing enabled services (dangling names are
// tolerated). Secrets are decrypted; the result feeds opts.MCPServers, which
// only the claude provider consumes.
func (e *Engine) ResolveAgentMcp(ctx context.Context, agentID string) ([]provider.MCPServerSpec, error) {
	if e.McpServiceRepo == nil {
		return nil, nil
	}
	ag, err := e.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("resolve agent mcp: get agent %s: %w", agentID, err)
	}
	var cfg struct {
		MCPServices []string `json:"mcp_services"`
		AllowAllMCP *bool    `json:"allow_all_mcp"`
	}
	if ag.Config != "" {
		_ = json.Unmarshal([]byte(ag.Config), &cfg)
	}

	rows, err := e.McpServiceRepo.ListByCorpID(ctx, e.corpID, true)
	if err != nil {
		return nil, fmt.Errorf("resolve agent mcp: list services: %w", err)
	}

	allowAll := cfg.AllowAllMCP == nil || *cfg.AllowAllMCP
	whitelist := make(map[string]bool, len(cfg.MCPServices))
	for _, n := range cfg.MCPServices {
		whitelist[n] = true
	}

	codec := NewMcpSecretsCodec(e.EncryptionKeyRepo)
	var specs []provider.MCPServerSpec
	for _, row := range rows {
		if !allowAll && !whitelist[row.Name] {
			continue
		}
		var args []string
		_ = json.Unmarshal([]byte(row.ArgsJSON), &args)
		specs = append(specs, provider.MCPServerSpec{
			Name:      row.Name,
			Transport: row.Transport,
			Command:   row.Command,
			Args:      args,
			Env:       codec.DecryptBlob(row.EnvBlob),
			URL:       row.URL,
			Headers:   codec.DecryptBlob(row.HeadersBlob),
		})
	}
	return specs, nil
}

// agentUsesMcpService reports whether the agent's effective set includes the
// named service (allow-all agents count as users of every enabled service).
// mcpRebootCandidate reports whether the agent's provider mounts external
// MCP services: claude via the vendored SDK, langchain via the partners/mcp
// adapter (DSN_42 W1). Only these providers need a reboot on service CRUD.
func mcpRebootCandidate(ag *repository.Agent) bool {
	return ag.Provider == "claude" || ag.Provider == "langchain"
}

func agentUsesMcpService(cfgBytes, serviceName string, serviceEnabled bool) bool {
	var cfg struct {
		MCPServices []string `json:"mcp_services"`
		AllowAllMCP *bool    `json:"allow_all_mcp"`
	}
	if cfgBytes != "" {
		_ = json.Unmarshal([]byte(cfgBytes), &cfg)
	}
	if cfg.AllowAllMCP == nil || *cfg.AllowAllMCP {
		return serviceEnabled
	}
	for _, n := range cfg.MCPServices {
		if n == serviceName {
			return true
		}
	}
	return false
}

// RebootAgentsAffectedByMcpChange re-boots every agent whose effective MCP
// set may have changed: claude-provider agents that either allow all or
// explicitly list serviceName (DSN_40 §5). Failures are logged per agent.
func (e *Engine) RebootAgentsAffectedByMcpChange(ctx context.Context, serviceName string, serviceEnabled bool) {
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		e.logger.Warn("reboot affected agents: list agents failed", "error", err)
		return
	}
	for _, ag := range agents {
		if !mcpRebootCandidate(ag) {
			continue
		}
		if !agentUsesMcpService(ag.Config, serviceName, serviceEnabled) {
			continue
		}
		if err := e.RebootAgent(ctx, ag.ID); err != nil {
			e.logger.Warn("reboot agent after mcp change failed", "agent", ag.Name, "error", err)
		}
	}
}

// PruneMcpServiceFromAgents removes a deleted service's name from every
// agent's mcp_services whitelist so no dangling references linger (DSN_40 §5).
func (e *Engine) PruneMcpServiceFromAgents(ctx context.Context, name string) {
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		e.logger.Warn("prune mcp service: list agents failed", "error", err)
		return
	}
	for _, ag := range agents {
		var cfg map[string]any
		if ag.Config == "" || json.Unmarshal([]byte(ag.Config), &cfg) != nil {
			continue
		}
		raw, ok := cfg["mcp_services"].([]any)
		if !ok {
			continue
		}
		kept := raw[:0]
		changed := false
		for _, v := range raw {
			if s, _ := v.(string); s == name {
				changed = true
				continue
			}
			kept = append(kept, v)
		}
		if !changed {
			continue
		}
		if len(kept) == 0 {
			delete(cfg, "mcp_services")
		} else {
			cfg["mcp_services"] = kept
		}
		out, err := json.Marshal(cfg)
		if err != nil {
			continue
		}
		ag.Config = string(out)
		if err := e.OrgManager.UpdateAgent(ctx, ag); err != nil {
			e.logger.Warn("prune mcp service from agent failed", "agent", ag.Name, "error", err)
		}
	}
}

// CountMcpServiceUsage returns, per service name, how many agents' effective
// sets include it (allow-all agents count). Powers used_by_count (DSN_40 §6).
func (e *Engine) CountMcpServiceUsage(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	if e.McpServiceRepo == nil {
		return out, nil
	}
	rows, err := e.McpServiceRepo.ListByCorpID(ctx, e.corpID, false)
	if err != nil {
		return nil, err
	}
	enabled := map[string]bool{}
	for _, r := range rows {
		enabled[r.Name] = r.Enabled
	}
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	// Deterministic order for tests; usage counting itself is order-free.
	names := make([]string, 0, len(enabled))
	for name := range enabled {
		names = append(names, name)
	}
	for i := range len(names) {
		for j := i + 1; j < len(names); j++ {
			if names[j] < names[i] {
				names[i], names[j] = names[j], names[i]
			}
		}
	}
	for _, name := range names {
		for _, ag := range agents {
			if agentUsesMcpService(ag.Config, name, enabled[name]) {
				out[name]++
			}
		}
	}
	return out, nil
}
