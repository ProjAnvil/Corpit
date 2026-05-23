---
id: "20260523-docker-deploy"
title: "创建 Dockerfile 和部署文档"
status: pending
assignee: lead
priority: P1
created: "2026-05-23"
updated: "2026-05-23"
tags: [deploy, infra]
depends_on: []
---

# 创建 Dockerfile 和部署文档

## 目标

创建容器化部署方案，使 Corpit 可通过 Docker 一键启动。

## 实际现状（源码核实）

- 无 Dockerfile、无 docker-compose.yml、无部署文档
- Makefile 支持 `make build` 编译 Go 二进制
- Web 前端通过 Go embed 嵌入，构建流程在 Makefile 中
- 使用 SQLite，无需外部数据库依赖

## 子任务
- [ ] 创建多阶段 Dockerfile：Go 编译阶段 + Vue 构建阶段 + 精简运行镜像（alpine/distroless）
- [ ] 创建 docker-compose.yml 示例（含数据卷挂载持久化 SQLite）
- [ ] 创建 docs/deploy.md 部署指南（Docker 方式 + 原生方式）
- [ ] 验证 `docker compose up` 能启动完整服务

## 验收标准
- [ ] `docker compose up` 能启动 Corpit 服务
- [ ] Web UI 可访问，API 正常响应
- [ ] 数据持久化（重启后数据不丢失）
- [ ] 部署文档步骤可执行

## 备注

SQLite 无外部依赖，Docker 化相对简单。注意数据卷挂载路径。
