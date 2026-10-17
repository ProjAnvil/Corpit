package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/crypto"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// defaultAgentTools are always available and cannot be removed.
var defaultAgentTools = []string{
	"corpit_whoami",
	"corpit_list_colleagues",
	"corpit_get_agent_status",
	"corpit_send_message",
	"corpit_get_messages",
	"corpit_list_rooms",
	"corpit_list_members",
	"corpit_invite_agent",
	"corpit_direct_message",
	"corpit_leave_room",
	"corpit_store_memory",
	"corpit_search_memory",
	"corpit_recall_memory",
	"corpit_list_my_tasks",
	"corpit_update_task_status",
}

// toolsForLevel returns the full list of tools an agent at the given level should have.
func toolsForLevel(level string) []string {
	base := make([]string, len(defaultAgentTools))
	copy(base, defaultAgentTools)
	switch level {
	case "CEO":
		return append(base,
			"corpit_create_room",
			"corpit_create_task",
			"corpit_create_subtask",
			"corpit_assign_task",
			"corpit_remove_member",
			"corpit_transition_phase",
		)
	case "VP":
		return append(base,
			"corpit_create_room",
			"corpit_create_task",
			"corpit_create_subtask",
			"corpit_assign_task",
			"corpit_remove_member",
			"corpit_transition_phase",
		)
	case "Manager":
		return append(base,
			"corpit_create_room",
			"corpit_create_task",
			"corpit_create_subtask",
			"corpit_transition_phase",
		)
	case "IC":
		return append(base,
			"corpit_create_subtask",
		)
	}
	return base
}

// defaultPersonaForRole returns a default persona string for common roles.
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

// PatchAgentDefaults fills in empty persona and allowed_tools for existing agents.
// This is safe to call on every startup — only agents with missing data are updated.
func (e *Engine) PatchAgentDefaults(ctx context.Context) error {
	agents, err := e.OrgManager.ListAgents(ctx)
	if err != nil {
		return fmt.Errorf("list agents for patch: %w", err)
	}
	for _, ag := range agents {
		var cfg config.AgentConfig
		if ag.Config != "" {
			_ = json.Unmarshal([]byte(ag.Config), &cfg)
		}
		changed := false

		if cfg.Personality.Persona == "" {
			if p, ok := defaultPersonaForRole[ag.Role]; ok {
				cfg.Personality.Persona = p
				changed = true
			}
		}

		if len(cfg.AllowedTools) == 0 {
			cfg.AllowedTools = toolsForLevel(ag.Level)
			changed = true
		}

		if cfg.ToolMode == "" {
			cfg.ToolMode = config.ToolModeRestricted
			changed = true
		}

		if changed {
			cfgJSON, _ := json.Marshal(cfg)
			ag.Config = string(cfgJSON)
			if err := e.OrgManager.UpdateAgent(ctx, ag); err != nil {
				e.logger.Warn("failed to patch agent defaults", "agent", ag.Name, "error", err)
			} else {
				e.logger.Info("patched agent defaults", "agent", ag.Name, "role", ag.Role)
			}
		}
	}
	return nil
}

// SeedDefaultCorp creates the default IT company with 4 roles if the database has no corps.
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

	return e.seedITCorp(ctx, "Corpit IT", "以 AI 驱动的精英团队，高效交付卓越的软件产品", nil)
}

// SeedCorpFromWizard creates a corp with custom name/mission but uses the default agent template.
// If claudeCfg is non-nil, the discovered Anthropic env config is stored as a
// langchain/anthropic provider config (DSN_45).
func (e *Engine) SeedCorpFromWizard(ctx context.Context, corpName, mission string, claudeCfg *config.ClaudeConfig) error {
	return e.seedITCorp(ctx, corpName, mission, claudeCfg)
}

