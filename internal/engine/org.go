package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// OrgManager manages the organizational hierarchy: departments, agents, and reporting relationships.
type OrgManager struct {
	agentRepo *repository.AgentRepo
	deptRepo  *repository.DeptRepo
	corpID    string
	eventBus  *EventBus
	logger    *slog.Logger
}

// NewOrgManager creates a new OrgManager.
func NewOrgManager(
	agentRepo *repository.AgentRepo,
	deptRepo *repository.DeptRepo,
	corpID string,
	eventBus *EventBus,
) *OrgManager {
	return &OrgManager{
		agentRepo: agentRepo,
		deptRepo:  deptRepo,
		corpID:    corpID,
		eventBus:  eventBus,
		logger:    slog.With("component", "org_manager"),
	}
}

// OrgNode represents a node in the organizational tree.
type OrgNode struct {
	Agent    *repository.Agent `json:"agent"`
	Children []*OrgNode        `json:"children,omitempty"`
}

// HireRequest contains the information needed to hire a new agent.
type HireRequest struct {
	Name     string
	Role     string
	Level    string
	DeptName string
	Provider string
	Model    string
	// Partner is only meaningful for langchain agents; when non-nil it is stored
	// in the agent's config JSON under the "partner" key so bootAgent can select
	// the matching partner config. Pointer so nil (unset) is distinguishable
	// from an empty string.
	Partner *string
	// ProviderProfile (DSN_47 §9.2) is stored in the agent's config JSON
	// under "provider_profile" so bootAgent resolves credentials by exact
	// provider-config name. Pointer so nil (unset) is distinguishable from
	// an empty string. Existence is not validated here — boot fails fast.
	ProviderProfile *string
	ReportsTo       string // Agent ID
	Persona         string
	Temperament     string
	DeptID          string // Resolved department ID
	ToolMode        string
}

// HireAgent creates a new agent in the organization.
func (m *OrgManager) HireAgent(ctx context.Context, req HireRequest) (*repository.Agent, error) {
	// Resolve department
	deptID := req.DeptID
	if deptID == "" && req.DeptName != "" {
		dept, err := m.deptRepo.FindByName(ctx, m.corpID, req.DeptName)
		if err != nil {
			return nil, fmt.Errorf("department not found: %s", req.DeptName)
		}
		deptID = dept.ID
	}

	// Build agent config JSON
	toolMode := req.ToolMode
	if toolMode == "" {
		toolMode = config.ToolModeRestricted
	}
	agentCfg := config.AgentConfig{
		Name:     req.Name,
		Role:     req.Role,
		Level:    req.Level,
		Provider: req.Provider,
		Model:    req.Model,
		Personality: config.PersonalityConfig{
			Persona:     req.Persona,
			Temperament: req.Temperament,
		},
		ToolMode: toolMode,
	}
	cfgJSON, _ := json.Marshal(agentCfg)

	// Partner is stored in the config JSON under the "partner" key (mirroring
	// agentConfigJSON / UpdateAgentSettings) so bootAgent can read it back.
	// config.AgentConfig has no Partner field, so we splice it in here when set.
	if req.Partner != nil {
		partner := strings.TrimSpace(*req.Partner)
		if partner != "" {
			switch partner {
			case "anthropic", "openai", "ollama", "gemini":
			default:
				return nil, fmt.Errorf("create agent: partner must be one of: anthropic, openai, ollama, gemini")
			}
		}
		var raw map[string]any
		if json.Unmarshal(cfgJSON, &raw) == nil {
			raw["partner"] = partner
			cfgJSON, _ = json.Marshal(raw)
		}
	}

	// provider_profile (DSN_47 §9.2) is likewise spliced into the config JSON.
	// The create path is deliberately lenient — no existence check here; boot
	// resolves it by exact name and fails fast on a missing/disabled profile
	// (AC-11), which surfaces a clear error instead of silently booting with
	// env credentials.
	if req.ProviderProfile != nil {
		profile := strings.TrimSpace(*req.ProviderProfile)
		var raw map[string]any
		if json.Unmarshal(cfgJSON, &raw) == nil {
			if profile != "" {
				raw["provider_profile"] = profile
			} else {
				delete(raw, "provider_profile")
			}
			cfgJSON, _ = json.Marshal(raw)
		}
	}

	ag := &repository.Agent{
		CorpID:   m.corpID,
		DeptID:   deptID,
		Name:     req.Name,
		Role:     req.Role,
		Level:    req.Level,
		Provider: req.Provider,
		Model:    req.Model,
		Config:   string(cfgJSON),
		Status:   "idle",
	}
	if req.ReportsTo != "" {
		ag.ReportsTo = req.ReportsTo
	}

	if err := m.agentRepo.Create(ctx, ag); err != nil {
		return nil, fmt.Errorf("create agent: %w", err)
	}

	m.logger.Info("agent hired", "name", req.Name, "role", req.Role, "id", ag.ID)
	m.eventBus.Publish(Event{
		Type:    EventAgentHired,
		AgentID: ag.ID,
		Data:    ag,
	})
	return ag, nil
}

