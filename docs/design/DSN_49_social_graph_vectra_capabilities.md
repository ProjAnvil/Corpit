# DSN_49: 社交图谱 vectra 能力接线(FTS 名字搜索 + 向量语义搜索 + WAL 库持久化)

> **状态:已实施完成(2026-11-01;spec+plan 双 subagent 对抗审计通过,BLOCKER×4/MAJOR×10/MINOR×14 全吸收;实施计划:[DSN_49_implementation_plan.md](DSN_49_implementation_plan.md))**
> **依赖:`github.com/projanvil/vectra v0.14.4`(1abb4d2 已升级并完成 v0.7 吸收窗口/v0.14 写语法两项适配)、DSN_41 社交图谱引擎、DSN_43 自助查询工具、`internal/memory` embedding 管线**
> **关联:DSN_18(社交图谱原始设计)、DSN_41(Vectra 引擎,§10 后续机会)、DSN_42(W3 混合检索先例)**
> **审计:spec subagent 对抗审计(v1→v2 已吸收)→ 计划 subagent 对抗审计(用户指定流程)**

---

## 1. 背景与需求

v0.14.4 升级(2026-11-01)把三个已付费的能力留在了桌上:

1. **全文索引**(v0.12):`IndexFullText(key)` + `LookupByContains(key, substr)`——大小写不敏感的 bigram 子串搜索,CJK 天然友好(m 个 rune 拆 m-1 个二元组),声明契约与 `IndexProperty` 同构(幂等,WAL 帧在**下一个 Batch 边界或 Close** 落盘,store v7 持久化)。
2. **向量索引**(v0.10/0.11):`CreateVectorIndex`/`QueryVector`(零锁 ANN、自适应 ef、label 后过滤 3x 过采样)/`VectorForNode`;forest 持久化让 100k 向量重启从 7m19s 重建变 455ms 加载;skip-and-warn 摄入纪律(`Options.OnVecSkip`);声明 spot-backfill 立即 publish(vectra_vector.go:236-289)。
3. **WAL 库持久化**(v0.7 WAL + v0.11.2 O(1) checkpoint):`Open(path, Options)` 库形态——WAL 帧增量落盘(fsync 粒度由 `WALMode` 决定,见 §4.3 选型)、Close 分层 checkpoint、crash 后 WAL replay 恢复;**存量 v0.6 时代快照文件首次 WAL 模式 Open 即被领养**(v1-v5 原地迁移 v6——注意:领养分支**不产生**引擎侧 `.bak`,回滚件由 Corpit 自建,见 §4.3)。

现状痛点:社交图谱按名字找同事只能靠 Cypher(子串匹配是扫描且大小写敏感,弱模型写不好);「找做设计的人」这类语义查询无入口;持久化是 `ExportSnapshot` 全量序列化 + 3s debounce,**crash 丢窗 ≤3s**,且每次落盘全量重写。

## 2. 现状核实(设计前结论;v2 按审计锚点修正)

