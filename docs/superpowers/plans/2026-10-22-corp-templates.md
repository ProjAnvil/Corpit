# 实施计划：公司模板体系（Corp Templates）

日期：2026-10-22
分支：`feat/corp-templates`
设计文档：`docs/superpowers/designs/2026-10-22-corp-templates.md`

## 目标

给 Corpit 加 5 个契合一人公司的公司模板（含岗位与初始员工），
模板以 YAML 资源形式 `go:embed` 进二进制，
并修掉 `SyncRoleTemplates` 把 IT 岗位灌进所有公司的问题。

## 任务拆解

### Task 1: 模板资源目录 + 5 个 YAML

- [x] 新建 `internal/templates/corps/`
- [x] `it-studio.yaml` —— 从 `seed.go` 原样迁移 16 岗位 / 3 部门 / 4 员工
- [x] `game-studio.yaml` —— 4 部门 / 12 岗位 / 5 员工
- [x] `content-studio.yaml` —— 4 部门 / 10 岗位 / 5 员工
- [x] `research-lab.yaml` —— 4 部门 / 9 岗位 / 5 员工
- [x] `growth-agency.yaml` —— 4 部门 / 9 岗位 / 5 员工

约束：category 只用现有 4 值（前端零改动）；skills 只用现有 4 个内置包；
不写 model id（由加载器填 `provider.DefaultModelFor`）。

### Task 2: 模板加载器

- [x] `internal/templates/templates.go`：`go:embed corps/*.yaml` + 解析 + 校验
- [x] 校验项：岗位名与 display_name 唯一、level/category/temperament/skills 取值合法、
      恰好 1 个 CEO、team 引用的 role/dept 存在、`reports_to` 只指向更早的成员
- [x] `sync.Once` 缓存，每进程解析一次
- [x] person a 在解析期 `TrimSpace`（YAML 块标量的尾换行是格式产物，不是内容）
- [x] 测试：`internal/templates/templates_test.go`（10 个用例）

### Task 3: corps.template_id

- [x] `migrations.go`：新增 `ddlGlobalV7`，挂在 **global 链 V7** 与 **full-schema 链 V25**
- [x] `corp_repo.go`：`Corp.TemplateID` 读写；`Update` 不改该列（模板写一次，不随改名变）
- [x] 新增 `repository.DefaultCorpTemplateID`，测试守护它与迁移默认值一致

> 踩坑记录：第一版把迁移挂到了 per-corp 链，报 `no such table: corps`。
> corps 表在 global 库。已加 `TestMigrateCorp_HasNoCorpsTable` 防止复发。

### Task 4: seed 改造

- [x] `seed.go` 删除 `seedITCorp` / `defaultRoleTemplates` 两个硬编码函数
- [x] 新增 `SeedCorpFromTemplate(ctx, templateID, name, mission, claudeCfg)`
- [x] `SeedDefaultCorp` / `SeedCorpFromWizard` 保留签名，委托给默认模板
- [x] `SyncRoleTemplates` 改为先读 corp 的 `template_id` 再决定同步哪套岗位
- [x] `PatchAgentDefaults` 先从 role template 取 persona，回退到硬编码 map
- [x] 测试：`internal/engine/seed_templates_test.go`

### Task 5: CLI + API 入口

- [x] `corpit init --template <id>`；未给 `--mission` 时用模板自带 mission
- [x] 新增 `corpit templates` 列出可用模板
- [x] `GET /api/v1/corp-templates` + `POST /api/v1/corps` 支持 `template_id`
- [x] `CorpManager.CreateCorpWithTemplate`（`CreateCorpWithEngine` 委托它，保持兼容）

## 验收

| 项 | 结果 |
|---|---|
| `go build ./...` | 通过 |
| `go vet ./internal/... ./cmd/...` | 无告警 |
| `go test ./internal/... ./cmd/...` | 17 个包全绿（含新增的 `internal/templates`） |
| `go test -tags=eval ./tests/eval/` | 通过，IT 公司假设未受影响 |
| `go vet ./...` | 无告警 |
| 端到端 `corpit templates` | 5 个模板，标注默认 |
| 端到端 `init --template game-studio` | 4 部门 / 12 岗位 / 5 员工，mission 取自模板 |
| 端到端 数据库核对 | `template_id='game-studio'`，岗位全为游戏岗，无 IT 岗 |
| 端到端 默认 `init` | `template_id='it-studio'`，16 岗位 / 4 员工 / 3 部门，与基线一致 |
| 端到端 `init --template law-firm` | 拒绝并列出可用模板，不落库 |

## 子代理审计与修复

实现完成后派了两个子代理做两段式评审（规格符合度 / 代码质量）。
审计结论：无 Critical，规格 5 条验收全部符合，向后兼容证据充分，非目标三条零越界。

审计发现并已修复：

| 问题 | 严重度 | 修复 |
|---|---|---|
| `validate()` 里 `seenMembers` 在 `reports_to` 检查前插入，导致自引用能通过 | Major | 加显式自指检查，插入移到末尾 |
| 默认模板 id 在 registry / repository / 迁移 SQL 三处硬编码，缺交叉测试 | Major | 加 `TestDefaultTemplateIDsAgree` |
| `corp_repo.go` 注释引用了不存在的迁移名 `ddlCorpV21` | Minor | 改为 `ddlGlobalV7` |
| `TestAll_CachedAndStable` 是恒真断言（比较同一个 slice） | Major | 改用 `assert.Same` 比指针 |
| `TestCreateCorp_NoTemplateIDUsesDefault` 缺 found 断言，静默通过 | Minor | 补 `assert.True(t, found)` |
| `validate()` 无任何负例测试 | Major | 加 19 个 table-driven 负例用例 |
| `corpit init --template` 校验太晚，拼错会先建目录和数据库 | Major | 校验提到 `--name` 检查之后 |
| `ListCorpTemplates()` 是死代码（只有测试调它） | Major | 删除函数与对应测试 |
| CLI 层无模板相关测试 | Major | 新增 `cm_templates_test.go`（5 个用例） |
| `templates.All()` 自身失败会被当成 400 而非 500 | Minor | 先判注册表健康再判 id |
| `personaByRoleFromTemplates` 静默吞掉错误 | Minor | 加 `logger.Warn` |
| `content-studio` 的 display_name 与 it-studio 重复 | Minor | 改为「动效设计师」 |
| 未知 template_id 会让 `SyncRoleTemplates` 每次启动报错 | Minor | 回退默认模板并告警 |

审计发现但**明确不修**（记录在案）：

- **it-studio 的 16 条 persona 文案质量落后于其余四个模板**（全是「我是……」开头）。
  不修的理由：这 16 条是存量公司的既有数据，改文案会通过 `SyncRoleTemplates`
  改写存量公司的 role template，违反验收标准第 3 条。留作独立变更。
- **`defaultPersonaForRole` 与 it-studio.yaml 的 16 条文案重复**。
  保留作 role template 缺失时的兜底，仅在注释中说明它不是真源。
- **`POST /api/v1/corps` 只记录 template_id，不建组织架构**。
  这是改动前就有的行为（API 建公司本就只建记录），不属本次范围。

## 后续（本次未做）

- 前端创建公司时选模板（API 已就绪，UI 未接）
- 用户自定义模板（明确列在设计文档的非目标里）