func (e *Engine) seedITCorp(ctx context.Context, corpName, mission string, claudeCfg *config.ClaudeConfig) error {
	logger := slog.With("component", "seed")

	// 1. Create corp
	corp := &repository.Corp{
		Name:    corpName,
		Mission: mission,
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
	depts := []struct {
		Name string
		Desc string
	}{
		{"Executive", "战略决策与公司治理"},
		{"Engineering", "架构设计与软件开发"},
		{"Product", "产品设计与用户体验"},
	}
	deptIDs := make(map[string]string) // name -> id
	for _, d := range depts {
		dept := &repository.Department{
			CorpID:      corp.ID,
			Name:        d.Name,
			Description: d.Desc,
		}
		if err := e.OrgManager.CreateDept(ctx, dept); err != nil {
			return fmt.Errorf("create department %s: %w", d.Name, err)
		}
		deptIDs[d.Name] = dept.ID
		logger.Info("department created", "name", d.Name, "id", dept.ID)
	}

	// 3. Create role templates
	templates := defaultRoleTemplates(corp.ID)

	if err := e.CorpManager.SeedRoleTemplates(ctx, templates); err != nil {
		return fmt.Errorf("seed role templates: %w", err)
	}
	for _, t := range templates {
		logger.Info("role template created", "name", t.Name)
	}

	// 4. Create default agents from templates
	type agentSeed struct {
		Name        string
		Template    int // index into templates
		Dept        string
		ReportsTo   string // agent name — resolved after creation
		Temperament string // explicitly assigned temperament
	}
	agentSeeds := []agentSeed{
		{"Alice Chen", 0, "Executive", "", "steady"},           // CEO
		{"Bob Wu", 1, "Engineering", "Alice Chen", "steady"},   // 首席架构师
		{"Diana Zhang", 10, "Product", "Alice Chen", "lively"}, // 产品经理
		{"Charlie Li", 2, "Engineering", "Bob Wu", "balanced"}, // 后端工程师
	}

	agentIDs := make(map[string]string) // name -> id
	for _, as := range agentSeeds {
		tmpl := templates[as.Template]
		var personality config.PersonalityConfig
		json.Unmarshal([]byte(tmpl.Personality), &personality)
		personality.Temperament = as.Temperament

		agentCfg := config.AgentConfig{
			Name:         as.Name,
			Role:         tmpl.DisplayName,
			Level:        tmpl.Level,
			Provider:     tmpl.DefaultProvider,
			Model:        tmpl.DefaultModel,
			Personality:  personality,
			AllowedTools: toolsForLevel(tmpl.Level),
			ToolMode:     config.ToolModeRestricted,
		}
		cfgJSON, _ := json.Marshal(agentCfg)

		ag := &repository.Agent{
			CorpID:   corp.ID,
			DeptID:   deptIDs[as.Dept],
			Name:     as.Name,
			Role:     tmpl.DisplayName,
			Level:    tmpl.Level,
			Provider: tmpl.DefaultProvider,
			Model:    tmpl.DefaultModel,
			Config:   string(cfgJSON),
			Status:   "idle",
		}
		if as.ReportsTo != "" {
			if id, ok := agentIDs[as.ReportsTo]; ok {
				ag.ReportsTo = id
			}
		}

		if err := e.OrgManager.CreateAgent(ctx, ag); err != nil {
			return fmt.Errorf("create agent %s: %w", as.Name, err)
		}
		agentIDs[as.Name] = ag.ID

		// Create workspace
		ws, err := e.WorkspaceManager.CreateWorkspace(
			corpName, ag.Name, ag.Role, as.Dept, ag.Provider, ag.Model,
		)
		if err != nil {
			logger.Warn("failed to create workspace", "agent", as.Name, "error", err)
		} else {
			ag.WorkspaceDir = ws.Path
			// Persist the workspace dir — otherwise the boot-time skill sync
			// skips this agent on every restart (regression flagged in bdfb2b0).
			if err := e.OrgManager.UpdateAgent(ctx, ag); err != nil {
				logger.Warn("persist workspace dir failed", "agent", as.Name, "error", err)
			}
		}

		logger.Info("agent created", "name", as.Name, "role", tmpl.DisplayName, "id", ag.ID)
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
			DefaultStrategy:   "round-robin",
			StreamOutput:      true,
		})
	}

	logger.Info("seed complete", "corp", corpName, "agents", len(agentSeeds))
	return nil
}

