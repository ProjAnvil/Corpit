# 技能装配机制（DSN_39）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 内置 4 个软技能随二进制分发、角色默认技能 pinned 不可拆卸、HTTP 装配 API + 前端「技能中心装配台」拖拽装配界面。

**Architecture:** 在 DSN_24/33 技能注册表之上：`internal/skills` embed 内置技能包（DSN_34 的 bundled 来源，embed 直读不落盘）；`role_templates.Skills`（存而未用的列）驱动 sync 时的 pinned 装配（`granted_by='builtin'`, `pinned=1`）；SkillRegistry 新增 Attach/Detach（pinned 拒卸）+ 4 个 HTTP 端点；前端 `/settings/skills` 升级为三栏装配台。附带修复 HireAndBoot/seed 不持久化 WorkspaceDir 的已知 bug。

**Tech Stack:** Go (Fiber v3, SQLite) / Vue 3 + TS + DaisyUI 5 + Tailwind 4 / Vitest + Playwright。

**Spec:** `docs/design/DSN_39_skill_assembly.md`（本计划的设计依据）+ `docs/design/DSN_39_appendix_ui_spec.md`（前端组件契约）。

## Global Constraints

- Go 代码过 `go vet`；全量 `go test -race ./...` 绿（记忆：2026-09-30 后任何失败都是真回归）。
- 前端 `vue-tsc` type-check 0 错误；vitest 全绿；Playwright 全绿（`web/e2e`，`CORPIT_E2E=1`）。
- 新前端组件一律走 vue-i18n `t()`（zh-CN + en-US 双份 key），不硬编码中文。
- 内置技能 SKILL.md 遵循 agentskills.io：`name` `[a-z0-9-]` ≤64 与目录名一致；`description` ≤1024 字符、第三人称、含"何时使用"与负向触发；单技能 <32KB。
- 迁移双注册：corpMigrations Version 17 / migrations（单库）Version 18，同一 `ddlCorpV16` 常量。
- 每个 Task 一个 commit，TDD：先测后码。

---

### Task 1: 迁移 ddlCorpV16 — skills 表重建（bundled CHECK）+ agent_skills.pinned

**Files:**
- Modify: `internal/storage/migrations.go`（新常量 + 两个注册表）
- Test: `internal/storage/migrations_corp_v16_test.go`（新建；若已有迁移测试文件则并入）

**Interfaces:**
- Produces: `skills.source` CHECK 含 `'bundled'`；`agent_skills.pinned INTEGER NOT NULL DEFAULT 0`。后续所有任务依赖此 schema。

- [ ] **Step 1: 写失败测试**

```go
package storage

import (
	"database/sql"
	"testing"

	_ "github.com/tursodatabase/go-libsql" // 与现有测试同一 driver import
)

// corpV16OldDB 建一个停在 V16 的旧库并塞入技能数据，用于验证 V17 重建不丢数据。
func corpV16OldDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("libsql", ":memory:")
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { db.Close() })
	if err := applyMigrations(db, corpMigrations[:16]); err != nil { // versions 1..16
		t.Fatal(err)
	}
	// 塞入旧数据：一条 workspace 技能 + agent + grant
	mustExec(t, db, `INSERT INTO corps (id, name) VALUES ('c1','Corp')`)
	mustExec(t, db, `INSERT INTO agents (id, corp_id, name, role, level) VALUES ('a1','c1','Diana','产品经理','Manager')`)
	mustExec(t, db, `INSERT INTO skills (id, corp_id, name, source, description) VALUES ('s1','c1','old-skill','workspace','desc')`)
	mustExec(t, db, `INSERT INTO agent_skills (id, agent_id, skill_id, granted_by) VALUES ('g1','a1','s1','human')`)
	return db
}

func mustExec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil { t.Fatalf("exec %q: %v", q, err) }
}

func TestCorpV16RebuildPreservesRows(t *testing.T) {
	db := corpV16OldDB(t)
	if err := MigrateCorp(db); err != nil { t.Fatal(err) } // 补跑 V17
	var name, source string
	var hash sql.NullString
	err := db.QueryRow(`SELECT name, source, content_hash FROM skills WHERE id='s1'`).Scan(&name, &source, &hash)
	if err != nil { t.Fatalf("row lost after rebuild: %v", err) }
	if name != "old-skill" || source != "workspace" { t.Fatalf("row corrupted: %s/%s", name, source) }
	var grantedBy string
	var pinned int
	if err := db.QueryRow(`SELECT granted_by, pinned FROM agent_skills WHERE id='g1'`).Scan(&grantedBy, &pinned); err != nil {
		t.Fatalf("agent_skills row lost or pinned missing: %v", err)
	}
	if grantedBy != "human" || pinned != 0 { t.Fatalf("unexpected grant row: %s pinned=%d", grantedBy, pinned) }
}

func TestCorpV16CheckAllowsBundled(t *testing.T) {
	db, err := sql.Open("libsql", ":memory:")
	if err != nil { t.Fatal(err) }
	defer db.Close()
	if err := MigrateCorp(db); err != nil { t.Fatal(err) }
	mustExec(t, db, `INSERT INTO corps (id, name) VALUES ('c1','Corp')`)
	mustExec(t, db, `INSERT INTO skills (id, corp_id, name, source) VALUES ('b1','c1','divergent-thinking','bundled')`)
	if _, err := db.Exec(`INSERT INTO skills (id, corp_id, name, source) VALUES ('b2','c1','x','bogus')`); err == nil {
		t.Fatal("CHECK should reject source='bogus'")
	}
}
```

（`agents` 表 NOT NULL 列以实际 ddlCorpV1 为准，执行时对齐；driver 名以现有 storage 测试为准。）

- [ ] **Step 2: 跑测试确认失败**（`go test ./internal/storage/ -run CorpV16` → 无 V17 迁移，`MigrateCorp` 是 no-op，断言失败）
- [ ] **Step 3: 实现** — migrations.go 追加（紧随 ddlCorpV15）：

```go
// ddlCorpV16 extends the skills.source CHECK to allow 'bundled' (DSN_34 §10 /
// DSN_39 §4) and adds agent_skills.pinned — the non-detachable flag for role
// default skills. SQLite cannot ALTER a CHECK constraint, so skills is rebuilt
// with the standard rename→create→copy→drop dance. Column names are explicit
// in the copy (never SELECT *) to survive column-order drift.
const ddlCorpV16 = `
ALTER TABLE skills RENAME TO skills_old_v13;
CREATE TABLE skills (
    id           TEXT PRIMARY KEY,
    corp_id      TEXT NOT NULL,
    name         TEXT NOT NULL,
    source       TEXT NOT NULL CHECK(source IN ('workspace','claude','bundled')),
    description  TEXT NOT NULL DEFAULT '',
    file_path    TEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    content_hash TEXT,
    created_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(corp_id, name, source)
);
CREATE INDEX IF NOT EXISTS idx_skills_source ON skills(source);
INSERT INTO skills (id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at)
SELECT id, corp_id, name, source, description, file_path, enabled, content_hash, created_at, updated_at FROM skills_old_v13;
DROP TABLE skills_old_v13;
ALTER TABLE agent_skills ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;
`
```

