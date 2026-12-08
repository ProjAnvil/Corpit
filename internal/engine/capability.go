package engine

import (
	"sort"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
)

// Capability is the unit of authorization in Corpit.
//
// A job title (agent.OrgLevel) is an organizational fact: it says who reports
// to whom and who decides. It is NOT an authorization unit. Coupling the two
// is what let a CEO-level agent hold shell execution: the level matrix granted
// "management" and "execution" in the same row, so an executive inherited the
// tools of the people it directs.
//
// A capability names one concrete power. Tools are bound to capabilities;
// capabilities are granted per agent (seeded from the role template, editable
// per agent). A tool whose capability is not granted is never exposed to the
// model — the overreach becomes impossible to emit rather than denied at
// execution time.
type Capability string

const (
	// CapCore is the baseline every agent holds: identity, messaging,
	// read-only inspection, memory, and its own task state.
	CapCore Capability = "core"

	// Task lifecycle.
	CapTaskCreate    Capability = "task.create"
	CapSubtaskCreate Capability = "subtask.create"
	CapTaskAssign    Capability = "task.assign"
	CapTaskReview    Capability = "task.review"

	// Room lifecycle.
	CapRoomCreate  Capability = "room.create"
	CapRoomMembers Capability = "room.members"
	CapPhase       Capability = "phase.transition"

	// Production capabilities.
	CapFileWrite  Capability = "file.write"
	CapExecShell  Capability = "exec.shell"
	CapExecPython Capability = "exec.python"

	// Skill governance.
	CapSkillAssign  Capability = "skill.assign"
	CapSkillPromote Capability = "skill.promote"
)

// AllCapabilities lists every capability in declaration order. Used by the API
// layer and by tests that assert the grant table is exhaustive.
var AllCapabilities = []Capability{
	CapCore,
	CapTaskCreate, CapSubtaskCreate, CapTaskAssign, CapTaskReview,
	CapRoomCreate, CapRoomMembers, CapPhase,
	CapFileWrite, CapExecShell, CapExecPython,
	CapSkillAssign, CapSkillPromote,
}

// toolCapabilities binds every registered MCP tool to the single capability
// that authorizes it.
//
// A tool absent from this table is never granted — the lookup is fail-closed.
// That is deliberate: a newly registered tool stays invisible to every agent
// until someone decides which capability owns it, instead of silently shipping
// to all of them (the failure mode that exposed corpit_run_shell to the CEO).
var toolCapabilities = map[string]Capability{
	// core — identity, messaging, read-only inspection, memory
	"corpit_whoami":             CapCore,
	"corpit_list_departments":   CapCore,
	"corpit_list_colleagues":    CapCore,
	"corpit_get_agent_status":   CapCore,
	"corpit_send_message":       CapCore,
	"corpit_get_messages":       CapCore,
	"corpit_direct_message":     CapCore,
	"corpit_list_rooms":         CapCore,
	"corpit_list_members":       CapCore,
	"corpit_leave_room":         CapCore,
	"corpit_invite_agent":       CapCore,
	"corpit_store_memory":       CapCore,
	"corpit_search_memory":      CapCore,
	"corpit_recall_memory":      CapCore,
	"corpit_list_my_tasks":      CapCore,
	"corpit_update_task_status": CapCore,
	"corpit_get_task_result":    CapCore,
	"corpit_update_plan":        CapCore,
	"corpit_read_file":          CapCore,
	"corpit_read_url":           CapCore,
	"corpit_skills_list":        CapCore,
	"corpit_skill_view":         CapCore,
	"corpit_social_connections": CapCore,
	"corpit_social_query":       CapCore,
	"corpit_social_search":      CapCore,
	"corpit_social_similar":     CapCore,
	"corpit_org_tree":           CapCore,

	// task lifecycle
	"corpit_create_task":    CapTaskCreate,
	"corpit_create_subtask": CapSubtaskCreate,
	"corpit_assign_task":    CapTaskAssign,
	"corpit_review_task":    CapTaskReview,

	// room lifecycle
	"corpit_create_room":      CapRoomCreate,
	"corpit_remove_member":    CapRoomMembers,
	"corpit_transition_phase": CapPhase,

	// production
	"corpit_write_file":        CapFileWrite,
	"corpit_run_shell":         CapExecShell,
	"corpit_run_python_script": CapExecPython,

	// skill governance
	"corpit_grant_skill":   CapSkillAssign,
	"corpit_promote_skill": CapSkillPromote,
}