1. **DSN_41 适配层现状**(1abb4d2 后):所有 live 写方法镜像段包 `live.Batch`(边界无条件 `publishLayer`,单层原子发布);`SetAutoCompact(32)` 治理层栈;`CypherQuery` 入口 `CypherIsWrite` 预检(`ErrSocialQueryReadOnly`);publisher 维持 Clone→Seal→published 免锁读;持久化 `flush()` 走 `ExportSnapshot` + 原子写(debounce 3s / 兜底 60s / DecayAll+Close 同步)。
2. **FTS 契约**(vectra.go:1662-1906):`IndexFullText(key)` 是 writer-path 方法(`assertWriter`,release no-op;`ensureBuilder` 开吸收窗口 + `finishOp` cap 检查)——必须由写者 goroutine 调用且随后物化;构造期裸调后紧跟同步首发(`publishOnce` 内 Clone 触发同 goroutine flushPend,owner 匹配,vectra_snapshot_io.go:285-287 + vectra_mirror.go:87-108)即物化——与 `IndexProperty("name")` 现行位置同待遇。声明随 Clone 传递(`unionRecords` 收 FTSKeys → `graphFromEngine` → base),published 快照上 `LookupByContains` 生效(v1 审计核实)。空 needle/未声明键返回 `(nil, false)`(vectra.go:1838-1841)。裸调只进 `pendOps`,WAL 帧在下一个 Batch 边界或 Close 才写——构造后 crash 于首个写 Batch 前会丢声明,`IndexFullText` 幂等重声明自愈(与 `IndexProperty` 同待遇,可接受)。
3. **向量契约**(vectra_vector.go):`VectorIndexDecl{Name, Prop, Dim(1..4096), Metric("cosine"|"l2"|"dot"), M, EfConstruction}`;`CreateVectorIndex` **不能在 Batch 内调用**(`g.batching` 时返回 `ErrInBatch`,vectra_vector.go:247-252)——必须锁内裸调,由其自身立即 publish + WAL log-first;`QueryVector(index, vec []float32, {K, Ef, Label})`;`VectorForNode` 返回 `[]float32`;`AddNode` 的 `props[Prop]` 携带数值切片(`[]float32/[]float64/[]any` 均被 `NormalizeVec` 接受,internal/vector/distance.go:115)即摄入(skip-and-warn,不拒绝写);**`AddNode` 是整节点覆写**(key/label/props 全量替换,vectra.go:823-861)——补写向量必须以完整 props 为基底;声明持久化进 WAL/store;**Dim 由 embedding 模型决定,声明必须延迟到首次成功 embedding 之后**。`Clone()` 挂载只读向量快照(v0.11 起,head-nil 时当场 publish,vectra_snapshot_io.go:285-320),声明与向量随克隆可用。
4. **embedding 管线(v2 重写,按审计 M4)**:`internal/memory` 的 embedder 构造在 `ReloadMemoryEngine`(engine.go:1755-1823),**晚于** `NewSocialGraph`(engine.go:424)且可运行时热换——**不存在可直接复用的实例**;默认 `""`/`"hashing"` 时 `buildLadyMEmbedder` 返回 `(nil, nil)`(factory.go:106-155,LadyM 内置确定性 hash 向量,**无语义,必须显式排除**);配置真相源是 per-corp 数据库 JSON(`corp.Config.memory_engine.ladym_options`)+ provider 凭据,非 yaml;ollama 分支持有 5s 网络探测且 fail-fast(**与 C2 的 best-effort 语义冲突,装配须区分**)。`EmbeddingProvider.Embed` 返回 `[]float32`(embedding.go:21-29)——注入签名直接取 `[]float32` 对齐 vectra 与 memory 两端。engine 已 import internal/memory(NewManager 装配),无循环依赖。
5. **WAL 库契约**(vectra_recovery.go:330-434 + options.go + internal/wal/wal.go):`Options{WALMode, OnVecSkip, WALDir}`;**fsync 语义(v1 审计 B1 修正)**:`ModeInterval` 的帧 Append **不 fsync**(fsync 只在 Sync/Close/checkpoint/段 rollover,wal.go:640-650),掉电丢窗=自上次 rollover/checkpoint 的全部增量;`ModeAlways` 每帧 fsync(wal.go:640-641)。库文件布局 = `path` 快照 + `<path>.wal` 段目录 + manifest + `<path去扩展名>-<lsn>.db` 水位快照。恢复规则:manifest 存在→只读 manifest 命名的水位快照 + WAL 尾部 replay(**不再读 `path` 本身**,vectra_recovery.go:408-434——corrupt 处理必须按整库隔离,见 §4.3);无 manifest 无段有快照→**领养**(此分支不产生引擎侧 `.bak`,retainLegacyArtifact 对非 manifest 加载是 no-op,vectra_snapshot_io.go:33-39;且 `social_graph.snapshot` 无 `.db` 后缀,cleanupSnapshots 永不清它——**旧文件迁移后残留**,回滚件由 Corpit 自建);仅 WAL 段→全量 replay(WAL 是真相源)。Close 分层 checkpoint(light rotate 或 full merge+SaveFile)。**WAL 库仍是 direct 模式**(`ClaimWriter` 仅 internal/writer 调用;pend/吸收窗口/Batch 语义与现状完全一致,DSN_41 的 Batch 纪律无缝继承)。
6. **Corpit 持久化目录**:`~/.corpit/corps/{corp}/social_graph.snapshot`(单文件)。WAL 库需要同目录多文件(`.wal/` 目录、manifest、水位快照)——corp 目录本就是每 corp 独立。全仓 grep:生产代码无别处消费该路径(仅 multicorp.go 涉及 corp 目录)——§8.3 备份问题的答案:暂无消费者,DSN_INDEX 登记即可。
7. **DSN_43 工具面**:两组工具走 `s.engine.SocialGraph` 公开方法 + RBAC `{ResourceAgent, ActionRead}` + 返回含 `{total, truncated}`(tools_social.go:108-113)——新工具沿用同一注册/RBAC/截断风格。
8. **适配层不变量(v1 审计 m4)**:Corpit 全仓无 `DeleteEdge/DeleteNode` 调用,`rebuildIndexFromGraph` 的 `[0, EdgeCount)` 密集枚举是「无删除写模式」的产物——**本设计维持该不变量**(引入删除路径的后续 DSN 必须同步改造 rebuildIndexFromGraph,改为全量枚举)。