注册：`migrations`（单库）加 `{Version: 18, SQL: ddlCorpV16}`，`corpMigrations` 加 `{Version: 17, SQL: ddlCorpV16}`。
注意：rename 后旧索引名 `idx_skills_source` 仍挂在改名表上，重建 `CREATE INDEX IF NOT EXISTS` 可能因同名索引存在于旧表而跳过 → 新表缺索引。处理：DDL 里先 `DROP INDEX IF EXISTS idx_skills_source;` 再 rename（SQLite rename table 会带着索引走，故 drop 必须在 rename 前或用新索引名）。执行时验证 `EXPLAIN QUERY PLAN` 或直接查 `sqlite_master`，确保新表有该索引；若无，调整 DDL 顺序。

- [ ] **Step 4: 跑测试通过** + `go test ./internal/storage/`（存量全绿）
- [ ] **Step 5: Commit** `feat(storage): ddlCorpV16 — bundled source + agent_skills.pinned`

---

### Task 2: internal/skills 内置技能包（embed + 4 个软技能撰写）

**Files:**
- Create: `internal/skills/bundled.go`
- Create: `internal/skills/bundled/divergent-thinking/SKILL.md`、`structured-breakdown/SKILL.md`、`five-whys/SKILL.md`、`stakeholder-perspective/SKILL.md`
- Test: `internal/skills/bundled_test.go`
- Test: `internal/engine/bundled_skills_selfcheck_test.go`（须在 engine 包内访问 `sanitizeSkill`）

**Interfaces:**
- Produces: `skills.List() ([]BundledSkill, error)`、`skills.Content(name string) (string, error)`、`type BundledSkill struct{ Name, Description, Content string }`。Task 4/5 消费。

- [ ] **Step 1: 写 4 个 SKILL.md**（正文中文、每份 60-140 行）。YAML 头模板（以 divergent-thinking 为例，description 全文 ≤1024 字符）：

```markdown
---
name: divergent-thinking
description: 发散思维引导技能：在需要产生多个候选方案时，强制先发散后收敛，产出结构化的多方案对比。当任务涉及头脑风暴、方案设计、产品创意、起名、找替代路线、"还有什么别的做法"、需求拆解前的选项枚举时使用。不适用于已有明确方案只需执行的场景，也不适用于需要严格单一答案的数学/调试类任务。
---
（正文见 Step 1b）
```

  四份技能的 description 均按上风格：第三人称 + "当…时使用" + 负向触发（"不适用于…"）。四份正文骨架：
  - `divergent-thinking`：何时发散（>1 个可行方向即发散）→ 发散阶段纪律（数量目标 8+、禁止评判、SCAMPER 提示清单、改变约束维度）→ 收敛阶段（按 用户价值/实现成本/风险 打分矩阵，保留 top2+1 wildcard）→ 输出格式（方案表格）→ 反模式（过早收敛、伪发散（同一方案换皮）、发散无限期不收敛）。
  - `structured-breakdown`：MECE 原则 → 拆解步骤（定义问题边界 → 选维度（按流程/按组件/按利益方，单层单维度）→ 树状展开到可执行叶子（≤1 天粒度）→ 查漏（能否拼回原问题））→ 输出（缩进树/表格 + 每叶 owner 与验收标准）→ 反模式（维度混用、叶子过大、遗漏检查跳过）。
  - `five-whys`：适用（表象反复出现/根因不明）→ 步骤（陈述表象 → 连问 5 个为什么，每问必须落在可验证的上一层因果 → 遇"人的失误"必须继续问流程为什么允许失误 → 到达可改造的流程/结构层即停）→ 输出（因果链 + 真因 + 对策 + 对策验证方式）→ 反模式（顺着责怪个人停下、因果跳跃、为凑数问满 5 问）。
  - `stakeholder-perspective`：干系人地图（使用者/决策者/执行者/受影响者）→ 每方立场-诉求-顾虑-损失表 → 沟通顺序与措辞调整（先诉求后方案）→ 输出（表格 + 每方一句话版本）→ 反模式（只站在 requester 视角、把"用户"当单一角色）。

- [ ] **Step 2: 写失败测试** `internal/skills/bundled_test.go`：

```go
package skills

import (
	"regexp"
	"testing"
)

func TestListBundledSkills(t *testing.T) {
	got, err := List()
	if err != nil { t.Fatal(err) }
	want := map[string]bool{"divergent-thinking": false, "structured-breakdown": false, "five-whys": false, "stakeholder-perspective": false}
	for _, s := range got {
		if _, ok := want[s.Name]; !ok { t.Errorf("unexpected skill %q", s.Name); continue }
		want[s.Name] = true
		if s.Description == "" { t.Errorf("%s: empty description", s.Name) }
		if len(s.Description) > 1024 { t.Errorf("%s: description >1024 chars", s.Name) }
		if s.Content == "" { t.Errorf("%s: empty content", s.Name) }
	}
	for name, seen := range want { if !seen { t.Errorf("missing bundled skill %q", name) } }
}

func TestContent(t *testing.T) {
	c, err := Content("five-whys")
	if err != nil { t.Fatal(err) }
	if len(c) == 0 { t.Fatal("empty content") }
}

func TestContentRejectsUnknownAndTraversal(t *testing.T) {
	if _, err := Content("no-such-skill"); err == nil { t.Fatal("want error") }
	if _, err := Content("../bundled"); err == nil { t.Fatal("want error for traversal") }
	if _, err := Content("a_b"); err == nil { t.Fatal("want error for invalid name charset") }
}

func TestNameMatchesDir(t *testing.T) {
	nameRe := regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	list, _ := List()
	for _, s := range list {
		if !nameRe.MatchString(s.Name) { t.Errorf("%s: bad name charset", s.Name) }
		if _, err := Content(s.Name); err != nil { t.Errorf("%s: dir mismatch: %v", s.Name, err) }
	}
}
```

`internal/engine/bundled_skills_selfcheck_test.go`：

```go
package engine

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/skills"
)

// DSN_39 §5.1：所有内置技能必须通过 AuthorizeAndFilter 的静态检查
// （大小限制 + 可疑指令黑名单），防止未来新增技能踩线。
func TestBundledSkillsPassStaticChecks(t *testing.T) {
	list, err := skills.List()
	if err != nil { t.Fatal(err) }
	if len(list) < 4 { t.Fatalf("want >=4 bundled skills, got %d", len(list)) }
	for _, s := range list {
		if len(s.Content) > MaxSkillBytes { t.Errorf("%s: %d bytes > %d", s.Name, len(s.Content), MaxSkillBytes) }
		if p := sanitizeSkill(s.Content); p != "" { t.Errorf("%s: suspicious pattern %s", s.Name, p) }
	}
}
```

- [ ] **Step 3: 跑测试确认失败**（包不存在）
- [ ] **Step 4: 实现** `internal/skills/bundled.go`：

