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
	"corpit_create_room":      {Resource: engine.ResourceRoom, Action: engine.ActionCreate},
	"corpit_send_message":     {Resource: engine.ResourceRoom, Action: engine.ActionUpdate},
	"corpit_get_messages":     {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_invite_agent":     {Resource: engine.ResourceRoom, Action: engine.ActionUpdate},
	"corpit_leave_room":       {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_remove_member":    {Resource: engine.ResourceAgent, Action: engine.ActionDelete},
	"corpit_list_members":     {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_list_rooms":       {Resource: engine.ResourceRoom, Action: engine.ActionRead},
	"corpit_direct_message":   {Resource: engine.ResourceRoom, Action: engine.ActionUpdate},
	"corpit_transition_phase": {Resource: engine.ResourceRoom, Action: engine.ActionUpdate},

	// Task tools
	"corpit_create_task":        {Resource: engine.ResourceTask, Action: engine.ActionCreate},
	"corpit_create_subtask":     {Resource: engine.ResourceTask, Action: engine.ActionCreate},
	"corpit_update_task_status": {Resource: engine.ResourceTask, Action: engine.ActionUpdate},
	"corpit_assign_task":        {Resource: engine.ResourceTask, Action: engine.ActionAssign},
	"corpit_list_my_tasks":      {Resource: engine.ResourceTask, Action: engine.ActionRead},
	"corpit_get_task_result":    {Resource: engine.ResourceTask, Action: engine.ActionRead},
	"corpit_update_plan":        {Resource: engine.ResourceTask, Action: engine.ActionUpdate},
	"corpit_review_task":        {Resource: engine.ResourceTask, Action: engine.ActionUpdate},

	// Memory tools
	"corpit_store_memory":  {Resource: engine.ResourceMemory, Action: engine.ActionCreate},
	"corpit_search_memory": {Resource: engine.ResourceMemory, Action: engine.ActionRead},
	"corpit_recall_memory": {Resource: engine.ResourceMemory, Action: engine.ActionRead},

	// Web tools (DSN_42 W3): external reads are gated as file-read class —
	// the nearest existing semantic for "fetch a document from outside".
	"corpit_read_url": {Resource: engine.ResourceFile, Action: engine.ActionRead},

	// Social graph queries (DSN_43): relationship facts about agents —
	// read-only, same information class as the colleagues listing.
	"corpit_social_query":       {Resource: engine.ResourceAgent, Action: engine.ActionRead},
	"corpit_social_connections": {Resource: engine.ResourceAgent, Action: engine.ActionRead},
	// DSN_49 C1/C2: agent search (name substring / semantic nearest) —
	// same information class as the DSN_43 social tools.
	"corpit_social_search":  {Resource: engine.ResourceAgent, Action: engine.ActionRead},
	"corpit_social_similar": {Resource: engine.ResourceAgent, Action: engine.ActionRead},
}

// checkToolPermission checks whether the agent is allowed to call the given tool.
// Returns nil if allowed or if the tool has no permission requirement.
func checkToolPermission(ctx context.Context, permMgr *engine.PermissionManager, agentID, toolName string) error {
	perm, ok := toolPermissionMap[toolName]
	if !ok {
		// Tool has no permission requirement (e.g. corpit_whoami, corpit_list_colleagues)
		return nil
	}
	if permMgr == nil {
		return nil
	}
	result := permMgr.Check(ctx, agentID, perm.Resource, perm.Action)
	if !result.Allowed {
		return fmt.Errorf("permission denied for %s: %s", toolName, result.Reason)
	}
	return nil
}
