# DSN_43: Agent 自助社交图谱查询(MCP 内部工具 + Cypher)

> **状态:已实施(实施计划见 [DSN_43_implementation_plan.md](DSN_43_implementation_plan.md);实施中发现并修正:Cypher 子集不支持 RETURN DISTINCT——行身份语义下重复行本就折叠,工具描述/测试/spec 示例同步去除)**
> **修订记录:v2 吸收审计 MAJOR×2(变长边不可过滤边属性——示例/文档/测试三处改写;IndexProperty 必须钉在 restore 之后——恢复路径整体替换 live 图,先声明会被静默丢弃且永不自愈)与 MINOR×7({key:} 锚定是扫描非索引、handler nil 守卫、connections 的 agent_id 缺省回退与未知 key 语义、截断位置钉死在适配方法、包数 17、锚点修正、1M 边界内存注记);v0.14.4 升级(2026-11-01)——v0.13 子句管线(WITH/UNWIND/OPTIONAL MATCH/重复 MATCH join/SKIP)扩宽 agent 可用语法,工具描述已同步;v0.14 引入 Cypher 写语法(CREATE/SET/DELETE/MERGE/DDL)且 v0.7 起密封图不再拒写,「子集天然无写子句」的安全论证失效——只读契约改由 `SocialGraph.CypherQuery` 入口的 `vectra.CypherIsWrite` 预检执行(`ErrSocialQueryReadOnly`),写语句在到达 published 快照前被拒**
> **依赖:`github.com/projanvil/vectra v0.14.4`(2026-11-01 自 v0.6.0 升级)、DSN_41 社交图谱引擎、DSN_42 W1 外部 MCP 装配**
> **关联:DSN_18(社交图谱原始设计)、DSN_41(Vectra 内置引擎,§10 后续机会)、DSN_42(langchain v0.11 能力落地)**

---

## 1. 背景与需求

DSN_41 把社交图谱搬进了进程内 Vectra 引擎,DSN_41 §10 留下后续愿景:「agent 自助查询——Corpit 内部 MCP 注册薄工具直调 published 快照(二度人脉/最短路/圈子)」。Vectra v0.6.0 的 **Cypher 子集查询语言**(`Graph.Cypher(query)`,运行于密封快照)让这个愿景可以用**一个通用工具**而不是一串定制端点来实现。

**用户定位**:人类看关系的可视化,Corpit 自己开发固定查询就够了(非目标);本设计的核心是 **agent 自身通过 MCP 服务查询关系图谱**——「我和谁熟?」「谁的影响力圈覆盖我?」「这两个同事之间有什么信任链?」成为 agent 的自助能力,反哺协作决策(调度感知、任务组队、问候破冰)。

## 2. 现状核实(设计前结论)

1. **Vectra v0.6.0 MCP 能力核实**(本地 tag 源码):工具面 `cypher/neighbors/bfs/shortest_path/reachable/cycles/lookup_property/stats/get_node` + 写工具 `inject_batch/seal`;stdio/HTTP 两种传输;`-snapshot` 模式**启动时 LoadFile 一次,不监听文件变化**,且**无只读开关**。
2. **独立进程形态不可用**(结论):Corpit 的图在进程内(live + published),快照文件异步落盘(3s debounce);外部 `vectra-mcp -snapshot` 只能看到启动时刻的冻结副本(陈旧),其写工具会造成与内存权威态的分叉(双写)。外部 HTTP 模式同理需要 server 模式图,Corpit 不运行。
3. **正确形态**:Corpit 内部 MCP 工具(agent 现有的全部 MCP 能力通道),直读 `SocialGraph.published` 密封快照——永远新鲜(≤100ms 发布延迟)、天然只读、吃 Corpit RBAC/审计/限流。工具语义对齐 Vectra MCP 的参数设计(降低 agent 学习成本,两处文档一致)。
4. **Cypher 引擎语义**(vectra cypher.go):`CypherResult{Columns []string, Rows []map[string]any}`(JSON 友好,`RETURN b` 的单元格为节点对象 `{id,key,label,props}`);**引擎层无行数上限**——Corpit 工具必须自设(截断钉死在适配方法 `CypherQuery` 内执行);查询要求已 Seal(published 恒为密封态 ✓);语法为只读子集(MATCH/WHERE/RETURN/ORDER/LIMIT,**无任何写子句**——任意查询天然只读);**边属性过滤仅支持固定单跳**——边变量出现在变长边上被静态校验拒绝(node-pair 语义,parser.go:610-660),因此「强关系过滤」必须写单跳形态,「多跳」与「边过滤」不可组合;中间行上限 1M(三处检查,边界处可物化近 1M 行,有限流兜底);`{name:value}` 锚定走类型化索引(键须已声明),`{key:...}`/`{label:...}` 是伪属性匹配、走扫描(当前规模无碍)。
5. **图数据面**(DSN_41):节点 key=agentID 或外部端点,label ∈ {agent, external, meta};边 label=edgeType(INVITED/MENTIONED/…),边 props={weight, event_count, last_update, created_at};**节点 props 仅有 name/role(string)**,未声明 IndexProperty(DSN_41 适配层没调用)。
6. **Corpit MCP 注册面**:第八组工具照 `tools_web.go` 模式注册(DSN_42 W3 刚建立了样板);RBAC `toolPermissionMap` 显式条目(DSN_42 W3 先例);`s.engine.SocialGraph` 是引擎导出字段,工具 handler 可达。
7. **新鲜度契约**:published 快照在写后 ~100ms(发布合并窗口)内刷新;查询工具读 published 即「有界陈旧 ≤100ms」,与 API 读路径一致。

