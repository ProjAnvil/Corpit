# DSN_41 实施计划:Vectra 内置社交图谱引擎

> 依据:[DSN_41_vectra_social_graph_engine.md](DSN_41_vectra_social_graph_engine.md)(spec v2,审计后修订版)
> 约束:不改 Vectra 上游;仅用 `github.com/projanvil/vectra@v0.2.1` 公共 API。
> 提交策略:每阶段一个提交单元;**P2+P3 合并提交**(构造签名变更与其 30 处测试迁移必须原子落地),其余阶段独立可绿。
> 修订:v2 吸收 plan 审计 BLOCKER×1(FlushNow 并发落盘竞态与 Close 后语义)、MAJOR×3(P4 测试清单、迁移后同步落盘、Snapshot 返回类型/DTO id)、MINOR×10。

---

## P0:依赖与构建基础(独立提交)

1. `go get github.com/projanvil/vectra@v0.2.1`(已核实 remote tag 存在,公共模块无 GOPRIVATE 需求;go.sum 仅新增该条)。
2. `go.mod`:`go 1.26.4` → `go 1.27.2`。
3. `Dockerfile:12`:`golang:1.26-bookworm` → `golang:1.27-bookworm`。
4. CI 核对:`.github/workflows/ci.yml` 用 `go-version-file: go.mod` 自动跟随,不改。

**验证门**:`go build ./...` 通过;`make test` 不回归(业务代码未动)。

## P1:配置(独立提交)

1. `internal/config/config.go`:`Config` 增 `Social SocialConfig \`mapstructure:"social"\``;新增:

```go
type SocialConfig struct {
    DecayRate       float64 `mapstructure:"decay_rate"`        // 每日 λ,默认 0.02
    PublishDebounce string  `mapstructure:"publish_debounce"`  // 默认 "100ms"
    PersistDebounce string  `mapstructure:"persist_debounce"`  // 默认 "3s"
    PersistInterval string  `mapstructure:"persist_interval"`  // 默认 "60s"
}
```

字符串时长对齐 viper/yaml 惯例;消费方 `time.ParseDuration` 一次解析缓存。`(c SocialConfig) resolved()` 统一补默认(≤0/空串)。
2. `configs/example.yaml`:追加 `social:` 节四键 + 注释。
3. 测试:config 包默认值/覆盖解析测试(仿 config_cov_test.go 风格)。

**验证门**:`go test ./internal/config/...`;`make test`。

## P2+P3:适配层核心 + Engine 接线(合并提交,主体工作)

### P2a graphPublisher(internal/engine/social_graph_publisher.go,新文件)

```go
type graphPublisher struct {
    mu        *sync.Mutex        // 与 SocialGraph 共享的写锁(绝不嵌套获取)
    live      func() *vectra.Graph
    version   func() uint64      // 读当前版本(锁内)
    store     func(*vectra.Graph, uint64) // version CAS + published.Store(锁外调用)
    snapshotPath string          // 空 = 持久化禁用
    wake      chan struct{}
    persistDebounce, publishMerge time.Duration
    persistInterval time.Duration
    flushMu   sync.Mutex         // FlushNow 串行化(审计 B1)
    closed    atomic.Bool        // Close 后 Wake/FlushNow 为幂等 no-op(审计 B1)
    // dirty 清除守卫:flush 记录克隆 version,仅当 current==克隆 version 才清 dirty
}
```

- `Run(ctx)`:for-select:`wake`(100ms 合并:drain 后发布)、`persistDebounce` 定时(dirty→发布+落盘)、`persistInterval` ticker(兜底落盘)、`ctx.Done→FlushNow→return`。
- `PublishOnce()`:`mu→Clone→v→unlock→Seal→store(clone,v)`;Seal 失败 log 丢弃(不发布坏快照)。
- `FlushNow()`(审计 B1 修订):**`flushMu` 全程串行化**;`closed.Load()` 为 true 直接返回;`mu→ExportSnapshot()→unlock→os.CreateTemp(同目录)→写+fsync→rename`;`snapshotPath==""` 跳过;目录 `os.MkdirAll`。ExportSnapshot 持锁纯读已核实安全(vectra.go:574-601 仅本地分配)。
- `Close()`:sync.Once:`closed.Store(true)→cancel→等 goroutine 退出(5s 超时)→最终 FlushNow`。
- 参照 Vectra `server/fsm.go:155-221` 的 publishLoop/publishOnce/dirty 守卫模式;**差异声明**:fsm 落盘仅单 goroutine,Corpit 侧 DecayAll/Close/Run 三个调用方,故新增 flushMu 串行化与 closed 语义;100ms 合并窗口为 Corpit 侧设计(非 fsm 对齐项)。

