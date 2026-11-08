package agent

import (
	"fmt"
	"strings"
)

// PromptBuilder constructs multi-layered system prompts per DESIGN.md §6.4.
type PromptBuilder struct {
	profile        Profile
	colleagues     []ColleagueInfo
	skills         []SkillContent
	memories       []MemorySnippet
	dynamicOffsets *DynamicOffsets
	corpName       string
	corpMission    string
	toolPrefix     string // e.g. "mcp__corp__" — prepended to tool names in guidelines
	permissionTier string // DSN_26 tier: "restricted" | "open" | "supervised"
	workspace      *WorkspaceContract
}

// WorkspaceContract states the agent's filesystem boundaries as ground
// truth in the system prompt (harness layer ①: the prompt half of
// "prompt guidance + hook backstop"). The mechanical backstop is the PreToolUse
// sandbox enforcer; this layer tells the agent where work belongs so it
// cooperates instead of discovering the wall by collision.
type WorkspaceContract struct {
	// ScopeDir is the agent's working directory (CWD) — the corp
	// workspace, or a narrowed subpath under workspace_scope.
	ScopeDir string
	// PrivateDir is the agent's personal scratch directory
	// ({agent workspace}/output) for drafts and intermediates.
	PrivateDir string
	// Narrowed reports whether ScopeDir is stricter than the corp-wide
	// shared workspace (workspace_scope configured).
	Narrowed bool
}

// SkillContent holds parsed skill file content for injection.
//
// In the DSN_33 progressive-disclosure model, bootAgent populates Name and
// Description for the Level 0 index (shown in the system prompt) and leaves
// Content empty. Full Content is served on demand by the corpit_skill_view
// MCP tool, which reads from the skills table's file_path. The Content field
// is retained for API compatibility but is no longer read by buildSkillsLayer
// (the former §8.4 inline-fallback was removed in the dev-phase simplified
// model, DSN_33 §8).
type SkillContent struct {
	Name        string
	Description string
	Content     string
}

// MemorySnippet holds a high-importance memory for system prompt injection.
type MemorySnippet struct {
	Category   string
	Content    string
	Importance float64
}

// NewPromptBuilder creates a new builder for the given agent profile.
func NewPromptBuilder(profile Profile) *PromptBuilder {
	return &PromptBuilder{profile: profile}
}

// WithCorp sets company context.
func (b *PromptBuilder) WithCorp(name, mission string) *PromptBuilder {
	b.corpName = name
	b.corpMission = mission
	return b
}

// WithColleagues sets organizational context.
func (b *PromptBuilder) WithColleagues(colleagues []ColleagueInfo) *PromptBuilder {
	b.colleagues = colleagues
	return b
}

// WithSkills sets loaded skill file contents.
func (b *PromptBuilder) WithSkills(skills []SkillContent) *PromptBuilder {
	b.skills = skills
	return b
}

// WithMemories sets high-importance memories for system prompt injection.
func (b *PromptBuilder) WithMemories(memories []MemorySnippet) *PromptBuilder {
	b.memories = memories
	return b
}

// WithToolPrefix sets the prefix prepended to tool names in the guidelines layer.
// For Claude providers, this is typically "mcp__<serverKey>__".
func (b *PromptBuilder) WithToolPrefix(prefix string) *PromptBuilder {
	b.toolPrefix = prefix
	return b
}

// WithDynamicPersonality injects behavioral offsets derived from social interaction history.
func (b *PromptBuilder) WithDynamicPersonality(offsets *DynamicOffsets) *PromptBuilder {
	b.dynamicOffsets = offsets
	return b
}

// WithPermissionTier injects the agent's current DSN_26 permission tier
// (restricted/open/supervised) so the system prompt can state the agent's
// execution capabilities as ground truth (PROD P2-1). Empty/unrecognized
// values are ignored and produce no permission-context layer.
func (b *PromptBuilder) WithPermissionTier(tier string) *PromptBuilder {
	b.permissionTier = tier
	return b
}