## 3. 目标与非目标

### 目标

- **G1**:`corpit_social_query` MCP 工具——参数 `{query string, limit int}`,Cypher 直查 published 快照,返回 `{columns, rows, total, truncated}`;行上限默认 50(社交图谱查询的合理页),最大 500,超出截断 + `truncated:true`(引擎无上限,防线在工具层)。
- **G2**:`corpit_social_connections` MCP 工具——参数 `{agent_id, direction, limit}`,一跳关系带边属性(weight/event_count/edge_type),为弱模型提供免写 Cypher 的入口;两个工具共用 published 快照。
- **G3**:RBAC:`corpit_social_query`/`corpit_social_connections` → `{ResourceAgent, ActionRead}`(关系数据是关于 agent 的只读信息;全 org 级别默认授权)。
- **G4**:DSN_41 适配层补 `IndexProperty("name")` 声明(快照 v3 持久化,`{name:"张三"}` 锚定走索引;为未来节点聚合分/范围查询铺路)。
- **G5**:测试 + 全量回归绿;DSN_INDEX 登记。

### 非目标

- 不引入 Vectra 的 MCP/server 模块(独立进程形态已排除,§2.2);
- 不做写路径工具(agent 不改关系;记录交互仍是 `RecordInteraction` 的引擎职责);
- 不做查询白名单/语法预检(Cypher 子集天然只读,无写子句可逃逸;错误语法在引擎层报 `line:col` 解析错误,agent 可自我纠正);
- 不做可视化/前端(人类侧固定查询属现有 API,非本期);
- 不做二度人脉等预制查询端点(Cypher 一个工具覆盖;`corpit_social_connections` 仅做一跳特例);
- 不做 per-agent 数据隔离(图谱本身是全公司共享关系事实,RBAC 按工具粒度控制)。

## 4. 设计

### 4.1 SocialGraph 公开查询面(internal/engine/social_graph.go 增量)

```go
// CypherQuery runs a read-only Cypher-subset query against the published
// sealed snapshot (DSN_43). Rows beyond limit are truncated (truncated=true).
func (g *SocialGraph) CypherQuery(query string, limit int) (columns []string, rows []map[string]any, total int, truncated bool, err error)
// ConnectionsOf returns one-hop edges of an endpoint with full props.
func (g *SocialGraph) ConnectionsOf(key string, dir vectra.Direction) ([]*repository.SocialEdge, error)
```

- 两者都读 `published.Load()`;构造函数同步首发,published 无 nil 窗口(nil 分支为纯防御)。**handler 层守卫**:`s.engine == nil || s.engine.SocialGraph == nil` → 报「social graph not ready」(半装配测试引擎场景,照 tools_skill.go:40 模式)。
- `CypherQuery` 的行截断在工具语义层做(引擎返回全量);`limit<=0` → 默认 50。
- `ConnectionsOf` 复用 DSN_41 的 `SnapshotAgentEdges` 内部实现(EdgesOf 双向),按 last_update 排序。

### 4.2 MCP 工具(internal/mcp/tools_social.go,新文件,第八组)

**corpit_social_query**:
- 入参:`{query: string, limit?: int}`;出参:`{columns, rows, total, truncated, error_hint?}`。
- 描述文案内置三个示例(二度人脉/强关系/影响面),对齐 Vectra MCP 的参数命名习惯(`limit` 默认 50)。
- 引擎错误(解析/语义)原样返回给 agent(带 line:col,可自我纠正);防滥用:查询长度上限 4 KiB。

**corpit_social_connections**:
- 入参:`{agent_id?: string(缺省回退调用者自己的 sess.AgentID——弱模型自助查「我的关系」零参数), direction?: "out"|"in", limit?: int(默认 20)}`;agent_id 也接受 external 端点 ID(如 "human");
- 出参:`{connections: [{agent_id, name?, edge_type, weight, event_count, last_update}], total}`——对端是 external 端点时 name 缺省为端点 ID;**未知端点返回空列表**(不报错——与「无关系」语义一致)。