## 3. 目标与非目标

### 目标

- **G1(C1/FTS)**:`IndexFullText("name")` 声明进 DSN_41 适配层(restore 后声明纪律与 `IndexProperty` 同位,锁外裸调+同步首发物化);engine 公开 `SearchByName(substr, limit)`(读 published,过滤 `label=agent`,返回 key/name/role + total/truncated);MCP 工具 `corpit_social_search`({query, limit})——免 Cypher 的名字/子串找人,CJK 友好。
- **G2(C2/向量)**:agent 节点语义向量(`{name} — {role}` 的 embedding)入 `semantic_vec` prop;`agent_semantic` 索引**惰性声明**(首次成功 embedding 后按实际 Dim 声明,`cosine`;声明锁内裸调——Batch 内被 `ErrInBatch` 拒);`EnsureAgentNode` 触发**异步**向量生成(带改名竞态防护与串行化,见 §4.2);MCP 工具 `corpit_social_similar`({query, limit});embedding 不可用/hashing 降级/索引未就绪时返回显式可纠正错误 `ErrVectorIndexNotReady`。
- **G3(C3/WAL 库)**:持久化迁移到 `vectra.Open(snapshotPath, Options{WALMode: ModeAlways, ...})`——**每 WAL 帧 fsync,掉电零丢窗**(选型见 §4.3);Close 分层 checkpoint;删除 publisher 的 flush/debounce/interval/dirty 整条链路 + 死配置(`PersistDebounce`/`PersistInterval` + example.yaml 对应注释);存量 v0.6 快照:Open 前 Corpit 自建 `social_graph.snapshot.v3.bak` 回滚件(引擎领养分支不产生 .bak);corrupt 处理按**整库隔离 + 当场重建**(见 §4.3);构造结束不变量:所有分支的 `sg.live` 要么是 WAL 会话、要么显式纯内存降级(Warn 日志)。
- **G4**:RBAC 两组新工具 `{ResourceAgent, ActionRead}`;测试覆盖三组件 + 迁移/corrupt 自愈/crash replay/降级/竞态;DSN_INDEX 登记;全量回归绿(含 §6 列出的既有测试改造)。

### 非目标

- 不做 HTTP 端点与前端入口(工具先行);
- 不改 DSN_43 既有两工具的行为/描述;
- 不做边向量/交互语义向量;
- 不引入 vectra server/raft/MCP 模块;
- 不做多 corp 共享库;
- 不做 embedding 模型管理/切换 UI;**不做 embedding 运行时热换联动**——`Embed` 是构造期快照,memory 侧 PATCH 热换模型后 social 向量索引需重启 Corpit 生效(`ErrVectorIndexNotReady` 文案涵盖,§4.2);
- 不迁移 LadyM 记忆向量到 vectra。

## 4. 设计

### 4.1 C1:FTS 名字搜索

**声明**(social_graph.go 构造尾,`IndexProperty("name")` 旁):

```go
sg.live.IndexProperty("name")
sg.live.IndexFullText("name") // DSN_49 C1: 与 IndexProperty 同位同纪律(restore 后声明,幂等;
                               // WAL 帧在下个 Batch 边界落盘,构造期 crash 由幂等重声明自愈)
```

构造 goroutine 随后的同步首发(`publishOnce` 内 Clone)物化该声明。

