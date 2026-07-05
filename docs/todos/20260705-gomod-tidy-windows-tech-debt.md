---
id: "20260705-gomod-tidy-windows-tech-debt"
title: "技术债：go.mod windows 平台 tidy 提示（golang.org/x/sync should be direct）"
status: pending
assignee: engineer
priority: P3
created: "2026-07-05"
updated: "2026-07-05"
tags: [tech-debt, go-mod, windows, lint]
depends_on: []
---

# 技术债：go.mod windows 平台 tidy 提示（golang.org/x/sync should be direct）

## 背景

Windows 交叉编译 Setsid 修复（[[20260705-windows-cross-compile-setsid]]）验收期间，LSP 报：

```
go.mod:69 golang.org/x/sync should be direct [windows,amd64] (go mod tidy)
```

QA 已核实：这是 **main 既有问题**——`git stash --include-untracked` 回干净 main 跑 `GOOS=windows go mod tidy -diff` 产生**完全相同**的 diff，与 Setsid 修复无关。windows build 仍 exit 0，不阻断。

## 目标

`GOOS=windows go mod tidy` 后 go.mod 干净，三平台 tidy 无 diff。

## 子任务

- [ ] `GOOS=windows go mod tidy`（把 `golang.org/x/sync` 提为 direct 依赖）
- [ ] `GOOS=linux go mod tidy` 与 `GOOS=darwin go mod tidy` 确认无副作用
- [ ] 三平台 `go build ./...` + `go test ./...` 回归

## 验收标准

- [ ] 三平台 `go mod tidy -diff` 均为空
- [ ] 三平台 build + test 通过

## 备注

- 优先级 **P3**：不阻断 build，仅 tidy 提示
- 既有问题，借 Setsid 修复验收之机暴露
- 关联：[[20260705-windows-cross-compile-setsid]]