### 4.3 RBAC 与安全

- 两工具 → `{ResourceAgent, ActionRead}`;经 bridgeHandler 自动获得审计 + 限流(DSN_40/42 同通道)。
- 只读性:三层保证——Cypher 子集无写子句(语法层)、工具 handler 只调 `CypherQuery`/`ConnectionsOf`(代码层)、published 快照不可变(数据层)。
- 信息边界:图谱含全公司关系事实(含 external 端点);RBAC 授予全级别(与 `corpit_list_colleagues` 同级的信息敏感度)。

### 4.4 IndexProperty 铺路(DSN_41 适配层)

对最终 live 图执行 `IndexProperty("name")`(幂等;声明随 Clone 迁移已核实——两个 Clone 分支都带 indexKeys,publisher 每次 Clone→Seal 构建进 published;快照 v3 持久化声明)。**顺序硬约束(审计 M2)**:DSN_41 的恢复路径 `sg.live = ImportSnapshot(...)` 会整体替换 live 图,且导入只注册快照文件携带的索引键——声明必须放在**恢复/迁移分支完成之后**;若放在结构体初始化处则被静默丢弃(Seal 后 IndexProperty 是 no-op,不会报错),且落盘继续写空声明,永不自愈。存量 v2/v3-无声明快照经此路径一轮落盘后即携带声明(自愈)。

## 5. 测试与验收

1. **CypherQuery 语义**(engine 内部测试):交互种子(RecordInteraction 数条 + 轮询等待发布)后——二度人脉 `MATCH (a {key:"A"})-[:CO_DISCUSSED|MENTIONED*1..2]->(b) RETURN b.key` 命中;**单跳**边属性过滤 `MATCH (a {key:"A"})-[e]->(b) WHERE e.weight > X RETURN b.key, b`(**注意:变长边+边变量组合被引擎拒绝,需一条断言该拒绝的用例钉死语义**);ORDER/LIMIT;行截断(truncated/total);解析错误带位置;防御性 nil published 空结果(包内手工构造)。
2. **ConnectionsOf**:out/in 方向、external 端点 name 回退、排序。
3. **MCP 工具**(handlers 层):注册与 RBAC 条目、参数校验(limit 钳制、query 长度上限)、错误透传形态。
4. **agent 视角行为测试**:模拟 agent 经 bridge 调 `corpit_social_query`(二度人脉查询)返回非空(承接 DSN_41 行为测试风格)。
5. **验收门**:`make test` 全部 17 包全绿(-race)、vet、前端不回归(零改动)、覆盖率不低于 95.0% 基线。

## 6. 风险与对策

| # | 风险 | 对策 |
|---|---|---|
| R1 | agent 构造深跳查询打满中间行(1M 边界处可物化近 1M 行 map) | 引擎 1M 中间行硬上限 + 工具 500 行返回上限 + 工具层 4 KiB 查询长度限制;默认 60/min 工具限流兜底 |
| R2 | published 陈旧窗口误导 agent | ≤100ms 与 API 同级;描述文案说明「近期交互可能尚未反映」 |
| R3 | IndexProperty 不随 Clone 迁移 | 实施时核实并补齐(§4.4 核实点) |
| R4 | Cypher 语法误用率高 | 工具描述带三示例;错误带 line:col;`corpit_social_connections` 提供免 Cypher 逃生门 |
| R5 | 泄露 external 端点信息 | 与 `corpit_list_colleagues` 同级敏感度;external 端点本就是协作事实(如 human 邀请者) |

## 7. 后续机会(本期不做)

- 圈子分析进 `/social-graph/stats`(Cycles 带 intra-cycle edges);
- 节点聚合分(信任分缓存到节点 props)+ 类型化范围查询;
- 查询结果接入调度感知(graphScore 之外的显式关系推理);
- MultiQuery 记忆检索(DSN_42 §10 遗留)。

---

## 附录 A:现状锚点

- Vectra v0.6.0(本地 tag):`cypher.go:14-27`(CypherResult/Cypher)、`mcp/server.go:26-29,234-302`(defaultLimit 与工具面)、`mcp/cmd/vectra-mcp/main.go:1-53`(stdio/http + 启动时 LoadFile 一次)、`internal/cypher/parser.go:610-660`(变长边边变量拒绝)
- Corpit:`internal/engine/social_graph.go`(DSN_41 适配层;published/publisher;SnapshotAgentEdges);`internal/mcp/tools_web.go`(第八组注册样板)、`server.go:453-462`(registerAllTools)、`tool_permissions.go`(RBAC 表);`internal/engine/engine.go:161`(SocialGraph 导出字段)
