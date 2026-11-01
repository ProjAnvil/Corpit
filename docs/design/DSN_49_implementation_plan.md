# DSN_49 实施计划

> **spec:[DSN_49_social_graph_vectra_capabilities.md](DSN_49_social_graph_vectra_capabilities.md)(v2)**
> **计划:v2(已吸收计划对抗审计:BLOCKER×2/MAJOR×5/MINOR×6,修订记录见文末)**
> 路线:P0 注入面 → P1 C1(FTS) → P2 C3(WAL 库,四步) → P3 C2(向量,四步含装配) → P4 文档回归。全程 TDD:每步先写失败测试再实现。vectra API 锚点见 spec §2。

## P0 基础:注入面与状态字段(无行为变化)

1. `SocialGraphDeps` 增 `Embed func(ctx context.Context, text string) ([]float32, error)`(social_graph.go,deps struct);
2. `SocialGraph` 增字段:`embed func(...)`(构造期快照)、`vecState atomic.Uint32`、`nodeInfo` 增 `vecEpoch uint64`、`vecInFlight map[string]bool`(mu 保护);
3. sentinel:`ErrVectorIndexNotReady`(spec §4.2 文案);`AgentCard`/`SimilarAgent` DTO(与 `SocialConnection` 用途不同,并存);
4. **测试**:编译级(无行为);`Embed==nil` 全降级前提由 P3 测试钉住。

## P1 C1:FTS 名字搜索

1. 声明:构造尾 `IndexProperty("name")` 旁加 `IndexFullText("name")`(锁外裸调,同步首发物化——spec §4.1);
2. `SearchByName(substr, limit) ([]AgentCard, int, bool)`:published nil/空 needle → 空结果;`LookupByContains("name", substr)` → 过滤 label==agent → name 稳定排序 → limit(默认 20/上限 50)截断,total/truncated;
3. MCP:`tools_social.go` 注册 `corpit_social_search`({query≤256, limit});RBAC `toolPermissionMap` 加 `{ResourceAgent, ActionRead}`;返回 `{results, total, truncated}`;
4. **测试**(engine + mcp):
   - `TestFTS_DeclarationSurvivesRestart`(P1 阶段快照仍走 ExportSnapshot/ImportSnapshot——FTSKeys 进 store v7,roundtrip 验证);
   - `TestSearchByName_HitMatrix`(CJK/大小写/子串/空 needle/label 过滤/截断);
   - `TestSocialSearch_*`(工具参数校验/超长 query/RBAC/返回结构)。

## P2 C3:WAL 库持久化(四步;P2.1 起每步列出既有测试的预期形态)

### P2.1 Open/领养/回滚件/Seal 物化(v2 按计划审计 B1+B2+M1 修订)

1. `isLegacyLibrary(path)`:`path` 存在 && 无 `<base>-*.db` && 无 `path.wal/` 目录 → 单文件时代(涵盖 v0.6/v3 旧字节**与 1abb4d2 后 v0.14.4 写的 v8 字节**);`libraryExists(path)`:`path`/`.wal` 目录/任一水位快照存在;
2. `backupLegacySnapshot`:`path` → `social_graph.snapshot.bak`(版本无关命名;已存在跳过);
3. 持久化分支改造(伪代码,loaded 判定是关键——Open 对不存在的库也成功建新库):
   ```go
   wasLegacy := isLegacyLibrary(path)      // Open 前探测
   existed := wasLegacy || libraryHadWALorManifest(path)
   g, openErr := vectra.Open(path, Options{WALMode: ModeAlways, OnVecSkip: nil}) // P3.1 再换 logger
   if openErr == nil {
       if wasLegacy {
           _ = g.Seal() // B1:领养后立即物化——否则重启走 WAL-only 空图 replay,存量静默丢失
       }
       sg.live = g; sg.rebuildIndexFromGraph(); loaded = existed
   } else {
       // M1:P2.1 就带最小 err 处理(整库隔离 P2.3 完整化,此处先「降级内存 + 不改名」,
       // 让既有 garbage/RO 测试改走该断言;P2.3 引入隔离后收紧)
       logger.Warn("social graph WAL open failed; running in-memory this session", "error", openErr)
   }
   ```
   **中间态语义(至 P2.2 删除)**:既有 flush 链路继续运行,每次 ExportSnapshot 写 `path`——该写对重启**无效**(manifest/水位快照才是恢复源),无害冗余;Open 领养后的 Seal 已建立 manifest,后续重启不受 flush 写 path 影响。
