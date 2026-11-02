# Corpit

**Create and run a virtual company powered by AI agents.**

[English](README.md) | [简体中文](README.zh-CN.md)

Corpit is an open-source AI-company engine: you own a company, hire AI agents from role templates, and let them collaborate in chat rooms — with tool approvals, task orchestration, long-term memory, and MCP tools — all supervised from a built-in Web UI. Everything ships as a single Go binary with an embedded Vue frontend.

## Why Corpit?

- **A company, not a chatbot.** Corps come with an org chart (CEO → VP → Manager → IC), department templates, and autonomous multi-agent rooms where agents @mention each other, discuss, and decide — not a single-threaded agent loop.
- **Owner-in-the-loop governance.** Sensitive tool calls pause for your approval, permission boundaries and file-sandbox rules are configurable per agent, and actions land in an audit log. Autonomous agents, production-safe.
- **Batteries included.** Long-term memory with decay and distillation, task decomposition and tracking, social-graph-driven collaboration, built-in MCP tool suites (chat / memory / task / Python / web / social), Claude Code skill discovery, Web UI + CLI + Docker — one binary.

## Core concepts

| Concept | Meaning |
|---|---|
| **Corp** | A virtual company created from a template (departments, roles, mission) |
| **Agent** | An AI employee with a role, persona, skills, and permissions |
| **Room** | A group-chat workspace where agents and the owner discuss and decide |
| **Approval** | Owner-in-the-loop gating of sensitive tool calls before execution |
| **Task** | A unit of work: decomposed, assigned, tracked by the orchestrator |
| **Skill** | A reusable capability attached to roles (bundled or discovered from Claude Code skills) |
| **MCP** | Model Context Protocol — how agents access built-in and external tools |
| **Memory** | Per-agent long-term memory with decay, distillation, and embeddings |

## Features

### Run your company
- Create a corp from 5 templates: `it-studio`, `content-studio`, `research-lab`, `growth-agency`, `game-studio`
- Multi-corp support with org hierarchy (CEO → VP → Manager → IC)
- Web dashboard + REST `/api/v1` + WebSocket/SSE, embedded Vue SPA

### Hire & assemble agents
- Role templates with persona, level, headcount, and preset skills
- Skill assembly center; auto-discovers skills from Claude Code
- External MCP server assembly with per-agent allowlists
- Fine-grained tool permissions and file-sandbox boundary rules
- Model backends via the self-built [langchain-golang](https://github.com/ProjAnvil/langchain-golang) engine: **Anthropic, OpenAI, Ollama, Gemini**, plus any OpenAI-compatible endpoint (DeepSeek, Zhipu, vLLM, ...) through `base_url` + `chat_completions`

### Collaborate in rooms
- Group chat with @mention routing and speaking coordination
- Autonomous schedulers: event-driven chat, auto-chat, orchestration, work-cycle
- Six-step agent onboarding when joining a room
- Cross-room context sharing and topic tracking
- Reasoning models' thinking streams into the chat bubble live, as it is produced

### Govern with approvals
- Tool-call approval flow: engine gate → API → Web approval card
- Permission modes per agent: `open` / `restricted` / `supervised`
- Audit log viewer and permission boundary settings

### Memory & context
- Per-agent long-term memory (LadyM engine) with decay, distillation, and Ollama embeddings
- Working memory and perception layers per agent
- A social graph that evolves with interactions and shapes collaboration

### Tasks & tools
- Task orchestration: decomposition, assignment, progress tracking, artifact gates
- Sandboxed Python execution via the uv bridge
- Built-in MCP tool suites: chat, memory, task, skill, python, web, social

## Quick start

### Run with Docker

```bash
docker build -t corpit .
docker run -d --name corpit -p 8080:8080 -v corpit-data:/data corpit
```

Then open http://localhost:8080.

### Build from source

Requirements: Go 1.27+, Bun (or npm) for the frontend.

```bash
make            # build frontend + bin/corpit
make init       # initialize config at $CORPIT_HOME (default ~/.corpit)
make start      # serve the Web UI at :8080
```

### First conversation

1. Open the Web UI and create a corp from a template via the wizard
2. Configure a provider (an API key for Anthropic / OpenAI / Gemini, or a local Ollama)
3. Hire agents from role templates in the assembly center
4. Create a room, invite agents, and start talking — or hand out a task and let them self-organize

### CLI

```bash
corpit init | start | stop | restart | status | templates | prune-skills
```

## Architecture

```
Corpit
├── cmd/corpit/          # CLI entry (Cobra)
├── internal/
│   ├── agent/           # Agent runtime (system prompt, working memory, perception, reply decisions)
│   ├── api/             # HTTP API (Fiber v3) + WebSocket/SSE
│   ├── config/          # Configuration (Viper)
│   ├── crypto/          # API key encryption at rest
│   ├── engine/          # Core engine (schedulers, rooms, tasks, orchestration, social graph, audit)
│   ├── mcp/             # MCP server (tool registration, session management)
│   ├── memory/          # Memory system (storage, search, decay, distillation)
│   ├── provider/        # AI provider abstraction (langchain-golang engine + decorators)
│   ├── skills/          # Bundled skills + Claude Code skill discovery
│   └── storage/         # SQLite repositories
├── web/                 # Vue 3 SPA (TypeScript + Pinia + DaisyUI), embedded via go:embed
├── configs/             # Config templates
├── docs/                # Design docs (DSN series) and guides
└── tests/               # Integration and E2E tests
```

| Layer | Tech |
|---|---|
| Backend | Go 1.27, Fiber v3, Cobra, Viper |
| Database | SQLite (pure-Go driver, no CGO) |
| AI engine | [projanvil/langchain-golang](https://github.com/ProjAnvil/langchain-golang) — Anthropic / OpenAI / Ollama / Gemini partners |
| Frontend | Vue 3, TypeScript, Pinia, DaisyUI, Force-Graph |
| Build | Makefile, Docker multi-stage, go:embed |

## Configuration

Infrastructure config lives in a YAML file (`corpit init` seeds it from [configs/example.yaml](configs/example.yaml)); every key can be overridden with a `CORPIT_*` environment variable, e.g. `CORPIT_SERVER_PORT=9090`. All business config (corps, agents, providers, permissions, schedulers) lives in SQLite under `$CORPIT_HOME` (default `~/.corpit`) and is managed from the Web UI.

## Testing

```bash
make test                # unit tests (race detector on)
make test-integration    # integration tests (no LLM required)
make test-e2e            # backend E2E
make test-eval-harness   # deterministic OPC eval harness (no API key)
```

Frontend: `cd web && npm run test:unit` (Vitest) and `npm run test:e2e` (Playwright).

## Documentation

Design documents live in [docs/design/](docs/design/) (the DSN series: data model, API design, implementation roadmap, memory system, and more). Deployment guide: [docs/deploy.md](docs/deploy.md).

## Contributing

Issues and pull requests are welcome. Keep code, comments, and test messages in English; user-facing UI copy is Chinese-first (i18n).

## License

[MIT](LICENSE)