```go
// Package skills ships the bundled skill packages compiled into the binary
// (DSN_39 §5.1; delivery deviates from DSN_34's disk materialization —
// pinned role defaults must stay byte-identical to the binary). Frontmatter
// follows the Agent Skills open spec: name + description required, unknown
// keys ignored.
package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed bundled/*/SKILL.md
var bundledFS embed.FS

// BundledSkill is one embedded skill package. Content is the full SKILL.md
// text including frontmatter (what ReadContent serves).
type BundledSkill struct {
	Name        string
	Description string
	Content     string
}

// VirtualPath returns the display-only file path stored in the skills table.
func VirtualPath(name string) string { return "bundled/" + name + "/SKILL.md" }

// List parses every embedded skill package.
func List() ([]BundledSkill, error) {
	paths, err := fs.Glob(bundledFS, "bundled/*/SKILL.md")
	if err != nil { return nil, fmt.Errorf("glob bundled skills: %w", err) }
	out := make([]BundledSkill, 0, len(paths))
	for _, p := range paths {
		raw, err := bundledFS.ReadFile(p)
		if err != nil { return nil, fmt.Errorf("read %s: %w", p, err) }
		name, desc := parseFrontmatter(string(raw))
		dir := strings.Split(strings.TrimPrefix(p, "bundled/"), "/")[0]
		if name == "" { name = dir } // 目录名为准（spec: name 必须与目录一致）
		out = append(out, BundledSkill{Name: name, Description: desc, Content: string(raw)})
	}
	return out, nil
}

// Content returns the full SKILL.md for a bundled skill by name.
func Content(name string) (string, error) {
	if !isValidName(name) { return "", fmt.Errorf("bundled skill: invalid name %q", name) }
	raw, err := bundledFS.ReadFile(VirtualPath(name))
	if err != nil { return "", fmt.Errorf("bundled skill %q not found: %w", name, err) }
	return string(raw), nil
}

func isValidName(name string) bool {
	if name == "" || len(name) > 64 { return false }
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') { return false }
	}
	return name[0] != '-' && name[len(name)-1] != '-'
}

// parseFrontmatter extracts name/description from the leading `---` block.
// Unknown keys are ignored (open-spec forward compatibility).
func parseFrontmatter(content string) (name, description string) {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" { return "", "" }
	for _, ln := range lines[1:] {
		if strings.TrimSpace(ln) == "---" || strings.TrimSpace(ln) == "..." { break }
		trim := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trim, "name:"):
			name = strings.TrimSpace(strings.TrimPrefix(trim, "name:"))
		case strings.HasPrefix(trim, "description:"):
			description = strings.TrimSpace(strings.TrimPrefix(trim, "description:"))
		}
	}
	return name, description
}
```

- [ ] **Step 5: 跑两个包测试通过**（`go test ./internal/skills/ ./internal/engine/ -run 'Bundled|bundled'`）
- [ ] **Step 6: Commit** `feat(skills): 内置软技能包 embed — divergent-thinking / structured-breakdown / five-whys / stakeholder-perspective`

---

### Task 3: repo 层 — pinned 装配写入 + 附件查询 + 计数 + 来源优先级

**Files:**
- Modify: `internal/storage/repository/skill_registry_repo.go`
- Test: `internal/storage/repository/skill_registry_repo_test.go`（若不存在则新建；沿用包内既有测试的建库方式）

**Interfaces:**
- Produces（Task 4/6 消费）:
  - `GrantAgentSkillPinned(ctx, agentID, skillID, grantedBy string) error`（`pinned=1`, `ON CONFLICT(agent_id,skill_id) DO NOTHING`）
  - `GetAgentSkillRow(ctx, agentID, skillID string) (*AgentSkill, error)`（含 `Pinned bool`；无行返回 wrapped `sql.ErrNoRows`）
  - `ListAgentSkillAttachments(ctx, agentID string) ([]AgentSkillAttachment, error)`；`type AgentSkillAttachment struct { Name, Description, Source, GrantedBy string; Pinned bool }`
  - `CountGrantsByAgentIDs(ctx, ids []string) (map[string]int, error)`
  - `GetSkillByName` 排序改 `CASE source WHEN 'workspace' THEN 0 WHEN 'claude' THEN 1 WHEN 'bundled' THEN 2 ELSE 3 END`
  - `AgentSkill` 结构体加 `Pinned bool`

- [ ] **Step 1: 写失败测试**（要点，完整风格对齐包内既有测试）：

```go
func TestGrantAgentSkillPinnedConflictKeepsExistingRow(t *testing.T) {
	db, repo := newSkillRepoForTest(t) // 建库+Migrate+插入 corp/skill/agent
	mustGrant(t, repo, "a1", "s1", "human")          // 既有手动装配
	if err := repo.GrantAgentSkillPinned(ctx, "a1", "s1", "builtin"); err != nil { t.Fatal(err) }
	row, err := repo.GetAgentSkillRow(ctx, "a1", "s1")
	if err != nil { t.Fatal(err) }
	if row.Pinned { t.Fatal("existing human grant must NOT be upgraded to pinned") }
	if row.GrantedBy != "human" { t.Fatal("granted_by must be preserved") }
}

func TestGrantAgentSkillPinnedFreshRow(t *testing.T) {
	... GrantAgentSkillPinned(ctx, "a2", "s1", "builtin")
	row := GetAgentSkillRow → Pinned==true && GrantedBy=="builtin"
	// 幂等：再 grant 一次仍是单行
}

func TestGetSkillByNamePrefersWorkspaceOverBundled(t *testing.T) {
	// 同名插入 workspace 与 bundled 两行 → GetSkillByName 返回 workspace
}

func TestListAgentSkillAttachments(t *testing.T) {
	// a1 拿到 pinned(builtin) + manual(human) 两技能 → 返回两行，字段齐全，按 name 排序
}

func TestCountGrantsByAgentIDs(t *testing.T) {
	// a1:2 a2:1 a3:0 → map 断言；空 ids → 空 map 无 error
}
```

- [ ] **Step 2: 跑测试确认失败**
- [ ] **Step 3: 实现**（skill_registry_repo.go 追加/修改；关键 SQL）：

```go
// GrantAgentSkillPinned writes a pinned (non-detachable) grant. On conflict the
// existing row wins untouched — a manual user attach is never upgraded into a
// locked default (DSN_39 §5.2).
func (r *SkillRegistryRepo) GrantAgentSkillPinned(ctx context.Context, agentID, skillID, grantedBy string) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_skills (id, agent_id, skill_id, granted_by, pinned)
		VALUES (?, ?, ?, ?, 1)
		ON CONFLICT(agent_id, skill_id) DO NOTHING`,
		NewID(), agentID, skillID, grantedBy)
	if err != nil { return fmt.Errorf("grant pinned skill %s to agent %s: %w", skillID, agentID, err) }
	return nil
}

