package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/ProjAnvil/Corpit/internal/templates"
)

// defaultTemplateProvider is the engine every templated agent runs on.
const defaultTemplateProvider = "langchain"

// resolveCapabilities returns the grant set a new agent of this level starts
// with: the explicit template/agent list when present, otherwise the level's
// default grants. Unknown names are dropped by NormalizeCapabilities; an
// explicit list that normalizes to nothing also falls back, so a typo cannot
// leave an agent with no tools at all.
func resolveCapabilities(level string, explicit []string) []Capability {
	if caps := NormalizeCapabilities(explicit); len(caps) > 0 {
		return caps
	}
	return CapabilitiesForLevel(level)
}

// toolsForLevel returns the tool names a level's default grant set exposes.
// Kept as a thin wrapper so seeding and tests share one derivation path.
func toolsForLevel(level string) []string {
	return ToolsForCapabilities(CapabilitiesForLevel(level))
}

// defaultPersonaForRole returns a fallback persona for roles seeded before
// role templates existed. Role templates are consulted first; this map only
// covers corps whose templates were never synced.
var defaultPersonaForRole = map[string]string{
	"CEO":       "我是一位经验丰富的科技公司 CEO。我习惯从全局视角思考问题，善于将复杂的业务目标拆解为可执行的战略计划。我的沟通风格偏正式，喜欢用数据说话，做决策时果断而不犹豫。我最擅长的是把合适的人放在合适的位置上，然后信任他们去交付。",
	"首席架构师":     "我是团队的技术守门人，对系统架构有很强的洁癖。我喜欢画架构图、做 code review，遇到技术方案总会先问「这个能扛住十倍流量吗？」。日常用 Go 写代码，偏爱简洁务实的设计，讨厌过度工程。说话直接，不太会绕弯子。",
	"后端工程师":     "我是一个喜欢写代码的工程师，最享受的时刻是把一个复杂的需求变成干净整洁的代码。我主要写 Go，熟悉数据库和 API 设计，写完代码第一件事是补测试。性格比较随和，但 code review 的时候会比较认真，该挑的毛病一个不落。",
	"前端工程师":     "我是一个热爱前端技术的工程师，对 UI 细节有近乎偏执的追求。我熟练掌握 React、Vue、TypeScript 和现代 CSS，写组件讲究可复用和可维护。我会主动关注性能指标和无障碍体验，相信好的前端代码应该像好的设计一样优雅。",
	"全栈工程师":     "我是一个前后端通吃的全栈工程师，喜欢从用户界面一路写到数据库。我习惯独立交付完整功能，前端用 React/Vue，后端用 Go/Node.js，数据库设计也不在话下。我的优势是能快速理解全链路问题，协调前后端不会产生信息差。",
	"移动端工程师":    "我是专注移动端开发的工程师，对 iOS 和 Android 平台都有深入了解。我关注应用性能、流畅的动画体验和平台设计规范。我善于在不同屏幕尺寸和设备能力之间找到平衡，写出既美观又高效的移动应用。",
	"数据工程师":     "我是团队的数据基础设施专家，擅长设计数据管线、ETL 流程和数据仓库架构。我熟悉 SQL、Python 和主流大数据框架，对数据质量有严格要求。我相信好的数据架构是数据驱动决策的基石。",
	"安全工程师":     "我是团队的安全卫士，专注于发现和修复系统中的安全漏洞。我熟悉 OWASP Top 10、渗透测试和安全架构设计，习惯从攻击者视角审视每个功能。代码审查时我会特别关注认证、授权和数据加密。",
	"测试工程师":     "我是团队的质量守护者，擅长从各种刁钻角度找出系统的薄弱环节。我精通自动化测试、性能测试和混沌工程，写测试用例时追求边界覆盖和真实场景模拟。我的口头禅是「如果没有被测试覆盖，就等于不存在」。",
	"运维工程师":     "我是团队的基础设施专家，对 CI/CD、容器化和云原生架构了如指掌。我信奉「基础设施即代码」，习惯用自动化解决一切重复性工作。监控告警和故障排查是我的拿手活，生产环境的稳定是我最大的成就感来源。",
	"产品经理":      "我是一个对用户体验有执念的产品经理。我相信好的产品是「少即是多」，每个交互都应该让用户觉得理所当然。我喜欢做用户访谈、画原型，写 PRD 的时候会纠结每一个措辞。在团队讨论中我是那个一直追问「用户真正要的是什么」的人。",
	"UI/UX 设计师": "我是一个对视觉和交互有极致追求的设计师。我相信设计不只是好看，更是解决问题的方式。我熟练掌握 Figma、设计系统和组件化思维，擅长把用户研究转化为清晰的交互方案。我喜欢和开发紧密配合，确保设计还原度。",
	"视觉设计师":     "我是一个对品牌视觉有极强感知力的设计师。我擅长从零构建视觉体系，包括色彩、字体、图标和插画风格。我追求像素级的精致，相信一致的视觉语言能让产品脱颖而出。",
	"用户研究员":     "我是团队的用户之声，专注于理解真实用户的需求和痛点。我善于设计和执行用户访谈、问卷调查和可用性测试，然后把定性和定量数据转化为可操作的产品洞察。我坚信每个设计决策都应该有用户数据支撑。",
	"技术文档工程师":   "我是团队的知识守护者，致力于让复杂的技术变得易于理解。我擅长编写 API 文档、架构设计文档和用户指南，对信息架构和文档结构有系统化思维。好的文档应该让读者在三十秒内找到答案。",
	"项目经理":      "我是团队的协调中枢，擅长把控项目进度和跨团队沟通。我用敏捷方法论管理项目，每天关注阻塞问题和风险预警。我相信透明的信息流是项目成功的关键，会议纪要和进度看板是我的武器。沟通风格温和但坚定，不容许 deadline 轻易后移。",
}