4. **fixture 预生成(M4)**:v3 旧字节 fixture 用一次性临时模块生成(require vectra v0.6.0,构造图 → ExportSnapshot → 拷入 `internal/engine/testdata/legacy_v3.snapshot`,生成脚本与来源记入本计划 git note);v8 字节用当前 `ExportSnapshot` 直接生成(无困难);
5. **测试**:
   - `TestWAL_AdoptsLegacyV3Snapshot`(testdata fixture → Open → 边/节点/声明齐全;`.bak` 存在;`.wal`/manifest/水位快照出现);
   - `TestWAL_AdoptsV8SnapshotAndSurvivesRestart`(B1 主测试:当前 ExportSnapshot 造 v8 单文件 → 领养 → 写增量 → Close → 重启 → base+增量齐全,**不丢存量**);
   - `TestWAL_ReplayWithoutClose`(**直驱 vectra.Open,不经 NewSocialGraph**——M5:双 SocialGraph 存活=同库双开,P2.4 后是 UB;单会话假设注明);
   - `TestWAL_ReopenAfterCloseCheckpoint`;
   - 既有测试预期形态:`TestSocialGraph_MigrationIdempotentAcrossRestarts` 不变(loaded=excluded 修复后 sg1 空目录 Open 建新库 → loaded=false → 迁移路径原样);`TestSocialGraph_CorruptSnapshotFallsBackToLegacy` 与 RO 两测试改为断言「Warn 内存降级 + 不改名」(P2.3 引入隔离后再收紧为整库隔离语义);
   - `TestWAL_SecondUpgradeAfterP21`(.wal 已存在 → isLegacyLibrary=false → 不重复备份,manifest 恢复正常——二次升级场景)。

### P2.2 删 flush 链路 + 死配置

1. `graphPublisher`:删 `flush/FlushNow/isDirty/dirty/persistDebounce/persistInterval/debounce+interval timer/writeSnapshotAtomic`;`Run` 瘦身 wake→coalesce→publishOnce;`newGraphPublisher` 签名收缩;
2. `social_graph.go`:删 `DecayAll` 的 `FlushNow` 调用、`dirty` 字段、构造里 debounce/interval 解析;
3. `config.go`:删 `PersistDebounce/PersistInterval` 字段;`configs/example.yaml` social 段窗口注释删除;`social_config_test.go` 同步;**新增 `TestSocialConfig_StrayPersistKeysTolerated`**(yaml 含已删 persist_* 键不报错——Viper 宽松解析钉住);
4. **中间态语义(P2.2→P2.4)**:Close=停 Run,无 live.Close/checkpoint——WAL 帧已每帧 fsync(ModeAlways),重启全量 replay 正确,仅 retained 字节暂不收敛(P2.4 补);此中间态可回归;
5. **测试**:publisher 守卫测试随删除调整;其余同 P2.1 形态。

### P2.3 corrupt 整库隔离 + 当场重建

1. `recoverCorruptLibrary(path, logger)`:Open err 分类——`fs.ErrNotExist` 不进此路径;其余(含 RO/权限类,保守统一)→ 隔离(`path`/`path.wal/`/`path-*.db` → `.corrupt-{ts}` 前缀)→ 当场重 `Open` 建新库(成功→新 WAL 会话,loaded=false 走 legacy 回填);隔离或重建失败 → 纯内存降级(Warn 明示"本 session 不持久化");
2. 构造不变量(spec M5):所有分支 `sg.live` = WAL 会话或显式纯内存降级;
3. **测试**:
   - `TestWAL_CorruptWatermarkSelfHeals`(损坏水位快照字节→隔离→新库→legacy 回填;`.corrupt-{ts}` 内容断言);
   - `TestWAL_CorruptManifestSelfHeals`;
   - `TestWAL_ReadOnlyDirDegradesToMemory`(RO 下 Open 失败→不触发隔离改名→Warn 内存降级);
   - P2.1 的 garbage 测试收紧为整库隔离语义。

### P2.4 Close 顺序/锁纪律/ErrClosed

