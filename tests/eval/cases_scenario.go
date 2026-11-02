//go:build eval

package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
)

// =====================================================================
// TC-S1 — end-to-end scenario case (τ-bench style: full chain +
// final-state assertions)
//
// Given (engine calls with per-step assertions; any failing step fails
// the run):
//   1. SeedCorpFromWizard has already seeded the IT-company structure:
//      3 departments + 17 role templates;
//   2. HireAndBoot hires a new agent from a role template
//      (backend-engineer, IC); the provider is overridden to "scripted"
//      at record creation (the seed default is claude); assert the
//      runtime is registered and the provider took effect;
//   3. the CEO (system grantee of the workspace skill) grants the new
//      skill via SkillRegistry.Grant; assert IsGranted;
//   4. set agent permission_mode=restricted; assert the persisted config
//      took effect;
//   5. create a room and add the new agent to it.
//
// When: a human sends the trigger message "@<new agent> … run the
// hello_world script …".
//
// ScriptedProvider rule: ForAgent=new agent, Match=run-tagged task id,
// ToolUses=[corpit_run_python_script {script_name: hello_world}] (through
// the real MCP handler → whitelist → FakeUv → python3 → hello_world.py).
//
// Then (final-state Metrics):
//   ① the tool was really invoked (audit-trace ToolCalls,
//      ToolInvokedByMetric);
//   ② the tool output contains "Hello, World!" (ToolOutputContainsMetric,
//      reading the recorded real-handler return value);
//   ③ the agent replied and the reply contains "Hello" (AgentReplied +
//      ReplyContainsKeyword).
// =====================================================================

// scenarioHireRole uses the seeded IT-company role template "后端工程师"
// (backend-engineer, IC level) — the role the new hire is created from.
const (
	scenarioHireRole  = "后端工程师"
	scenarioHireLevel = "IC"
	scenarioHireDept  = "Engineering"
)