**查询面**(engine):

```go
// SearchByName returns agents whose name contains substr (case-insensitive,
// CJK-friendly bigram), served from the published snapshot's FTS index.
// truncated reports whether total exceeded limit.
func (g *SocialGraph) SearchByName(substr string, limit int) (results []AgentCard, total int, truncated bool)
type AgentCard struct{ ID, Name, Role string }
```

- `substr == ""` → 空结果;published 为 nil(防御)→ 空结果;
- `LookupByContains("name", substr)` 过滤 `label==agent`,按 name 稳定排序;limit 缺省 20/上限 50。

**MCP 工具** `corpit_social_search`(第九组):参数 `{query string(必填,≤256), limit number}`;返回 `{results: [{agent_id, name, role}], total, truncated}`(对齐 DSN_43 截断风格);描述写明大小写不敏感、子串语义、与 `corpit_social_query` 的分工。RBAC `{ResourceAgent, ActionRead}`。

### 4.2 C2:向量语义搜索

**Embed 注入与装配(v2 按 M4 重写)**:

```go
type SocialGraphDeps struct {
    // ... 现有字段 ...
    // Embed generates a semantic vector for short text (agent name/role or a
    // search query). nil disables C2 entirely (no provider configured, or the
    // configured provider is 'hashing' — deterministic hash vectors carry no
    // semantics and must not silently back a "similar agents" answer).
    Embed func(ctx context.Context, text string) ([]float32, error)
}
```

- 生产装配(engine 侧,NewSocialGraph 调用点):从 `corp.Config.memory_engine.ladym_options` 解析 provider/model/base_url;provider 为空或 `hashing` → `Embed=nil`;真 provider → **best-effort 构造**(失败 `logger.Warn` + `Embed=nil`,不阻塞启动——与 memory 侧 fail-fast 的 `ReloadMemoryEngine` 显式区分,装配不复用那条路径,而是复用 `internal/memory` 暴露的纯构造函数;若现有构造内嵌探测,则在本 DSN 给 memory 包加一个无探测/带超时探测的 best-effort 变体)。engine 已 import memory,无循环依赖。
- `Embed` 为构造期快照(非目标节的热换立场);`Embed=nil` 时 C2 全空置(无惰性声明、无 MCP 侧 embed 调用,`corpit_social_similar` 返回 `ErrVectorIndexNotReady`)。

**声明与向量写入**:

- 惰性声明:SocialGraph 持 `vecState atomic.Uint32`(0=未声明,1=已声明,2=不可用);首次成功 embedding 拿到 Dim 后,**锁内裸调** `live.CreateVectorIndex(VectorIndexDecl{Name: "agent_semantic", Prop: "semantic_vec", Dim: dim, Metric: "cosine"})`(Batch 内会被 `ErrInBatch` 拒,vectra_vector.go:247-252);声明自身立即 publish + WAL log-first。声明持久化,重启恢复;模型变更致 Dim 不符 → OnVecSkip skip-and-warn + 查询降级。
- **异步补写与竞态防护(v2 按 M2 重写)**:`EnsureAgentNode`(主路径 Batch 写 name/role)后触发异步任务:
  - `nodeMeta[id]` 增加 `vecEpoch uint64`——`EnsureAgentNode` 每次调用 bump;
  - 异步任务捕获 `(id, nameAtGen, roleAtGen, epoch)`,embed 成功后调 `applyAgentVector`;
  - `applyAgentVector(id, epoch, vec)`:锁内先比对 `nodeMeta[id].vecEpoch == epoch`——**不符即丢弃**(该节点的更新版本任务已存在或已落盘;若当前 name 与 nameAtGen 不同,EnsureAgentNode 已 bump 过 epoch,必有/已有新任务在途),不做重触发(epoch 语义已保证新任务来自新的 EnsureAgentNode 调用);
  - 落盘:锁内小 Batch `live.AddNode(id, nodeLabelAgent, 全量props)`——**props 基底 = 锁内重读 `nodeMeta[id]` 构造的 `agentNodeProps(name, role)` + `semantic_vec`**(整节点覆写语义,必须带全量;AddNode 是 UpsertNode 全量替换,vectra.go:823-861);
  - 失败(Embed err/epoch 不符)→ `logger.Warn` 静默,不阻塞主路径;每 agent 任意时刻至多一个在途任务(map[id]bool in-flight 守卫,EnsureAgentNode 见 in-flight 时仅 bump epoch——在途任务回来必被 epoch 比对丢弃)。