1. `SocialGraph.Close`:`closeOnce`;顺序 = `pub.Close()`(停 Run)→ `mu.Lock` → `live.Close()` → unlock(spec §4.3 写死;mu 内保证与写者/publisher 的 publishOnce 互斥,Close 超时分支安全);
2. **测试**:
   - `TestClose_IdempotentAndErrClosedAfter`(Close 幂等;Close 后 `RecordInteraction` 返回 ErrClosed——行为变化钉住);
   - `TestClose_ConcurrentWithWritesNoRace`(-race:并发 RecordInteraction+publishOnce 与 Close 竞争);
   - `TestWAL_ReplayWithoutClose` 在本步后回归(M5 已直驱,无双开)。

## P3 C2:向量语义搜索(四步,P3.0 为生产装配——v2 按 M3 补)

### P3.0 生产装配(Embed 构造)

1. `internal/memory`:检查 `buildLadyMEmbedder`(factory.go:106-155)是否可无探测调用;不能则加 best-effort 变体(无 ProbeDimensions 或带 1s 超时探测;**失败返回 (nil, nil) 而非 error**——与 ReloadMemoryEngine 的 fail-fast 语义显式区分),配 `TestBuildEmbedderBestEffort_*`;
2. `engine.go` 的 `newSocialGraphDeps`(engine.go:1897 附近):解析 corp 配置——provider 空或 `hashing` → `Embed=nil`(hashing 无语义,spec §4.2);真 provider → best-effort 构造,失败 Warn+nil;
3. **测试**:`TestNewSocialGraphDeps_EmbedWiring`(配置矩阵:无配置/hashing/真 provider/构造失败)。

### P3.1 惰性声明 + OnVecSkip(v2 按 M2 修订)

1. `ensureVectorIndexLocked(dim)`:vecState==0 且 embed!=nil → 锁内**裸调**(绝不在 Batch 闭包内——ErrInBatch)`CreateVectorIndex({Name:"agent_semantic", Prop:"semantic_vec", Dim:dim, Metric:"cosine"})`;结果分支:**成功 → vecState=1;`ErrVectorIndexExists` → vecState=1(重启后声明已在库中,属正常——漏此分支则每次重启 C2 永久降级);Dim 非法 → vecState=2+Warn**。Dim 漂移不在声明侧检测,由查询侧 dim mismatch 兜底(QueryVector 报错→映射 `ErrVectorIndexNotReady`);
2. `onVecSkipLogger(logger)`:记 key+index;P2.1 的 `OnVecSkip: nil` 换为本 logger;
3. **测试**:`TestVector_LazyDeclaration`(假 embedder Dim=8);`TestVector_DeclarationSurvivesRestart`(重启后 embed 触发 → ErrVectorIndexExists → vecState=1 → SimilarAgents 正常——M2 主测试)。

### P3.2 异步补写(竞态防护)

1. `EnsureAgentNode`:主路径 Batch 写 name/role 后 `nodeMeta[id].vecEpoch++`;`embed!=nil && vecState!=2` 时触发 `go sg.genAgentVector(id, epoch)`(in-flight 守卫:已有在途→只 bump epoch 不启新任务);
2. `genAgentVector`:锁内快照 (name, role) → embed(`"{name} — {role}"`,带 ctx 超时)→ `applyAgentVector(id, epoch, vec)`;**三类失败全部 Warn 静默**:embed err / epoch 不符 / **Close 后(applyAgentVector 拿 mu 后发现 `live` 已 closed,AddNode 返回 ErrClosed)——丢弃即可,不是 bug**;
3. `applyAgentVector`:锁内 epoch 比对(不符丢弃)→ `ensureVectorIndexLocked(len(vec))` → 小 Batch `live.AddNode(id, agent, agentNodeProps(锁内重读 name/role)+semantic_vec)`(全量 props 基底;顺序:先声明后 Batch);
4. **测试**(时序设计是关键,避免 flaky):
   - `TestVector_AsyncBackfillLands`(轮询 published `VectorForNode` 落位;props 基底断言:name/role 不被抹掉);
   - `TestVector_RenameRaceDropsStaleVector`(**先等首任务落位(轮询 VectorForNode 非 nil)再改名**→断言旧 epoch 任务被丢弃、最终向量与最终 name 一致——in-flight 语义下改名不启新任务?不:改名走 EnsureAgentNode,若首任务已落位则 in-flight 已清,会启新任务→新向量落位;若未落位仅 bump→旧任务 epoch 丢弃→该 agent 停在旧向量直至下次改名/重启(spec 接受的语义,断言按此写));
   - `TestVector_ConcurrentBackfillsConverge`(连续 N 次 EnsureAgentNode,每次间隔至上一任务落位——轮询同步化,断言最终一致)。

