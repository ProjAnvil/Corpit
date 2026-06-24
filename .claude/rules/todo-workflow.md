---
paths:
  - "docs/todos/**"
---

# Todo 与看板工作流

## Todo 文件管理

- Todo 文件存放在 `docs/todos/` 目录下
- 每个任务/功能对应一个独立的 Markdown 文件
- 文件命名格式：`{YYYYMMDD}-{short-kebab-name}.md`
- Todo 文件是进度追踪的唯一可信来源

## Todo 文件模板

```markdown
---
id: "{YYYYMMDD}-{short-kebab-name}"
title: "任务标题"
status: pending | in-progress | review | done | blocked
assignee: lead | designer | engineer | qa
priority: P0 | P1 | P2 | P3
created: "{YYYY-MM-DD}"
updated: "{YYYY-MM-DD}"
tags: [tag1, tag2]
depends_on: []
---

# 任务标题

## 目标
<!-- 明确的完成标准 -->

## 子任务
- [ ] 子任务 1
- [ ] 子任务 2

## 验收标准
- [ ] 标准 1
- [ ] 标准 2

## 备注
<!-- 上下文、约束、设计决策 -->
```

## 看板 (Kanban)

看板状态流转：

```
pending → in-progress → review → done
              ↑            ↓
           blocked ←-------┘
```

### 状态定义

| 状态 | 含义 | 负责人 |
|------|------|--------|
| pending | 已创建，等待分配 | lead |
| in-progress | 正在实施 | designer/engineer |
| review | 实施完成，等待验证 | qa |
| blocked | 遇到阻塞，需要帮助 | lead |
| done | 验收通过，已关闭 | lead |

### 看板视图

**不维护全局 `KANBAN.md` 文件。** 每个 TODO 文件**自身**维护其 kanban 状态——即文件内的 mermaid `kanban` 块（见 TODO 模板与各 TODO 顶部）。条目状态变更时，直接更新该 TODO 文件内的 kanban 块（卡片在「待办 / 进行中 / 待验证 / 阻塞 / 已完成」列间移动）以及对应条目的标记（`[ ]` / `[~]` / `[v]` / `[!]` / `[x]`）。

如需跨 TODO 的全局进度总览，直接扫描 `docs/todos/` 下各 TODO 的 frontmatter `status` 字段与 kanban 块即可，无需汇总到单一文件。

## 工作流程

1. **创建任务**：lead agent 创建 todo 文件，status = pending
2. **分配任务**：lead 分配给对应 agent，更新 assignee 和 status
3. **执行任务**：agent 更新子任务 checklist 和 status = in-progress
4. **提交审查**：agent 完成后设置 status = review，通知 qa
5. **验证验收**：qa 验证验收标准，通过则 status = done
6. **关闭任务**：lead 更新看板，归档完成记录
