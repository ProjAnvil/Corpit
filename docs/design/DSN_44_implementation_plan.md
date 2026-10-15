# DSN_44 实施计划

> **spec:[DSN_44_decision_engine_pluggability.md](DSN_44_decision_engine_pluggability.md)**
> 路线:P0 迁移 → P1 decision 包 → P2 配置读写/热切换 → P3 API → P4 调度拦截 → P5 前端 → P6 全量回归。v2(2026-10-15):影子模式按用户裁决移除,本计划中影子相关条目同步作废。

## P0 迁移与记录扩展

- `internal/storage/migrations.go`:ddlCorpV18(decision_records 增 engine/engine_probability/engine_mode/engine_latency_ms 四列,注册进 corp 迁移序列);
- `decision_record_repo.go`:Create/Scan/List DTO 增四字段;旧行零值兼容断言。

**验收**:`make test` 存量全绿;新迁移测试通过。

## P1 internal/decision 包

- `config.go`:EngineConfig/SystemOneOptions/ParseSegment(从 Corp.Config JSON 提取 decision_engine 段)/Validate;
- `state.go`:BuildState(Request)——中文模板 + 字段截断(消息 500/persona 200/topic 100/上下文 3×100);
- `builtin.go`:BuiltinEngine(Decide 返回 nil);
- `systemone.go`:SystemOneEngine——双后端(ollama/typesafe)HTTP 客户端,noul 问题,鉴权头,超时,重试 1 次;Decide 返回 Result{Reply,Probability,LatencyMs,Err};
- `systemone_test.go`:httptest 四路径(ok 高/ok 低/500/timeout)+ state 截断 + 解析容错。

**验收**:包级 -race 全绿。

## P2 配置读写与热切换

- `engine/multicorp.go`:updateConfigSegment 私有通用段写入;GetCorpDecisionEngine/UpdateCorpDecisionEngine;UpdateCorpMemoryEngine 改走段写入(保留其余段);
- `engine/engine.go`:Engine 增 decisionCfg atomic.Pointer + SetDecisionEngine/DecisionEngineName;StartWithCorpID 流程加载 corp 段;
- typesafe key:经 provider_configs 解析(复用 memory KeyResolver 模式,引用名 decision-jev;未配 → Decide 返回 Err)。

**验收**:段读写单测(两段共存互不清除);热切换并发测试。

## P3 API

- `api/handlers/decision_engine_handlers.go`:GET/PATCH/POST test 三端点;key 只回 configured 布尔;test 用请求体临时配置真实调用一次;
- `api/server.go`:注册三路由;
- handlers 测试:校验 400/key 不回传/test 不落库。

## P4 调度拦截

- `auto_chat_scheduler.go` CONSIDER 分支开头:读引擎(非 builtin 时)→ Decide → 按 spec §4.4/4.5 分派(active 放行→handleReplyNow;低置信→SILENCE+pass 事件;shadow→记录后原路径;错误→SILENCE+错误 pass);
- pass 指示:复用既有 EventAgentPassed,Data 扩展 variant/engine/probability(spec §4.7,实施时从落库 system 消息改为瞬态通道);
- record 填 engine 四字段;
- 集成测试:mock 引擎注入四路径断言 + shadow 不改变原路径断言。

## P5 前端

- `views/settings/DecisionSettings.vue`:状态条/引擎卡/systemone 双后端表单/测试连接/阈值高级折叠/保存热切换(v2:影子开关已随影子模式移除);
- `SettingsView.vue` menuGroups AI 组加「发言判断」(Scale 图标,/settings/decision,memory 之后);router 注册;
- `MessageBubble.vue`:system+decision_pass 单行提示渲染;
- `thinking/ThinkingFeedCard.vue`:引擎徽标;
- api 客户端:getDecisionEngine/updateDecisionEngine/testDecisionEngine;types;i18n zh/en;
- vitest:表单显隐、测试连接状态机、pass 渲染、徽标。

## P6 回归与收尾

- make test / make lint / 前端 type-check + vitest;
- DSN_INDEX 登记 44;
- spec 状态行更新;提交。
