# 配置极简化与可拓展性重构

详见 [PLAN_7_config_simplify_tui.md](../plan/PLAN_7_config_simplify_tui.md)

- config.yaml 仅保留 server.host、server.port、logging.level、logging.format、frontend.api_url 等基础配置。
- 所有部门、员工模板、员工、Provider、角色、性格等功能性配置全部数据库化，通过 CLI/Web 前端动态管理。
- 组织结构默认 IT 公司四角色（CEO、架构师、产品设计、工程师），支持未来自定义扩展。
- `corpit init` 通过命令行参数 (`--name`, `--mission`) 完成初始化，无需手写 YAML。

