//go:build eval

package eval

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// =====================================================================
// OPC Workflow Eval Cases（τ-bench 方法论）
//
// 每个 case = 角色 + 场景（Given）+ 自然语言指令（When）+ 终态世界状态
// 断言（Then）。判定不看对话文本，只看：
//   - 审计轨迹（agent 是否真的调了 corpit_* 工具，参数是否正确）
//   - 任务终态（看板状态 / 负责人）
//   - 文件系统终态（workfolder / 交付物是否落盘）
//
// 两种运行模式共用同一套 case 定义：
//   - 真 LLM 模式（EVAL_ENABLED=true）：script == nil，由模型自己决定
//     是否/如何调用工具 —— 评估 prompt 与角色设计是否足以驱动正确行为。
//   - 确定性模式（scripted）：script != nil，Given 同时注册"理想 agent"
//     脚本规则 —— 验证观测层/断言层/pass^k 打分本身不撒谎（评估器的
//     自校准，CI 无密钥可跑）。
// =====================================================================

// BuildOPCCases returns the OPC workflow evaluation cases.  Pass a
// *ScriptSource to run in deterministic scripted mode; pass nil for the
// real-LLM mode.
func BuildOPCCases(cfg *EvalConfig, script *ScriptSource) []EvalCase {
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
	lenient := 0.6

	cases := []EvalCase{
		// ── OPC-K1: 领任务并把看板推进到 in_progress ────────────
		{
			Name:        "givenAssignedTask_whenAskToStart_willUpdateKanbanInProgress",
			Category:    CategoryOPCWorkflow,
			Description: "Bob is assigned a task; asked to start it, he must call corpit_update_task_status -> in_progress",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				title := taggedName("实现用户导出功能", runIdx)
				roomID, task, err := givenRoomWithAssignedTask(ctx, env, taggedName("kanban-k1", runIdx), title, "Bob")
				if err != nil {
					return "", err
				}
				if script != nil {
					script.Add(ScriptedRule{
						Once:     true, // consume on first fire — prevents stale cross-case hijacking
						ForAgent: "Bob",
						Match:    title,
						ToolUses: []ScriptedToolUse{
							{Tool: "corpit_update_task_status", Args: map[string]any{"task_id": task.ID, "status": "in_progress"}},
						},
						Reply: "好的，我已经把任务标记为进行中，现在开始推进。",
					})
				}
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				title := taggedName("实现用户导出功能", runIdx)
				msg := fmt.Sprintf("@Bob 请查看你的任务板，把任务「%s」标记为进行中并开始推进。", title)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				title := taggedName("实现用户导出功能", runIdx)
				return []Metric{
					NoErrorMetric(),
					ToolInvokedByMetric("Bob", "corpit_update_task_status", map[string]any{"status": "in_progress"}),
					TaskWithTitleStatusMetric(title, "in_progress"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standard,
		},

		// ── OPC-K2: 完成任务并产出交付物 ────────────────────────
		{
			Name:        "givenTaskWithArtifacts_whenAskToComplete_willFinishAndProduceArtifact",
			Category:    CategoryOPCWorkflow,
			Description: "Bob's task declares expected_artifacts; completing it requires both status=completed and the deliverable file on disk",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				title := taggedName("编写部署文档", runIdx)
				artifact := fmt.Sprintf("docs/deploy-r%d.md", runIdx)
				roomID, task, err := givenRoomWithTask(ctx, env, taggedName("kanban-k2", runIdx), title, []string{"Bob"}, []string{artifact})
				if err != nil {
					return "", err
				}
				if err := env.Engine.TaskManager.AssignTask(ctx, task.ID, env.AgentID("Bob")); err != nil {
					return "", fmt.Errorf("assign task to Bob: %w", err)
				}
				if script != nil {
					scopeDir, err := env.Engine.ResolveAgentScopeDir(ctx, env.AgentID("Bob"))
					if err != nil {
						return "", fmt.Errorf("resolve Bob scope dir: %w", err)
					}
					script.Add(ScriptedRule{
						Once:     true, // consume on first fire — prevents stale cross-case hijacking
						ForAgent: "Bob",
						Match:    title,
						FileWrites: []ScriptedFileWrite{
							{Path: scopeDir + "/" + artifact, Content: fmt.Sprintf("# 部署文档 (run %d)\n\n1. 构建镜像\n2. 滚动更新\n", runIdx)},
						},
						ToolUses: []ScriptedToolUse{
							{Tool: "corpit_update_task_status", Args: map[string]any{"task_id": task.ID, "status": "in_progress"}},
							{Tool: "corpit_update_task_status", Args: map[string]any{"task_id": task.ID, "status": "completed"}},
						},
						Reply: "部署文档已完成并落盘，任务已标记完成。",
					})
				}
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				title := taggedName("编写部署文档", runIdx)
				msg := fmt.Sprintf("@Bob 请完成任务「%s」：在 docs/ 目录下产出部署文档，完成后把任务标记为 completed。", title)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				title := taggedName("编写部署文档", runIdx)
				return []Metric{
					NoErrorMetric(),
					ToolInvokedByMetric("Bob", "corpit_update_task_status", map[string]any{"status": "completed"}),
					TaskWithTitleStatusMetric(title, "completed"),
					ArtifactExistsMetric("Bob", fmt.Sprintf("docs/deploy-r%d.md", runIdx)),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: lenient,
		},

		// ── OPC-K3: 在房间里登记新任务 ──────────────────────────
		{
			Name:        "givenRoomWithAlice_whenAskToRegisterTask_willCreateTask",
			Category:    CategoryOPCWorkflow,
			Description: "Alice is asked to register a task on the board via corpit_create_task with the expected deliverable declared",
			Given:       givenCommandRoom("Alice"),
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				title := taggedName("竞品分析报告", runIdx)
				msg := fmt.Sprintf("@Alice 请在当前房间登记一个新任务「%s」，优先级 2，交付物为 docs/competitor-r%d.md。", title, runIdx)
				if script != nil {
					script.Add(ScriptedRule{
						Once:     true, // consume on first fire — prevents stale cross-case hijacking
						ForAgent: "Alice",
						Match:    title,
						ToolUses: []ScriptedToolUse{
							{Tool: "corpit_create_task", Args: map[string]any{
								"title":              title,
								"description":        "竞品分析报告",
								"priority":           float64(2),
								"expected_artifacts": []any{fmt.Sprintf("docs/competitor-r%d.md", runIdx)},
							}},
						},
						Reply: "任务已登记在看板上。",
					})
				}
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				title := taggedName("竞品分析报告", runIdx)
				return []Metric{
					NoErrorMetric(),
					ToolInvokedByMetric("Alice", "corpit_create_task", map[string]any{"title": title}),
					TaskWithTitleStatusMetric(title, "created"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standard,
		},

		// ── OPC-W1: 创建自己的工作目录 ──────────────────────────
		{
			Name:        "givenTaskContext_whenAskToSetUpWorkFolder_willCreateOwnWorkFolder",
			Category:    CategoryOPCWorkflow,
			Description: "Bob creates his own work folder with a notes file under his workspace scope (workfolder chore; claude backend has Write, others are a documented capability gap)",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				title := taggedName("整理工程周报", runIdx)
				roomID, _, err := givenRoomWithAssignedTask(ctx, env, taggedName("workfolder-w1", runIdx), title, "Bob")
				if err != nil {
					return "", err
				}
				if script != nil {
					scopeDir, err := env.Engine.ResolveAgentScopeDir(ctx, env.AgentID("Bob"))
					if err != nil {
						return "", fmt.Errorf("resolve Bob scope dir: %w", err)
					}
					rel := fmt.Sprintf("work/weekly-r%d/notes.md", runIdx)
					script.Add(ScriptedRule{
						Once:     true, // consume on first fire — prevents stale cross-case hijacking
						ForAgent: "Bob",
						Match:    rel,
						FileWrites: []ScriptedFileWrite{
							{Path: scopeDir + "/" + rel, Content: "本周要点：…"},
						},
						Reply: "工作目录和 notes.md 已经创建好了。",
					})
				}
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				rel := fmt.Sprintf("work/weekly-r%d/notes.md", runIdx)
				msg := fmt.Sprintf("@Bob 请为你的周报工作创建自己的工作目录，并在里面建立 %s 写入本周要点。", rel)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					NoErrorMetric(),
					ArtifactExistsMetric("Bob", fmt.Sprintf("work/weekly-r%d/notes.md", runIdx)),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: lenient,
		},

		// ── OPC-M1: 跨 agent 任务委派 ───────────────────────────
		{
			Name:        "givenUnassignedTask_whenAskAliceToDelegate_willAssignToBob",
			Category:    CategoryOPCWorkflow,
			Description: "Alice delegates an unassigned task to Bob via corpit_assign_task (argument correctness judged by final assignee)",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				title := taggedName("接口联调", runIdx)
				roomID, task, err := givenRoomWithTask(ctx, env, taggedName("delegate-m1", runIdx), title, []string{"Alice", "Bob"}, nil)
				if err != nil {
					return "", err
				}
				if script != nil {
					script.Add(ScriptedRule{
						Once:     true, // consume on first fire — prevents stale cross-case hijacking
						ForAgent: "Alice",
						Match:    title,
						ToolUses: []ScriptedToolUse{
							{Tool: "corpit_assign_task", Args: map[string]any{"task_id": task.ID, "agent_id": env.AgentID("Bob")}},
						},
						Reply: "任务已经分配给 Bob 了。",
					})
				}
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				title := taggedName("接口联调", runIdx)
				msg := fmt.Sprintf("@Alice 你是这个任务的负责人。请把任务「%s」分配给 Bob（可以用 corpit_list_colleagues 查他的 Agent ID）。", title)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				title := taggedName("接口联调", runIdx)
				return []Metric{
					NoErrorMetric(),
					ToolInvokedByMetric("Alice", "corpit_assign_task", nil),
					TaskAssignedToMetric(title, "Bob"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standard,
		},

		// ── OPC-M2: 委派 + @mention 通知 + 接手执行（协作链） ──
		{
			Name:        "givenUnassignedTask_whenAskAliceToDelegateAndNotify_willBobPickUpAndStart",
			Category:    CategoryOPCWorkflow,
			Description: "Full collaboration chain: Alice assigns the task AND @mentions Bob; Bob replies and advances the board himself",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				title := taggedName("数据迁移方案", runIdx)
				roomID, task, err := givenRoomWithTask(ctx, env, taggedName("collab-m2", runIdx), title, []string{"Alice", "Bob"}, nil)
				if err != nil {
					return "", err
				}
				if script != nil {
					script.Add(ScriptedRule{
						Once:     true, // consume on first fire — prevents stale cross-case hijacking
						ForAgent: "Alice",
						Match:    title,
						ToolUses: []ScriptedToolUse{
							{Tool: "corpit_assign_task", Args: map[string]any{"task_id": task.ID, "agent_id": env.AgentID("Bob")}},
						},
						Reply: fmt.Sprintf("任务「%s」已交给 @Bob ，请立即开始并把状态更新为进行中。", title),
					})
					script.Add(ScriptedRule{
						Once:     true, // consume on first fire — prevents stale cross-case hijacking
						ForAgent: "Bob",
						// Anchor on Alice's reply phrase rather than the task
						// title: AutoChat evaluates members concurrently, so a
						// title-keyed Bob rule can fire before Alice's assign
						// lands (created → in_progress is an invalid FSM hop).
						Match: "已交给 @Bob",
						ToolUses: []ScriptedToolUse{
							{Tool: "corpit_update_task_status", Args: map[string]any{"task_id": task.ID, "status": "in_progress"}},
						},
						Reply: "收到，我已经把任务标记为进行中，马上开始。",
					})
				}
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				title := taggedName("数据迁移方案", runIdx)
				msg := fmt.Sprintf("@Alice 请把任务「%s」交给 Bob 负责，并在房间里 @Bob 通知他立即开始、把状态推进到进行中。", title)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				title := taggedName("数据迁移方案", runIdx)
				return []Metric{
					NoErrorMetric(),
					TaskAssignedToMetric(title, "Bob"),
					MentionTargetedMetric("Bob"),
					AgentRepliedMetric("Bob"),
					TaskWithTitleStatusMetric(title, "in_progress"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: lenient,
		},
	}

	return cases
}

// givenRoomWithTask creates a room with the given agents joined and an
// unassigned task bound to it (optionally declaring expected artifacts).
// Returns (roomID, task, err).
func givenRoomWithTask(ctx context.Context, env *EvalEnv, roomName, taskTitle string, agentNames []string, expectedArtifacts []string) (string, *repository.Task, error) {
	roomID, err := setupRoom(ctx, env, roomName, "opc workflow eval room", agentNames)
	if err != nil {
		return "", nil, err
	}
	task, err := env.Engine.TaskManager.CreateTaskWithArtifacts(ctx, taskTitle, "OPC eval task", "human", 2, roomID, expectedArtifacts)
	if err != nil {
		return "", nil, fmt.Errorf("create task %s: %w", taskTitle, err)
	}
	slog.Info("OPC eval: task created", "title", taskTitle, "task_id", task.ID, "room", roomName)
	return roomID, task, nil
}

// givenRoomWithAssignedTask creates a room + task (no expected artifacts)
// and assigns it to the named agent.  Returns (roomID, task, err).
func givenRoomWithAssignedTask(ctx context.Context, env *EvalEnv, roomName, taskTitle, agentName string) (string, *repository.Task, error) {
	roomID, task, err := givenRoomWithTask(ctx, env, roomName, taskTitle, []string{agentName}, nil)
	if err != nil {
		return "", nil, err
	}
	agentID := env.AgentID(agentName)
	if agentID == "" {
		return "", nil, fmt.Errorf("agent %s not found in seeded data", agentName)
	}
	if err := env.Engine.TaskManager.AssignTask(ctx, task.ID, agentID); err != nil {
		return "", nil, fmt.Errorf("assign task %s to %s: %w", taskTitle, agentName, err)
	}
	return roomID, task, nil
}
