# 设计文档：公司模板体系（Corp Templates）

日期：2026-10-22
分支：`feat/corp-templates`
状态：已确认（用户 2026-10-22 拍板三个决策点）

---

## 1. 背景

Corpit 现在只有 1 个公司模板和 16 个岗位模板，全部硬编码在
`internal/engine/seed.go`。`corpit init` 只能改公司名和 Mission，
组织架构固定为 IT 公司的 3 部门 + 4 名员工。

一人公司（OPC）的用户不是只有软件开发者。竞品 OMC 已经开出游戏工作室、
漫画工作室、研究实验室、CMO 公司等多种形态。Corpit 缺这套能力。

### 1.1 现状的两个硬伤

**硬伤一：模板不可选择。** `SeedDefaultCorp` 和 `SeedCorpFromWizard`
都直接调 `seedITCorp`。没有任何公司级模板的抽象。

**硬伤二：`SyncRoleTemplates` 会污染其他公司。** 每次启动，
`engine.go` 调 `SyncRoleTemplates`，该函数无条件把
`defaultRoleTemplates(corpID)` 的 16 个 IT 岗位灌进当前 corp。

现在只有一种模板，这个 bug 看不出来。加了模板后，
游戏工作室每次启动都会被灌入一批「后端工程师」「数据工程师」。
**这是本次改造必须先修掉的前置问题。**

---

## 2. 目标与非目标

### 目标

1. 提供 5 个契合一人公司的公司模板，每个含部门、岗位模板、初始员工小队。
2. 模板定义为 YAML 资源文件，`go:embed` 打进二进制。加模板不改 Go 代码。
3. `corpit init --template X` 与 API 都能选模板。
4. 修掉 `SyncRoleTemplates` 的跨模板污染。

### 非目标

1. **不做用户自定义模板。** 不做 `corp_templates` 数据库表，不做模板编辑器。
   模板是随二进制发布的资源，不是用户数据。
2. **不改前端。** `web/src/views/AgentsView.vue` 硬编码了 4 个 category
   的展示顺序，但有「其他」兜底。新模板的岗位全部复用现有 4 个 category，
   前端零改动即可正确分组。
3. **不新增软技能包。** 岗位只能引用现有 4 个内置包：
   `structured-breakdown`、`five-whys`、`divergent-thinking`、
   `stakeholder-perspective`。

---

## 3. 模板筛选判据

判据不是「行业热不热」，是**交付链路能不能全部收敛到数字产物**。

| 可做 | 不可做 |
|---|---|
| 交付物是文件（代码、图、文、表、音视频） | 要牌照（律所、医疗、金融） |
| 履约在线上完成 | 要线下履约（餐饮、零售、带看） |
| 责任主体可以是一个人 | 要重资产或用工主体（制造、人力外包） |

**跨境电商不做。** 用户的判断成立。选品、供应链、物流、清关、
退换货、跨境支付，任一段都有 AI 无法闭环的物理与合规责任。

### 3.1 五个模板

| ID | 名称 | 定位 | 部门 | 岗位数 | 初始员工 |
|---|---|---|---|---|---|
| `it-studio` | 软件工作室 | 现有模板迁移，保持向后兼容 | 3 | 16 | 4 |
| `game-studio` | 独立游戏工作室 | 小团队做出能被记住的独立游戏 | 4 | 12 | 5 |
| `content-studio` | 内容工作室 | 自媒体、短剧、漫画、虚拟偶像 | 4 | 10 | 5 |
| `research-lab` | 研究与咨询机构 | 可复核的行业研究与尽调 | 4 | 9 | 5 |
| `growth-agency` | 品牌与增长营销 | 小预算花出大声量 | 4 | 9 | 5 |

默认模板仍是 `it-studio`，保证所有存量公司、测试、eval harness 行为不变。

### 3.2 岗位设计原则

每个模板的岗位覆盖一条完整交付链，不堆人头：

- **一个决策者**（CEO，max_count=1）
- **一到两个 VP/总监**，把决策翻译成可执行的规格
- **若干 Manager**，管一条子链路
- **若干 IC**，具体产出

初始小队 4-5 人，覆盖「决策 → 设计 → 生产 → 交付」最短闭环。

---

## 4. 数据模型

### 4.1 YAML 资源

位置：`internal/templates/corps/<id>.yaml`

```yaml
id: game-studio
name: 独立游戏工作室
mission: 用一支小而精的团队，做出让人记住的独立游戏
summary: 适合独立游戏与小游戏研发。交付物是可运行的构建、美术资源与测试报告。

departments:
  - name: Executive
    description: 制作决策与项目统筹
  - name: Design
    description: 玩法、数值与关卡设计

roles:
  - name: producer
    display_name: 制作人
    level: CEO
    category: executive
    max_count: 1
    skills:
      - structured-breakdown
    persona: |
      我是一名独立游戏制作人……

team:
  - name: Iris Lin
    role: producer
    department: Executive
    reports_to: ""
    temperament: steady
```