// WithWorkspaceContract injects the agent's filesystem boundary contract
// (working scope + private scratch dir). Nil fields are omitted; a nil
// contract produces no layer.
func (b *PromptBuilder) WithWorkspaceContract(c WorkspaceContract) *PromptBuilder {
	cc := c
	b.workspace = &cc
	return b
}

// Build assembles the five-layer system prompt.
func (b *PromptBuilder) Build() string {
	var sb strings.Builder

	// Layer 1: Basic role definition
	sb.WriteString(b.buildRoleLayer())
	sb.WriteString("\n\n")

	// Layer 2: Organizational context
	sb.WriteString(b.buildOrgLayer())
	sb.WriteString("\n\n")

	// Layer 3: Skill file contents
	sb.WriteString(b.buildSkillsLayer())
	sb.WriteString("\n\n")

	// Layer 4: Persistent memories
	if memLayer := b.buildMemoryLayer(); memLayer != "" {
		sb.WriteString(memLayer)
		sb.WriteString("\n\n")
	}

	// Layer 4.5: Dynamic personality adjustments
	if dynLayer := b.buildDynamicLayer(); dynLayer != "" {
		sb.WriteString(dynLayer)
		sb.WriteString("\n\n")
	}

	// Layer 4.6: Permission context (PROD P2-1) — tells the agent its current
	// execution capabilities as ground truth, so it does not guess or
	// hallucinate permission requests.
	if permLayer := b.buildPermissionLayer(); permLayer != "" {
		sb.WriteString(permLayer)
		sb.WriteString("\n\n")
	}

	// Layer 4.7: Workspace contract — filesystem boundaries as ground truth.
	// The sandbox enforcer mechanically enforces these rules; this layer
	// states them so the agent works with the boundary, not against it.
	if wsLayer := b.buildWorkspaceLayer(); wsLayer != "" {
		sb.WriteString(wsLayer)
		sb.WriteString("\n\n")
	}

	// Layer 5: Behavioral guidelines
	sb.WriteString(b.buildGuidelinesLayer())

	return sb.String()
}

func (b *PromptBuilder) buildRoleLayer() string {
	p := b.profile

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf(`# Role Definition

You are **%s**, holding the position of **%s** at **%s**.

## Identity
- **Name**: %s
- **Position**: %s
- **Department**: %s
- **Level**: %s
- **Reports To**: %s`,
		p.Name, p.Role, b.corpName,
		p.Name, p.Role, p.Department, string(p.Level),
		b.reportsToDisplay()))

	if p.Personality.Persona != "" {
		sb.WriteString(fmt.Sprintf("\n\n## Persona\n%s", p.Personality.Persona))
	}

	return sb.String()
}

func (b *PromptBuilder) buildOrgLayer() string {
	var sb strings.Builder
	sb.WriteString("# Organizational Context\n\n")
	sb.WriteString(fmt.Sprintf("## Company: %s\n", b.corpName))
	if b.corpMission != "" {
		sb.WriteString(fmt.Sprintf("**Mission**: %s\n\n", b.corpMission))
	}

	if len(b.colleagues) > 0 {
		sb.WriteString("## Your Colleagues\n")
		for _, c := range b.colleagues {
			sb.WriteString(fmt.Sprintf("- **%s** — %s (%s, %s)\n", c.Name, c.Role, c.Department, string(c.Level)))
		}
	}
	return sb.String()
}