### P3.3 查询面 + MCP

1. `SimilarAgents(ctx, query, limit)`:embed→vecState/dim 校验→`published.QueryVector("agent_semantic", vec, {K:limit, Label:"agent"})`→DTO(total/truncated);降级映射:Embed==nil/embed err/dim mismatch/未声明 → `ErrVectorIndexNotReady`;
2. MCP `corpit_social_similar`({query≤512, limit}):RBAC 同组;`ErrVectorIndexNotReady` 透传;**测试 helper**:`ensureSocialGraph`(tools_social_test.go:99-109)硬编码 `SocialGraphDeps{}`——加 `ensureSocialGraphWithEmbed(t, embed)` 变体(原函数保持委托),similar 工具测试用变体注入假 embedder;
3. **测试**:
   - `TestSimilarAgents_NearestNeighbors`(可分向量构造,近邻正确+Label 过滤+total/truncated);
   - 降级矩阵:`TestSimilarAgents_DegradationMatrix`(Embed=nil/embed err/Dim 漂移→OnVecSkip 日志+ErrVectorIndexNotReady);
   - `TestSocialSimilar_*` 工具层(参数校验/RBAC/降级透传)。

## P4 文档 + 回归

1. DSN_INDEX 登记 49 行;DSN_41 加勘注(持久化形态变更+新增能力指针+回滚步骤);
2. `make test`(-race,Makefile:25-26)全绿;`go vet ./...` 0;gofmt;
3. 发布说明素材:回滚步骤(删 `.wal/`/水位快照/manifest,从 `social_graph.snapshot.bak` 恢复)、Close 后写行为变化(ErrClosed)、ModeAlways fsync 语义、领养迁移自动发生。

## 交付物清单

- `internal/engine/social_graph.go`(声明/查询面/异步向量/Close/装配改造)
- `internal/engine/social_graph_publisher.go`(flush 链路删除)
- `internal/engine/social_graph_wal.go`(新:isLegacyLibrary/backup/Open/Seal 物化/recoverCorruptLibrary/降级)
- `internal/engine/testdata/legacy_v3.snapshot`(预生成 fixture)
- `internal/mcp/tools_social.go` + `tool_permissions.go`(两组新工具)
- `internal/config/config.go`(死配置删除)
- `internal/engine/engine.go` + `internal/memory/factory.go`(P3.0 装配;memory 可能加 best-effort 变体)
- 测试:engine/mcp 新增约 25 用例 + 既有改造(corrupt/RO/publisher 守卫/MigrationIdempotent)
- docs:DSN_49 spec/plan、DSN_INDEX、DSN_41 勘注

## 计划审计修订记录(v1→v2)

- **B1 v8 领养陷阱**:1abb4d2 后 Corpit 写出的快照已是 v8——领养后 Open 无 manifest,下次重启 WAL-only 空图 replay 静默丢存量。→ P2.1 补领养后显式 `Seal()` 物化 + `TestWAL_AdoptsV8SnapshotAndSurvivesRestart`;spec §4.3 同步回写;
- **B2 loaded 判定**:"Open 成功"≠loaded(空库 Open 也成功,会跳过 legacy 迁移)。→ loaded = Open 前库已存在(伪代码入 P2.1);
- **M1 中间态 err 处理**:P2.1 起带最小 openErr 降级(内存+不改名),既有 garbage/RO 测试的过渡形态逐条列出,P2.3 收紧;
- **M2 ErrVectorIndexExists**:漏此分支则每次重启 C2 永久降级。→ P3.1 分支补全 + 重启测试;
- **M3 生产装配缺失**:spec §4.2 装配在 v1 计划零步骤(生产 Embed 恒 nil)。→ 新增 P3.0;
- **M4 v3 fixture 制造**:临时模块预生成提交 testdata;
- **M5 双开 UB**:ReplayWithoutClose 改 vectra.Open 直驱;
- **MINOR×6**:OnVecSkip 时序(nil 先行)、genAgentVector Close 后静默、竞态测试时序设计(轮询同步化)、ensureSocialGraph 变体、persist_* 残留键测试、P2.2→P2.4 中间态语义——全部吸收。