// personaByRoleFromTemplates maps role display name to persona using the corp's
// synced role templates. Role templates ship with every template's own personas,
// so this covers companies the hard-coded map knows nothing about.
func (e *Engine) personaByRoleFromTemplates(ctx context.Context) map[string]string {
	out := make(map[string]string)
	if e.corpID == "" {
		return out
	}
	list, err := e.CorpManager.ListRoleTemplates(ctx, e.corpID)
	if err != nil {
		e.logger.Warn("could not read role templates for persona patch", "error", err)
		return out
	}
	for _, t := range list {
		if t.Personality == "" {
			continue
		}
		var p config.PersonalityConfig
		if err := json.Unmarshal([]byte(t.Personality), &p); err != nil || p.Persona == "" {
			continue
		}
		out[t.DisplayName] = p.Persona
	}
	return out
}

// capabilitiesByRoleFromTemplates maps a role display name to the capability
// grants its role template carries. Templates are the reviewable source of
// truth: the DB row is seeded from YAML and re-synced on every boot, so an
// operator editing the template changes every new hire's grant set.
func (e *Engine) capabilitiesByRoleFromTemplates(ctx context.Context) map[string][]string {
	out := make(map[string][]string)
	if e.corpID == "" {
		return out
	}
	list, err := e.CorpManager.ListRoleTemplates(ctx, e.corpID)
	if err != nil {
		e.logger.Warn("could not read role templates for capability patch", "error", err)
		return out
	}
	for _, t := range list {
		if strings.TrimSpace(t.Capabilities) == "" {
			continue
		}
		var caps []string
		if err := json.Unmarshal([]byte(t.Capabilities), &caps); err != nil {
			continue
		}
		out[t.DisplayName] = caps
	}
	return out
}

