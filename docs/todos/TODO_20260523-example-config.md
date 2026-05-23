---
id: "20260523-example-config"
title: "创建 configs/example.yaml 示例配置"
status: pending
assignee: lead
priority: P0
created: "2026-05-23"
updated: "2026-05-23"
tags: [config, onboarding]
depends_on: []
---

# 创建 configs/example.yaml 示例配置

## 目标

创建示例配置文件，使 CLI init 命令可用，新用户有配置参考。

## 实际现状（源码核实）

- configs/ 目录为空（仅 .gitkeep）
- CLI init 命令引用 `-c configs/example.yaml`，文件不存在
- 配置结构定义在 `internal/config/config.go`，使用 Viper 加载
- 极简化设计：仅 server/storage/logging/frontend 四个配置段

## 子任务
- [ ] 阅读 config.go 确认所有配置项和默认值
- [ ] 创建 configs/example.yaml，每个配置项添加中文注释
- [ ] 包含 server/storage/logging/frontend 四个配置段
- [ ] 添加常用配置示例（如端口修改、日志级别、SQLite 路径）

## 验收标准
- [ ] configs/example.yaml 存在且格式正确
- [ ] `corpit init -c configs/example.yaml` 能成功初始化
- [ ] 每个配置项都有中文注释说明

## 备注

配置极简化，业务配置全部 DB 化，example.yaml 只需覆盖基础启动配置。
