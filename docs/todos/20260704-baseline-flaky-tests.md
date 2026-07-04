---
id: "20260704-baseline-flaky-tests"
title: "治理 4 个 baseline flaky 测试（:memory: 连接池 + ListByRoom 排序）"
status: done
assignee: lead
priority: P2
created: "2026-07-04"
updated: "2026-07-04"
tags: [testing, flaky, tech-debt]
depends_on: []
---

# 治理 3 个 baseline flaky 测试（artifact 表 + ULID 顺序）

## 背景

在 R5 SendMessage 兜底修复（[20260704-r5-sendscheduler-factory-fix.md](20260704-r5-sendscheduler-factory-fix.md)）
的全量回归中被发现：`go test ./internal/engine/...` 全套并发跑时偶发 3 个失败，
但每个**单独 `-run` 跑都绿**，撤销本次改动同样 flaky——确认是 pre-existing baseline 问题，
非本次引入。虽不阻塞 R5，但污染回归信号（每次全套跑都可能误报），值得单独治理。

## 目标

3 个测试在 `go test -count=1 ./internal/engine/... ./internal/api/...` 全套并发下
**连续 5 次稳定通过**，不再偶发失败。

## 待治理清单

| # | 测试 | 症状 | 单跑 | 初步定位 |
|---|------|------|------|---------|
| 1 | `TestArtifactReview` | `SQL logic error: no such table: artifact_reviews (1)` | 绿 | schema 迁移时序——全套并发跑时 artifact_reviews 表偶发未建。疑似迁移注册/执行在并行 subtest 下有竞态 |
| 2 | `TestArtifactVersioning` | `SQL logic error: no such table: artifact_versions (1)` | 绿 | 同上，artifact_versions 表 |
| 3 | `TestOrchSequential_RespectsConfiguredAgentOrder` | 顺序断言偶发不匹配 | 绿（3 次未复现） | ULID 顺序竞态——同毫秒内 ULID 随机段导致自然序不确定。断言若依赖 ULID 单调则不稳 |

## 子任务

- [x] 复现：QA 已完成（根因 brief 见任务描述）
- [x] 定位 #1/#2/#4：根因 A — `:memory:` SQLite 连接池无 `SetMaxOpenConns`，并发连接看不到迁移 DDL 的表
- [x] 定位 #3：根因 B — `ListByRoom` 用 `ORDER BY created_at DESC`（秒精度），同秒 tie 非确定性
- [x] 修复 A：`sqlite.go` 的 `Open(":memory:")` 和 `OpenMemory()` 都加 `SetMaxOpenConns(1)`
- [x] 修复 B：`decision_record_repo.go` 的 `ListByRoom` 改为 `ORDER BY created_at DESC, id DESC`
- [x] 修复 B 测试：`TestOrchSequential_RespectsConfiguredAgentOrder` 改为按最小 ULID 找首轮记录
- [x] 验证：连续 5 次全套 `go test ./internal/engine/... ./internal/api/...` 稳定全绿（678 passed ×5）

## 验收标准

- [x] 4 个测试在全套并发 `go test -count=1 ./internal/engine/... ./internal/api/...` 下连续 5 次通过
- [x] 修复不降低现有测试覆盖率，不引入新的测试隔离问题
- [x] Fix A 防御所有 `:memory:` DSN（不止 artifact 两张表）——Open + OpenMemory 两个入口覆盖

## 备注

- **优先级 P2**：非阻塞，但建议在下一次回归窗口前治理，避免持续误报污染信号。
- 治理路径建议：先派 corpit-qa 复现+定位（写最小复现脚本），结论清晰后派 corpit-engineer 修。
- 关联：R5 验收报告（[20260704-r5-sendscheduler-factory-fix.md](20260704-r5-sendscheduler-factory-fix.md) 验收结论节）记录了这 3 个 flaky 的发现过程。
- 注意区分：`TestOrchSequential_RespectsConfiguredAgentOrder` 名字带 Sequential/orchestration，
  但根因在 ListByRoom 同秒 tie（非 ULID 生成层），与 DSN_27 orchestration 逻辑无关。

## 验收结论（Lead 2026-07-04 关闭）

**修复落地**：
- Fix A — `internal/storage/sqlite.go`：`Open(path)` 检测 `:memory:` + `OpenMemory()` 都加 `SetMaxOpenConns(1)`，
  覆盖 25 处测试混用的两入口；生产文件 DB 不受影响（红线守住）。
- Fix B — `decision_record_repo.go`：`ListByRoom` 改 `ORDER BY created_at DESC, id DESC`（ULID 毫秒级 tiebreaker）。
- Fix C — `orchestration_scheduler_test.go`：断言改为遍历找最小 ULID（首轮记录），脱离返回顺序依赖。

**Lead 亲自高压核实**（不信汇总）：
- `go build ./...` exit 0
- Fix A `-race`：3 个连接池 flaky 全绿（曾 ~63%/56%/6% 失败 → 0%）
- Fix B `-race -count=20`：20/20 绿

**QA 独立验收**：code review 通过（红线/调用方/语义强度/规范全 OK）；
全套连续 5 次 engine+handlers 全绿（未用 `-p 1` 减压）；高压复跑确认；todo 清单 3/3 + 子任务 7/7 ✅。

**误判纠正**：engineer 在 flaky 治理时顺带报告「event_scheduler 4 个 panic、close(s.done) 二次关闭、零 DATA RACE」，
**经 qa 复现三条全部纠正**：实为 `WARNING: DATA RACE`（`event_scheduler.go:142` / `orchestration_scheduler.go:186`
Stop() 日志裸读 `turnCount`/`roundCount` 未持 `s.mu`，与并发写竞争）。该问题独立于本 flaky 治理、
不阻塞合并，已新建 P2 todo [20260704-scheduler-stop-data-race.md](20260704-scheduler-stop-data-race.md) 单独治理。