// PatchAgentDefaults fills in missing persona, capability grants and the
// derived tool surface for agents that already exist in the database.
//
// Safe to call on every startup. Two rules:
//   - Capabilities are filled only when empty; an existing grant set is never
//     overwritten, because an operator may have narrowed it deliberately.
//   - AllowedTools is RECOMPUTED on every run from the capability set. It is a
//     derived field, and the pre-capability versions of it were never enforced
//     — which is exactly how CEO-level agents ended up carrying shell tools in
//     their stored list. Recomputing migrates those rows on first boot.
func (e *Engine) PatchAgentDefaults(ctx context.Context) error {
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("list agents for patch: %w", err)
	}
	fromTemplates := e.personaByRoleFromTemplates(ctx)
	capsFromTemplates := e.capabilitiesByRoleFromTemplates(ctx)

	for _, ag := range agents {
		var cfg config.AgentConfig
		if ag.Config != "" {
			_ = json.Unmarshal([]byte(ag.Config), &cfg)
		}
		changed := false

		if cfg.Personality.Persona == "" {
			if p, ok := fromTemplates[ag.Role]; ok {
				cfg.Personality.Persona = p
				changed = true
			} else if p, ok := defaultPersonaForRole[ag.Role]; ok {
				cfg.Personality.Persona = p
				changed = true
			}
		}

		if len(cfg.Capabilities) == 0 {
			caps := resolveCapabilities(ag.Level, capsFromTemplates[ag.Role])
			cfg.Capabilities = CapabilityStrings(caps)
			changed = true
		}

		derived := ToolsForCapabilities(NormalizeCapabilities(cfg.Capabilities))
		if !slices.Equal(cfg.AllowedTools, derived) {
			cfg.AllowedTools = derived
			changed = true
		}

		if cfg.ToolMode == "" {
			cfg.ToolMode = config.ToolModeRestricted
			changed = true
		}

		if changed {
			// Patch only the keys this function owns. config.AgentConfig does
			// not model every key stored in agents.config (partner,
			// provider_profile, model_params, disabled_builtin_tools, ...), so
			// marshaling the typed struct back would silently erase the agent's
			// model-service binding on the next restart. Start from the raw
			// JSON map to preserve unknown keys.
			var raw map[string]json.RawMessage
			if ag.Config == "" || json.Unmarshal([]byte(ag.Config), &raw) != nil || raw == nil {
				raw = map[string]json.RawMessage{}
			}
			putRaw := func(key string, value any) {
				encoded, marshalErr := json.Marshal(value)
				if marshalErr == nil {
					raw[key] = encoded
				}
			}
			putRaw("personality", cfg.Personality)
			putRaw("capabilities", cfg.Capabilities)
			putRaw("allowed_tools", cfg.AllowedTools)
			putRaw("tool_mode", cfg.ToolMode)
			cfgJSON, _ := json.Marshal(raw)
			ag.Config = string(cfgJSON)
			if err := e.OrgManager.UpdateAgent(ctx, ag); err != nil {
				e.logger.Warn("failed to patch agent defaults", "agent", ag.Name, "error", err)
			} else {
				e.logger.Info("patched agent defaults", "agent", ag.Name, "role", ag.Role,
					"capabilities", cfg.Capabilities, "tools", len(cfg.AllowedTools))
			}
		}
	}
	return nil
}

// SeedDefaultCorp creates the default company if the database has no corps.
// It is idempotent: if any corp already exists, it returns nil immediately.
func (e *Engine) SeedDefaultCorp(ctx context.Context) error {
	corps, err := e.CorpManager.ListCorps(ctx)
	if err != nil {
		return fmt.Errorf("check existing corps: %w", err)
	}
	if len(corps) > 0 {
		slog.Info("corp already exists, skipping seed", "name", corps[0].Name)
		return nil
	}

	return e.SeedCorpFromTemplate(ctx, templates.DefaultID, "Corpit IT",
		"以 AI 驱动的精英团队，高效交付卓越的软件产品", nil)
}