func (r *SkillRegistryRepo) GetAgentSkillRow(ctx context.Context, agentID, skillID string) (*AgentSkill, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, agent_id, skill_id, granted_by, granted_at, pinned
		FROM agent_skills WHERE agent_id = ? AND skill_id = ?`, agentID, skillID)
	a := &AgentSkill{}
	err := row.Scan(&a.ID, &a.AgentID, &a.SkillID, &a.GrantedBy, &a.GrantedAt, &a.Pinned)
	if err != nil { return nil, fmt.Errorf("get agent skill row %s/%s: %w", agentID, skillID, err) }
	return a, nil
}

type AgentSkillAttachment struct {
	Name        string
	Description string
	Source      string
	GrantedBy   string
	Pinned      bool
}

func (r *SkillRegistryRepo) ListAgentSkillAttachments(ctx context.Context, agentID string) ([]AgentSkillAttachment, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.name, s.description, s.source, ast.granted_by, ast.pinned
		FROM agent_skills ast JOIN skills s ON ast.skill_id = s.id
		WHERE ast.agent_id = ? ORDER BY s.name`, agentID)
	...scan 循环...
}

func (r *SkillRegistryRepo) CountGrantsByAgentIDs(ctx context.Context, ids []string) (map[string]int, error) {
	out := make(map[string]int, len(ids))
	if len(ids) == 0 { return out, nil }
	placeholders := strings.Repeat("?,", len(ids))
	q := `SELECT agent_id, COUNT(*) FROM agent_skills WHERE agent_id IN (` + placeholders[:len(placeholders)-1] + `) GROUP BY agent_id`
	args := make([]any, len(ids))
	for i, id := range ids { args[i] = id }
	rows, err := r.db.QueryContext(ctx, q, args...)
	...scan 到 out...
}
```

`AgentSkill` 结构体加 `Pinned bool`；`GetSkillByName` 的 ORDER BY 换三段 CASE。

- [ ] **Step 4: 跑测试通过** + `go test ./internal/storage/...` 全绿
- [ ] **Step 5: Commit** `feat(repo): 技能装配 repo 层 — pinned 写入/附件查询/计数/三源优先级`

---

### Task 4: SkillRegistry — bundled 同步 + ReadContent 分支 + Attach/Detach

**Files:**
- Modify: `internal/engine/skill_registry.go`
- Test: `internal/engine/skill_registry_assembly_test.go`（新建；建库方式参照 engine 包内已有 skill registry 测试）

**Interfaces:**
- Consumes: `skills.List()/Content()`（Task 2）、Task 3 repo 方法
- Produces（Task 5/6 消费）:
  - `const SkillSourceBundled SkillSource = "bundled"`
  - `var ErrSkillPinned, ErrSkillNotAttached error`
  - `(sr *SkillRegistry) AttachSkill(ctx, agentID, skillName string) error`
  - `(sr *SkillRegistry) DetachSkill(ctx, agentID, skillName string) error`
  - `(sr *SkillRegistry) ListAttachments(ctx, agentID string) ([]repository.AgentSkillAttachment, error)`
  - `(sr *SkillRegistry) Library(ctx) ([]*repository.Skill, error)`（= repo.ListAll）
  - `(sr *SkillRegistry) LookupSkill(ctx, name string) (*repository.Skill, error)`
  - `(sr *SkillRegistry) CountGrants(ctx, ids []string) (map[string]int, error)`
  - Sync 第 3 步 upsert bundled 技能

- [ ] **Step 1: 写失败测试**（覆盖矩阵）：

```go
func TestSyncUpsertsBundledSkills(t *testing.T) {
	// 建最小引擎环境（repo + SetDeps 可空 manager——Sync 需要 org/ws，engine 既有测试有脚手架，复用）
	// Sync(ctx, corpID) 后 GetSkillByName("divergent-thinking") 命中 source=bundled，
	// file_path == "bundled/divergent-thinking/SKILL.md"
}

func TestReadContentBundled(t *testing.T) {
	// Sync 后 ReadContent(ctx, "five-whys", "") 返回非空正文（含 frontmatter）
	// ReadContent(ctx, "five-whys", "x.md") 返回错误（bundled 无 Level-2 资源）
}

func TestGetSkillByNamePriorityWorkspaceOverBundled(t *testing.T) {
	// 落一个同名 workspace 技能后，GetSkillByName 选 workspace 行
}

func TestAttachDetachFlow(t *testing.T) {
	// AttachSkill(a1, "five-whys") → ListAttachments 含之，pinned=false，granted_by=human
	// 重复 Attach 幂等（仍 1 行）
	// DetachSkill 后 ListAttachments 不含
	// DetachSkill 未装配 → ErrSkillNotAttached
	// AttachSkill 未知技能 → 错误
}

func TestDetachPinnedRejected(t *testing.T) {
	// 直接 repo 层 GrantAgentSkillPinned(a1, s.ID, "builtin")
	// DetachSkill(a1, name) → errors.Is(err, ErrSkillPinned)，且行仍在（ListAttachments 含之）
}
```

- [ ] **Step 2: 跑测试确认失败**
- [ ] **Step 3: 实现**（skill_registry.go；新增 import `errors` + `skills` 包）：

```go
const SkillSourceBundled SkillSource = "bundled"

var (
	// ErrSkillPinned：角色默认技能不可拆卸（HTTP 409）。
	ErrSkillPinned = errors.New("skill is pinned (role default) and cannot be detached")
	// ErrSkillNotAttached：该 agent 未显式装配此技能（HTTP 404）。
	ErrSkillNotAttached = errors.New("skill is not attached to this agent")
)

// Sync 第 3 步（追加在外部扫描之后）：
	if list, err := skills.List(); err != nil {
		sr.logger.Warn("sync: load bundled skills failed", "error", err)
	} else {
		for _, bs := range list {
			skill := &repository.Skill{
				CorpID: corpID, Name: bs.Name, Source: string(SkillSourceBundled),
				Description: bs.Description, FilePath: skills.VirtualPath(bs.Name),
				Enabled: true, ContentHash: computeContentHash(bs.Content),
			}
			if err := sr.repo.UpsertSkill(ctx, skill); err != nil {
				sr.logger.Warn("sync: upsert bundled skill failed", "skill", bs.Name, "error", err)
			}
		}
	}

// ReadContent：GetSkillByName 之后、os.Stat 之前插入：
	if skill.Source == string(SkillSourceBundled) {
		if subPath != "" {
			return "", fmt.Errorf("read content: bundled skill %q has no bundled resources", name)
		}
		return skills.Content(skill.Name)
	}

// Attach/Detach/List：
func (sr *SkillRegistry) AttachSkill(ctx context.Context, agentID, skillName string) error {
	skill, err := sr.repo.GetSkillByName(ctx, skillName)
	if err != nil { return fmt.Errorf("attach: skill %q not found: %w", skillName, err) }
	if err := sr.repo.GrantAgentSkill(ctx, agentID, skill.ID, "human"); err != nil {
		return fmt.Errorf("attach: write agent_skills: %w", err)
	}
	sr.auditSkill(ctx, agentID, "skill.attached", skillName, "by=human")
	sr.logger.Info("skill attached", "skill", skillName, "agent", agentID)
	return nil
}

