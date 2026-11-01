# DSN_41: Vectra 内置社交图谱引擎

> **状态:已实施(spec v2 + plan v2 双审计通过;实施见 git log `feat(engine)`)**
> **依赖:`github.com/projanvil/vectra`(同 org 仓库,零第三方依赖,纯标准库);初始 v0.2.1 → 2026-10 v0.6.0(DSN_43 升级)→ 2026-11-01 v0.14.4**
> **DSN_49 勘注(2026-11-01)**:本 DSN 的持久化形态已被 DSN_49 C3 取代——`ExportSnapshot`+3s debounce 单文件快照 → `vectra.Open(ModeAlways)` WAL 库(每帧 fsync 掉电零丢窗;`.bak` 回滚件由 Corpit 自建;corrupt 走整库隔离;Close 后写返回 `ErrClosed` 而非静默丢)。publisher 的 flush/dirty/debounce 链路已删除,发布职责(Clone→Seal→published)不变。快照路径沿用 `~/.corpit/corps/{corp}/social_graph.snapshot`(现为库主快照,同目录伴生 `.wal/` 目录与水位快照)。FTS 名字搜索/向量语义搜索见 DSN_49 C1/C2。
> **v0.14.4 升级适配(2026-11-01)**:vectra v0.7 起写路径改为「absorption window(吸收窗口)」模型——pend 写只有开窗 goroutine 自己能物化(publisher 的 `Clone()` 是非 owner,flush 无效),且 v0.7 溶解了 sealed 写门、v0.14 引入 Cypher 写语法。适配三点:(1) 所有 live 图写方法(`RecordInteraction`/`DecayAll`/`EnsureAgentNode`/`migrateFromLegacy`)的镜像段包进 `live.Batch`——Batch 边界无条件 `publishLayer`,跨 goroutine 安全,且多步写单层原子发布;(2) `live.SetAutoCompact(32)` 治理每写一层带来的层栈增长;(3) `CypherQuery` 入口 `vectra.CypherIsWrite` 预检拒绝写语句(DSN_43 只读契约改由适配层执行,见 `ErrSocialQueryReadOnly`)。同时 v0.13 的子句管线(WITH/UNWIND/OPTIONAL MATCH/重复 MATCH/SKIP)让 DSN_43 工具的可用查询语法自动扩宽。
> **关联:DSN_18(自动群聊与社交图谱原始设计)、DSN_21(关系图谱页面与 API)**
> **实施计划:[DSN_41_implementation_plan.md](DSN_41_implementation_plan.md)**

---

## 1. 背景与需求

Corpit 的社交图谱(员工关系图谱)自 DSN_18 起由 `internal/engine/social_graph.go` 承载,存储在 per-corp SQLite 的 `social_edges` 表(UPSERT 累积权重 + 读侧聚合打分)。该实现只有单点/单跳查询能力,无法表达二度人脉、信任链路、圈子结构等关系推理;且衰减(DecayAll)自 DSN_18 设计后从未接入生产调度,处于死代码状态。

Vectra(同 org,`projanvil/Vectra`)是嵌入式内存图引擎:v0.2.0 引入 `UpsertEdge`((src,dst,label) 三元组唯一、props 原地替换)/`DeleteEdge`/`DeleteNode`(级联)与墓碑压缩,v0.2.1 补齐 `EdgesOf` 与全批量路径的真 upsert 语义。其三元组唯一性与 `social_edges` 表的 `UNIQUE(from_id,to_id,edge_type)` 完全同构。

本设计将 Vectra 以**嵌入式 Go 库**形态(进程内直调,不用其 server/raft 与 MCP 模块)接入 Corpit,作为员工关系图谱的**默认且唯一**持久化与查询引擎。

**约束:不修改 Vectra 上游**(「不做拓展」)——所有适配均在 Corpit 侧完成,仅使用其 v0.2.1 公共 API。