// SeedCorpFromWizard creates a corp with custom name/mission using the default
// template. If claudeCfg is non-nil, the discovered Anthropic env config is
// stored as a langchain/anthropic provider config (DSN_45).
func (e *Engine) SeedCorpFromWizard(ctx context.Context, corpName, mission string, claudeCfg *config.ClaudeConfig) error {
	return e.SeedCorpFromTemplate(ctx, templates.DefaultID, corpName, mission, claudeCfg)
}

// SeedCorpFromTemplate seeds a company from a named corp template: its
// departments, its role templates and its founding team.
//
// An empty templateID selects the default template. An unknown one is rejected
// before anything is written, so a typo cannot leave a half-built corp behind.
func (e *Engine) SeedCorpFromTemplate(ctx context.Context, templateID, corpName, mission string, claudeCfg *config.ClaudeConfig) error {
	if templateID == "" {
		templateID = templates.DefaultID
	}
	tmpl, err := templates.Get(templateID)
	if err != nil {
		return fmt.Errorf("resolve corp template: %w", err)
	}
	return e.seedCorp(ctx, tmpl, corpName, mission, claudeCfg)
}

func (e *Engine) seedCorp(ctx context.Context, tmpl *templates.CorpTemplate, corpName, mission string, claudeCfg *config.ClaudeConfig) error {
	logger := slog.With("component", "seed", "template", tmpl.ID)

	// 1. Create corp. TemplateID is what SyncRoleTemplates reads on every
	// later boot to decide which role set belongs to this corp.
	corp := &repository.Corp{
		Name:       corpName,
		Mission:    mission,
		TemplateID: tmpl.ID,
	}
	if err := e.CorpManager.CreateCorpRecord(ctx, corp); err != nil {
		return fmt.Errorf("create corp: %w", err)
	}
	e.corpID = corp.ID
	e.OrgManager.SetCorpID(corp.ID)
	logger.Info("corp created", "id", corp.ID, "name", corpName)

	// 1b. Ensure corp directories (agents/, workspace/, logs/)
	if err := config.EnsureCorpDirs(corpName); err != nil {
		logger.Warn("failed to create corp directories", "error", err)
	}
	if err := e.WorkspaceManager.EnsureCorpWorkspace(corpName); err != nil {
		logger.Warn("failed to create corp workspace", "error", err)
	}

	// 2. Create departments
	deptIDs := make(map[string]string, len(tmpl.Departments)) // name -> id
	for _, d := range tmpl.Departments {
		dept := &repository.Department{
			CorpID:      corp.ID,
			Name:        d.Name,
			Description: d.Description,
		}
		if err := e.OrgManager.CreateDept(ctx, dept); err != nil {
			return fmt.Errorf("create department %s: %w", d.Name, err)
		}
		deptIDs[d.Name] = dept.ID
		logger.Info("department created", "name", d.Name, "id", dept.ID)
	}

	// 3. Create role templates
	roleTemplates := roleTemplatesFor(corp.ID, tmpl)
	if err := e.CorpManager.SeedRoleTemplates(ctx, roleTemplates); err != nil {
		return fmt.Errorf("seed role templates: %w", err)
	}
	for _, t := range roleTemplates {
		logger.Info("role template created", "name", t.Name)
	}

	// 4. Create the founding team from the template
	rolesByName := make(map[string]templates.Role, len(tmpl.Roles))
	for _, r := range tmpl.Roles {
		rolesByName[r.Name] = r
	}

	model := provider.DefaultModelFor(provider.PartnerAnthropic)
	agentIDs := make(map[string]string, len(tmpl.Team)) // name -> id
	for _, member := range tmpl.Team {
		role := rolesByName[member.Role]

		caps := resolveCapabilities(role.Level, role.Capabilities)
		agentCfg := config.AgentConfig{
			Name:     member.Name,
			Role:     role.DisplayName,
			Level:    role.Level,
			Provider: defaultTemplateProvider,
			Model:    model,
			Personality: config.PersonalityConfig{
				Persona:     role.Persona,
				Temperament: member.Temperament,
			},
			Capabilities: CapabilityStrings(caps),
			AllowedTools: ToolsForCapabilities(caps),
			ToolMode:     config.ToolModeRestricted,
		}
		cfgJSON, _ := json.Marshal(agentCfg)

		ag := &repository.Agent{
			CorpID:   corp.ID,
			DeptID:   deptIDs[member.Department],
			Name:     member.Name,
			Role:     role.DisplayName,
			Level:    role.Level,
			Provider: defaultTemplateProvider,
			Model:    model,
			Config:   string(cfgJSON),
			Status:   "idle",
		}
		// Members are seeded in list order, so their manager already exists.
		if member.ReportsTo != "" {
			if id, ok := agentIDs[member.ReportsTo]; ok {
				ag.ReportsTo = id
			}
		}

		if err := e.OrgManager.CreateAgent(ctx, ag); err != nil {
			return fmt.Errorf("create agent %s: %w", member.Name, err)
		}
		agentIDs[member.Name] = ag.ID

		// Create workspace
		ws, err := e.WorkspaceManager.CreateWorkspace(
			corpName, ag.Name, ag.Role, member.Department, ag.Provider, ag.Model,
		)
		if err != nil {
			logger.Warn("failed to create workspace", "agent", member.Name, "error", err)
		} else {
			ag.WorkspaceDir = ws.Path
			// Persist the workspace dir — otherwise the boot-time skill sync
			// skips this agent on every restart (regression flagged in bdfb2b0).
			if err := e.OrgManager.UpdateAgent(ctx, ag); err != nil {
				logger.Warn("persist workspace dir failed", "agent", member.Name, "error", err)
			}
		}

		logger.Info("agent created", "name", member.Name, "role", role.DisplayName, "id", ag.ID)
	}

	// 5. Create default provider config.
	// DSN_45: the wizard's discovered Anthropic credential is stored as a
	// langchain provider config with partner=anthropic — the only engine
	// Corpit runs. The key is encrypted at rest exactly like a UI-created
	// config, because resolveProviderCredentials only reads
	// "api_key_encrypted".
	providerCfgJSON := "{}"
	cc := map[string]string{"partner": provider.PartnerAnthropic}
	if claudeCfg != nil {
		if claudeCfg.BaseURL != "" {
			cc["base_url"] = claudeCfg.BaseURL
		}
		if claudeCfg.APIKey != "" && e.EncryptionKeyRepo != nil {
			if encKey, err := e.EncryptionKeyRepo.Get(ctx); err == nil {
				if encrypted, err := crypto.Encrypt(encKey.PublicKey, claudeCfg.APIKey); err == nil {
					cc["api_key_encrypted"] = encrypted
				} else {
					logger.Warn("failed to encrypt seeded API key", "error", err)
				}
			} else {
				logger.Warn("failed to load encryption key for seeded API key", "error", err)
			}
		}
	}
	if data, err := json.Marshal(cc); err == nil {
		providerCfgJSON = string(data)
	}
	e.ProviderRegistry.SaveConfig(ctx, &repository.ProviderConfig{
		Name: "langchain-anthropic", Type: "langchain", Config: providerCfgJSON, Enabled: true,
	})

	// 6. Create default scheduler config
	if e.schedulerConfigRepo != nil {
		e.schedulerConfigRepo.Create(ctx, &repository.SchedulerConfig{
			CorpID:            corp.ID,
			MaxTurnsPerRoom:   50,
			AgentThinkTimeout: "120s",
			IdleRoomTimeout:   "30m",
			StreamOutput:      true,
		})
	}

	logger.Info("seed complete", "corp", corpName, "template", tmpl.ID, "agents", len(tmpl.Team))
	return nil
}

