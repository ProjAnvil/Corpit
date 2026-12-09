package mcp

import (
	"context"
	"fmt"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// toolPermission maps a tool name to the required resource and action.
type toolPermission struct {
	Resource engine.ResourceType
	Action   engine.ActionType
}

// toolPermissionMap defines resource-action requirements for each MCP tool.
// Tools not in this map are exempt from permission checks (e.g. identity queries).
var toolPermissionMap = map[string]toolPermission{
	// Chat tools
	"corpit_create_room":  {Resource: engine.ResourceRoom, Action: engine.ActionCreate},
	"corpit_send_message": {Resource: engine.ResourceRoom, Action: engine.ActionUpdate},
	"corpit_get_messages": {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	// Invite is a request, not a membership change: the room admin decides.
	// Room/Read lets every member propose; InviteToRoom runs only after approval.
	"corpit_invite_agent":     {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_leave_room":       {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_remove_member":    {Resource: engine.ResourceAgent, Action: engine.ActionDelete},
	"corpit_list_members":     {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_list_rooms":       {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_list_departments": {Resource: engine.ResourceAgent, Action: engine.ActionRead},
	"corpit_direct_message":   {Resource: engine.ResourceRoom, Action: engine.ActionUpdate},

	// Task tools
	"corpit_create_task":        {Resource: engine.ResourceTask, Action: engine.ActionCreate},
	"corpit_create_subtask":     {Resource: engine.ResourceTask, Action: engine.ActionCreate},
	"corpit_update_task_status": {Resource: engine.ResourceTask, Action: engine.ActionUpdate},
	"corpit_assign_task":        {Resource: engine.ResourceTask, Action: engine.ActionAssign},
	"corpit_list_my_tasks":      {Resource: engine.ResourceTask, Action: engine.ActionRead},
	"corpit_list_open_tasks":    {Resource: engine.ResourceTask, Action: engine.ActionRead},
	// Claiming writes only the caller's own assignee on an unowned card, so it
	// is an update, not an assign — that keeps it available to ICs, who have
	// no task.assign permission.
	"corpit_claim_task":      {Resource: engine.ResourceTask, Action: engine.ActionUpdate},
	"corpit_get_task_result": {Resource: engine.ResourceTask, Action: engine.ActionRead},
	"corpit_update_plan":     {Resource: engine.ResourceTask, Action: engine.ActionUpdate},
	"corpit_review_task":     {Resource: engine.ResourceTask, Action: engine.ActionUpdate},

	// Memory tools
	"corpit_store_memory":  {Resource: engine.ResourceMemory, Action: engine.ActionCreate},
	"corpit_search_memory": {Resource: engine.ResourceMemory, Action: engine.ActionRead},
	"corpit_recall_memory": {Resource: engine.ResourceMemory, Action: engine.ActionRead},

	// Web tools (DSN_42 W3): external reads are gated as file-read class —
	// the nearest existing semantic for "fetch a document from outside".
	"corpit_read_url": {Resource: engine.ResourceFile, Action: engine.ActionRead},

	// Shell execution is the command face of the file resource: running a
	// command can read, write and delete inside the scope, so it requires
	// ActionExecute on ResourceFile (the same mapping the org matrix used for
	// the retired Bash builtin).
	"corpit_run_shell": {Resource: engine.ResourceFile, Action: engine.ActionExecute},

	// Org tree (DSN_53): read-only structure of the company.
	"corpit_org_tree": {Resource: engine.ResourceAgent, Action: engine.ActionRead},

	// Social graph queries (DSN_43): relationship facts about agents —
	// read-only, same information class as the colleagues listing.
	"corpit_social_query":       {Resource: engine.ResourceAgent, Action: engine.ActionRead},
	"corpit_social_connections": {Resource: engine.ResourceAgent, Action: engine.ActionRead},
	// DSN_49 C1/C2: agent search (name substring / semantic nearest) —
	// same information class as the DSN_43 social tools.
	"corpit_social_search":  {Resource: engine.ResourceAgent, Action: engine.ActionRead},
	"corpit_social_similar": {Resource: engine.ResourceAgent, Action: engine.ActionRead},
}

// checkToolPermission checks whether the agent is allowed to call the given
// tool with the given arguments. Two gates must both pass:
//
//  1. CheckCall — capability ownership plus argument guards (fail-closed). This
//     is the gate that stops a title-based overreach: an agent without the
//     exec.shell capability is denied even if it crafts the call.
//  2. The tool→resource/action map — the org matrix, including custom
//     allow/deny policies and the open tier.
func checkToolPermission(ctx context.Context, permMgr *engine.PermissionManager, agentID, toolName string, args map[string]any) error {
	if permMgr == nil {
		return nil
	}
	if result := permMgr.CheckCall(ctx, agentID, toolName, args); !result.Allowed {
		return fmt.Errorf("permission denied for %s: %s", toolName, result.Reason)
	}
	perm, ok := toolPermissionMap[toolName]
	if !ok {
		// Tool has no matrix requirement (e.g. corpit_whoami);
		// the capability gate above already decided.
		return nil
	}
	if result := permMgr.Check(ctx, agentID, perm.Resource, perm.Action); !result.Allowed {
		return fmt.Errorf("permission denied for %s: %s", toolName, result.Reason)
	}
	return nil
}