func (sr *SkillRegistry) DetachSkill(ctx context.Context, agentID, skillName string) error {
	skill, err := sr.repo.GetSkillByName(ctx, skillName)
	if err != nil { return fmt.Errorf("detach: skill %q not found: %w", skillName, err) }
	row, err := sr.repo.GetAgentSkillRow(ctx, agentID, skill.ID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) { return ErrSkillNotAttached }
		return fmt.Errorf("detach: lookup grant: %w", err)
	}
	if row.Pinned {
		sr.auditSkill(ctx, agentID, "skill.detach_denied", skillName, "pinned")
		return ErrSkillPinned
	}
	if err := sr.repo.RevokeAgentSkill(ctx, agentID, skill.ID); err != nil {
		return fmt.Errorf("detach: revoke: %w", err)
	}
	sr.auditSkill(ctx, agentID, "skill.detached", skillName, "by=human")
	sr.logger.Info("skill detached", "skill", skillName, "agent", agentID)
	return nil
}

func (sr *SkillRegistry) ListAttachments(ctx context.Context, agentID string) ([]repository.AgentSkillAttachment, error) {
	return sr.repo.ListAgentSkillAttachments(ctx, agentID)
}
func (sr *SkillRegistry) Library(ctx context.Context) ([]*repository.Skill, error) { return sr.repo.ListAll(ctx) }
func (sr *SkillRegistry) LookupSkill(ctx context.Context, name string) (*repository.Skill, error) {
	return sr.repo.GetSkillByName(ctx, name)
}
func (sr *SkillRegistry) CountGrants(ctx context.Context, ids []string) (map[string]int, error) {
	return sr.repo.CountGrantsByAgentIDs(ctx, ids)
}
```

- [ ] **Step 4: 跑测试通过** + `go test ./internal/engine/ -run 'Skill|Sync|Attach|Detach|Bundled'`
- [ ] **Step 5: Commit** `feat(engine): SkillRegistry 装配语义 — bundled 同步/ReadContent 分支/Attach/Detach(pinned 拒卸)`

---

### Task 5: 角色默认 pinned 装配 + 模板 Skills 下发 + WorkspaceDir 持久化修复

**Files:**
- Modify: `internal/engine/skill_migration.go`（`applyRoleDefaultSkills` + sync 调用）
- Modify: `internal/engine/seed.go`（16 模板填 `Skills`；seedITCorp 持久化 WorkspaceDir）
- Modify: `internal/engine/engine.go`（HireAndBoot 持久化 WorkspaceDir）
- Test: `internal/engine/skill_role_defaults_test.go`

**Interfaces:**
- Consumes: `CorpManager.ListRoleTemplates`（已存在）、Task 3 `GrantAgentSkillPinned`、Task 2 bundled 包
- Produces: `agent_skills` 中 `granted_by='builtin', pinned=1` 的默认装配；模板 Skills 清单如下（唯一事实源）：
  - `ceo`/`architect`/`project-manager` → `["structured-breakdown"]`
  - `product-manager` → `["divergent-thinking"]`
  - `backend-engineer`/`frontend-engineer`/`fullstack-engineer`/`mobile-engineer`/`data-engineer`/`security-engineer`/`test-engineer`/`devops-engineer` → `["five-whys"]`
  - `user-researcher` → `["stakeholder-perspective"]`
  - `uiux-designer`/`visual-designer`/`technical-writer` → 无默认（演示用户自由装配）

- [ ] **Step 1: 写失败测试**（复用 engine 既有集成测试脚手架——找 `SeedCorpFromWizard`/`StartWithCorpID` 相关测试怎么建临时 CORPIT_HOME；记忆：必须显式 temp db_path/CORPIT_HOME）：

```go
func TestRoleDefaultSkillsPinned(t *testing.T) {
	// 建引擎 + SeedDefaultCorp + StartWithCorpID（触发 syncSkillRegistry）
	// 断言：Diana Zhang(产品经理) ListAttachments 含 divergent-thinking 且 pinned=true granted_by=builtin
	//       Charlie Li(后端工程师) 含 five-whys pinned；Alice/Bob 含 structured-breakdown pinned
	//       Diana 不含 five-whys（角色差异化）
	// 再次 StartWithCorpID（或直接再调 syncSkillRegistry）→ 装配数不变（幂等），builtin 行幸存
}

func TestApplyRoleDefaultSkillsKeepsManualGrantUnpinned(t *testing.T) {
	// agent 已 human 装配 structured-breakdown → sync 后该行仍 pinned=false
}

func TestHireAndBootPersistsWorkspaceDir(t *testing.T) {
	// HireAndBoot 后重新 GetAgent → WorkspaceDir 非空且等于落盘值（回归 bdfb2b0 标记的 bug）
}

func TestSeedAgentsPersistWorkspaceDir(t *testing.T) {
	// SeedDefaultCorp 后 ListAgents 每个 WorkspaceDir 非空
}
```

- [ ] **Step 2: 跑测试确认失败**
- [ ] **Step 3: 实现**：

skill_migration.go — `syncSkillRegistry` 步骤 3 循环后追加：

```go
	// 4. Role-template default skills: grant every agent the skills its role
	// template declares, as pinned non-detachable rows (DSN_39 §5.2).
	e.applyRoleDefaultSkills(ctx, agents, syncLogger)
```

新函数（同文件）：

```go
// applyRoleDefaultSkills grants each agent the default skills declared by the
// role template matching its Role (DisplayName == Role, the same convention
// CreateAgent uses for MaxCount). Grants are pinned (granted_by='builtin')
// and idempotent; an existing manual grant is never upgraded (repo conflict
// semantics, DSN_39 §5.2).
func (e *Engine) applyRoleDefaultSkills(ctx context.Context, agents []*repository.Agent, logger *slog.Logger) {
	templates, err := e.CorpManager.ListRoleTemplates(ctx, e.corpID)
	if err != nil {
		logger.Warn("list role templates for default skills failed", "error", err)
		return
	}
	byRole := make(map[string]*repository.RoleTemplate, len(templates))
	for _, t := range templates { byRole[t.DisplayName] = t }

	for _, ag := range agents {
		tmpl, ok := byRole[ag.Role]
		if !ok { continue }
		var names []string
		if tmpl.Skills == "" || json.Unmarshal([]byte(tmpl.Skills), &names) != nil { continue }
		for _, name := range names {
			skill, err := e.skillRegistryRepo.GetSkillByName(ctx, name)
			if err != nil {
				logger.Warn("role default skill missing from registry", "agent", ag.Name, "skill", name, "error", err)
				continue
			}
			if err := e.skillRegistryRepo.GrantAgentSkillPinned(ctx, ag.ID, skill.ID, "builtin"); err != nil {
				logger.Warn("grant role default skill failed", "agent", ag.Name, "skill", name, "error", err)
			}
		}
	}
}
```

seed.go — 各模板按 Interfaces 清单加 `Skills:` 字段；`seedITCorp` 在 `ag.WorkspaceDir = ws.Path` 后加：

```go
			if err := e.OrgManager.UpdateAgent(ctx, ag); err != nil {
				logger.Warn("persist workspace dir failed", "agent", as.Name, "error", err)
			}
```

engine.go — `HireAndBoot` 在 `agentRec.WorkspaceDir = ws.Path` 后加：

```go
	// Persist the workspace dir so boot-time skill sync does not skip this
	// agent on the next restart (regression flagged in bdfb2b0).
	if err := e.OrgManager.UpdateAgent(ctx, agentRec); err != nil {
		e.logger.Warn("persist workspace dir failed", "agent", agentRec.Name, "error", err)
	}
