# Corpit 部署指南

## Docker 部署（推荐）

### 快速启动

```bash
docker compose up -d
```

服务启动后访问 http://localhost:8080。

### 初始化

首次启动需要初始化公司：

```bash
docker exec corpit corpit init -c /etc/corpit/example.yaml
docker compose restart
```

### 数据持久化

数据存储在 Docker 卷 `corpit-data` 中，包括：
- SQLite 数据库
- Agent 工作空间
- 日志文件

查看数据卷位置：

```bash
docker volume inspect corpit_corpit-data
```

### 自定义配置

编辑 `docker-compose.yml` 挂载自定义配置文件：

```yaml
volumes:
  - ./my-config.yaml:/etc/corpit/example.yaml
  - corpit-data:/data
```

### 环境变量

| 变量 | 默认值 | 说明 |
|------|--------|------|
| `CORPIT_HOME` | `/data` | 数据根目录 |
| `CORPIT_SERVER_HOST` | `0.0.0.0` | 监听地址 |
| `CORPIT_SERVER_PORT` | `8080` | 服务端口 |
| `CORPIT_LOGGING_LEVEL` | `info` | 日志级别 |

## 原生部署

### 环境要求

- Go 1.26+
- Node.js 20.19+ 或 22.12+
- Bun（前端构建工具）

### 构建与运行

```bash
# 构建前端 + Go 二进制
make build

# 初始化
./bin/corpit init -c configs/example.yaml

# 启动
./bin/corpit start -c configs/example.yaml

# 查看状态
./bin/corpit status

# 停止
./bin/corpit stop
```

### 后台运行

Corpit 默认以守护进程方式运行。使用 Makefile 命令管理：

```bash
make start    # 构建并启动
make stop     # 停止
make restart  # 重启
make status   # 查看状态
```

## API Key 配置

通过 Web UI 的 Settings -> Providers 页面配置 AI Provider 的 API Key。

支持的 Provider：
- Claude (Anthropic)
- OpenAI
- Gemini (Google)
- Ollama (本地模型，无需 API Key)

API Key 使用 AES-256 加密存储在数据库中。