字段约束：

| 字段 | 取值 | 说明 |
|---|---|---|
| `level` | `CEO` / `VP` / `Manager` / `IC` | 决定工具权限矩阵，见 `toolsForLevel` |
| `category` | `executive` / `engineering` / `product` / `operations` | UI 分组，复用现有四值 |
| `max_count` | 整数，0 = 不限 | 创建员工时校验，见 `handlers.go` |
| `skills` | 现有 4 个内置包名 | 启动时 pinned 装配 |
| `temperament` | `steady` / `balanced` / `lively` | 映射 LLM temperature 0.3/0.6/0.9 |

### 4.2 模型 ID 不进 YAML

YAML 不写 `default_provider` / `default_model`。
加载器统一填 `provider.DefaultModelFor(provider.PartnerAnthropic)`。

理由：模型 ID 会随供应商演进而变。YAML 是资源，不该随代码里的常量漂移。
参考 `migrations.go` 里 v21/v22/v23 三连迁移退休旧 `claude` provider 的教训。

### 4.3 corps.template_id

新增列，记录这家公司由哪个模板生成。`SyncRoleTemplates` 靠它决定同步哪套岗位。

```sql
ALTER TABLE corps ADD COLUMN template_id TEXT NOT NULL DEFAULT 'it-studio';
```

存量公司全部落到 `it-studio`，与现状一致。

**为什么不用 `corps.config` 的 JSON？**
`config` 已经被 memory engine 配置占用。混在一个 JSON 里会增加读写双方的解析负担。
独立列可以直接 `WHERE template_id = ?`，也能加索引。

---

## 5. 关键设计决策与取舍

### 决策一：YAML + embed，而不是数据库表

| 方案 | 取舍 |
|---|---|
| **YAML + embed（选）** | 模板随二进制发布，版本一致；加模板是加文件，不是改代码；`go:embed` 零运行时 IO |
| Go 常量 | 现状扩展，加 5 个模板后 `seed.go` 膨胀到 2000+ 行 |
| 数据库表 | 支持用户自定义，但要加表、API、前端，工作量翻几倍，超出本次目标 |

代价：用户不能自定义模板。这是明确的非目标。

### 决策二：category 复用现有四值

新模板的岗位按语义映射到现有 category：

| category | 承接的岗位 |
|---|---|
| `executive` | 制作人、主编、管理合伙人、品牌总监及其 VP 层 |
| `engineering` | 客户端/引擎工程师、剪辑、投放优化、数据分析 |
| `product` | 策划、美术、设计、编剧、研究员 |
| `operations` | 发行、社媒、商务、客户成功 |

代价：游戏工作室的「概念美术」归入 `product`，语义略宽。
收益：前端零改动。category 本质是 UI 分组维度，不是 taxonomy。

### 决策三：向后兼容 seed 入口

保留 `SeedCorpFromWizard(ctx, name, mission, claudeCfg)` 签名，
内部走默认模板 `it-studio`。新增：

```go
func (e *Engine) SeedCorpFromTemplate(
    ctx context.Context, templateID, corpName, mission string,
    claudeCfg *config.ClaudeConfig,
) error
```

`tests/eval/scenario_env.go` 与 `cmd/corpit` 的调用点无需改动。

---

## 6. 风险

| 风险 | 处理 |
|---|---|
| `seed_test.go` 断言 16 个岗位 | it-studio 模板保持 16 个岗位、4 名员工、3 个部门，断言不变 |
| eval harness 假设 IT 公司 | 默认模板不变，`scenarioCorpName` 路径不受影响 |
| 岗位 DisplayName 在同一 corp 内重复 | 加载器校验唯一性，`applyRoleDefaultSkills` 靠 DisplayName 匹配 |
| `team` 引用了不存在的 role/dept | 加载器在解析期报错，fail fast |
| 非 it-studio 公司缺 `template_id` | migration 默认值 `it-studio` 兜底 |

---

## 7. 验收标准

1. `corpit init --template game-studio --name X` 建出游戏工作室：
   4 个部门、12 个岗位模板、5 名员工，汇报链完整。
2. 该公司重启后（触发 `SyncRoleTemplates`），岗位模板仍是 12 个，
   **不出现任何 IT 岗位**。
3. 存量 it-studio 公司的 16 个岗位、4 名员工、3 个部门完全不变。
4. `GET /api/v1/corp-templates` 返回 5 个模板摘要。
5. `go test ./...` 全绿，`go vet ./...` 无新增告警。