### P2b SocialGraph 重写(internal/engine/social_graph.go)

**类型**(spec §4.2):`edgeKey{from,to,edgeType}`、`edgeData{weight,eventCount,lastUpdate,createdAt}`、`nodeInfo{label,name,role}`;`SocialGraph{mu, idx map[edgeKey]*edgeData, byFrom map[string]map[edgeKey]struct{}, nodeMeta, live, published(atomic.Pointer), pub, decayRate}`。

**byFrom 二级索引**(审计 MINOR-5):applyMutation 同临界区维护,`GetRelationScore` 的 wTotal 与 `GetInteractionRatio` 走 byFrom,消除每消息×每候选的 O(E) 扫描。

**构造**:

```go
type SocialGraphDeps struct {
    CorpName   string
    Cfg        config.SocialConfig
    LegacyRepo *repository.SocialEdgeRepo          // 迁移读取器,可空
    AgentInfo  func(id string) (name, role string, ok bool) // 迁移期节点定级,可空
    Logger     *slog.Logger
}
func NewSocialGraph(deps SocialGraphDeps) *SocialGraph
```

构造序列(spec §4.4):快照存在→`ImportSnapshot`→密集枚举(`for id in [0,EdgeCount): EdgeByID`;节点同法)重建 idx/byFrom/nodeMeta/meta;不存在或损坏(改名 `.corrupt-{ts}`+error 日志)→LegacyRepo.ListAll 迁移(**全边导入无门控**;端点定级:AgentInfo 命中→"agent"+name/role,否则 "external";**迁移路径完成后调用 FlushNow 同步落盘**——审计 M2,兑现 spec §4.4 承诺)→空图;最后**同步首发**(PublishOnce)保证 published 就绪。`lastDecay` 元数据存合成节点 `key="__corpit_meta", label="meta"`(无边;props={last_decay: RFC3339})。

**props 编解码**(上游边界,已核实 store.go:29 注释明示):快照 round-trip 后数值统一变 float64——读取侧 `toF64/toI64` 矫正助手;时间一律 RFC3339 字符串。

**方法**(spec §5.1 映射表):

- `RecordInteraction(ctx, from, to, edgeType)`:持锁 ensureNode(两端,不在 nodeMeta → AddNode label="external")→`applyMutation(key, fn)`:`fn` 读 idx 旧值算新值(封顶 min(old+Δ,5.0)、eventCount+1、lastUpdate=now;新边 weight=Δ、eventCount=1、createdAt=now)→写 idx+byFrom→构造**新 props map**→`UpsertEdge`;解锁后 `pub.Wake()`。
- `applyMutation` 为**唯一变更收口**(R1 对策):同临界区先 idx 后 Vectra。
- `GetRelationScore`:持锁 idx 点查 wPair(`<=0`→基线 0.05)+ byFrom 求 wTotal;**任何缺失→(0.05, nil)**。
- `GetGroupEngagement`:循环均值(不变)。
- `GetInteractionRatio`:持锁 byFrom[agent] 聚合 event_count。
- `DecayAll`:单一临界区遍历 idx 全边 weight×e^(-λ) 双写 + meta.lastDecay=now;解锁后 Wake+FlushNow。
- `EnsureAgentNode(id, name, role)`:持锁 AddNode(幂等升级 label/props)+nodeMeta 更新。
- 快照读(免锁,读 published)——**返回 `[]*repository.SocialEdge`**(审计 M3:handler 的 filterKnownAgentEdges/toSocialEdgeDTO/statsFromEdges 按此类型化,原样保留):`SnapshotEdges(f SnapshotFilter{Types,MinWeight,Since})`、`SnapshotAgentEdges(id)`(EdgesOf DirOut+DirIn)、`SnapshotStats()`。`SocialEdge.ID` 由适配层合成为 `from|to|edgeType` 复合键(前端仅作 key 用,已核实);**MinWeight 过滤为 `abs(weight) >= min`**(对齐 SQL `ABS(weight) >= ?`,负权重 IGNORED 边可见性不变)。
- `Close()`:委托 pub.Close;`MetaLastDecay() time.Time`。