**已核实的上游 API 边界(v0.2.1,设计约束的来源)**:
- 写态边 ID 追加不紧凑(墓碑存在时 `EdgeCount+EdgeByID` 枚举会漏边);**但 `ExportSnapshot` 导出前会压缩重编号**,故 `ImportSnapshot` 后的图 ID 密集,可一次性全量枚举重建索引;
- 写态无「按键读单边」API(`EdgesOf` 为 O(历史追加总数) 扫描);
- 写态 `Clone()` 对 props map 浅共享——**「整体替换、禁止就地修改」纪律**必须由调用方遵守;
- 密封态查询(`EdgesOf`/`Query`/`NeighborsOf`/`Stats`)免锁,基于压缩后的密集 ID。

## 2. 现状核实(设计前结论)

以下事实已逐一核实并经独立审计复核(锚点见附录 A):

1. **数据模型**:`social_edges` 表 `UNIQUE(from_id,to_id,edge_type)`,字段 weight/event_count/last_update/created_at。`SocialGraph` 对仓储的依赖面仅 5 个方法:`UpsertWithCap`/`WeightFromTo`/`SumWeightFrom`/`DecayAll`/`ListByAgent`。
2. **写入方**(全部经 `SocialGraph`,无绕过;**端点不限于 agent**):
   - `onboarding.go`:INVITED/INVITED_BY(入房邀请,**inviterID 可为字面量 `"human"`,engine.go:1642/1684 的 StartGroupChat/StartAutoGroupChat 均以 "human" 触发 Onboard**)+ CO_DISCUSSED×2;
   - `auto_chat_scheduler.go`:每条消息 CO_DISCUSSED(**发送者可为人类用户,无守卫**;`msg.SenderID` 直接入边)、@mention MENTIONED、回复后 REPLIED_TO、5 条窗口未回应 IGNORED;
   - 无删除路径:解雇(`FireAgent`)是软删除(仅置 status=offline,agent 行与边均保留);`DeleteByAgent` 生产零调用。
3. **读取方**:
   - 调度感知:`evaluateAgent` 每条消息对每个候选 agent 调 `GetRelationScore`(**人类发送者的边参与评分**:wPair/wTotal 不过滤非 agent 端点);
   - 动态人格:`agent.SocialGrapher` 接口(`GetRelationScore`+`GetInteractionRatio`)注入 system prompt;
   - onboarding 问候决策:`RecordInteraction(INVITED)` 后同流程内 `GetRelationScore`(**写后立读,必须 read-your-writes**);
   - HTTP API 三个端点**直接用 `SocialEdgeRepo`**(不经过 SocialGraph),前端 `RelationshipGraphView` 消费,DTO 含 `NormalizedWeight`;读侧 `filterKnownAgentEdges` 隐藏端点不在当前 agent 列表中的边(**因解雇为软删除,被解雇者的边现行仍可见**;human 边现行不可见)。
4. **衰减**:`DecayAll` 生产零调用(`startMemoryDecay` 1h ticker 只调记忆子系统);decayRate=0.02 硬编码于两处构造点。
5. **生命周期**:`SocialGraph` 无 goroutine 无 Stop;`InitManagers()`(engine.go:1517,**生产零调用,纯测试辅助**)会重建实例;`StartWithCorpID`(engine.go:310)在构造 SocialGraph(377)**之前**已设置 `e.corpName`,init 流程(commands.go:129)不调 Start、不构造 SocialGraph。
6. **配置**:社交图谱零配置项。
7. **`GetGroupEngagement` 生产零调用**(仅接口声明 + 测试)。
8. **go.mod**:`go 1.26.4`,无 replace 先例;Vectra 根模块要求 `go 1.27.2`;`Dockerfile:12` pin `golang:1.26-bookworm`(需同步);CI 用 `go-version-file: go.mod` 自动跟随;Makefile 无 go 版本 pin。

## 3. 目标与非目标

### 目标