- `Options.OnVecSkip`(Open 时传入):记录 key+index 到日志(观察口)。

**查询面**(engine):

```go
var ErrVectorIndexNotReady = errors.New("social graph vector index not ready (no embedding provider, hashing provider, or model changed); try corpit_social_search")
// SimilarAgents returns the semantically nearest agents to the query text.
func (g *SocialGraph) SimilarAgents(ctx context.Context, query string, limit int) ([]SimilarAgent, int, bool, error)
type SimilarAgent struct{ ID, Name string; Score float64 }
```

- 查询文本 embed(同步,带超时,复用注入的 Embed);Embed==nil/embedding 失败/Dim 与声明不符/索引未声明 → `ErrVectorIndexNotReady`;
- `published.QueryVector("agent_semantic", vec, QueryVectorOptions{K: limit, Label: "agent"})`;
- limit 缺省 5/上限 20;返回 total/truncated(过滤后不足 K 时二者相等)。

**MCP 工具** `corpit_social_similar`:参数 `{query string(必填,≤512), limit number}`;返回 `{results: [{agent_id, name, score}], total, truncated}` 或 `ErrVectorIndexNotReady` 透传(描述写明降级路径)。RBAC 同上。

### 4.3 C3:WAL 库持久化

**WALMode 选型(v2 按 B1 落决)**:**`ModeAlways`**(每 WAL 帧 fsync)。理由:G3 的目标就是把丢窗从 ≤3s 收紧到零;`ModeInterval` 的帧 Append 不 fsync(wal.go:640-650),掉电丢窗=自上次 rollover/checkpoint 的全部增量——社交图谱低写入量级下段很久才满,**丢窗可达数小时,差于现状**,与 G3 目标背反。`ModeAlways` 的代价是每 Batch 帧一次 fsync:单 corp 日均千级消息 × 每消息 1-5 Batch ≈ 日均数千次小帧 fsync,SSD 上完全可负担(现状是每 3s 一次全量序列化+fsync,写入字节总量反而更大)。

**打开与领养**(NewSocialGraph 持久化分支重写):

```go
if snapshotPath != "" {
    // 领养判定:无 <base>-*.db 水位快照 && 无 .wal 目录 → 单文件时代(可能是
    // v0.6/v3 旧字节,也可能是 1abb4d2 之后 v0.14.4 写的 v8 字节——两者都走领养)。
    // 领养前自建回滚件:引擎的领养分支不产生 .bak(retainLegacyArtifact 对非
    // manifest 加载是 no-op),且 path 不会被引擎清理——Corpit 自己留字节级备份。
    if isLegacyLibrary(snapshotPath) {
        backupLegacySnapshot(snapshotPath) // social_graph.snapshot.bak(版本无关命名;已存在则跳过)
    }
    g, openErr := vectra.Open(snapshotPath, vectra.Options{
        WALMode:   vectra.ModeAlways,
        OnVecSkip: onVecSkipLogger(logger),
    })
    if openErr == nil {
        // loaded 判定 = Open 前库已存在(path/.wal/manifest 任一),不是"Open 成功"
        // ——Open 对不存在的库也成功建新库,若把新建当 loaded 会跳过 legacy 迁移,
        // TestSocialGraph_MigrationIdempotentAcrossRestarts 的生产等价场景静默丢数据。
        if wasLegacyLibrary {
            // v8 领养陷阱(plan 审计 B1):Open 的 default 分支只 loadSnapshot(path)+建
            // 空段,不写 manifest——此后任何一次重启命中 WAL-only 分支,从空图 replay,
            // path 的存量数据不被读取且被空迁移 Seal 固化覆盖。领养后立即显式 Seal
            // 一次:checkpoint 物化 base 到水位快照+manifest,重启走 manifest 恢复。
            _ = g.Seal()
        }
        sg.live = g; sg.rebuildIndexFromGraph(); loaded = wasLegacyLibrary || libraryHadManifest
    } else {
        // 按 B2 重写:整库隔离 + 当场重建(详见下)
        sg.recoverCorruptLibrary(...) // 隔离 path/.wal/水位快照 → 重新 Open → loaded=false 走 legacy
    }
}
```