### P2c 测试(internal/engine/,与实现同提交)

1. `social_graph_test.go` 重写:**保留全部黄金数值**(0.60/1.20 累加、5.0 封顶、-0.10、sigmoid/基线 0.05、NoEdge/SelfRelation);断言改走公开方法 + 包内测试读 idx 原始值(已核实原断言仅依赖 repo.GetEdge)。
2. `social_graph_internal_test.go`(新,package engine):双表示对账不变式——随机操作序列后 idx 与 published 密集枚举逐边一致;**EnsureAgentNode 幂等升级测试**(external→agent,props 更新,边不动)。
3. `social_graph_publisher_test.go`(新):version 单调;published 启动即就绪;dirty 守卫(克隆后新写不清 dirty);Close 幂等;**Close 后 Wake/FlushNow no-op 不 panic**(审计 B1);**并发 FlushNow 串行化**(两 goroutine 同时 Flush,文件可读且 CRC 有效);落盘文件 ImportSnapshot 可读;`snapshotPath==""` 无磁盘写。
4. 迁移测试:内存 SQLite + 真 SocialEdgeRepo 种子→NewSocialGraph→断言全边/human 端点/label 定级/幂等(二次构造走快照,LegacyRepo 不再读);损坏文件回退表重建。
5. 并发测试:`-race` 下 N goroutine RecordInteraction + M goroutine GetRelationScore/SnapshotEdges + publisher 运行 2s。
6. roundtrip:存→新实例读→三方一致;**恢复后追加随机操作再对账**(审计 MINOR-4:捕获「恢复漏建边被后续 UpsertEdge 静默重置掩盖」的盲区);meta.lastDecay 恢复。

### P3 Engine 接线(internal/engine/engine.go 等,与 P2 同提交)

1. `StartWithCorpID`(engine.go:377)与 `InitManagers`(engine.go:1517):`NewSocialGraph(e.socialEdgeRepo, 0.02)` → `NewSocialGraph(SocialGraphDeps{CorpName: e.corpName, Cfg: e.Config.Social, LegacyRepo: e.socialEdgeRepo, AgentInfo: closure(e.agentRepo), Logger: e.logger})`(注:engine 配置字段为 `e.Config`,engine.go:68);**InitManagers 先 `if e.SocialGraph != nil { e.SocialGraph.Close() }`**;注释声明旧指针残留为测试已知项(spec R5;`core_cov1_test.go:61-67` 的 ccReadyEngine 裸覆盖 `eng.SocialGraph` 会泄漏第一个实例的 publisher——在该测试处改为先 Close 或复用,实施时处理)。
2. `HireAndBoot`(engine.go:1545;bootAgent :1581 后、return :1585 前):`if e.SocialGraph != nil { e.SocialGraph.EnsureAgentNode(...) }`(幂等,失败仅日志)。
3. 衰减接线:`startMemoryDecay`(engine.go:954-982)ticker 内追加:`if time.Since(e.SocialGraph.MetaLastDecay()) >= 24h → DecayAll`;lastDecay 启动时从快照恢复。
4. `Stop()`:`schedReg.StopAll()`(engine.go:**1006**,:1000-1002 为 TaskOrchestrator)**之后**追加 `if e.SocialGraph != nil { e.SocialGraph.Close() }`。
5. **30 处测试构造点迁移(8 个测试文件**:social_graph_test 17、core_cov6 4、auto_chat_scheduler_test 4、reply_decide/onboarding/core_cov5/core_cov1/concurrency_interfaces 各 1):`NewSocialGraph(repo, 0.02)` → `NewSocialGraph(SocialGraphDeps{LegacyRepo: repo})`;接口满足性测试(SocialGrapher 两接口)签名未变应直接通过。