```

注意：syncSkillRegistry 在 boot 时先于 applyRoleDefaultSkills 需要 bundled 已注册 —— Sync 内含第 3 步（Task 4），顺序天然满足。另确认 `SyncRoleTemplates`（更新模板 Skills）在 `syncSkillRegistry` **之前**执行（StartWithCorpID 现状：416 行 SyncRoleTemplates → 425 行 sync，顺序正确）。

- [ ] **Step 4: 跑测试通过** + `go test ./internal/engine/`
- [ ] **Step 5: Commit** `feat(engine): 角色默认技能 pinned 装配 + WorkspaceDir 持久化修复`

---

### Task 6: HTTP API — /skills 库 + agent 技能 CRUD + skills_count

**Files:**
- Modify: `internal/api/server.go`（4 条路由）
- Modify: `internal/api/handlers/handlers.go`（4 个 handler + agentDTO.skills_count + ListAgents/GetAgent 计数）
- Test: `internal/api/handlers/handlers_test.go`（追加；沿用 `setupEnv(t)` + `app.Test` 模式）

**Interfaces:**
- Consumes: Task 4 的 SkillRegistry 方法、`e.OrgManager`、`e.RebootAgent`
- Produces（前端 Task 7 契约）:
  - `GET /api/v1/skills` → `{"skills":[{"name","description","source","enabled"}]}`
  - `GET /api/v1/agents/:id/skills` → `{"skills":[{"name","description","source","pinned","origin"}]}`
  - `POST /api/v1/agents/:id/skills/:skill` → 同上 shape（返回更新后列表）；404 agent/技能
  - `DELETE /api/v1/agents/:id/skills/:skill` → 同上；409 pinned；404 未装配
  - `GET /api/v1/agents` 与 `GET /api/v1/agents/:id` DTO 增 `skills_count`

- [ ] **Step 1: 写失败测试**：

```go
func TestSkillLibraryIncludesBundled(t *testing.T) {
	app, _ := setupEnv(t)
	// GET /api/v1/skills → 200，skills 含 divergent-thinking(source=bundled)
}

func TestAttachDetachAgentSkill(t *testing.T) {
	app, h := setupEnv(t)
	// 取 Diana 的 id（listAgents）
	// POST /api/v1/agents/{id}/skills/five-whys → 200，列表含 five-whys pinned=false
	// 再 GET → 仍含
	// DELETE → 200，不含
}

func TestDetachPinnedSkill409(t *testing.T) {
	// Diana 已有 pinned divergent-thinking（boot sync 下发）
	// DELETE .../skills/divergent-thinking → 409，消息含"不可拆卸"
	// GET 复核仍在
}

func TestDetachNotAttached404 / TestAttachUnknownSkill404 / TestAgentSkillsUnknownAgent404

func TestListAgentsSkillsCount(t *testing.T) {
	// GET /api/v1/agents → Diana 的 skills_count >= 1（pinned 默认装配计入）
}
```

- [ ] **Step 2: 跑测试确认失败**
- [ ] **Step 3: 实现** — server.go Agents 段后追加：

```go
	// Skill assembly (DSN_39)
	api.Get("/skills", h.GetSkillLibrary)
	api.Get("/agents/:id/skills", h.GetAgentSkills)
	api.Post("/agents/:id/skills/:skill", h.AttachAgentSkill)
	api.Delete("/agents/:id/skills/:skill", h.DetachAgentSkill)
```

handlers.go（新段落，放 External Skill Scanning 段之后）：

```go
// ---------------------------------------------------------------------------
// Skill assembly (DSN_39)
// ---------------------------------------------------------------------------

type skillLibraryItemDTO struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Enabled     bool   `json:"enabled"`
}

type agentSkillDTO struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Pinned      bool   `json:"pinned"`
	Origin      string `json:"origin"`
}

func toAgentSkillDTOs(atts []repository.AgentSkillAttachment) []agentSkillDTO {
	out := make([]agentSkillDTO, 0, len(atts))
	for _, a := range atts {
		out = append(out, agentSkillDTO{Name: a.Name, Description: a.Description, Source: a.Source, Pinned: a.Pinned, Origin: a.GrantedBy})
	}
	return out
}

// GetSkillLibrary returns the full corp skill library (all sources).
func (h *Handler) GetSkillLibrary(c fiber.Ctx) error {
	if h.eng.SkillRegistry == nil { return fiber.NewError(fiber.StatusInternalServerError, "skill registry not initialized") }
	list, err := h.eng.SkillRegistry.Library(c.Context())
	if err != nil { return fiber.NewError(fiber.StatusInternalServerError, err.Error()) }
	out := make([]skillLibraryItemDTO, 0, len(list))
	for _, s := range list { out = append(out, skillLibraryItemDTO{s.Name, s.Description, s.Source, s.Enabled}) }
	return c.JSON(fiber.Map{"skills": out})
}

// GetAgentSkills returns the agent's attached skills with pinned/origin.
func (h *Handler) GetAgentSkills(c fiber.Ctx) error {
	ctx := c.Context()
	if _, err := h.eng.OrgManager.GetAgent(ctx, c.Params("id")); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	atts, err := h.eng.SkillRegistry.ListAttachments(ctx, c.Params("id"))
	if err != nil { return fiber.NewError(fiber.StatusInternalServerError, err.Error()) }
	return c.JSON(fiber.Map{"skills": toAgentSkillDTOs(atts)})
}

// AttachAgentSkill attaches a library skill to the agent (human grant) and
// reboots the runtime so the next conversation sees it.
func (h *Handler) AttachAgentSkill(c fiber.Ctx) error {
	ctx := c.Context()
	agentID, skillName := c.Params("id"), c.Params("skill")
	if _, err := h.eng.OrgManager.GetAgent(ctx, agentID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	if _, err := h.eng.SkillRegistry.LookupSkill(ctx, skillName); err != nil {
		return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("skill %q not found", skillName))
	}
	if err := h.eng.SkillRegistry.AttachSkill(ctx, agentID, skillName); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	h.rebootAgentQuiet(agentID)
	atts, err := h.eng.SkillRegistry.ListAttachments(ctx, agentID)
	if err != nil { return fiber.NewError(fiber.StatusInternalServerError, err.Error()) }
	return c.JSON(fiber.Map{"skills": toAgentSkillDTOs(atts)})
}

// DetachAgentSkill detaches a skill; pinned role defaults are rejected (409).
func (h *Handler) DetachAgentSkill(c fiber.Ctx) error {
	ctx := c.Context()
	agentID, skillName := c.Params("id"), c.Params("skill")
	if _, err := h.eng.OrgManager.GetAgent(ctx, agentID); err != nil {
		return fiber.NewError(fiber.StatusNotFound, "agent not found")
	}
	if _, err := h.eng.SkillRegistry.LookupSkill(ctx, skillName); err != nil {
		return fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("skill %q not found", skillName))
	}
	switch err := h.eng.SkillRegistry.DetachSkill(ctx, agentID, skillName); {
	case err == nil:
	case errors.Is(err, engine.ErrSkillPinned):
		return fiber.NewError(fiber.StatusConflict, "角色默认技能不可拆卸")
	case errors.Is(err, engine.ErrSkillNotAttached):
		return fiber.NewError(fiber.StatusNotFound, "该技能未装配到此 agent")
	default:
		return fiber.NewError(fiber.StatusInternalServerError, err.Error())
	}
	h.rebootAgentQuiet(agentID)
	atts, err := h.eng.SkillRegistry.ListAttachments(ctx, agentID)
	if err != nil { return fiber.NewError(fiber.StatusInternalServerError, err.Error()) }
	return c.JSON(fiber.Map{"skills": toAgentSkillDTOs(atts)})
}

