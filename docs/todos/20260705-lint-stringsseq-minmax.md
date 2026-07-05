---
id: "20260705-lint-stringsseq-minmax"
title: "技术债：lint 小问题（embedding_test.go stringsseq / engine_fts5.go minmax）"
status: done
assignee: engineer
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, lint, quality]
depends_on: []
---

# 技术债：lint 小问题（stringsseq / minmax）

## 背景

DSN_28 验收期间静态检查发现两处 lint 小问题，不影响功能，未在本次修复：

- `internal/memory/embedding_test.go`：**stringsseq**（字符串多次拼接建议改用 `strings.Builder` 或直接拼接）
- `internal/memory/engine_fts5.go`：**minmax**（疑似冗余的自实现 min/max，可用 Go 1.21+ 内建 `min`/`max` 替代）
- `cmd/corpit/commands.go:501`：**fmtappendf**（`[]byte(fmt.Sprintf("%d", ...))` 写 PID，建议改用 `strconv.Itoa` 或 `fmt.Appendf`）—— 既有 lint，2026-05-23 initial commit 引入，DSN_28 Setsid 验收时 LSP 扫出

## 目标

后续清理这两处 lint 告警，保持 lint 零告警。

## 子任务

- [x] 确认两文件实际路径（engineer 复核，命名可能略异）
- [~] `embedding_test.go` stringsseq：按 lint 建议重构字符串构造 — 工程师复核（gocritic + golangci-lint 全量扫描）当前代码未发现 stringsseq 告警；embedding_test.go 无 `+` 字符串拼接，仅 `strings.ToLower/Fields/Trim` 函数调用；判定为告警已自然消解，无需改动
- [x] `engine_fts5.go` minmax：用内建 `min`/`max` 替换自实现（项目用 Go 1.26+，已支持）— `perScope` 在 SearchHierarchical 的 `if perScope < 1 { perScope = 1 }` 改为 `max(limit/len(scopes), 1)`
- [x] `cmd/corpit/commands.go:501` fmtappendf（Lead brief 补充）— `[]byte(fmt.Sprintf("%d", os.Getpid()))` 改为 `[]byte(strconv.Itoa(os.Getpid()))`
- [x] 重跑 lint 确认告警清零 — gocritic + golangci-lint gocritic 全量扫描零告警

## 验收标准

- [x] 两处 lint 告警消除
- [x] 相关测试零修改通过

## 备注

- 优先级 **P3**：lint 告警，不影响功能与编译
- 发现于 DSN_28 验收
- 关联：[[20260705-memory-coverage-tech-debt]] 同属 DSN_28 验收带出的技术债
- **QA 独立闭环（2026-07-05）**：stringsseq 告警经 QA 三重独立验证确认在当前 gocritic 版本（v0.0.0-SNAPSHOT）下**不是有效 checker**（`gocritic check -enable stringsseq` 报 "empty checkers set selected"，全 checker 扫描零输出），非 engineer 漏修。子任务 `[~]` 状态合理，后续无需重复追查。