// levelCapabilities are the default grants for each org level.
//
// The split that matters: executives direct work, individual contributors
// produce it. CapExecShell / CapExecPython appear only at IC — a CEO who wants
// code executed assigns the task. Nothing else about the level changes; the
// agent can still write decision documents (CapFileWrite).
var levelCapabilities = map[string][]Capability{
	"CEO": {
		CapCore,
		CapTaskCreate, CapSubtaskCreate, CapTaskAssign, CapTaskReview,
		CapRoomCreate, CapRoomMembers, CapPhase,
		CapFileWrite, CapSkillAssign, CapSkillPromote,
	},
	"VP": {
		CapCore,
		CapTaskCreate, CapSubtaskCreate, CapTaskAssign, CapTaskReview,
		CapRoomCreate, CapRoomMembers, CapPhase,
		CapFileWrite, CapSkillAssign, CapSkillPromote,
	},
	"Manager": {
		CapCore,
		CapTaskCreate, CapSubtaskCreate, CapTaskAssign, CapTaskReview,
		CapRoomCreate, CapPhase,
		CapFileWrite, CapSkillAssign,
	},
	"IC": {
		CapCore,
		CapTaskCreate, CapSubtaskCreate,
		CapFileWrite, CapExecShell, CapExecPython,
	},
}

// CapabilitiesForLevel returns a copy of the default grant set for a level.
// An unknown level receives nothing — fail-closed, same rule as the tool table.
func CapabilitiesForLevel(level string) []Capability {
	src := levelCapabilities[strings.TrimSpace(level)]
	out := make([]Capability, len(src))
	copy(out, src)
	return out
}

// ToolsForCapabilities resolves a grant set to the tool names it exposes,
// sorted for deterministic prompts and tests.
func ToolsForCapabilities(caps []Capability) []string {
	granted := make(map[Capability]bool, len(caps))
	for _, c := range caps {
		granted[c] = true
	}
	out := make([]string, 0, len(toolCapabilities))
	for tool, cap := range toolCapabilities {
		if granted[cap] {
			out = append(out, tool)
		}
	}
	sort.Strings(out)
	return out
}

// CheckCapability reports whether caps include the capability owning tool.
// A tool with no owning capability is denied.
func CheckCapability(caps []Capability, tool string) (Capability, bool) {
	need, ok := toolCapabilities[tool]
	if !ok {
		return "", false
	}
	for _, c := range caps {
		if c == need {
			return need, true
		}
	}
	return need, false
}

// NormalizeCapabilities parses string capability names from config/templates,
// dropping unknown values. Returning only valid capabilities keeps a typo from
// silently granting nothing (the caller falls back to the level default when
// the normalized set is empty).
func NormalizeCapabilities(raw []string) []Capability {
	valid := make(map[Capability]bool, len(AllCapabilities))
	for _, c := range AllCapabilities {
		valid[c] = true
	}
	seen := make(map[Capability]bool, len(raw))
	out := make([]Capability, 0, len(raw))
	for _, r := range raw {
		c := Capability(strings.TrimSpace(r))
		if !valid[c] || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

// CapabilityStrings renders a grant set for JSON config storage.
func CapabilityStrings(caps []Capability) []string {
	out := make([]string, len(caps))
	for i, c := range caps {
		out[i] = string(c)
	}
	return out
}

// RoleBoundaryReminder renders the short contract appended to every turn.
//
// Deliberately terse: a reminder competes for attention with the recent
// conversation, so it states identity, grants, and the one prohibition that
// matters for this agent. It follows the agent's locale — a Chinese prompt with
// an English footer reads as background noise.
func RoleBoundaryReminder(locale agent.Locale, name, role, level string, caps []Capability) string {
	execs := hasCapability(caps, CapExecShell) || hasCapability(caps, CapExecPython)
	granted := strings.Join(CapabilityStrings(caps), ", ")

	if locale == agent.LocaleEN {
		var sb strings.Builder
		sb.WriteString("[Role boundary] You are ")
		sb.WriteString(name)
		sb.WriteString(" (")
		sb.WriteString(role)
		sb.WriteString(" / ")
		sb.WriteString(level)
		sb.WriteString("). Your capabilities this turn: ")
		sb.WriteString(granted)
		sb.WriteString(".")
		if !execs {
			sb.WriteString(" You do not execute commands or author code — delegate implementation to a colleague who holds exec, and stick to deciding, decomposing and reviewing.")
		}
		return sb.String()
	}

	var sb strings.Builder
	sb.WriteString("【角色边界】你是 ")
	sb.WriteString(name)
	sb.WriteString("（")
	sb.WriteString(role)
	sb.WriteString(" / ")
	sb.WriteString(level)
	sb.WriteString("）。本轮只能行使已授予的能力：")
	sb.WriteString(granted)
	sb.WriteString("。")
	if !execs {
		sb.WriteString("你不执行命令、不写代码文件——把实现类工作指派给有 exec 能力的同事，你只做决策、拆解与验收。")
	}
	return sb.String()
}

// hasCapability reports whether caps contains c.
func hasCapability(caps []Capability, c Capability) bool {
	for _, got := range caps {
		if got == c {
			return true
		}
	}
	return false
}