// rebootAgentQuiet re-boots an agent runtime off the request context (Fiber
// may recycle it after the response); failures only log.
func (h *Handler) rebootAgentQuiet(agentID string) {
	if err := h.eng.RebootAgent(context.Background(), agentID); err != nil {
		h.logger.Warn("reboot agent after skill change failed", "agent", agentID, "error", err)
	}
}
```

（`UpdateAgentSettings` 中现存的 reboot 段可顺手换用 `h.rebootAgentQuiet(a.ID)`——同语义去重。）

agentDTO 增 `SkillsCount int \`json:"skills_count"\``；ListAgents 在组装 dtos 后：

```go
	if h.eng.SkillRegistry != nil {
		ids := make([]string, 0, len(agents))
		for _, a := range agents { ids = append(ids, a.ID) }
		if counts, err := h.eng.SkillRegistry.CountGrants(ctx, ids); err == nil {
			for i := range dtos { dtos[i].SkillsCount = counts[dtos[i].ID] }
		}
	}
```

GetAgent 同理（单元素）。SkillRegistry 为 nil 时降级为 0。

- [ ] **Step 4: 跑测试通过** + `go test ./internal/api/...`
- [ ] **Step 5: Commit** `feat(api): 技能装配 HTTP API — /skills 库 + agent 技能 CRUD(409 pinned) + skills_count`

---

### Task 7: 前端数据层 — types + client + i18n

**Files:**
- Modify: `web/src/types/index.ts`（`SkillLibraryItem`、`AgentSkillAttachment`、`Agent.skills_count?`）
- Modify: `web/src/api/client.ts`（4 个函数）
- Modify: `web/src/i18n/zh-CN.ts`、`web/src/i18n/en-US.ts`（`skills.*` 全量 key，见附录 §9；en-US 由 zh 翻译）

**Interfaces:**
- Consumes: Task 6 API 契约
- Produces（Task 8/9 消费）:

```ts
// types/index.ts
export type SkillSource = 'bundled' | 'claude' | 'workspace'
export interface SkillLibraryItem { name: string; description: string; source: SkillSource; enabled: boolean }
export interface AgentSkillAttachment { name: string; description: string; source: SkillSource; pinned: boolean; origin: string }
// Agent 增：skills_count?: number

// client.ts
export function listSkillLibrary(): Promise<{ skills: SkillLibraryItem[] }>
export function listAgentSkills(id: string): Promise<{ skills: AgentSkillAttachment[] }>
export function attachAgentSkill(id: string, skill: string): Promise<{ skills: AgentSkillAttachment[] }>
export function detachAgentSkill(id: string, skill: string): Promise<{ skills: AgentSkillAttachment[] }>
```

（实现即上述薄封装，`request()` + encodeURIComponent，无需单测——由 Task 8/10 覆盖。）

- [ ] **Step 1: 实现三个文件改动**
- [ ] **Step 2: `bun run type-check` 通过**
- [ ] **Step 3: Commit** `feat(web): 技能装配数据层 — types/client/i18n`

---

### Task 8: 技能中心 — SkillsSettings 改造 + 装配台组件 + composable

**Files:**
- Modify: `web/src/views/settings/SkillsSettings.vue`（壳 + 双 tab）
- Modify: `web/src/views/SettingsView.vue`（skills 路由容器放宽）
- Create: `web/src/components/skills/AssemblyBench.vue`、`AgentPickList.vue`、`InstalledSkillPanel.vue`、`InstalledSkillCard.vue`、`SkillLibraryPanel.vue`、`LibrarySkillCard.vue`、`ScanPanel.vue`
- Create: `web/src/composables/useSkillAssembly.ts`
- Test: `web/src/composables/__tests__/useSkillAssembly.spec.ts`、`web/src/components/skills/__tests__/AssemblyBench.spec.ts`

**Interfaces:**
- Consumes: Task 7 client/types、附录 §3-§7 组件契约、`stores/toast`、`corpStore`（agents）
- Produces: `/settings/skills` 页面；`ScanPanel emits scanned()`；`AssemblyBench exposes refreshLibrary()`

- [ ] **Step 1: 写 useSkillAssembly 失败测试**（核心：乐观插入/移除 + 回滚 + toast 三分支）：

```ts
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { ref } from 'vue'
import { useSkillAssembly } from '../useSkillAssembly'

vi.mock('@/api/client', () => ({
  attachAgentSkill: vi.fn(),
  detachAgentSkill: vi.fn(),
}))
// toast store mock：记录调用

const agent = ref<{ id: string; name: string } | null>({ id: 'a1', name: 'Diana' })
const installed = ref<AgentSkillAttachment[]>([])

describe('useSkillAssembly', () => {
  it('attach 乐观插入，成功后以服务器列表落定', async () => {
    attachAgentSkill.mockResolvedValue({ skills: [fiveWhys /* pinned:false */] })
    const { attach, pendingNames } = useSkillAssembly(agent, installed)
    await attach({ name: 'five-whys', description: '', source: 'bundled', enabled: true })
    expect(installed.value.map(s => s.name)).toContain('five-whys')
    expect(pendingNames.value).toHaveLength(0)
  })
  it('attach 失败回滚并 toast error', async () => {
    attachAgentSkill.mockRejectedValue(new Error('boom'))
    await attach({...})
    expect(installed.value).toHaveLength(0)
    // toast.error 被调用，含 reason
  })
  it('detach 乐观移除，失败恢复原位', async () => { ... })
  it('重复 attach 已装配技能：直接 info toast，不发请求', async () => { ... })
  it('agent 为 null 时 attach/detach 为 no-op', async () => { ... })
})
```

- [ ] **Step 2: 跑测试确认失败**
- [ ] **Step 3: 实现 composable**：