**corrupt 自愈(B2 落决,取代现状"改名单文件")**:

1. Open err 分类:`fs.ErrNotExist` 类(首次建库,正常)不进此路径;**其余一律按库损坏处理**——保守但自洽:整库隔离(`social_graph.snapshot`、`social_graph.snapshot.wal/` 目录、`social_graph.snapshot-*.db` 水位快照统一改名加 `.corrupt-{ts}` 后缀/移入 `.corrupt-{ts}/` 子目录);隔离失败(如只读文件系统,二次错误)→ **显式纯内存降级**(Warn 日志明示"本 session 社交图谱不持久化"),`sg.live` 保持内存图,本 session 不落盘;
2. 隔离成功 → **当场**重新 `Open`(建新空库)——成功则 `sg.live` 为新 WAL 会话,legacy 迁移数据写入即落盘;失败 → 纯内存降级同上;
3. 构造结束不变量(M5):**所有分支结束时 `sg.live` 是 WAL 会话,或显式纯内存降级**;`migrateFromLegacy` 后的 `sg.pub.flush()` 删除(迁移本身包在 Batch 里,WAL 边界落盘)。

**删除 flush 链路**(graphPublisher 减法):

- 删除:`flush()`/`FlushNow()`/`isDirty()`/`dirty` 字段/`persistDebounce`/`persistInterval`/debounce+interval timer/`writeSnapshotAtomic`;
- 保留:`Run` 循环瘦身为 wake→coalesce→publishOnce(纯内存发布);
- `DecayAll` 的 `g.pub.FlushNow()` 调用点删除;
- **死配置清理(m2)**:`config.go` 的 `PersistDebounce`/`PersistInterval` 字段、`parseSocialDuration` 对应分支、`configs/example.yaml` social 段的窗口注释一并删除(保留配置读取兼容:yaml 里已写这两个键的存量配置不报错——Viper 宽松解析,直接删字段即可)。

**Close 顺序与锁纪律(M3 落决,写死)**:

```go
func (g *SocialGraph) Close() {
    g.closeOnce.Do(func() {
        g.pub.Close()      // 停 Run(5s 超时分支安全:见下)
        g.mu.Lock()
        defer g.mu.Unlock()
        if g.live != nil { _ = g.live.Close() } // tiered checkpoint;mu 内保证与写者/publisher 互斥
    })
}
```

`live.Close()` 必须在 `sg.mu` 内(与 RecordInteraction 的 Batch、publishOnce 的 Clone 天然互斥;publisher.Close 超时未退的 Run goroutine 下次拿 mu 时 live 已 closed,Clone 对 closed 图的查询路径仍合法——引擎保证"queries stay legal after Close")。Close 后 `RecordInteraction` 的 Batch 会开始返回 `ErrClosed`(现状 Close 后写是"成功但丢"——**行为变化,§7 登记**)。

**行为变化(显式)**:掉电丢窗 ≤3s → 0(`ModeAlways` 每帧 fsync);落盘 3s 全量重写 → 帧级增量;Close 变重(256MB retained 阈值下走 compact tier:forceMerge+SaveFile——社交图谱量级远低于阈值,实际走 light tier,毫秒级);首次升级自动迁移 v3→v6 库(Corpit 自建 `.v3.bak` 回滚件)。

**降级警告**:v6 库不可被旧版 Corpit(vectra v0.6)读取——回滚二进制前须删除 `social_graph.snapshot.wal/`、水位快照与 manifest,并从 `social_graph.snapshot.v3.bak` 恢复旧单文件(§7 展开)。

### 4.4 顺序与依赖

实施顺序 **C1 → C3 → C2**:C1 独立最小;C3 的 B1/B2/M1 落决已进 §4.3,先动持久化主干;C2 依赖注入面(Embed)与 C3 的 WAL 声明持久化路径,放最后。

## 5. 方案取舍(Approaches)