// FireAgent marks an agent as offline and archived.
func (m *OrgManager) FireAgent(ctx context.Context, agentID string) error {
	ag, err := m.agentRepo.GetByID(ctx, agentID)
	if err != nil {
		return fmt.Errorf("get agent: %w", err)
	}

	// Reassign subordinates to this agent's supervisor
	subs, err := m.agentRepo.ListSubordinates(ctx, agentID)
	if err != nil {
		return fmt.Errorf("list subordinates: %w", err)
	}
	for _, sub := range subs {
		sub.ReportsTo = ag.ReportsTo
		if err := m.agentRepo.Update(ctx, sub); err != nil {
			return fmt.Errorf("reassign subordinate %s: %w", sub.Name, err)
		}
	}

	// If this agent is a department head, clear it
	if ag.DeptID != "" {
		dept, err := m.deptRepo.GetByID(ctx, ag.DeptID)
		if err == nil && dept.HeadAgentID == agentID {
			m.deptRepo.UpdateHeadAgent(ctx, ag.DeptID, "")
		}
	}

	// Mark as offline
	if err := m.agentRepo.UpdateStatus(ctx, agentID, "offline"); err != nil {
		return fmt.Errorf("update status: %w", err)
	}

	m.logger.Info("agent fired", "name", ag.Name, "id", agentID)
	m.eventBus.Publish(Event{
		Type:    EventAgentFired,
		AgentID: agentID,
		Data:    ag,
	})
	return nil
}

// PromoteAgent changes an agent's level and optionally role.
func (m *OrgManager) PromoteAgent(ctx context.Context, agentID string, newLevel agent.OrgLevel, newRole string) error {
	ag, err := m.agentRepo.GetByID(ctx, agentID)
	if err != nil {
		return fmt.Errorf("get agent: %w", err)
	}

	oldLevel := ag.Level
	ag.Level = string(newLevel)
	if newRole != "" {
		ag.Role = newRole
	}

	if err := m.agentRepo.Update(ctx, ag); err != nil {
		return fmt.Errorf("update agent: %w", err)
	}

	m.logger.Info("agent promoted", "name", ag.Name, "from", oldLevel, "to", string(newLevel))
	m.eventBus.Publish(Event{
		Type:    EventAgentPromoted,
		AgentID: agentID,
		Data:    map[string]string{"from": oldLevel, "to": string(newLevel)},
	})
	return nil
}

// ReassignAgent moves an agent to a different department or supervisor.
func (m *OrgManager) ReassignAgent(ctx context.Context, agentID, newDeptID, newReportsTo string) error {
	ag, err := m.agentRepo.GetByID(ctx, agentID)
	if err != nil {
		return fmt.Errorf("get agent: %w", err)
	}

	if newDeptID != "" {
		ag.DeptID = newDeptID
	}
	if newReportsTo != "" {
		ag.ReportsTo = newReportsTo
	}

	if err := m.agentRepo.Update(ctx, ag); err != nil {
		return fmt.Errorf("update agent: %w", err)
	}

	m.logger.Info("agent reassigned", "name", ag.Name, "dept", newDeptID, "reports_to", newReportsTo)
	m.eventBus.Publish(Event{
		Type:    EventAgentReassigned,
		AgentID: agentID,
		Data:    ag,
	})
	return nil
}

// GetReportingChain returns the chain of supervisors from agent to top.
func (m *OrgManager) GetReportingChain(ctx context.Context, agentID string) ([]*repository.Agent, error) {
	var chain []*repository.Agent
	visited := make(map[string]bool)
	currentID := agentID

	for currentID != "" && !visited[currentID] {
		visited[currentID] = true
		ag, err := m.agentRepo.GetByID(ctx, currentID)
		if err != nil {
			break
		}
		chain = append(chain, ag)
		currentID = ag.ReportsTo
	}
	return chain, nil
}

// GetSubordinates returns all direct reports of an agent.
func (m *OrgManager) GetSubordinates(ctx context.Context, agentID string) ([]*repository.Agent, error) {
	return m.agentRepo.ListSubordinates(ctx, agentID)
}