1. **G1 存储替换**:`SocialGraph` 内部存储从 SQLite `social_edges` 表替换为进程内 Vectra 图,对外方法签名与语义(权重表、封顶 5.0、sigmoid 公式、基线 0.05、未知类型 0.10、**human/external 端点边一律保留且参与评分**)完全不变。
2. **G2 持久化**:图快照落盘(corp 目录内原子写),重启恢复;含一次性 legacy 表迁移。
3. **G3 API 读路径切换**:三个 social-graph 端点改读图快照,DTO 与过滤参数(types/min_weight/since)不变,前端零改动。
4. **G4 生命周期闭环**:agent 入职建/升级节点;引擎 Stop 时先停写者再落盘退出。
5. **G5 衰减接线**:补全 DSN_18 遗留——每日社交衰减接入现有 1h 定时循环;decayRate 进配置。
6. **G6 工程合规**:go 1.27 升级(含 Dockerfile 基镜像)、`make test`/`vet` 全绿、覆盖率不低于 96.6% 基线。

### 非目标

- 不修改 Vectra 上游任何代码;
- 不改权重语义/评分公式/EdgeWeights 数值;
- 不新增/修改 HTTP 端点与前端(二度人脉、最短路、SCC 圈子等遍历能力**留待后续 DSN**,本期只把引擎就位);
- 不删除 `social_edges` 表(冻结只读,处置留待后续 DSN);
- 不引入 Vectra server(raft)/MCP 模块;
- 不做多 corp 共享图(每 corp 独立图,与现状一致);
- **不改变解雇语义**(现行:边保留、API 仍可见;故本期**不接线 DeleteNode/级联清边**——审计确认原设想的「级联清边」是用户可见的行为变化且其动机「消除悬挂数据」在生产中不成立);
- 不实现 `speaker_selector` Phase 1 stub 的图谱激活。

## 4. 数据模型(Vectra 图映射)

### 4.1 节点与边

| 概念 | Vectra 表达 | 说明 |
|---|---|---|
| 端点节点 | `AddNode(key=端点ID, label, props)` | **惰性创建,不做 AgentRepo 门控**(与 SQLite 无外键语义一致):`EnsureAgentNode`(入职时调用)建/升级 `label="agent"`、props={name, role};其余端点(字面量 `"human"`、人类用户 ID)在首次入边时以 `label="external"`、props={} 创建 |
| 关系边 | `UpsertEdge(src=fromID, dst=toID, label=edgeType, props)` | 三元组唯一 ≡ 表 UNIQUE 约束;替换语义 ≡ UPSERT |
| 边属性 | `props = {weight: float64, event_count: int, last_update: RFC3339, created_at: RFC3339}` | `UpsertEdge` 整体替换;新值由适配层计算 |

edgeType 取值沿用 `EdgeWeights` 表(+ fallback 0.10),label 即 Vectra interning 标签名,按 label 过滤天然支持 `types` 查询参数。

**props 纪律(硬约束)**:Vectra `Clone()` 对 props map 浅共享、`UpsertEdge` 走整体替换——适配层**禁止就地修改任何从 Vectra 返回的 map**,一切更新必须构造新 map 后整体写入(Vectra 公共契约原文:"updates must replace (再次 AddNode/AddEdge), 禁止就地修改")。

### 4.2 适配层索引(sidecar)与读写双态

Vectra v0.2.1 写态没有「按键读单边」API,且写态枚举受墓碑影响(§1 已核实的上游边界)。为同时满足**点读 O(1)、写后立读、DecayAll 原子性**,适配层维护一个**权威索引**(sidecar),与 Vectra 图在**同一把写锁下双写**:

```go
type edgeKey struct{ from, to, edgeType string }
type edgeData struct{ weight float64; eventCount int; lastUpdate, createdAt time.Time }

type SocialGraph struct {
    mu        sync.Mutex                    // 单写者:sidecar+live 同锁双写;点读亦持锁
    idx       map[edgeKey]*edgeData         // 权威索引:点读/枚举/衰减的数据源
    nodeMeta  map[string]nodeInfo           // 节点集(label/props),同锁维护
    live      *vectra.Graph                 // 永不 Seal;遍历/持久化/发布投影
    published atomic.Pointer[vectra.Graph]  // 最近密封快照,免锁读
    pub       *graphPublisher               // 后台发布+落盘
    decayRate float64                       // 每日 λ
}
```