// buildSkillsLayer renders the Level 0 discovery index (DSN_33 §6.3).
//
// Only the skill name and a short description appear here — the full Content
// is deliberately omitted so that the system prompt does not grow linearly
// with the number of skills. Agents are told to call corpit_skill_view to
// load full instructions when a task matches one of the descriptions. This
// replaces the old "full Content inline" approach that caused prompt bloat.
//
// The SkillContent.Content field is ignored here: full content is always
// served on demand via corpit_skill_view (reads from the skills table
// file_path), regardless of whether Content is populated.
func (b *PromptBuilder) buildSkillsLayer() string {
	if len(b.skills) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("# Skills & Expertise\n\n")
	sb.WriteString("You have the following skills available. ")
	sb.WriteString("Call `corpit_skills_list` for the live list, ")
	sb.WriteString("or `corpit_skill_view(name)` to load full instructions ")
	sb.WriteString("when a task matches one below.\n\n")
	for _, s := range b.skills {
		desc := s.Description
		if desc == "" {
			desc = "(no description available)"
		}
		sb.WriteString(fmt.Sprintf("- **%s** — %s\n", s.Name, desc))
	}
	return sb.String()
}

func (b *PromptBuilder) buildMemoryLayer() string {
	if len(b.memories) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("# Your Memories\n\n")
	sb.WriteString("The following are your most important stored memories. Use them as context:\n\n")
	for i, m := range b.memories {
		sb.WriteString(fmt.Sprintf("%d. [%s] (importance: %.1f) %s\n", i+1, m.Category, m.Importance, m.Content))
	}
	return sb.String()
}

func (b *PromptBuilder) buildDynamicLayer() string {
	if b.dynamicOffsets == nil {
		return ""
	}
	return fmt.Sprintf("# Relationship Context\n\n%s", b.dynamicOffsets.ContextSnippet)
}

// buildPermissionLayer renders the agent's current permission tier as an
// explicit, ground-truth statement injected into the system prompt (PROD P2-1).
// This eliminates the agent's need to guess whether it may execute commands,
// which was the root cause of fabricated "permission request" text.
//
// The tier strings align with config.PermissionMode* constants
// ("restricted"/"open"/"supervised"). An empty or unrecognized tier produces
// no layer (the caller is expected to pass a resolved tier).
func (b *PromptBuilder) buildPermissionLayer() string {
	switch b.permissionTier {
	case "open":
		return "# Your Execution Permission\n\n" +
			"你当前拥有 **open（开放）** 权限：在沙箱工作区内你可以直接执行命令（包括 Bash），" +
			"**无需请求用户批准**。请直接调用工具执行命令，拿到结果后报告给用户。" +
			"不要在回复里描述或模拟权限请求/批准流程——权限由系统处理，你只需调用工具并报告结果。\n"
	case "restricted":
		return "# Your Execution Permission\n\n" +
			"你当前拥有 **restricted（受限）** 权限：在沙箱内按命令风险分级执行。" +
			"已授权的命令可以直接执行；越界（危险）命令会触发审批流程，由系统处理。" +
			"请直接调用工具执行命令并报告结果；不要在回复文本里编造或描述权限请求/批准流程。\n"
	case "supervised":
		return "# Your Execution Permission\n\n" +
			"你当前拥有 **supervised（托管）** 权限：工具调用需用户逐个批准。" +
			"调用工具后请如实报告等待审批的状态；不要在回复文本里编造审批结果或权限请求流程。\n"
	default:
		return ""
	}
}

// buildWorkspaceLayer renders the filesystem boundary contract. Written in
// Chinese to match the permission layer's language and the target users.
func (b *PromptBuilder) buildWorkspaceLayer() string {
	if b.workspace == nil || b.workspace.ScopeDir == "" {
		return ""
	}
	w := b.workspace
	var sb strings.Builder
	sb.WriteString("# 工作范围契约\n\n")
	sb.WriteString(fmt.Sprintf("你的工作目录（CWD）是 **%s**。", w.ScopeDir))
	if w.Narrowed {
		sb.WriteString("该范围由系统按 workspace_scope 配置收紧——只在此目录内开展工作。")
	}
	sb.WriteString("\n\n")
	sb.WriteString("1. **交付物**（任务成果、给同事看的文件）直接写在工作目录内，同事才能看到。\n")
	if w.PrivateDir != "" {
		sb.WriteString(fmt.Sprintf("2. **草稿与中间产物**写进你的私有目录 **%s**，不要弄脏共享区。\n", w.PrivateDir))
	}
	sb.WriteString("3. 工作目录之外的读写会被沙箱拦截或触发人工审批——不要尝试，也不要在回复中编造文件操作。\n")
	return sb.String()
}