// BuildOrgTree constructs the full organizational tree.
func (m *OrgManager) BuildOrgTree(ctx context.Context) ([]*OrgNode, error) {
	agents, err := m.agentRepo.ListByCorpID(ctx, m.corpID)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}

	// Build index by ID
	byID := make(map[string]*OrgNode, len(agents))
	for _, ag := range agents {
		byID[ag.ID] = &OrgNode{Agent: ag}
	}

	// Build tree
	var roots []*OrgNode
	for _, ag := range agents {
		node := byID[ag.ID]
		if ag.ReportsTo != "" {
			if parent, ok := byID[ag.ReportsTo]; ok {
				parent.Children = append(parent.Children, node)
				continue
			}
		}
		roots = append(roots, node)
	}
	return roots, nil
}

// RenderOrgTree returns a text representation of the org tree.
func RenderOrgTree(nodes []*OrgNode, indent string) string {
	var sb strings.Builder
	for i, node := range nodes {
		prefix := "├── "
		childIndent := indent + "│   "
		if i == len(nodes)-1 {
			prefix = "└── "
			childIndent = indent + "    "
		}
		sb.WriteString(fmt.Sprintf("%s%s%s (%s) [%s]\n", indent, prefix, node.Agent.Name, node.Agent.Role, node.Agent.Level))
		if len(node.Children) > 0 {
			sb.WriteString(RenderOrgTree(node.Children, childIndent))
		}
	}
	return sb.String()
}

// CreateDepartment creates a new department.
func (m *OrgManager) CreateDepartment(ctx context.Context, name, description string) (*repository.Department, error) {
	dept := &repository.Department{
		CorpID:      m.corpID,
		Name:        name,
		Description: description,
	}
	if err := m.deptRepo.Create(ctx, dept); err != nil {
		return nil, fmt.Errorf("create department: %w", err)
	}
	m.logger.Info("department created", "name", name, "id", dept.ID)
	return dept, nil
}

// SetDepartmentHead sets the head of a department.
func (m *OrgManager) SetDepartmentHead(ctx context.Context, deptID, agentID string) error {
	return m.deptRepo.UpdateHeadAgent(ctx, deptID, agentID)
}

// SetCorpID updates the active corp ID.
func (m *OrgManager) SetCorpID(id string) {
	m.corpID = id
}

// --- Thin repo wrappers for converging AgentRepo/DeptRepo access ---

// GetAgent returns an agent by ID.
func (m *OrgManager) GetAgent(ctx context.Context, agentID string) (*repository.Agent, error) {
	return m.agentRepo.GetByID(ctx, agentID)
}

// ListAgents returns all agents in the current corp.
func (m *OrgManager) ListAgents(ctx context.Context) ([]*repository.Agent, error) {
	return m.agentRepo.ListByCorpID(ctx, m.corpID)
}

// ListAgentsByDept returns only the agents assigned to one department. Roster
// tools use this instead of ListAgents so a large corp never ships its whole
// headcount into a model context in one call.
func (m *OrgManager) ListAgentsByDept(ctx context.Context, deptID string) ([]*repository.Agent, error) {
	return m.agentRepo.FindByDepartment(ctx, deptID)
}

// UpdateAgent persists an agent record.
func (m *OrgManager) UpdateAgent(ctx context.Context, a *repository.Agent) error {
	return m.agentRepo.Update(ctx, a)
}

// SearchAgentByName searches agents by name substring.
func (m *OrgManager) SearchAgentByName(ctx context.Context, name string) ([]*repository.Agent, error) {
	return m.agentRepo.SearchByName(ctx, m.corpID, name)
}

// CreateAgent persists a new agent record.
func (m *OrgManager) CreateAgent(ctx context.Context, a *repository.Agent) error {
	return m.agentRepo.Create(ctx, a)
}

// ListDepts returns all departments in the current corp.
func (m *OrgManager) ListDepts(ctx context.Context) ([]*repository.Department, error) {
	return m.deptRepo.ListByCorpID(ctx, m.corpID)
}

// GetDept returns a department by ID.
func (m *OrgManager) GetDept(ctx context.Context, deptID string) (*repository.Department, error) {
	return m.deptRepo.GetByID(ctx, deptID)
}

// CreateDept persists a new department record.
func (m *OrgManager) CreateDept(ctx context.Context, dept *repository.Department) error {
	return m.deptRepo.Create(ctx, dept)
}

// UpdateAgentStatus updates only the status field of an agent.
func (m *OrgManager) UpdateAgentStatus(ctx context.Context, agentID, status string) error {
	return m.agentRepo.UpdateStatus(ctx, agentID, status)
}

// FindAgentByName returns an agent by exact name match.
func (m *OrgManager) FindAgentByName(ctx context.Context, name string) (*repository.Agent, error) {
	return m.agentRepo.FindByName(ctx, m.corpID, name)
}