**不变式**:`mu` 持有期间 `idx` 与 `live` 内容一致(同一次临界区内先写 idx 再写 Vectra);`idx` 是点读/聚合/衰减的唯一数据源(不依赖 Vectra 写态读 API);`live/published` 承担遍历查询、快照持久化、API 全量读。一致性由单一双写代码路径保证(所有变更经 `applyMutation(key, fn)` 收口),测试断言双表示对账(rebuild 对拍,见 §8)。

```
                 ┌──────── mu(单写者) ─────────────────────────┐
写路径            │ idx map[edgeKey]*edgeData   ← 权威点读/枚举    │
RecordInteraction │ live *vectra.Graph(UpsertEdge) ← 遍历/持久投影  │
DecayAll          │ (同临界区双写;先 idx 后 Vectra)                │
                 └───────────────┬─────────────────────────────┘
                                 │ Wake(100ms 合并)
                                 ▼
                 publisher:mu→Clone→unlock→Seal→version CAS→published.Store
                                 │
                 API 快照读(全图 dump/边列表/stats,免锁)
                 未来遍历查询(二度人脉/最短路/SCC)
```

**读路径分级**:

- **点读(持锁,读 sidecar,read-your-writes + O(1))**:`GetRelationScore`/`GetInteractionRatio`/`GetGroupEngagement`。onboarding 的「记 INVITED 后立读打分」语义天然满足;**端点/边不存在时一律返回基线值,不向上传播 `ErrNodeNotFound`**(对齐现行 SQLite 语义,`TestGetRelationScore_NoEdge/_SelfRelation` 依赖)。
- **快照读(published,免锁)**:API 全图/按 agent 边列表/stats。启动时同步完成首次发布(Clone+Seal),消灭 published 为 nil 的窗口。

**恢复与重建**:`ImportSnapshot` 得到的图经导出压缩、ID 密集,启动时一次性 `for id in [0,EdgeCount): EdgeByID(id)` / 同法枚举节点,重建 `idx` 与 `nodeMeta`(此为写态全量枚举的唯一合法时机,依赖导出压缩这一上游保证)。

### 4.3 持久化格式与路径

- 格式:Vectra `ExportSnapshot()`(写态导出,v2 编码带 CRC32);恢复用 `ImportSnapshot()`(可继续写的 live 图)。
- 路径:`config.CorpDir(e.corpName)/social_graph.snapshot`(`e.corpName` 为空——测试与部分 harness——则持久化禁用 + debug 日志,显式 opt-out);`e.corpName` 由 `StartWithCorpID` 在构造前设置,init 流程不构造 SocialGraph,无需新增绑定 API。
- 写盘时机:脏后 debounce 3s + 60s 兜底周期 + DecayAll 后**解锁后**调用 FlushNow + Stop 时同步;临时文件 + fsync + 原子 rename(不用 Vectra `SaveFile`,其要求 Sealed 态)。
- **dirty 清除守卫**:发布/落盘时记录克隆时刻的 version,仅当 `current version == 克隆 version` 才清 dirty(照抄 Vectra `fsm.go:213-216` 的守卫)——否则该写只能等下次 Wake,杜绝「克隆后新写被 60s 兜底掩盖」超出 B3 承诺窗口。
- 损坏处理:加载失败时改名 `social_graph.snapshot.corrupt-{ts}` 并回退 legacy 表重建,error 日志。

### 4.4 一次性迁移(legacy 表 → 图)

`NewSocialGraph` 构造序列:

1. 快照文件存在 → `ImportSnapshot` → 全量枚举重建 sidecar → 完成(迁移幂等:文件存在即跳过表扫描);
2. 不存在 → 读 `social_edges` 表(仅 `ListAll`,只读):**逐条导入全部边,不做端点门控**(human/external 端点与现行 SQLite 语义一致地保留并继续参与评分);每个端点 `AddNode`(在 `AgentRepo` 中→`label="agent"`+name/role props,否则 `label="external"`),`UpsertEdge` 携带原 weight/event_count/last_update/created_at;随后同步落盘快照。
3. 迁移后 `social_edges` 表**冻结**:生产代码不再写入、不再读取(迁移读取器除外);表的删除留待后续 DSN。

## 5. 引擎与生命周期

### 5.1 SocialGraph 适配层(internal/engine/social_graph.go 重写内部)

方法映射(签名不变):

| 现方法 | 新实现(全部持 mu) |
|---|---|
| `RecordInteraction` | ensureNode(两端,`AddNode` 幂等)→ `idx` 读旧 weight/event_count → 新 weight=min(old+Δ, 5.0)(负值同样受封顶约束,与现行 `UpsertWithCap` 一致)、event_count+1、last_update=now → 双写(idx + `UpsertEdge` 新 props map)→ 解锁后 Wake |
| `GetRelationScore` | `idx` 点查 wPair + 遍历 sender 出边求 wTotal → sigmoid(公式/基线 0.05/γ=5.0 不变);**任意缺失→基线 0.05、无错误** |
| `GetGroupEngagement` | 循环 GetRelationScore 求均值(不变) |
| `GetInteractionRatio` | 遍历 `idx` 中 from==agent 的边,按 edgeType 聚合 event_count |
| `DecayAll` | **单一临界区内**遍历 `idx` 全部边:weight×e^(-λ)、event_count/时间戳不变 → 双写;解锁后 Wake + FlushNow(落盘在解锁后,避免与 ExportSnapshot 的锁重入) |

新增快照读方法(供 API,读 published,免锁;published 就绪由启动同步首发保证):

- `SnapshotEdges(filter)` / `SnapshotAgentEdges(id)` / `SnapshotStats()`——从密封图枚举(`EdgesOf` 按节点或全量 `EdgeByID`,密封态 ID 密集合法)。

新增节点方法:`EnsureAgentNode(id, name, role)`(幂等建/升级 label="agent")。**不提供 RemoveAgent/级联**(非目标,见 §3)。

### 5.2 graphPublisher(internal/engine/social_graph_publisher.go 新文件)

照抄 Vectra `fsm.publishOnce` 模式(Corpit 侧实现,含其 dirty version 守卫):

- **发布**:`Wake()` 非阻塞唤醒;循环 `mu.Lock → live.Clone() → 记 version → mu.Unlock → clone.Seal() → version 单调 CAS → published.Store`;合并窗口 100ms;
- **落盘**:`FlushNow()`(DecayAll/Stop 用):克隆(或直接 `ExportSnapshot` 于锁内——导出为纯读操作,持锁安全)→ 临时文件+fsync+rename;周期:脏后 debounce 3s + 60s ticker 兜底;**dirty 仅在 version 守卫通过时清除**;
- **Close()**:cancel → 最终 FlushNow(5s 超时保护)→ join;幂等。

### 5.3 Engine 接线改动

1. **构造**:`Start()` 与 `InitManagers()` 中 `NewSocialGraph(repo, 0.02)` 改为 `NewSocialGraph(SocialGraphDeps)`;deps:corpName(派生快照路径)、`SocialConfig`、legacy 迁移读取器(可空)、logger。**`InitManagers` 重建前先 `Close()` 旧实例**(防 publisher goroutine 泄漏);已知残留:重建前已构造的调度器/Onboarder 持旧指针(InitManagers 生产零调用,测试自担,注释说明)。
2. **入职**:`HireAndBoot` 成功后 `EnsureAgentNode`(软升级,不改任何既有边)。
3. **解雇**:不改(FireAgent 软删除语义保持,边保留、API 可见性不变)。
4. **衰减接线**:`startMemoryDecay` 的 1h ticker 内追加:距上次社交衰减 ≥24h → `DecayAll`(每日一次,λ=config 值);last-decay 时间戳随快照 props 存储(图根节点或 sidecar 元数据,落盘恢复)。
5. **Stop**:`Stop()` 在 **`schedReg.StopAll()`(engine.go:1000-1004)之后**追加 `SocialGraph.Close()`——先停全部写者(调度器),再落盘,杜绝「停机尾部交互写向已关闭 publisher」。