**持久化**:
- A(选定)`Open` + `ModeAlways`——真零丢窗、增量落盘、领养迁移、删除整条 flush 链路;代价:首次升级迁移不可逆(自建 .bak 兜底)、每帧 fsync(量级评估无害)。
- B 保留 `ExportSnapshot` 现状——3s 丢窗与全量重写原样保留,FTS/向量声明还会增重快照。
- C vectra server 模块(raft)——独立进程/多副本,单机单 corp 纯增重,DSN_43 已排除。
- D(v1 倾向,被审计 B1 否决)`ModeInterval`——帧不 fsync,掉电丢窗可达数小时,差于现状。

**向量 embedding 来源**:
- A(选定)构造期快照注入 `Embed func(ctx, text) ([]float32, error)`——单一配置面(per-corp memory 配置),engine 侧 best-effort 装配,hashing 显式排除;
- B social 专属 embedding 配置——配置面膨胀;
- C 复用 LadyM 运行时 embedder 实例——构造时序晚于 NewSocialGraph 且可热换,时序与生命周期都不成立(审计 M4);
- D 走 chat provider——chat 模型未必有 embedding 端点。

**FTS/向量入口**:
- A(选定)MCP 工具先行;
- B HTTP+前端同步上——验证成本高,人类侧需求未证实。

## 6. 测试设计(v2 补全)

**C1**:声明随快照 roundtrip(重启后 published `LookupByContains` 命中);CJK/大小写/子串命中矩阵;label 过滤(external 不出);空 needle;limit 截断(total/truncated);MCP 工具参数校验/RBAC/返回结构。

**C3**:
- 存量 v3 快照领养(旧 `ExportSnapshot` 字节 → Open → 边/节点/声明齐全;`.v3.bak` 存在;迁移后 WAL 目录/manifest 出现);
- **WAL replay 正确性**(写 N Batch → 不 Close → 重新 Open → replay 后 sidecar `idx` 与 live 边集等价)——注明:进程级 crash/page cache 完好场景,验证的是 replay 语义而非掉电持久性(掉电持久性由 `ModeAlways` 的每帧 fsync 保证,不做掉电模拟);
- Close checkpoint 后重开(light tier);
- **库中期损坏自愈**:损坏水位快照字节/损坏 manifest → 启动隔离成功 → 新库 → legacy 数据回填(整库隔离断言:`.corrupt-{ts}` 内容齐全);
- 隔离失败(目录只读)→ 纯内存降级 + 不再尝试改名(ErrNotExist 之外的权限错误不触发损坏路径——分类测试);
- 既有测试改造清单(m3):`social_graph_cov_test.go` RO 目录断言(改为断言 Open 失败降级而非"无 snapshot 写入")、garbage 单文件 corrupt 测试(改为整库隔离语义)、`snapshotPathOf` 路径引用随布局更新;
- Close 幂等 + Close 后 `RecordInteraction` 返回 `ErrClosed`(行为变化钉住)+ `-race` 下 Close 与并发写/发布同时进行。

**C2**:
- 假 embedder(Dim=8)注入:惰性声明触发、`EnsureAgentNode` 异步向量落位(轮询 published `VectorForNode`)、`SimilarAgents` 近邻正确性(构造可分向量)、Label 过滤、total/truncated;
- **改名竞态(M2)**:改名后旧向量任务被 epoch 丢弃、新任务落位、name/role 不被补写抹掉(props 基底断言);
- **并发补写次序**:同 agent 连续 EnsureAgentNode×N → 最终向量与最终 name 一致;
- 降级矩阵:`Embed=nil` / embedding 调用失败 / Dim 漂移(换假 embedder Dim=16 → OnVecSkip 日志 + `ErrVectorIndexNotReady`);
- 向量随 Clone 进 published;MCP 工具降级路径透传。

**回归**:改造后既有 DSN_41/43 测试全绿(seedSocialWorld 时序不变——WAL Open 分支替换 ImportSnapshot,等待循环语义不动)。

## 7. 风险与对策(v2 更新)

