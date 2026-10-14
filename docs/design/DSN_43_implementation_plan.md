# DSN_43 实施计划:Agent 自助社交图谱查询

> 依据:[DSN_43_social_graph_mcp_queries.md](DSN_43_social_graph_mcp_queries.md)(spec v2,审计后修订)
> 单提交(改动面集中:engine 适配层增量 + 一个 MCP 工具文件 + 测试);P2 收尾独立提交。
> 修订:v2 吸收 plan 审计 MAJOR×1(**ConnectionsOf 改返回 engine 侧 DTO `[]SocialConnection{PeerID, PeerName, EdgeType, Weight, EventCount, LastUpdate}`**——name 由 engine 用 `pub.NodeByKey(peerID).Props` 解析、空回退 peerID;方向参数收 string "out"/"in" 避免 mcp 包 import vectra;out 对端=ToID/in=FromID)与 MINOR×8(snapshotEdgesDirected 抽取、IndexProperty 测试断言钉 published/IndexedPropertyKeys、示例占位符 `<agent_id>`+whoami 提示、error_hint 从出参删除、legacy 首启首 flush 不带声明自愈注释、行为测试落 mcp 包、spec/plan 出参统一)。

---

## P1:主体(单提交)

### 1a. SocialGraph 公开查询面(internal/engine/social_graph.go 增量)

1. `CypherQuery(query string, limit int) (columns []string, rows []map[string]any, total int, truncated bool, err error)`:
   - 读 `published.Load()`(nil → 空结果,纯防御);`limit<=0` → 50;
   - 引擎 `Cypher(query)` 返回全量 → **适配方法内截断**至 limit(MINOR-m4 钉死),`total=len(全量)`,`truncated=total>limit`;
   - 引擎错误原样返回(带 line:col)。
2. `ConnectionsOf(key, dir string) []SocialConnection`(dir ∈ "out"|"in"):抽取 `snapshotEdgesDirected(pub, id, dir) []*repository.SocialEdge` 供双返回方法与本方法复用;对端名在 engine 侧解析(`pub.NodeByKey(peerID)` props name,空回退 peerID)装进 `SocialConnection{PeerID, PeerName, EdgeType, Weight, EventCount, LastUpdate}`;未知端点 → 空列表(不报错)。
3. **IndexProperty("name")(审计 M2 顺序硬约束)**:`NewSocialGraph` 的恢复/迁移分支全部完成后、`publishOnce()` 首发**之前**,对最终 `sg.live` 执行——恢复路径整体替换 live 图,先声明即被静默丢弃。

### 1b. MCP 工具(internal/mcp/tools_social.go,新文件,第八组)

1. `registerSocialTools()` 进 `registerAllTools`(server.go)。
2. `corpit_social_query`:
   - 入参 `{query: string, limit?: int}`;query 长度上限 4 KiB;limit 钳制 [1, 500],默认 50;
   - handler 守卫:`s.engine == nil || s.engine.SocialGraph == nil` → `"social graph not ready"`(照 tools_skill.go:40 模式);
   - 出参 `{columns, rows, total, truncated}`;
   - 描述文案:三示例(二度人脉/单跳强关系/影响面)+ **明确「边属性过滤仅固定单跳;变长跳不可过滤边」限制**(审计 M1)+ 「最近交互可能尚未反映(≤秒级)」新鲜度提示。
3. `corpit_social_connections`:
   - 入参 `{agent_id?: string(缺省回退 sess.AgentID), direction?: "out"|"in"(默认 out), limit?: int(默认 20,钳制 [1,100])}`;
   - 出参 `{connections: [{agent_id, name, edge_type, weight, event_count, last_update}], total}`;external 对端 name 回退端点 ID(name 取 `published.NodeByID` props 或 engine agent 名单不在查询路径,直接用节点 props name,无则端点 ID);未知端点空列表。

### 1c. RBAC(internal/mcp/tool_permissions.go)

两工具 → `{Resource: engine.ResourceAgent, Action: engine.ActionRead}`。

### 1d. 测试

1. engine 内部(`social_graph_cypher_test.go`,package engine):种子交互 + 轮询发布;二度人脉命中;**单跳边过滤**;**变长边+边变量被拒**(钉死 M1 语义);ORDER/LIMIT/RETURN 节点对象形态;截断 total/truncated;解析错误带位置;手工 nil published 防御分支;ConnectionsOf 双向/external 回退/未知空;**IndexProperty 恢复顺序**(带声明落盘→重启→LookupByProperty("name") 命中)。
2. mcp handler(`tools_social_test.go`):注册 + RBAC 条目;参数校验(4KiB/钳制);nil engine 守卫;错误透传;agent_id 缺省回退 session。
3. 行为测试(承接 DSN_41 风格):agent 经 bridge 调 `corpit_social_query` 二度人脉返回非空。
4. 工具清单断言:`mcAllToolNames` 增两工具(27→29)。

**门**:`go test ./internal/engine/ ./internal/mcp/` 全绿;vet。

## P2:收尾(独立提交)

1. `make test` 全部 17 包(-race)、vet、覆盖率 ≥95.0%、前端零改动;
2. spec 状态行 → 已实施;DSN_INDEX 登记 DSN_43。

## 风险预案

- **R-nodeprops**:`RETURN b` 单元格节点对象过大(props 含 name/role)→ 工具描述建议 `RETURN b.key`;不改返回结构。
- **R-freshness**:行为测试轮询超时(2s)偶发 → 沿用 DSN_41 的 100ms 发布窗,必要时轮询上限放宽到 3s。