### 5.4 行为变化清单(显式声明)

| # | 变化 | 理由 | 影响评估 |
|---|---|---|---|
| B1 | 每日衰减生效(旧:死代码,权重只增不减) | 补全 DSN_18 设计;内存图下成本 O(E)/日 | 长期不活跃关系分数回落至 baseline 0.05;模拟「关系自然淡化」的预期行为 |
| B2 | crash 丢数据窗口 ≤ debounce(3s)的交互记录 | 内存引擎 + 异步落盘的固有权衡 | 边为聊天行为派生数据,丢失影响为分数轻微漂移;Stop/Decay 落盘为同步 |
| B3 | go 指令 1.26.4 → 1.27.2;`Dockerfile` 基镜像 `golang:1.26-bookworm` → `1.27-bookworm` | Vectra 依赖要求 | CI 用 `go-version-file: go.mod` 自动跟随;Makefile 无 pin(已核实);GOTOOLCHAIN=auto 兜底 |

(审计 v1 的「解雇级联清边」项**撤销**——审计证实其为用户可见行为变化且动机不成立,已移入非目标。)

## 6. HTTP API(不变性声明)

- 端点、路由、查询参数、响应 DTO(`nodes/edges/stats/normalized_weight/outgoing/incoming`)全部不变;
- handlers 改为经 `eng.SocialGraph` 快照读方法(`SnapshotEdges` 内存过滤 types/min_weight/since——since 比较边 `last_update`);human/external 端点的边沿用 `filterKnownAgentEdges` 在读侧隐藏(与现状一致);
- `agentNames` 获取路径不变(仍走 agentRepo);
- `repository_accessors.go` 的 `SocialEdgeRepo()` 访问器随 handler 切换而移除;`SocialEdgeRepo` 缩减为迁移专用只读面(保留 `ListAll`,移除写方法与其测试)。
- 前端 `web/src` 零改动。

## 7. 配置

新增 `social` 节(`internal/config` + `configs/example.yaml`),全部有默认值、零配置可跑:

```yaml
social:
  decay_rate: 0.02        # 每日衰减 λ(B1)
  publish_debounce: 100ms # published 快照合并窗口
  persist_debounce: 3s    # 落盘 debounce(B2)
  persist_interval: 60s   # 兜底周期落盘
```

`SocialConfig` struct + viper 默认值;替换现有两处硬编码 0.02。

## 8. 测试与验收

1. **语义对拍(零漂移证明)**:现有 `social_graph_test.go` 的**期望数值全部保留**(权重累加 0.60/1.20、封顶 5.0、负权重 -0.10、sigmoid/基线 0.05);断言读取路径从 `repo.GetEdge`(SQLite 行)改写为适配层读(`idx` 经公开方法/测试探针);构造从 `NewSocialGraph(repo, 0.02)` 改为 deps 形式。
2. **构造点迁移**:`NewSocialGraph` 签名变化波及约 30 处测试构造点、8 个测试文件(social_graph_test 17 处、core_cov6 4 处、auto_chat_scheduler_test 4 处、reply_decide/onboarding/core_cov5/core_cov1/concurrency_interfaces 各 1 处)——机械替换为 deps 零值/测试助手。
3. **适配层单测**:upsert 幂等、点读 O(1) 语义、DecayAll 衰减值与原子性、EnsureAgentNode 幂等升级、迁移(**全部边含 human 端点导入**、二次启动幂等)、快照 roundtrip(存→启→idx/live/published 三方对账)、损坏文件回退、**双表示对账不变式**(随机操作序列后 idx 与密封图枚举一致)。
4. **并发**:`-race` 下并发 RecordInteraction + GetRelationScore + SnapshotEdges + publisher 运行。
5. **publisher**:version 单调、published 永远可用(启动同步首发)、dirty version 守卫(克隆后新写不清 dirty)、Close 幂等、落盘文件 CRC 有效。
6. **API handler 测试**:种子改经图注入,DTO 断言不变。
7. **仓库测试修剪**:SocialEdgeRepo 缩为只读迁移面后,同步修剪写路径测试(覆盖率口径不降)。
8. **验收门**:`make test`(全包 0 失败)、`go vet ./...`、覆盖率 ≥96.6%(口径同 2026-08-28 基线)、前端 type-check/vitest 不回归(零改动)。