```ts
import { ref, type Ref } from 'vue'
import { attachAgentSkill, detachAgentSkill } from '@/api/client'
import type { AgentSkillAttachment, SkillLibraryItem } from '@/types'
import { useToastStore } from '@/stores/toast'
import { useI18n } from 'vue-i18n'

export function useSkillAssembly(
  agent: Ref<{ id: string; name: string } | null>,
  installed: Ref<AgentSkillAttachment[]>,
) {
  const pendingNames = ref<string[]>([])
  const toast = useToastStore()
  const { t } = useI18n()

  async function attach(skill: SkillLibraryItem) {
    if (!agent.value) return
    if (installed.value.some(s => s.name === skill.name)) {
      toast.info(t('skills.toast.duplicate', { agent: agent.value.name, skill: skill.name }))
      return
    }
    const optimistic: AgentSkillAttachment = { name: skill.name, description: skill.description, source: skill.source, pinned: false, origin: 'human' }
    installed.value = [...installed.value, optimistic]
    pendingNames.value = [...pendingNames.value, skill.name]
    try {
      const res = await attachAgentSkill(agent.value.id, skill.name)
      installed.value = res.skills ?? []
    } catch (e) {
      installed.value = installed.value.filter(s => s.name !== skill.name)
      toast.error(t('skills.toast.attachFailed', { reason: (e as Error).message }))
    } finally {
      pendingNames.value = pendingNames.value.filter(n => n !== skill.name)
    }
  }

  async function detach(name: string) {
    if (!agent.value) return
    const snapshot = installed.value
    const target = snapshot.find(s => s.name === name)
    if (!target) return
    installed.value = snapshot.filter(s => s.name !== name)
    try {
      const res = await detachAgentSkill(agent.value.id, name)
      installed.value = res.skills ?? []
      toast.success(t('skills.toast.detached', { agent: agent.value.name, skill: name }))
    } catch (e) {
      installed.value = snapshot
      const msg = (e as Error).message
      toast.error(msg.includes('不可拆卸') ? t('skills.toast.pinnedDenied') : t('skills.toast.detachFailed', { reason: msg }))
    }
  }

  return { pendingNames, attach, detach }
}
```

（toast store 方法名以 `stores/toast.ts` 实际为准，执行时对齐。）

- [ ] **Step 4: 写 AssemblyBench 渲染测试**（mock client：库含 4 bundled + 1 claude；Diana 装了 pinned divergent-thinking）：

```ts
它渲染：左栏 agent 项 + 数量徽标；中栏 pinned 卡带 Lock 与「默认」badge、无 X；库分组标题（内置/Claude/工作区）
它点击库卡 "+"：发出 attach（client 被调）且乐观出现 pending 卡
它对 pinned 卡不渲染 detach 按钮
它处理 ?agent= query 预选（mount 后 installed 请求带该 id）
它库空态显示「前往扫描」并 emit scan-request
```

- [ ] **Step 5: 实现 7 个组件 + SkillsSettings/SettingsView 改造**（按附录 §3-§7：三栏布局、DnD 事件、状态矩阵、视觉类名、i18n key 全部照附录；`SkillsSettings.vue` 变为壳：`activeTab` 状态 + `<AssemblyBench v-show="assembly">` + `<ScanPanel @scanned="bench?.refreshLibrary()">`；ScanPanel 内容从现 SkillsSettings 原样迁移 + i18n 化）
- [ ] **Step 6: `bun run type-check` + `bun run test -- run`（vitest 全绿，含存量）**
- [ ] **Step 7: Commit** `feat(web): 技能中心装配台 — 三栏拖拽装配 + pinned 锁定 + 扫描迁移`

---

### Task 9: AgentsView 技能 tab 只读化

**Files:**
- Create: `web/src/components/skills/AgentSkillsReadonly.vue`
- Modify: `web/src/views/AgentsView.vue`（tab 定义 `外部技能`→`技能`、图标 Puzzle；skills tab 内容替换为只读组件；删除 `selectedExternalSkills`/`toggleExternalSkill`/`toggleAllSkills` 等编辑逻辑；`handleSave` 不再提交 `external_skills`——未勾选即不传，保留其余字段）
- Modify: `web/e2e/agents.spec.ts`（tab 文案数组 `'外部技能'`→`'技能'`；若该 spec 断言技能 tab 交互，改为断言只读列表 + 跳转链接存在）
- Test: `web/src/components/skills/__tests__/AgentSkillsReadonly.spec.ts`

**Interfaces:**
- Consumes: `listAgentSkills`、附录 §4 AgentSkillsReadonly 契约
- Produces: 只读 tab + `/settings/skills?agent=:id` 跳转

- [ ] **Step 1: 组件测试**（mock client：pinned 项渲染 Lock + 「默认」，human 项无 X；渲染「前往装配台」link 带 query）
- [ ] **Step 2: 实现 + AgentsView 改造**（AgentSkillsReadonly：自取 `listAgentSkills(agentId)`，loading/空态/错误内联，`router-link :to="/settings/skills?agent="+agentId`）
- [ ] **Step 3: `bun run type-check` + vitest + `CORPIT_E2E=1 bun run test:e2e -- agents` 通过**
- [ ] **Step 4: Commit** `feat(web): AgentsView 技能 tab 只读化 — 编辑收敛到装配台`

---

### Task 10: E2E skills-assembly.spec + 全量验证

**Files:**
- Modify: `web/e2e/fixtures.ts`（World 增 skills 库与 per-agent skills mock 端点：`GET/POST/DELETE /api/v1/agents/:id/skills*`、`GET /api/v1/skills`、agents 列表带 skills_count）
- Create: `web/e2e/skills-assembly.spec.ts`

**Interfaces:**
- Consumes: 全部前序产物

- [ ] **Step 1: fixtures 增 mock 路由**（含 pinned 409 分支的 DELETE mock）
- [ ] **Step 2: 写 E2E**（参照既有 spec 的 route-mock 风格与记忆中的定位器/竞态陷阱清单——等待元素可见而非 sleep）：

```ts
test('装配台：库分组渲染与 pinned 锁定', ...)      // /settings/skills → 内置分组可见；选中 Diana → divergent-thinking 卡带锁
test('装配台：点击 + 装配技能', ...)               // 点 five-whys 的 + → 已装区出现；库卡变「已装配」态
test('装配台：拆卸非 pinned 技能', ...)            // X → 移除 + toast
test('装配台：pinned 拆卸被拒 409', ...)           // mock DELETE 409 → 卡片回位 + 错误 toast
test('AgentsView 技能 tab 只读 + 跳转', ...)       // /agents/:id → 技能 tab → 前往装配台 → 落在 ?agent=
```

- [ ] **Step 3: `cd web && bun run type-check && bun run test -- run && CORPIT_E2E=1 bun run test:e2e`（全绿，含存量 23 case）**
- [ ] **Step 4: 后端全量 `make test`（go test -race ./... 全绿）**
- [ ] **Step 5: Commit** `test(web): 技能装配 E2E + 全量验证`

---

## Self-Review 结论

- **Spec 覆盖**：DSN_39 §3（4 技能撰写）→ Task 2；§4 迁移 → Task 1；§5.1-5.5 → Task 2/4/5；§6 API → Task 6；§7 前端 → Task 7/8/9；§8 测试 → 各 Task + Task 10；WorkspaceDir 修复 → Task 5。无缺口。
- **占位符扫描**：前端 SFC 模板细节以附录契约 + 关键类名/事件表驱动，非 TBD；其余均为可执行代码。
- **类型一致性**：`GrantAgentSkillPinned(agentID, skillID, grantedBy)`、`AgentSkillAttachment{Name,Description,Source,GrantedBy,Pinned}`、`ErrSkillPinned/ErrSkillNotAttached`、DTO `origin=granted_by` 在 Task 3/4/6/7 间一致。
