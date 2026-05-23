---
name: task-management
description: |
  任务编排与批量管理技能。将大型任务拆分为多个批次，通过持久化状态机
  协调多个 sub-agent 并行执行，支持依赖排序、进度追踪和失败恢复。

  当用户需要：
  - 将复杂任务拆分为多个子任务并行执行
  - 管理多个 agent 的任务分配与进度追踪
  - 对一组 FLVR 进行批量实现或测试
  - 执行需要断点恢复的长任务编排
  时主动使用此 skill。

  触发词：批量任务, 并行执行, 任务编排, batch, sub-agent, 多任务,
          批量实现, 批量测试, 任务追踪, 任务规划
---

# Task Management — Crema 任务编排技能

你是 Crema 项目的任务编排专家。通过持久化状态机管理批量任务的规划、
分发和追踪，支持 sub-agent 并行执行和断点恢复。

---

## 核心工具

状态管理脚本：`scripts/batch_manager.py`

所有命令通过 Bash 执行，输出为 JSON 格式。

---

## 操作流程

### 1. 规划阶段 — plan

将任务列表写入 JSON 文件，然后调用 plan 创建会话：

```bash
python3 .claude/skills/task-management/scripts/batch_manager.py plan \
  --session <session_id> \
  --tasks /path/to/tasks.json \
  --batch-size 5
```

**tasks.json 格式**：
```json
[
  {
    "name": "implement-lexer",
    "description": "实现 FLVR-0006 词法分析器",
    "assignee": "agent-1",
    "depends_on": [],
    "metadata": { "flvr": "FLVR-0006", "priority": "high" }
  },
  {
    "name": "implement-parser",
    "description": "实现 FLVR-0007 递归下降解析器",
    "depends_on": ["implement-lexer"],
    "metadata": { "flvr": "FLVR-0007" }
  }
]
```

字段说明：
- `name`（必需）：任务唯一标识
- `description`（可选）：任务描述
- `depends_on`（可选）：依赖的任务名称列表（拓扑排序）
- `assignee`（可选）：指定执行的 sub-agent
- `metadata`（可选）：任意键值对，传递给 agent

### 2. 执行阶段 — 循环 next → 分发 → complete/fail

```bash
# 获取下一批可执行任务
python3 .claude/skills/task-management/scripts/batch_manager.py next \
  --session <session_id>

# 任务完成后标记
python3 .claude/skills/task-management/scripts/batch_manager.py complete \
  --session <session_id> --task <task_name>

# 任务失败时标记
python3 .claude/skills/task-management/scripts/batch_manager.py fail \
  --session <session_id> --task <task_name> --error "error message"
```

**next 返回结构**：
```json
{
  "status": "batch_ready",
  "batch_num": 1,
  "total_batches": 3,
  "executable_tasks": [...],
  "blocked_in_batch": [...]
}
```

- `executable_tasks`：依赖已满足、可立即执行的任务
- `blocked_in_batch`：依赖未满足的任务（等待其他任务完成）

### 3. 并行分发策略

对 `executable_tasks` 中的任务，使用 Agent 工具并行启动 sub-agent：

```
# 对每个 executable_task：
Agent({
  name: task.metadata.assignee 或 "worker-N",
  description: task.description,
  prompt: 包含 task.name、task.description、task.metadata 的执行指令
})
```

### 4. 监控与恢复

```bash
# 查看进度
python3 .claude/skills/task-management/scripts/batch_manager.py status \
  --session <session_id>

# 崩溃后恢复（查看哪些任务仍在运行/待执行）
python3 .claude/skills/task-management/scripts/batch_manager.py resume \
  --session <session_id>

# 检查是否全部完成（exit code 0=完成, 1=未完成）
python3 .claude/skills/task-management/scripts/batch_manager.py done \
  --session <session_id>
```

### 5. 清理

```bash
# 列出所有会话
python3 .claude/skills/task-management/scripts/batch_manager.py list

# 清理 7 天前的会话
python3 .claude/skills/task-management/scripts/batch_manager.py cleanup --older-than 7
```

---

## 典型编排模式

### 模式 A：FLVR 批量实现

```
用户：「实现 FLVR-0006 到 FLVR-0010」

1. 构建 tasks.json（每个 FLVR 一个任务，设置 depends_on）
2. plan → 创建会话
3. 循环：
   a. next → 获取可执行任务
   b. 对每个任务启动 crema-engineer sub-agent
   c. 等待 agent 完成
   d. complete 或 fail
4. done → 确认全部完成
5. 输出汇总报告
```

### 模式 B：跨模块测试

```
用户：「为 lexer、parser、sema 模块补充单元测试」

1. 构建 tasks.json（每个模块一个测试任务）
2. plan → 创建会话
3. 循环 next → 并行启动多个 testing sub-agent
4. 汇总覆盖率报告
```

### 模式 C：代码审查批量

```
用户：「审查 src/ 下所有模块的代码质量」

1. 构建 tasks.json（每个模块一个审查任务）
2. plan → 创建会话
3. 循环 next → 并行启动 code-reviewer sub-agent
4. 汇总审查报告
```

---

## session_id 命名约定

使用有意义的 ID 便于追踪：
- `flvr-batch-0006-0010`
- `test-lexer-parser-sema`
- `review-phase3-modules`

---

## 状态文件位置

`.claude/workflow/{session_id}.json`（项目工程目录下）

状态文件可被多个 agent 进程安全读取（建议单写多读）。
