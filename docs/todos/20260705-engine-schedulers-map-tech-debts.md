---
id: "20260705-engine-schedulers-map-tech-debts"
title: "技术债：engine.go 既存 map 相关隐患（QA 同族扫描发现）"
status: pending
assignee: lead
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, concurrency, map, engine, qa-scan]
depends_on: []
---

# 技术债：engine.go 既存 map 相关隐患（QA 同族扫描发现）

## 背景

[[20260705-autochat-episodiccounters-map-race]] 验收期间，corpit-qa 做 D 节同族防御扫描，
在 internal/engine/engine.go 发现 2 处既存 map 相关隐患。**非本次 race 引入**，且与
episodicCounters race 不同 struct / 不同锁 / 不同 fanout 路径，**无同构关系**。

## 隐患

### 1. Engine.Stop range-delete 未持 schedMu（理论 map race）

- 位置：[internal/engine/engine.go:874-885](internal/engine/engine.go#L874-L885)
- 现状：`for roomID, sched := range e.schedulers { delete(e.schedulers, roomID) }` 等四个 range-delete 未持 `e.schedMu`
- 风险：与 `StartConversation`（约 line 917）/ `StopConversation`（约 line 953）并发时会触发
  `fatal error: concurrent map iteration and map write`
- 严重度：**低**（关闭路径通常单线程执行，理论 race）

### 2. Engine.Schedulers 暴露内部 map 引用（死代码）

- 位置：[internal/engine/engine.go:1051-1053](internal/engine/engine.go#L1051-L1053)
- 现状：`func (e *Engine) Schedulers() map[string]Scheduler { return e.schedulers }` 直接返回内部 map
- 风险：调用方可绕过 schedMu 读写内部 map；QA 全仓 grep 无任何调用方，等同死代码
- 严重度：**极低**（无调用方）

## 目标

- 隐患 1：Stop 的 range-delete 加 schedMu 保护（或先 snapshot 再解锁后逐个 Stop）
- 隐患 2：删除 `Schedulers()`，或改为返回 snapshot（先确认确无调用方）

## 子任务

- [ ] 隐患 1：Stop range-delete 加锁（需 designer 确认与 schedMu 既有持锁点不冲突 / 不死锁）
- [ ] 隐患 2：删除 `Schedulers()` 或改 snapshot（grep 复核无调用方）
- [ ] 回归 `-race -count=3 ./internal/engine/` 零 WARNING

## 验收标准

- [ ] 两处隐患修复
- [ ] `-race -count=3 ./internal/engine/` 零 `WARNING: DATA RACE`
- [ ] `go test ./...` 通过

## 备注

- 发现于 [[20260705-autochat-episodiccounters-map-race]] QA D 节同族扫描
- **P3**：理论 race / 死代码，非活跃 race，可在后续批次处理
- 实施前建议 designer 快速确认 Stop 加锁方案是否与既有 schedMu 持锁点死锁
