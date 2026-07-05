---
id: "20260705-windows-cross-compile-setsid"
title: "Windows 交叉编译修复：cmd/corpit Setsid 字段在 syscall.SysProcAttr 不存在"
status: pending
assignee: engineer
priority: P2
created: "2026-07-05"
updated: "2026-07-05"
tags: [windows, cross-compile, build, syscall, bug]
depends_on: []
---

# Windows 交叉编译修复：cmd/corpit Setsid 字段在 syscall.SysProcAttr 不存在

## 背景

DSN_28 Phase 2 验收三平台 `CGO_ENABLED=0 go build ./...` 时发现 Windows 编译失败：

```
cmd/corpit/commands.go:471:31: unknown field Setsid in struct literal of type "syscall".SysProcAttr
```

已独立核实（Lead + QA 双重确认）：这是 **main 分支既有 bug**，与 DSN_28 chromem-go 引入无关：
- `cmd/corpit/commands.go:471` engineer 未改动（git diff 为空）
- `git stash --include-untracked` 到干净 main 跑同样 windows build，同样报错

根因：`syscall.SysProcAttr.Setsid` 字段只在 POSIX 系统（linux/darwin）存在，用于
创建新会话脱离控制终端；Windows 的 `syscall.SysProcAttr` 结构体没有这个字段，编译期
直接报 unknown field。这是典型的"跨平台 syscall 字段未做条件编译"问题。

## 影响

- **阻断 Windows 部署**：Windows 平台无法 `go build`，纯 Go 二进制无法在 Windows 交付
- 不影响 linux/darwin：两平台编译正常，Setsid 行为有效
- 与 DSN_28 chromem-go 引入无关（chromem-go 三平台均编译通过）

## 目标

`GOOS=windows CGO_ENABLED=0 go build ./...` 成功，且不破坏 linux/darwin 现有 Setsid 行为。

## 子任务

- [ ] `git blame cmd/corpit/commands.go:471` 定位引入 commit 与上下文，理解 Setsid 的
      业务用途（大概率是后台进程/守护进程脱离控制终端）
- [ ] 调研修复方案，候选：
      - **方案 A（推荐）**：条件编译——把 Setsid 设置拆到单独文件，用 `//go:build !windows`
        包裹；Windows 用 `//go:build windows` 的 stub 文件（SysProcAttr 不设 Setsid）
      - **方案 B**：运行时 `runtime.GOOS != "windows"` 判断后再设 Setsid（但字段访问
        本身就是编译期错误，需配合条件编译或 unsafe，不如方案 A 干净）
      - 方案 C：用 `cmd/exec` 或第三方库（如 `go-daemon`）抽象跨平台 daemon 行为——
        重，不推荐除非已有 daemon 抽象需求
- [ ] 实施修复（engineer 判断选哪个方案，给理由）
- [ ] 验证：`GOOS=windows CGO_ENABLED=0 go build ./...` 成功
- [ ] 回归：`GOOS=linux CGO_ENABLED=0 go build ./...` 与 `GOOS=darwin CGO_ENABLED=0 go build ./...`
      仍成功，Setsid 行为不变（如有相关守护进程/后台运行测试，确认仍通过）

## 验收标准

- [ ] `GOOS=windows CGO_ENABLED=0 go build ./...` 成功
- [ ] `GOOS=linux CGO_ENABLED=0 go build ./...` 成功
- [ ] `GOOS=darwin CGO_ENABLED=0 go build ./...` 成功
- [ ] linux/darwin 的 Setsid/守护进程行为不变（现有测试零修改通过）
- [ ] （建议）在 CI 或本地构建脚本加入三平台交叉编译矩阵，防止未来再次回归

## 备注

- 发现于 DSN_28 Phase 2 验收，但**不属于 DSN_28**——是 main 既有 bug 借验收之机暴露
- 优先级 P2：阻断 Windows 部署，但 linux/darwin 可用，非紧急
- 修复后可考虑把"三平台交叉编译"加入项目默认 CI 矩阵（目前似乎没有，否则这个 bug 早该被拦截）