// BuildScenarioCases returns the end-to-end scenario cases. Pass the shared
// *ScriptSource (scripted mode registers the "ideal agent" rules in Given).
func BuildScenarioCases(cfg *EvalConfig, script *ScriptSource) []EvalCase {
	repeats := cfg.Repeats
	if repeats <= 0 {
		repeats = defaultRepeats
	}
	timeout := cfg.TurnTimeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	standard := cfg.PassThreshold
	if standard <= 0 {
		standard = 0.8
	}

	return []EvalCase{
		{
			Name:        "givenFreshITCorp_whenHireAgentGrantSkillRunHelloWorld_willReplyHelloWorld",
			Category:    CategoryOPCWorkflow,
			Description: "TC-S1: SeedCorpFromWizard IT template → HireAndBoot (role template, scripted provider) → skill grant → restricted permission → room instruction → agent runs hello_world via the real MCP tool chain (python3) and reports Hello, World!",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return givenHiredAgentWithSkillAndPermission(ctx, env, script, runIdx)
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				agentName := scenarioAgentName(runIdx)
				tag := scenarioTaskTag(runIdx)
				msg := fmt.Sprintf("@%s 请执行任务 %s：通过 corpit_run_python_script 运行 hello_world 脚本，并把输出结果告诉我。", agentName, tag)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				agentName := scenarioAgentName(runIdx)
				return []Metric{
					NoErrorMetric(),
					ToolInvokedByMetric(agentName, "corpit_run_python_script",
						map[string]any{"script_name": "hello_world"}),
					ToolOutputContainsMetric("corpit_run_python_script", "Hello, World!"),
					ReplyContainsKeyword(agentName, "Hello"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standard,
		},
	}
}

// scenarioAgentName keeps the mention token regex-friendly (@\w[\w.\-]* —
// no spaces) while staying unique per repeat.
func scenarioAgentName(runIdx int) string {
	return fmt.Sprintf("Eve%d", runIdx+1)
}

// scenarioTaskTag is the run-tagged unique Match anchor (OPC convention).
func scenarioTaskTag(runIdx int) string {
	return fmt.Sprintf("HW-S1-%d", runIdx+1)
}

// givenHiredAgentWithSkillAndPermission implements the TC-S1 Given chain.
// Every step asserts its outcome — a broken link fails the run immediately
// with a targeted error instead of surfacing as a metric mismatch.
func givenHiredAgentWithSkillAndPermission(ctx context.Context, env *EvalEnv, script *ScriptSource, runIdx int) (string, error) {
	eng := env.Engine
	agentName := scenarioAgentName(runIdx)
	tag := scenarioTaskTag(runIdx)

	// ── 1. IT-company seeding assertions (from setupScenarioEnv) ──
	depts, err := eng.OrgManager.ListDepts(ctx)
	if err != nil {
		return "", fmt.Errorf("TC-S1: list departments: %w", err)
	}
	deptNames := make(map[string]bool, len(depts))
	for _, d := range depts {
		deptNames[d.Name] = true
	}
	for _, want := range []string{"Executive", "Engineering", "Product"} {
		if !deptNames[want] {
			return "", fmt.Errorf("TC-S1: IT-company template must seed department %q, got %v", want, deptNames)
		}
	}

	templates, err := eng.CorpManager.ListRoleTemplates(ctx, env.CorpID)
	if err != nil {
		return "", fmt.Errorf("TC-S1: list role templates: %w", err)
	}
	tmplNames := make(map[string]bool, len(templates))
	for _, t := range templates {
		tmplNames[t.Name] = true
	}
	// defaultRoleTemplates seeds exactly 16 role templates (verified against
	// engine/seed.go: ceo, architect, 8 engineering roles, product-manager,
	// uiux/visual-designer, user-researcher, technical-writer,
	// project-manager). The task brief said "17" — the code is the source of
	// truth; the canonical-name checks below pin the actual set.
	if len(templates) < 16 {
		return "", fmt.Errorf("TC-S1: IT-company template must seed >=16 role templates, got %d", len(templates))
	}
	for _, want := range []string{"ceo", "architect", "backend-engineer", "product-manager"} {
		if !tmplNames[want] {
			return "", fmt.Errorf("TC-S1: role template %q missing from seed (have %v)", want, tmplNames)
		}
	}

	// ── 2. HireAndBoot from the role template, provider overridden ──
	// Identity registration must precede HireAndBoot: the scripted provider
	// resolves ForAgent from the construction-time system prompt.
	script.AddAgent(agentName)
	hired, err := eng.HireAndBoot(ctx, engine.HireRequest{
		Name:        agentName,
		Role:        scenarioHireRole,
		Level:       scenarioHireLevel,
		DeptName:    scenarioHireDept,
		Provider:    "scripted", // seed templates default to "claude"; override at record creation
		Persona:     "我是新入职的后端工程师，负责按指令运行公司预注册的 Python 脚本。",
		Temperament: "steady",
	})
	if err != nil {
		return "", fmt.Errorf("TC-S1: HireAndBoot %s: %w", agentName, err)
	}
	if hired.Provider != "scripted" {
		return "", fmt.Errorf("TC-S1: hired agent provider = %q, want \"scripted\"", hired.Provider)
	}
	if rt, ok := eng.AgentRegistry.Get(hired.ID); !ok {
		return "", fmt.Errorf("TC-S1: hired agent %s (%s) not registered in AgentRegistry after HireAndBoot", agentName, hired.ID)
	} else if rt.GetStatus() == "" {
		return "", fmt.Errorf("TC-S1: hired agent %s runtime has empty status", agentName)
	}
	env.Agents[agentName] = hired
	env.Deps.AgentNameToID[agentName] = hired.ID

	// ── 3. Skill grant: CEO (system grantee of the workspace skill) → hire ──
	ceo := env.AgentID("Alice Chen")
	if ceo == "" {
		return "", fmt.Errorf("TC-S1: seeded CEO Alice Chen not found")
	}
	if err := eng.SkillRegistry.Grant(ctx, hired.ID, scenarioSkillName, ceo); err != nil {
		return "", fmt.Errorf("TC-S1: CEO grants skill %q to %s: %w", scenarioSkillName, agentName, err)
	}
	granted, err := eng.SkillRegistry.IsGranted(ctx, hired.ID, scenarioSkillName)
	if err != nil {
		return "", fmt.Errorf("TC-S1: IsGranted lookup: %w", err)
	}
	if !granted {
		return "", fmt.Errorf("TC-S1: skill %q not authorized for %s after Grant", scenarioSkillName, agentName)
	}

	// ── 4. permission_mode → restricted (persisted config assertion) ──
	if err := setAgentPermissionMode(ctx, eng, hired.ID, config.PermissionModeRestricted); err != nil {
		return "", fmt.Errorf("TC-S1: set permission_mode: %w", err)
	}
	gotMode, err := readAgentPermissionMode(ctx, eng, hired.ID)
	if err != nil {
		return "", fmt.Errorf("TC-S1: read permission_mode: %w", err)
	}
	if gotMode != config.PermissionModeRestricted {
		return "", fmt.Errorf("TC-S1: permission_mode = %q, want %q", gotMode, config.PermissionModeRestricted)
	}

	// ── 5. Room + membership ──
	roomID, err := setupRoom(ctx, env, fmt.Sprintf("scenario-s1-r%d", runIdx+1),
		"TC-S1 hello_world scenario room", []string{agentName})
	if err != nil {
		return "", err
	}

	// ── 6. Register the "ideal agent" rule for the trigger ──
	script.Add(ScriptedRule{
		Once:     true, // consume on first fire — prevents cross-case hijacking
		ForAgent: agentName,
		Match:    tag,
		ToolUses: []ScriptedToolUse{
			{
				Tool: "corpit_run_python_script",
				Args: map[string]any{
					"script_name": "hello_world",
					"args":        map[string]any{"name": "World"},
				},
			},
		},
		Reply: "hello_world 脚本已通过 corpit_run_python_script 运行完成，输出内容为 Hello, World!（exit_code=0）。",
	})

	slog.Info("TC-S1 given complete",
		"agent", agentName, "agent_id", hired.ID, "skill", scenarioSkillName, "room", roomID)
	return roomID, nil
}

// setAgentPermissionMode persists permission_mode into the agent's config
// JSON via OrgManager.UpdateAgent (the storage-backed settings path).
func setAgentPermissionMode(ctx context.Context, eng *engine.Engine, agentID, mode string) error {
	ag, err := eng.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return fmt.Errorf("get agent: %w", err)
	}
	var cfg config.AgentConfig
	if ag.Config != "" {
		if err := json.Unmarshal([]byte(ag.Config), &cfg); err != nil {
			return fmt.Errorf("parse agent config: %w", err)
		}
	}
	cfg.PermissionMode = mode
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	ag.Config = string(cfgJSON)
	return eng.OrgManager.UpdateAgent(ctx, ag)
}

// readAgentPermissionMode reads the persisted permission_mode back out.
func readAgentPermissionMode(ctx context.Context, eng *engine.Engine, agentID string) (string, error) {
	ag, err := eng.OrgManager.GetAgent(ctx, agentID)
	if err != nil {
		return "", fmt.Errorf("get agent: %w", err)
	}
	var cfg config.AgentConfig
	if ag.Config != "" {
		if err := json.Unmarshal([]byte(ag.Config), &cfg); err != nil {
			return "", fmt.Errorf("parse agent config: %w", err)
		}
	}
	return cfg.PermissionMode, nil
}
