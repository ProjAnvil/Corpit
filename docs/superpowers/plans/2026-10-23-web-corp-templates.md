# 实施计划：前端按模板创建公司 + 公司切换

日期：2026-10-23
分支：`feat/corp-templates`（承接 2026-10-22 的模板体系）
上游设计：`docs/superpowers/designs/2026-10-22-corp-templates.md`

---

## 现状调研结论

1. **前端完全没有创建公司的入口**。公司是「已存在的前提」——`App.vue` 启动直接
   `corpStore.loadAll()`，没有空态分支；`CorpHeader` 是只读展示；`OrgOverview` 是只读卡片。
   `POST /api/v1/corps` 在前端零调用，唯一调用方是后端测试。
2. **`GET /corp` 返回的是 `corps[0]`**（`handlers.go:256`），不是引擎当前激活的公司。
   单公司场景下两者一致，所以这个语义错误一直没暴露。
3. **`Engine.Stop()` 故意把 agent runtime 留在 registry 里**（DSN_42 W1 注释：
   "Stop→Start must keep working"）。这是为同公司重启设计的，切换公司必须先清理 registry，
   否则新旧公司的员工会混在一起。
4. `StartWithCorpID(ctx, corpID)` 已存在，是切换的现成落点。
5. 前端测试基建完整：Vitest 4 + @vue/test-utils（53 个 spec，`__tests__/*.spec.ts`），
   Playwright 1.63（`web/e2e/`，后端全 mock）。

## 已确认的设计决策（用户 2026-10-23 拍板）

- 入口放在**设置 → 概览页**（`OrgOverview`）的公司信息卡上。
- 创建成功后**切到新公司**，为此后端补一个切换接口。

---