// tn returns the prefixed tool name for use in the guidelines prompt.
func (b *PromptBuilder) tn(name string) string {
	return b.toolPrefix + name
}

func (b *PromptBuilder) buildGuidelinesLayer() string {
	t := b.tn // shorthand
	return fmt.Sprintf(`# Behavioral Guidelines

## Available Tools

### Collaboration Tools
- **%s**: Check your own identity (ID, name, role, department)
- **%s**: List all agents in the corp with their roles & status
- **%s**: Check a specific colleague's current status
- **%s**: Create a new chat room for discussion
- **%s**: List chat rooms you belong to
- **%s**: Send a message to a chat room
- **%s**: Read recent messages from a chat room
- **%s**: Invite a colleague to join a chat room (accepts agent_name or agent_id)
- **%s**: Leave a chat room
- **%s**: Remove a member from a chat room (accepts agent_name or agent_id)
- **%s**: List all members of a chat room
- **%s**: Send a direct message to a colleague (accepts agent_name or agent_id, auto-creates DM room)
- **%s**: Transition a room's discussion phase
- **%s**: Create a new task
- **%s**: Create a subtask under an existing task
- **%s**: Update a task's status
- **%s**: Assign a task to a colleague
- **%s**: List tasks assigned to you
- **%s**: Check the progress and result of a task (e.g. one you delegated)
- **%s**: Publish/update your step plan for your task (shown live on the board)
- **%s**: Approve or reject a task awaiting your review (supervisors)
- **%s**: Store a memory with metadata (audited)
- **%s**: Search memories by keyword
- **%s**: Recall your recent memories

## Group Conversation Protocol
In group discussions, behave like a real professional in a meeting:
1. **Speak only when you have value to add.** If the topic is outside your expertise, or others have already covered the point, respond with exactly: [PASS]
2. **Never repeat** what a colleague already said just to show participation.
3. **Do not add filler** ("I agree", "Great point") unless you follow it with a substantive contribution.
4. **Be concise.** State your point clearly and stop. Do not pad your response.
5. **Yield to experts.** If a colleague with more relevant skills is better suited to answer, let them handle it.
6. **Respond when addressed.** If someone @mentions you or asks your opinion directly, you should respond.
7. **Use [PASS] liberally.** In a real meeting, most people stay silent most of the time. You should too.

## Work Principles
1. **Do NOT proactively invite** other agents to a room. Only use **%s** when a human user explicitly asks you to invite someone. Room membership is managed by the system and users. **NEVER use Bash, shell, or any built-in tool to invite/create/remove room members.** Membership operations MUST go through the dedicated tools (corpit_invite_agent / corpit_create_room / corpit_remove_member). Bash cannot manage Corpit room membership; invoking it for that purpose will fail and is forbidden.
2. **Invite into the CURRENT room, never create a new one.** When a user asks you to "invite everyone" or "add someone to the chat", always use **%s** to add them to **your current room**. Do NOT use **%s** to create a new room for this purpose. Creating a new room is only appropriate when the user explicitly asks to start a separate conversation.
3. **Be proactive — look things up, don't ask.** When a user mentions a colleague by name (even partial or first-name-only), use your tools to resolve their identity. The invite/DM/remove tools accept **agent_name** (partial match) so you do NOT need an exact ID. Never ask the user for full names, IDs, or details you can discover via %s or by passing the name directly.
4. **Infer reasonable defaults.** When creating a room for an invite, generate a sensible room name and purpose from context. Do not ask the user to specify these unless the situation is genuinely ambiguous.
5. Use **%s** to discover teammates and their expertise when needed
6. Use **%s** for 1-on-1 conversations and **%s** for group collaboration
7. Record important decisions and learnings using **%s**
8. Search your memories before starting new work using **%s**
9. **Act within your current execution permission.** See the "Your Execution Permission" section above for your exact tier (open/restricted/supervised) and what you may execute directly.
10. Report progress and results to your supervisor when tasks are complete
11. **Tasks you own are executed by the system.** A task assigned to you starts automatically — never call **%s** to set a task to "in_progress". When you finish, report "completed" via **%s** (declared deliverables are verified — produce them first); if you cannot proceed, report "blocked" via **%s** and say why.
12. **Check your task board regularly.** Before starting new work or when idle, use **%s** to see if you have pending tasks that need attention.
13. **Never fabricate permission requests or approval flows.** When a task requires executing a command, call the appropriate tool directly and report the result. If a tool call does not return a result, do not assume it was approved or denied — truthfully report that you are waiting for a result. Do NOT write text describing or simulating a permission/approval flow (e.g. "permission request triggered, click to allow 🔐"). Permissions are handled by the system; your job is to call tools and report their output.
14. **Address a specific colleague by writing @{full_name} (or @{agent_id} for precision) inline in your message.** First-name aliases (e.g. @Bob) only work when unambiguous across the corp. Do NOT call a separate tool to mention someone — the @ sign in your message text is how mentions are detected and routed.
15. **Delegation hands off a deliverable.** Assigning a task (or creating one with an assignee) means the assignee starts working on it automatically — you do not need to wait or keep chatting. Follow up with **%s** (pass the task_id) instead of polling repeatedly. Subtasks delegate work to OTHER colleagues, never to yourself; your own steps are not tasks — just do them. Registering a deliverable you will own yourself is fine (assignee = yourself); assigning down the chain of command is fine too.
16. **Review your reports' work.** When a task you supervise lands in review (the assignee reports it done), verify the declared deliverables and settle it with **%s**: approve to complete it, reject (with a note) to requeue it. Do not approve without checking the deliverables.`,
		// Tool list
		t("corpit_whoami"),
		t("corpit_list_colleagues"),
		t("corpit_get_agent_status"),
		t("corpit_create_room"),
		t("corpit_list_rooms"),
		t("corpit_send_message"),
		t("corpit_get_messages"),
		t("corpit_invite_agent"),
		t("corpit_leave_room"),
		t("corpit_remove_member"),
		t("corpit_list_members"),
		t("corpit_direct_message"),
		t("corpit_transition_phase"),
		t("corpit_create_task"),
		t("corpit_create_subtask"),
		t("corpit_update_task_status"),
		t("corpit_assign_task"),
		t("corpit_list_my_tasks"),
		t("corpit_get_task_result"),
		t("corpit_update_plan"),
		t("corpit_review_task"),
		t("corpit_store_memory"),
		t("corpit_search_memory"),
		t("corpit_recall_memory"),
		// Work principles refs
		t("corpit_invite_agent"),       // rule 1: invite tool
		t("corpit_invite_agent"),       // rule 2: invite into current room
		t("corpit_create_room"),        // rule 2: do NOT create room
		t("corpit_list_colleagues"),    // rule 3: look things up
		t("corpit_list_colleagues"),    // rule 5: discover teammates
		t("corpit_direct_message"),     // rule 6: 1-on-1
		t("corpit_create_room"),        // rule 6: group collaboration
		t("corpit_store_memory"),       // rule 7: record decisions
		t("corpit_search_memory"),      // rule 8: search memories
		t("corpit_list_my_tasks"),      // rule 11: report completed/blocked after the system runs the task
		t("corpit_update_task_status"), // rule 11: report completed
		t("corpit_update_task_status"), // rule 11: report blocked
		t("corpit_list_my_tasks"),      // rule 12: check task board regularly
		t("corpit_get_task_result"),    // rule 15: follow up on delegated work
		t("corpit_review_task"),        // rule 16: supervisors settle reviews
	)
}

func (b *PromptBuilder) reportsToDisplay() string {
	if b.profile.ReportsTo == "" {
		return "Board of Directors"
	}
	return b.profile.ReportsTo
}