## 9. 风险与对策

| # | 风险 | 评估与对策 |
|---|---|---|
| R1 | sidecar 与 Vectra 图双表示发散 | 单一收口 `applyMutation`(同临界区先 idx 后 Vectra);测试对账不变式;恢复时从快照全量重建 sidecar(单一事实源=快照文件) |
| R2 | 内存快照丢窗口(B2) | debounce 3s + version 守卫 + 关键点同步落盘;边为派生数据,可接受 |
| R3 | go 1.27 升级波及 | go.mod/Dockerfile 基镜像/CI(go-version-file 自动跟随)三点;GOTOOLCHAIN=auto 兜底 |
| R4 | Vectra 上游为 0-star 个人项目 | 同 org 可控;tag 锁定 v0.2.1;零依赖纯标准库,审计面小 |
| R5 | InitManagers 重建的 publisher 泄漏/旧指针脱钩 | 重建前 Close 旧实例;生产零调用,残留为测试已知项(注释声明) |
| R6 | published 首发前读空 | NewSocialGraph 返回前同步首发(Clone+Seal,ms 级) |
| R7 | 长期运行边数增长 | 三元组唯一 + Upsert 替换,边数上界=不同三元组数(与 SQLite UNIQUE 一致);无墓碑产生路径(无删除调用) |

## 10. 后续机会(本期不做,引擎就位后自然解锁)

- agent 自助查询:Corpit 内部 MCP 注册薄工具直调 published 快照(二度人脉/最短路/圈子);
- `speaker_selector` Phase 1 激活(遍历查询替代 stub);
- API 透出 Vectra `Stats` 的 SCC/圈子数(前端小改);
- `social_edges` 表下线与清理 DSN;
- 解雇语义演进(如需真删除,届时再评估 DeleteNode 级联的可见性影响)。

---

## 附录 A:现状核实锚点

- `internal/engine/social_graph.go:13-146`(EdgeWeights/方法面);
- `internal/engine/onboarding.go:101-189`;`internal/engine/auto_chat_scheduler.go:339,359,473,915,1354`;
- `internal/engine/engine.go:156,161,273,310,377,449-456,954-982,984-1023(Stop 顺序,:1000-1004 schedReg.StopAll),1517,1545,1595(软删除),1642,1684,1713-1723,1972-1984`;
- `internal/engine/personality_integration.go:36-44`;`internal/agent/dynamic_personality.go:10-13,90,125`;`internal/engine/interfaces.go:36-40`;`internal/engine/speaker_selector.go:38-83`;
- `internal/engine/org.go:174-176`(FireAgent 软删除);`internal/storage/repository/agent_repo.go:75-84`(ListAgents 无 status 过滤);
- `internal/storage/repository/social_edge_repo.go:12-271`;`internal/storage/migrations.go:645-659`;
- `internal/api/server.go:141-143`;`internal/api/handlers/social_graph_handlers.go:60-174`;
- `internal/config/config.go:16-30,80-83`;`internal/config/paths.go:40-79`;
- `cmd/corpit/commands.go:115-133,249-275`;`Dockerfile:12`;`.github/workflows/ci.yml`(go-version-file);
- 前端:`web/src/api/relationships.ts`、`views/RelationshipGraphView.vue`、`components/relationship-graph/*`。