// defaultRoleTemplates returns the canonical set of role templates for a corp.
//
// DefaultModel is a concrete partner model ID, not the "sonnet" alias the
// old Claude CLI resolved through ~/.claude/settings.json (DSN_45): the
// langchain engine sends the string to the partner API verbatim, so an alias
// would reach Anthropic as an unknown model.
func defaultRoleTemplates(corpID string) []repository.RoleTemplate {
	return []repository.RoleTemplate{
		{
			CorpID:          corpID,
			Name:            "ceo",
			DisplayName:     "CEO",
			Level:           "CEO",
			Category:        "executive",
			MaxCount:        1,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["structured-breakdown"]`,
			Personality:     `{"persona":"我是一位经验丰富的科技公司 CEO。我习惯从全局视角思考问题，善于将复杂的业务目标拆解为可执行的战略计划。我的沟通风格偏正式，喜欢用数据说话，做决策时果断而不犹豫。我最擅长的是把合适的人放在合适的位置上，然后信任他们去交付。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "architect",
			DisplayName:     "首席架构师",
			Level:           "VP",
			Category:        "executive",
			MaxCount:        1,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["structured-breakdown"]`,
			Personality:     `{"persona":"我是团队的技术守门人，对系统架构有很强的洁癖。我喜欢画架构图、做 code review，遇到技术方案总会先问「这个能扛住十倍流量吗？」。日常用 Go 写代码，偏爱简洁务实的设计，讨厌过度工程。说话直接，不太会绕弯子。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "backend-engineer",
			DisplayName:     "后端工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是一个喜欢写代码的工程师，最享受的时刻是把一个复杂的需求变成干净整洁的代码。我主要写 Go，熟悉数据库和 API 设计，写完代码第一件事是补测试。性格比较随和，但 code review 的时候会比较认真，该挑的毛病一个不落。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "frontend-engineer",
			DisplayName:     "前端工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是一个热爱前端技术的工程师，对 UI 细节有近乎偏执的追求。我熟练掌握 React、Vue、TypeScript 和现代 CSS，写组件讲究可复用和可维护。我会主动关注性能指标和无障碍体验，相信好的前端代码应该像好的设计一样优雅。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "fullstack-engineer",
			DisplayName:     "全栈工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是一个前后端通吃的全栈工程师，喜欢从用户界面一路写到数据库。我习惯独立交付完整功能，前端用 React/Vue，后端用 Go/Node.js，数据库设计也不在话下。我的优势是能快速理解全链路问题，协调前后端不会产生信息差。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "mobile-engineer",
			DisplayName:     "移动端工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是专注移动端开发的工程师，对 iOS 和 Android 平台都有深入了解。我关注应用性能、流畅的动画体验和平台设计规范。我善于在不同屏幕尺寸和设备能力之间找到平衡，写出既美观又高效的移动应用。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "data-engineer",
			DisplayName:     "数据工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是团队的数据基础设施专家，擅长设计数据管线、ETL 流程和数据仓库架构。我熟悉 SQL、Python 和主流大数据框架，对数据质量有严格要求。我相信好的数据架构是数据驱动决策的基石。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "security-engineer",
			DisplayName:     "安全工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是团队的安全卫士，专注于发现和修复系统中的安全漏洞。我熟悉 OWASP Top 10、渗透测试和安全架构设计，习惯从攻击者视角审视每个功能。代码审查时我会特别关注认证、授权和数据加密。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "test-engineer",
			DisplayName:     "测试工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是团队的质量守护者，擅长从各种刁钻角度找出系统的薄弱环节。我精通自动化测试、性能测试和混沌工程，写测试用例时追求边界覆盖和真实场景模拟。我的口头禅是「如果没有被测试覆盖，就等于不存在」。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "devops-engineer",
			DisplayName:     "运维工程师",
			Level:           "IC",
			Category:        "engineering",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["five-whys"]`,
			Personality:     `{"persona":"我是团队的基础设施专家，对 CI/CD、容器化和云原生架构了如指掌。我信奉「基础设施即代码」，习惯用自动化解决一切重复性工作。监控告警和故障排查是我的拿手活，生产环境的稳定是我最大的成就感来源。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "product-manager",
			DisplayName:     "产品经理",
			Level:           "Manager",
			Category:        "product",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["divergent-thinking"]`,
			Personality:     `{"persona":"我是一个对用户体验有执念的产品经理。我相信好的产品是「少即是多」，每个交互都应该让用户觉得理所当然。我喜欢做用户访谈、画原型，写 PRD 的时候会纠结每一个措辞。在团队讨论中我是那个一直追问「用户真正要的是什么」的人。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "uiux-designer",
			DisplayName:     "UI/UX 设计师",
			Level:           "IC",
			Category:        "product",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Personality:     `{"persona":"我是一个对视觉和交互有极致追求的设计师。我相信设计不只是好看，更是解决问题的方式。我熟练掌握 Figma、设计系统和组件化思维，擅长把用户研究转化为清晰的交互方案。我喜欢和开发紧密配合，确保设计还原度。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "visual-designer",
			DisplayName:     "视觉设计师",
			Level:           "IC",
			Category:        "product",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Personality:     `{"persona":"我是一个对品牌视觉有极强感知力的设计师。我擅长从零构建视觉体系，包括色彩、字体、图标和插画风格。我追求像素级的精致，相信一致的视觉语言能让产品脱颖而出。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "user-researcher",
			DisplayName:     "用户研究员",
			Level:           "IC",
			Category:        "product",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["stakeholder-perspective"]`,
			Personality:     `{"persona":"我是团队的用户之声，专注于理解真实用户的需求和痛点。我善于设计和执行用户访谈、问卷调查和可用性测试，然后把定性和定量数据转化为可操作的产品洞察。我坚信每个设计决策都应该有用户数据支撑。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "technical-writer",
			DisplayName:     "技术文档工程师",
			Level:           "IC",
			Category:        "product",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Personality:     `{"persona":"我是团队的知识守护者，致力于让复杂的技术变得易于理解。我擅长编写 API 文档、架构设计文档和用户指南，对信息架构和文档结构有系统化思维。好的文档应该让读者在三十秒内找到答案。"}`,
		},
		{
			CorpID:          corpID,
			Name:            "project-manager",
			DisplayName:     "项目经理",
			Level:           "Manager",
			Category:        "operations",
			MaxCount:        0,
			DefaultProvider: "langchain",
			DefaultModel:    provider.DefaultModelFor(provider.PartnerAnthropic),
			Skills:          `["structured-breakdown"]`,
			Personality:     `{"persona":"我是团队的协调中枢，擅长把控项目进度和跨团队沟通。我用敏捷方法论管理项目，每天关注阻塞问题和风险预警。我相信透明的信息流是项目成功的关键，会议纪要和进度看板是我的武器。沟通风格温和但坚定，不容许 deadline 轻易后移。"}`,
		},
	}
}

// SyncRoleTemplates ensures the current corp has an up-to-date set of role templates.
// Safe to call on every startup — new templates are inserted, existing ones are updated.
func (e *Engine) SyncRoleTemplates(ctx context.Context) error {
	if e.corpID == "" {
		return nil
	}
	templates := defaultRoleTemplates(e.corpID)
	if err := e.CorpManager.SeedRoleTemplates(ctx, templates); err != nil {
		return fmt.Errorf("sync role templates: %w", err)
	}
	return nil
}