**验证门(P2+P3 合并后)**:`make test` 全绿;`go vet ./...`;`go test -race ./internal/engine/ -run 'Social|Concurr'`。

## P4:API 切换 + 仓储缩减(独立提交)

1. `internal/api/handlers/social_graph_handlers.go`:`GetGraph`→`SnapshotEdges`;`GetAgentEdges`→`SnapshotAgentEdges`;`GetStats`→`SnapshotStats`;DTO/NormalizedWeight/filterKnownAgentEdges/agentNames 逻辑原样保留(过滤改内存,MinWeight 用 abs);`since` 过滤比较 `SocialEdge.LastUpdate`。
2. `internal/engine/repository_accessors.go`:删除 `SocialEdgeRepo()` 访问器;**同步修复 `core_cov1_test.go:417`**(`assert.NotNil(t, eng.SocialEdgeRepo())` 断言移除/改写)。
3. `internal/storage/repository/social_edge_repo.go`:缩减为 `SocialEdge`/`SocialEdgeRepo`/`NewSocialEdgeRepo`/`ListAll`(**将 ListAllWithFilter 的 SQL 内联进 ListAll**,原实现是委托调用);删除 Upsert/UpsertWithCap/GetEdge/ListAllWithFilter/Stats/ListByAgent/ListEdgesToAgent/SumWeightFrom/WeightFromTo/DecayAll/DeleteByAgent。
4. 测试修剪与改写:**`repo_rc1_test.go`**(DecayAll 等写路径用例缩除)、**`repo_rc4_test.go:195-201`**(TestRCScanErrors_SocialEdges 用 repo.Upsert 种子——改为直插 SQL 行,保留表扫描错误路径覆盖)、handler 测试种子改经 SocialGraph(RecordInteraction);grep `social_edges` 与 `SocialEdgeRepo` 双重兜底确认无编译残留。
5. 测试 harness 声明(注释):`tests/integration/testenv.go:155,197` InitManagers(corpName 非空→持久化开,CORPIT_HOME 已重定向,清理有兜底);e2e/eval 经 Engine.Stop 正常 Close。

**验证门**:`make test`;本地起服务 `GET /api/v1/social-graph` 响应结构与改前 fixture 对比(字段名/嵌套不变)。

## P5:全量验证与收尾(独立提交)

1. `make test`(全包 0 失败)、`go vet ./...`、覆盖率:`go test -coverpkg=./... ./...` 聚合对照 96.6% 基线(Makefile 无 coverage 目标,命令显式执行);前端零改动(如跑 vitest 须 644 基线不回归)。
2. E2E 手工冒烟(可选):init→hire→交互→relationships 页可见→重启→图恢复。
3. spec 状态行更新为「已实施」;`DSN_INDEX.md` 表头登记 DSN_41(格式对齐 DSN_39/40,含 commit 范围与验证数据)。
4. 提交信息:`feat(engine): DSN_41 — Vectra 内置社交图谱引擎(存储替换/快照持久化/legacy 迁移/衰减接线)`。

---

## 关键风险预案(实施中触发即停并回到 spec)

- **R-props**:若 round-trip 出现 toF64/toI64 之外的类型劣化,改全字符串编码(weight/event_count 字符串化)——实现自由度,不触碰上游。
- **R-seal**:若同步首发在测试规模下 >100ms,改异步+启动读降级锁读(spec R6 对策)。
- **R-tests**:深耦合 SQLite 行断言的用例移入迁移测试(验证表冻结前历史语义)。
- **R-publish-cost**:每次发布 = Clone O(V+E) + Seal(含 Tarjan);当前规模(百~千边)µs~ms 级;若未来边数增长导致发布抖动,收紧 Wake 合并窗口或改事件触发节流(记录在案,本期不做)。