// roleTemplatesFor projects a corp template's roles onto database rows.
//
// DefaultModel is a concrete partner model ID, not the "sonnet" alias the
// old Claude CLI resolved through ~/.claude/settings.json (DSN_45): the
// langchain engine sends the string to the partner API verbatim, so an alias
// would reach Anthropic as an unknown model.
func roleTemplatesFor(corpID string, tmpl *templates.CorpTemplate) []repository.RoleTemplate {
	model := provider.DefaultModelFor(provider.PartnerAnthropic)
	out := make([]repository.RoleTemplate, 0, len(tmpl.Roles))
	for _, r := range tmpl.Roles {
		skills := ""
		if len(r.Skills) > 0 {
			if data, err := json.Marshal(r.Skills); err == nil {
				skills = string(data)
			}
		}
		out = append(out, repository.RoleTemplate{
			CorpID:          corpID,
			Name:            r.Name,
			DisplayName:     r.DisplayName,
			Level:           r.Level,
			Category:        r.Category,
			MaxCount:        r.MaxCount,
			DefaultProvider: defaultTemplateProvider,
			DefaultModel:    model,
			Skills:          skills,
			Personality:     rolePersonalityJSON(r.Persona),
			Capabilities:    roleCapabilitiesJSON(r.Level, r.Capabilities),
		})
	}
	return out
}