## API 契约

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/v1/corp-templates` | 已有。返回 5 个模板摘要 |
| POST | `/api/v1/corps` | 已有。body `{name, mission, template_id?}` → 201 |
| **POST** | **`/api/v1/corp/switch`** | **新增**。body `{corp_id}` → 200 返回切换后的公司 |

`GET /corp` 语义修正：返回**引擎当前激活的公司**，而不是 `corps[0]`。
单公司场景行为不变（引擎启动时用的就是 `corps[0]`）。

---

## 任务拆解

### 后端

- [ ] `Engine.SwitchCorp(ctx, corpID)`（`internal/engine/engine.go`）
      顺序：`Stop()` → 逐个 `AgentRegistry.Unregister` → `StartWithCorpID`。
      停止阶段失败不能吞掉：返回错误让调用方知道切换没完成。
- [ ] `Handler.SwitchCorp` + `switchCorpReq`（`internal/api/handlers/handlers.go`）
      校验 corp 存在（不存在 → 404）。
- [ ] 路由 `api.Post("/corp/switch", h.SwitchCorp)`（`internal/api/server.go`）
- [ ] `GetCorp` 改为按 `engine.CorpID()` 取当前公司
- [ ] 测试：`SwitchCorp` 成功后 `CorpID()` 变化、registry 只含新公司员工；
      切到不存在的公司报 404；HTTP 层覆盖 200/404

### 前端

- [ ] `web/src/types/index.ts`：加 `CorpTemplate`
- [ ] `web/src/api/client.ts`：加 `listCorpTemplates` / `createCorp` / `switchCorp`
- [ ] `web/src/stores/corp.ts`：加 `createCorp` / `switchCorp` action
- [ ] 新组件 `web/src/components/CreateCorpDialog.vue`：模板卡片选择 + 名称 + 使命
      （使命默认取模板自带，可改）
- [ ] `web/src/views/settings/OrgOverview.vue`：公司信息卡上加「新建公司」按钮
- [ ] **同步补齐所有 `vi.mock('@/api/client', ...)` 全量工厂**（现有 53 个 spec 里
      凡是整模块 mock 的，新函数不列进去会是 `undefined`）

### 测试

- [ ] 前端单测：API client（stub fetch，照抄 `python-bridge.spec.ts` 风格）
- [ ] 前端单测：`CreateCorpDialog` 组件（模板渲染、选中、提交、错误处理）
- [ ] 前端单测：`corp` store 的 create/switch action
- [ ] 前端 E2E：`web/e2e/fixtures.ts` 的 `resolve()` 补 `GET /corp-templates`、
      `POST /corps`、`POST /corp/switch` 三个分支
- [ ] 前端 E2E：新 spec，走完「设置 → 新建公司 → 选模板 → 创建 → 切换」全流程
- [ ] 后端：`make test` 全绿

---

## 风险

| 风险 | 处理 |
|---|---|
| `Stop()`→`Start()` 之间 registry 残留 | SwitchCorp 里显式 Unregister 全部旧 runtime |
| 切换时正在跑的群聊 scheduler | `Stop()` 已含 `schedReg.StopAll()`，切换后新公司房间为空，符合预期 |
| 改 `GetCorp` 语义可能破坏既有测试 | 单公司下 `corps[0]` 即当前公司，行为一致；跑全量验证 |
| 新增 API 会让整模块 mock 的 spec 拿到 `undefined` | 逐个 spec 补工厂；`bun run test:unit` 兜底 |
| 后端返回 400 时 body 是纯文本 | 前端拿不到具体文案，提交前自行校验 template_id 在列表内 |

## 子代理审计与修复

两份审计（后端正确性 / 前端实现与测试质量），结论都是「先别合」。修完如下：

### 后端三个 Critical

1. **无并发保护**。`StartWithCorpID` 原地替换引擎十几个字段，`CorpID()` 裸读 → data race；
   两个并发切换会把两家公司的 agent 注册进同一个 registry。
   修法：`corpMu`（保护 corp 身份读写）+ `switchMu`（串行化切换）。
2. **回滚失败后引擎永久 stopped**。新公司启动失败会回滚，回滚也失败时只打一行日志，
   进程还在监听但所有 agent 能力全废。修法：回滚失败把「引擎已停止」写进返回的 error。
3. **`ResumeCorp` 跳回 `corps[0]`**。它调 `Start()`，永远启动第一行公司——
   这是改 `GetCorp` 语义后直接引入的不一致。修法：resume 改用 `engine.CorpID()`。

### 前端三个 Major

1. **切换部分失败被静默吞掉**。`fetchAgents`/`fetchDepartments` catch 不抛，
   `switchCorp` 的 `Promise.all` 照样 resolve → 界面「新公司 + 旧员工」混装 + 假成功 toast。
   修法：加 rethrow 参数，失败时清空组织树；toast 依据真实结果。
2. **模板卡片键盘不可达**。裸 `<div @click>` 无 role/tabindex/键盘事件，
   核心功能键盘用户用不了。修法：改 `<button role="radio" aria-checked>` + radiogroup，dialog 支持 Esc。
3. **切换失败文案误导**。公司其实已建成，文案却像没建成，用户会重复创建（后端 name 无唯一校验）。
   修法：文案改为「公司「X」已创建，但切换失败」。

### 两条待办：论证与修复

后续按「先论证再动手」重做了一遍，结论比审计建议的方案更简单。

#### 1. 切换窗口保护 —— 不需要新状态

审计建议引入 `EngineStatusSwitching`。查证后发现**不需要**：`Stop()` 本来就把
`status` 置为 stopped，切换窗口的 `Status()` 就是 stopped。所以只要让关键接口
检查「引擎在不在跑」，切换中和用户主动暂停两种情况就一起覆盖了，比新增一个状态值更小。

修法：`requireRunning()` helper，`Status() != running` 时返回 503，
加在会启动调度器或会往 registry 塞 runtime 的接口上
（`SendMessage` / `CreateRoom` / `RetryAgent` / `CancelRoom` / `CreateAgent`）。
只读接口不加——暂停时浏览房间不该报错。

审计复核时发现一处真实漏洞：**`status.Store(Stopped)` 原本在 `Stop()` 的末尾**，
而 `Stop()` 里先跑 `schedReg.StopAll()` 再关 provider。那段窗口里 `Status()` 仍是
running，请求会通过检查并在 `StopAll` 之后注册出一个孤儿调度器。
修法是把置位移到 `Stop()` 的第一条语句（全仓库没有用 `Status()` 做流程控制，安全）。

#### 2. `AgentRegistry.Clear()`

新增 `Clear() int`，一次写锁内换掉整张 map，替代 `List()` 快照 + 逐个 `Unregister`。

#### 3. 顺带：29 个 spec 的 mock 工厂

29 个 spec 手抄了 `vi.mock('@/api/client', () => ({...}))` 工厂，新加的 API 在其中 27 个
里缺失，一旦被调用就是 `undefined`。改成从真实模块的 key 自动生成 `vi.fn()` 兜底，
显式 stub 优先——以后加 API 不用再改任何 spec。

（中途先试过「展开真实实现兜底」，审计指出那会把响亮的 `TypeError` 换成可能被 store
吞掉的真 fetch，所以改成自动全 mock。）

#### 已知留白

`requireRunning()` 是 check-then-act，收窄窗口但不消除竞态。要彻底消除得让 handler
拿读锁、`SwitchCorp`/`PauseCorp` 拿写锁，属更大的改造，本次不做。

## 验收

1. 设置 → 概览能看到「新建公司」，打开对话框列出 5 个模板。
2. 选「独立游戏工作室」→ 填名 → 创建成功 → 界面切到新公司（顶栏公司名变化）。
3. `bun run test:unit --run` 全绿；`bun run test:e2e` 全绿；`make test` 全绿。
4. `bun run type-check` 无错误。