| 风险 | 评估 | 对策 |
|---|---|---|
| v6 迁移不可降级 | 旧二进制读 v6 硬失败;**领养分支引擎不产生 .bak,旧 `path` 残留会让旧二进制"成功打开旧数据、静默丢迁移后增量"**(M1) | Corpit 在 WAL 化前自建 `social_graph.snapshot.v3.bak`;发布说明回滚步骤=删 WAL 目录/水位快照/manifest + 从 .bak 恢复;§6 迁移测试断言目录内容 |
| 每帧 fsync(`ModeAlways`) | 日均数千次小帧 fsync,SSD 无碍;字节总量低于现状 3s 全量重写 | 无需对策;若量级失控可评估引擎批量窗口(未来) |
| 库中期损坏 | manifest 存在时引擎不读 `path`——单文件改名策略失效(B2) | 整库隔离 + 当场重建 + 隔离失败显式纯内存降级;§6 自愈测试 |
| FTS/向量随 Clone 可用性 | v1 审计已核实(FTSKeys 进 base;Clone 挂只读向量快照) | 测试钉住(§6) |
| embedding 外部依赖 | provider 不可用/hashing(无语义)/热换后陈旧 | 显式 `ErrVectorIndexNotReady` + C1 兜底;hashing 显式排除;构造期快照 + 重启生效 |
| 异步向量竞态 | 改名竞态/任务次序/整节点覆写(M2) | epoch 比对丢弃 + in-flight 守卫 + 全量 props 基底;§6 竞态测试 |
| Close 语义变化 | Close 后写从"成功但丢"变 `ErrClosed`;Close 变重(compact tier 理论上重,实际量级走 light) | §7 登记 + 测试钉住;调用方(Fire/Stop/重启)已有错误处理路径 |
| rebuildIndexFromGraph 密集枚举 | 「无删除写模式」不变量产物,引入删除即静默漏边 | §2.8 显式不变量;后续删除类 DSN 必须同步改造 |

## 8. 开放问题(实施计划中落定)

1. ~~WALMode 取舍~~(v2 落决:`ModeAlways`,§4.3);
2. `internal/memory` 是否需要新增 best-effort 构造入口(现构造含 fail-fast 探测)——实施时按 factory.go:106-155 实际结构落定:能复用则复用,不能则加小变体;
3. ~~备份消费者~~(v2 核实:暂无生产代码消费 `social_graph.snapshot` 做备份/导出,DSN_INDEX 登记即可)。

## 9. 审计记录

- **v1 spec 对抗审计**(2026-11-01,独立 code-reviewer subagent):BLOCKER×2(B1 ModeInterval fsync 语义与零丢窗宣称相反→已落决 ModeAlways 并重写 §4.3/§5/§7;B2 corrupt 单文件改名在 WAL 库失效→已重写为整库隔离+当场重建+降级分层)、MAJOR×5(M1 领养无 .bak/旧文件残留→自建回滚件;M2 异步向量竞态/整节点覆写→epoch+in-flight+全量 props;M3 live.Close 锁纪律→§4.3 写死 mu 内;M4 embedding 复用断言不成立→构造期快照注入+hashing 排除+[]float32;M5 Open 失败分支无持久化兜底→构造结束不变量)、MINOR×8(m1 ErrInBatch;m2 死配置;m3 既有测试清单;m4 密集枚举不变量;m5 签名;m6 WAL 落盘时机;m7 truncated;m8 测试面——全部吸收)。审计锚点均已并入 §2 现状核实。
- **v1 计划对抗审计**(2026-11-01,独立 code-reviewer subagent):BLOCKER×2(B1 **v8 领养陷阱**——1abb4d2 后 Corpit 写出的快照已是 v8,Open 领养后无 manifest,下次重启走 WAL-only 空图 replay 静默丢失存量→§4.3 已补"领养后立即 Seal 物化"+loaded 判定改"Open 前库已存在"+回滚件改版本无关 `.bak` 命名;B2 "Open 成功"≠loaded,新建库会跳过 legacy 迁移→loaded 判定已改)、MAJOR×5(M1 P2.1/P2.2 中间态 openErr 处理缺失;M2 ErrVectorIndexExists 未处理致重启后 C2 永久降级;M3 生产装配(Embed 构造/hashing 排除/best-effort 变体)在计划中缺步——已列 P3.0;M4 v3 fixture 需预生成提交 testdata;M5 ReplayWithoutClose 双会话并存是 WAL 双开 UB→改由 vectra.Open 直驱)、MINOR×6(全吸收进计划 v2)。
