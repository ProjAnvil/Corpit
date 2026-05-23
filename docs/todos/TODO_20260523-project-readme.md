---
id: "20260523-project-readme"
title: "创建项目 README.md"
status: pending
assignee: lead
priority: P0
created: "2026-05-23"
updated: "2026-05-23"
tags: [docs, onboarding]
depends_on: []
---

# 创建项目 README.md

## 目标

为项目根目录创建入口文档，让新用户（或新 Agent session）能快速了解项目是什么、怎么用。

## 实际现状（源码核实）

- 项目根目录无 README.md
- docs/ 下有 56 个设计/计划文档，信息丰富但无入口
- CLI 命令 `corpit init/start` 在 Makefile 中有定义
- 配置结构定义在 `internal/config/config.go`

## 子任务
- [ ] 编写项目简介（Corpit 是什么、解决什么问题）
- [ ] 列出核心功能特性
- [ ] 编写快速开始（安装 → 初始化 → 启动 → 使用）
- [ ] 添加架构概览和目录结构说明
- [ ] 添加配置说明（引用 configs/example.yaml）

## 验收标准
- [ ] README.md 存在于项目根目录
- [ ] 包含可执行的安装和启动步骤
- [ ] 新用户能在 5 分钟内理解项目并完成首次启动

## 备注

优先参考 docs/ 下的设计文档提炼关键信息。中文撰写。
