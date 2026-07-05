---
id: "20260705-memory-coverage-tech-debt"
title: "技术债：internal/memory 覆盖率提升（SyncToFile 低覆盖）"
status: done
assignee: engineer
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, testing, coverage, memory]
depends_on: []
---

# 技术债：internal/memory 覆盖率提升（SyncToFile 低覆盖）

## 背景

DSN_28（chromem-go 语义检索）验收期间统计 `internal/memory` 包覆盖率为 **74.5%**。
关键路径（Embed / Query / 检索逻辑）覆盖良好，但 **SyncToFile 持久化路径覆盖较低**，
存在错误路径、并发写等分支未验证的隐患。

## 目标

后续迭代中提升 `internal/memory` 覆盖率，重点补齐 SyncToFile 及周边持久化逻辑测试。

## 子任务

- [x] 跑 `go test -cover ./internal/memory/...` 取当前基线，定位低覆盖函数（SyncToFile 及相关）— 基线 74.5% 已复核，SyncToFile 0%、search.go 全 0%、SearchHierarchical（Manager + chromem + hybrid）0%
- [x] 补齐 SyncToFile 边界用例（错误路径、并发写、空数据、增量同步等）— 见 `internal/memory/manager_sync_test.go`：8 个子用例（happy + empty + dir-create + incremental + 3 error paths）+ concurrent test + nil-engine Close + Manager.SearchHierarchical 3 子用例
- [x] 覆盖率提升目标：≥ 85% — 实际 **85.8%**（从 74.5% 提升 11.3pp）；附带补齐 search.go（0→100%）、engine chromem/hybrid SearchHierarchical（0→100%）、CleanExpired（0→85.7%）

## 验收标准

- [x] `internal/memory` 覆盖率 ≥ 85%（实测 85.8%，`go tool cover -func` 输出）
- [x] SyncToFile 关键分支（含错误路径）有测试覆盖（SyncToFile 函数覆盖率 100%）

## 备注

- 优先级 **P3**：非阻断，关键路径已覆盖，后续迭代处理
- 发现于 DSN_28 验收，**不属 DSN_28 范围**——是借验收之机暴露的既有覆盖盲区
- 关联：[[20260705-lint-stringsseq-minmax]] 同属 DSN_28 验收带出的技术债
