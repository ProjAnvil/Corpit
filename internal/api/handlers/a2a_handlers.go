package handlers

import (
	"sort"

	"github.com/gofiber/fiber/v3"

	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/mcp"
)

const (
	// agentCardProtocolVersion is fixed by DSN_55 §4.4 (A2A discovery only).
	agentCardProtocolVersion = "1.0"
	// agentCardVersion is the released Corpit app version (CHANGELOG [0.3.3]).
	// It is not the MCP component version in internal/mcp/server.go: those two
	// describe different things and intentionally differ. The repo exposes no
	// build-time version, so this constant is pinned by TestAgentCardStructure.
	agentCardVersion             = "0.3.3"
	agentCardFallbackName        = "Corpit"
	agentCardFallbackDescription = "Corpit AI company runtime (read-only A2A Agent Card)"
)

// AgentCard is the read-only A2A discovery document for the running corp.
// It advertises capabilities and skills only: task delegation, signed cards,
// and multi-tenancy are out of scope (DSN_55 §4.4).
type AgentCard struct {
	Name            string                `json:"name"`
	Description     string                `json:"description"`
	URL             string                `json:"url"`
	Version         string                `json:"version"`
	ProtocolVersion string                `json:"protocolVersion"`
	Capabilities    AgentCardCapabilities `json:"capabilities"`
	Skills          []AgentCardSkill      `json:"skills"`
	// Explicit empty map: no scheme is declared this round (DSN_55 §4.4).
	SecuritySchemes map[string]AgentCardSecurityScheme `json:"securitySchemes"`
}

// AgentCardCapabilities declares the optional A2A protocol features. The zero
// value is deliberate: no streaming, no push notifications, no task state
// history, because no message/send or Task/Artifact mapping exists.
type AgentCardCapabilities struct {
	Streaming              bool `json:"streaming"`
	PushNotifications      bool `json:"pushNotifications"`
	StateTransitionHistory bool `json:"stateTransitionHistory"`
}

// AgentCardSkill describes one advertised capability-owned MCP tool.
type AgentCardSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

// AgentCardSecurityScheme is the shape of a declared A2A auth scheme. No
// scheme is declared yet, so the card exposes an explicit empty map.
type AgentCardSecurityScheme struct {
	Type string `json:"type"`
}

// NewAgentCardHandler returns a GET-only handler serving the Agent Card.
// Skills are derived on each request from the live MCP tool registry, so a
// card never advertises a tool that is no longer registered.
func NewAgentCardHandler(eng *engine.Engine, mcpSrv *mcp.Server) fiber.Handler {
	return func(c fiber.Ctx) error {
		return c.JSON(buildAgentCard(c, eng, mcpSrv))
	}
}

func buildAgentCard(c fiber.Ctx, eng *engine.Engine, mcpSrv *mcp.Server) AgentCard {
	name, description := agentCardFallbackName, agentCardFallbackDescription
	if eng != nil && eng.CorpManager != nil {
		if corpID := eng.CorpID(); corpID != "" {
			// Best effort: a corp lookup failure must not break discovery.
			if corp, err := eng.CorpManager.GetCorp(c.Context(), corpID); err == nil && corp != nil {
				if corp.Name != "" {
					name = corp.Name
				}
				if corp.Mission != "" {
					description = corp.Mission
				}
			}
		}
	}
	return AgentCard{
		Name:        name,
		Description: description,
		// URL is derived from the request's Host header (c.BaseURL), so it
		// follows whichever address the caller used to reach this server. This
		// is acceptable for read-only discovery: there is no delegation
		// endpoint, no credentials in the card, and no signed card this round.
		URL:             c.BaseURL(),
		Version:         agentCardVersion,
		ProtocolVersion: agentCardProtocolVersion,
		Capabilities:    AgentCardCapabilities{},
		Skills:          agentCardSkills(mcpSrv),
		// Explicit empty, no security scheme or signed card is declared.
		SecuritySchemes: map[string]AgentCardSecurityScheme{},
	}
}

// agentCardSkills maps registered MCP tools to the capability that owns each
// one. A tool with no declared capability is skipped — the same fail-closed
// rule capability.go applies when granting tools to agents.
func agentCardSkills(mcpSrv *mcp.Server) []AgentCardSkill {
	skills := make([]AgentCardSkill, 0)
	if mcpSrv == nil {
		return skills
	}
	for _, tool := range mcpSrv.ListTools() {
		capability, ok := engine.CheckCapability(engine.AllCapabilities, tool.Name)
		if !ok {
			continue
		}
		skills = append(skills, AgentCardSkill{
			// The tool name is the stable identifier, so id and name coincide.
			ID:          tool.Name,
			Name:        tool.Name,
			Description: tool.Description,
			Tags:        []string{"mcp", string(capability)},
		})
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].ID < skills[j].ID })
	return skills
}