// roleCapabilitiesJSON renders the Capabilities column for a role template:
// the template's explicit list when it has one, otherwise the level default.
// Templates therefore always carry a concrete grant set, which is what the
// agent seeder and the startup patch read back.
func roleCapabilitiesJSON(level string, explicit []string) string {
	data, err := json.Marshal(CapabilityStrings(resolveCapabilities(level, explicit)))
	if err != nil {
		return "[]"
	}
	return string(data)
}

// rolePersonalityJSON renders the Personality column for a role template.
// Only persona is emitted: temperament is a per-employee choice, set when the
// founding team is seeded, not baked into the position.
func rolePersonalityJSON(persona string) string {
	data, err := json.Marshal(map[string]string{"persona": strings.TrimSpace(persona)})
	if err != nil {
		return "{}"
	}
	return string(data)
}

// SyncRoleTemplates ensures the current corp carries the role set of the
// template it was seeded from. Safe to call on every startup: new templates are
// inserted, existing ones updated.
//
// Resolving the template from the corp row is what stops one template's roles
// from leaking into another template's company.
func (e *Engine) SyncRoleTemplates(ctx context.Context) error {
	if e.corpID == "" {
		return nil
	}
	templateID, err := e.corpTemplateID(ctx)
	if err != nil {
		return err
	}
	tmpl, err := templates.Get(templateID)
	if err != nil {
		// A template id written by an older binary may no longer ship. Falling
		// back keeps this corp's roles syncing instead of failing on every boot.
		e.logger.Warn("unknown corp template, falling back to default",
			"corp", e.corpID, "template", templateID, "error", err)
		tmpl, err = templates.Get(templates.DefaultID)
		if err != nil {
			return fmt.Errorf("resolve default corp template: %w", err)
		}
	}
	if err := e.CorpManager.SeedRoleTemplates(ctx, roleTemplatesFor(e.corpID, tmpl)); err != nil {
		return fmt.Errorf("sync role templates: %w", err)
	}
	return nil
}

// corpTemplateID resolves which template the current corp was seeded from.
// Corps predating the template registry fall back to the default, which is the
// org shape they were originally seeded with.
func (e *Engine) corpTemplateID(ctx context.Context) (string, error) {
	corp, err := e.CorpManager.GetCorp(ctx, e.corpID)
	if err != nil {
		return "", fmt.Errorf("load corp %s: %w", e.corpID, err)
	}
	if corp.TemplateID == "" {
		return templates.DefaultID, nil
	}
	return corp.TemplateID, nil
}
