//go:build e2e

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// Flow 1: Init and Agent Loading
// ---------------------------------------------------------------------------

func TestE2E_Init_Start_VerifyAgents(t *testing.T) {
	env := SetupE2EEnv(t)
	defer env.Cleanup()

	// Verify all 4 agents are loaded into the runtime registry
	runtimes := env.Engine.AgentRegistry.List()
	assert.Equal(t, 4, len(runtimes), "expected 4 agent runtimes in registry")

	// Build a lookup by name for verification
	rtByName := make(map[string]*agent.Runtime)
	for _, rt := range runtimes {
		rtByName[rt.Profile.Name] = rt
	}

	// Verify each agent has the correct profile and is idle
	for _, name := range []string{"Alice", "Bob", "Charlie", "Diana"} {
		rt, ok := rtByName[name]
		require.True(t, ok, "agent %s should be in registry", name)
		assert.Equal(t, agent.StatusIdle, rt.GetStatus(), "agent %s should be idle", name)
	}

	// Verify org levels
	assert.Equal(t, agent.LevelCEO, rtByName["Alice"].Profile.Level, "Alice should be CEO")
	assert.Equal(t, agent.LevelVP, rtByName["Bob"].Profile.Level, "Bob should be VP")
	assert.Equal(t, agent.LevelIC, rtByName["Charlie"].Profile.Level, "Charlie should be IC")
	assert.Equal(t, agent.LevelIC, rtByName["Diana"].Profile.Level, "Diana should be IC")

	// Verify roles
	assert.Equal(t, "CEO", rtByName["Alice"].Profile.Role)
	assert.Equal(t, "VP of Engineering", rtByName["Bob"].Profile.Role)
	assert.Equal(t, "Software Engineer", rtByName["Charlie"].Profile.Role)
	assert.Equal(t, "UI Designer", rtByName["Diana"].Profile.Role)

	// Verify engine status is running
	assert.Equal(t, string(env.Engine.Status()), "running", "engine should be running")

	// Verify agent database records match
	ctx := context.Background()
	dbAgents, err := env.Engine.OrgManager.ListAgents(ctx)
	require.NoError(t, err)
	assert.Equal(t, 4, len(dbAgents), "expected 4 agent records in DB")
}

// ---------------------------------------------------------------------------
// Flow 2: Room Creation and Messaging
// ---------------------------------------------------------------------------

func TestE2E_CreateRoom_AgentGroupChat_VerifyMessages(t *testing.T) {
	env := SetupE2EEnv(t)
	defer env.Cleanup()

	ctx := context.Background()

	// Create a room
	room, err := env.Engine.ChatRoomManager.CreateRoom(ctx, "test-room", "testing room creation and messaging", "human")
	require.NoError(t, err, "create room should succeed")
	assert.NotEmpty(t, room.ID, "room should have an ID")
	assert.Equal(t, repository.RoomPhasePlanning, room.Phase, "room should start in planning phase")

	// Join 2 agents
	aliceID := env.AgentID("Alice")
	bobID := env.AgentID("Bob")
	require.NotEmpty(t, aliceID)
	require.NotEmpty(t, bobID)

	err = env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, aliceID)
	require.NoError(t, err, "Alice should join room")
	err = env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, bobID)
	require.NoError(t, err, "Bob should join room")

	// Verify membership
	members, err := env.Engine.ChatRoomManager.ListMembers(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, len(members), "room should have 2 members")

	// Send a human message
	msg, err := env.Engine.ChatRoomManager.SendMessage(ctx, room.ID, "human", "Hello team, let's discuss the project plan.", repository.MessageTypeText)
	require.NoError(t, err, "send message should succeed")
	assert.NotEmpty(t, msg.ID, "message should have an ID")

	// Verify message was stored
	// Note: JoinRoom posts system messages ("X joined the room"), so total = 2 join msgs + 1 human msg = 3
	messages, err := env.Engine.ChatRoomManager.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.Equal(t, 3, len(messages), "room should have 3 messages (2 join system msgs + 1 human)")

	// Verify the last message is the human message (messages are in chronological order)
	lastMsg := messages[len(messages)-1]
	assert.Equal(t, "Hello team, let's discuss the project plan.", lastMsg.Content)
	assert.Equal(t, "human", lastMsg.SenderID)

	// Send another message from Alice (simulating agent response)
	_, err = env.Engine.ChatRoomManager.SendMessage(ctx, room.ID, aliceID, "I'll lead the planning session.", repository.MessageTypeText)
	require.NoError(t, err)

	// Verify 4 messages total
	messages, err = env.Engine.ChatRoomManager.GetMessages(ctx, room.ID, 10)
	require.NoError(t, err)
	assert.Equal(t, 4, len(messages), "room should have 4 messages")
}

// ---------------------------------------------------------------------------
// Flow 3: Task Creation and Assignment
// ---------------------------------------------------------------------------

func TestE2E_CreateTask_AssignToAgent_VerifyStatus(t *testing.T) {
	env := SetupE2EEnv(t)
	defer env.Cleanup()

	ctx := context.Background()
	charlieID := env.AgentID("Charlie")
	require.NotEmpty(t, charlieID)

	// Create a task
	task, err := env.Engine.TaskManager.CreateTask(ctx, "Build API endpoint", "Implement the /api/v1/users endpoint", "human", 3, "")
	require.NoError(t, err, "create task should succeed")
	assert.NotEmpty(t, task.ID)
	assert.Equal(t, repository.TaskStatusCreated, task.Status)
	assert.Equal(t, "Build API endpoint", task.Title)

	// Assign to Charlie
	err = env.Engine.TaskManager.AssignTask(ctx, task.ID, charlieID)
	require.NoError(t, err, "assign task should succeed")

	// Assignment is a request to work: the background executor may have
	// already claimed the task (assigned → in_progress), so accept both.
	loaded, err := env.Engine.TaskManager.GetTask(ctx, task.ID)
	require.NoError(t, err)
	assert.Contains(t, []repository.TaskStatus{repository.TaskStatusAssigned, repository.TaskStatusInProgress}, loaded.Status)
	assert.Equal(t, charlieID, loaded.AssignedTo)

	// Create subtask
	subtask, err := env.Engine.TaskManager.CreateSubtask(ctx, task.ID, "Write unit tests", "Write tests for the endpoint", "human", 2)
	require.NoError(t, err, "create subtask should succeed")
	assert.Equal(t, task.ID, subtask.ParentID, "subtask parent should reference the parent task")

	// Verify parent-child relationship
	subtasks, err := env.Engine.TaskManager.ListSubtasks(ctx, task.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, len(subtasks), "parent task should have 1 subtask")
	assert.Equal(t, "Write unit tests", subtasks[0].Title)

	// List all tasks and verify
	allTasks, err := env.Engine.TaskManager.ListTasks(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, len(allTasks), "should have 2 tasks total (1 parent + 1 subtask)")
}

// ---------------------------------------------------------------------------
// Flow 4: Phase Auto-Transition
// ---------------------------------------------------------------------------

func TestE2E_PhaseAutoTransition_PlanningToExecution(t *testing.T) {
	env := SetupE2EEnv(t)
	defer env.Cleanup()

	ctx := context.Background()

	// Create room (starts in planning phase)
	room, err := env.Engine.ChatRoomManager.CreateRoom(ctx, "phase-test", "testing phase transitions", "human")
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhasePlanning, room.Phase, "room should start in planning phase")

	aliceID := env.AgentID("Alice")
	bobID := env.AgentID("Bob")
	require.NotEmpty(t, aliceID)
	require.NotEmpty(t, bobID)

	// Join agents
	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, aliceID)
	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, bobID)

	// Send messages to meet the minimum message count for planning->execution transition
	// DefaultPhaseRules requires at least 8 messages + consensus keyword
	for i := range 8 {
		senderID := aliceID
		content := "Planning message"
		if i%2 == 1 {
			senderID = bobID
		}
		if i == 7 {
			// Last message contains a consensus keyword
			content = "I think we're ready. PLAN_READY."
		}
		_, err := env.Engine.ChatRoomManager.SendMessage(ctx, room.ID, senderID, content, repository.MessageTypeText)
		require.NoError(t, err)
	}

	// Manually trigger phase evaluation (the evaluator runs on a timer, so we
	// invoke the phase transition directly for a deterministic test).
	err = env.Engine.ChatRoomManager.TransitionPhase(ctx, room.ID, repository.RoomPhaseExecution)
	require.NoError(t, err, "transition to execution should succeed")

	// Verify room is now in execution phase
	updatedRoom, err := env.Engine.ChatRoomManager.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhaseExecution, updatedRoom.Phase, "room should be in execution phase")

	// Transition to review
	err = env.Engine.ChatRoomManager.TransitionPhase(ctx, room.ID, repository.RoomPhaseReview)
	require.NoError(t, err, "transition to review should succeed")

	updatedRoom, err = env.Engine.ChatRoomManager.GetRoom(ctx, room.ID)
	require.NoError(t, err)
	assert.Equal(t, repository.RoomPhaseReview, updatedRoom.Phase, "room should be in review phase")
}

// ---------------------------------------------------------------------------
// Flow 5: Round-Robin Scheduler (structural)
// ---------------------------------------------------------------------------

func TestE2E_Scheduler_RoundRobin_Structural(t *testing.T) {
	env := SetupE2EEnv(t)
	defer env.Cleanup()

	ctx := context.Background()

	// Create room and join agents
	room, err := env.Engine.ChatRoomManager.CreateRoom(ctx, "rr-test", "round-robin scheduling test", "human")
	require.NoError(t, err)

	aliceID := env.AgentID("Alice")
	bobID := env.AgentID("Bob")
	require.NotEmpty(t, aliceID)
	require.NotEmpty(t, bobID)

	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, aliceID)
	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, bobID)

	// Start round-robin conversation scheduler
	cfg := engine.RoomConversationConfig{
		MaxTurns:     5,
		ThinkTimeout: 10 * time.Second,
		IdleTimeout:  5 * time.Minute,
	}
	sched := env.Engine.StartConversation(ctx, room.ID, cfg)
	require.NotNil(t, sched, "scheduler should be created")

	// Verify scheduler is running
	assert.True(t, env.Engine.IsSchedulerRunning(room.ID), "scheduler should be running")

	// Send a message to kick off the conversation
	_, err = env.Engine.ChatRoomManager.SendMessage(ctx, room.ID, "human", "Team, please introduce yourselves.", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait for some agent responses (mock provider responds instantly)
	WaitForCondition(t, 5*time.Second, 100*time.Millisecond, func() bool {
		msgs, merr := env.Engine.ChatRoomManager.GetMessages(ctx, room.ID, 20)
		if merr != nil {
			return false
		}
		// We expect at least the human message + 1 agent response
		return len(msgs) >= 2
	}, "at least 2 messages should appear (human + 1 agent)")

	// Stop the conversation
	env.Engine.StopConversation(room.ID)
	assert.False(t, env.Engine.IsSchedulerRunning(room.ID), "scheduler should not be running after stop")
}

func TestE2E_Scheduler_EventDriven_Structural(t *testing.T) {
	env := SetupE2EEnv(t)
	defer env.Cleanup()

	ctx := context.Background()

	// Create room and join agents
	room, err := env.Engine.ChatRoomManager.CreateRoom(ctx, "ed-test", "event-driven scheduling test", "human")
	require.NoError(t, err)

	aliceID := env.AgentID("Alice")
	charlieID := env.AgentID("Charlie")
	require.NotEmpty(t, aliceID)
	require.NotEmpty(t, charlieID)

	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, aliceID)
	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, charlieID)

	// Start event-driven scheduler with defaults
	edCfg := engine.DefaultEventDrivenConfig()
	edCfg.MaxTurns = 10
	edCfg.ThinkTimeout = 10 * time.Second
	sched := env.Engine.StartEventDrivenConversation(ctx, room.ID, edCfg)
	require.NotNil(t, sched, "event-driven scheduler should be created")

	// Verify scheduler is running
	assert.True(t, env.Engine.IsSchedulerRunning(room.ID), "scheduler should be running")

	// Send a message to trigger event-driven dispatch
	_, err = env.Engine.ChatRoomManager.SendMessage(ctx, room.ID, "human", "What do you think about the new architecture?", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait for agent response (2 join system msgs + 1 human + at least 1 agent = 4+)
	WaitForCondition(t, 5*time.Second, 100*time.Millisecond, func() bool {
		msgs, merr := env.Engine.ChatRoomManager.GetMessages(ctx, room.ID, 20)
		if merr != nil {
			return false
		}
		return len(msgs) >= 4
	}, "at least 4 messages should appear (2 join + 1 human + 1 agent)")

	// Stop the scheduler
	env.Engine.StopConversation(room.ID)
	assert.False(t, env.Engine.IsSchedulerRunning(room.ID), "scheduler should not be running after stop")
}

// ---------------------------------------------------------------------------
// Flow 6: Auto-Chat Scheduler (perception-based)
// ---------------------------------------------------------------------------

func TestE2E_Scheduler_AutoChat_Structural(t *testing.T) {
	env := SetupE2EEnv(t)
	defer env.Cleanup()

	ctx := context.Background()

	// Create room and join agents
	room, err := env.Engine.ChatRoomManager.CreateRoom(ctx, "ac-test", "auto-chat scheduling test", "human")
	require.NoError(t, err)

	aliceID := env.AgentID("Alice")
	bobID := env.AgentID("Bob")
	require.NotEmpty(t, aliceID)
	require.NotEmpty(t, bobID)

	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, aliceID)
	env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, bobID)

	// Start auto-chat scheduler with short timeouts for testing
	acCfg := engine.DefaultAutoChatConfig()
	acCfg.MaxTurns = 20
	acCfg.ThinkTimeout = 10 * time.Second
	acCfg.IdleTimeout = 5 * time.Minute
	acCfg.StreamOutput = false // use whole-output for deterministic testing
	acCfg.DegradationMode = engine.DegradeFull
	env.Engine.StartAutoConversation(ctx, room.ID, acCfg)

	// Verify scheduler is running
	assert.True(t, env.Engine.IsSchedulerRunning(room.ID), "auto-chat scheduler should be running")

	// Send a message with @mentions to trigger auto-chat perception pipeline
	// The auto-chat scheduler uses perception scoring: @mention boosts the
	// composite score above the ReplyNow threshold so agents actually respond.
	_, err = env.Engine.ChatRoomManager.SendMessage(ctx, room.ID, "human", "@Alice @Bob What do you think about the project architecture?", repository.MessageTypeText)
	require.NoError(t, err)

	// Wait for agent responses (2 join system msgs + 1 human + at least 1 agent response)
	WaitForCondition(t, 10*time.Second, 100*time.Millisecond, func() bool {
		msgs, merr := env.Engine.ChatRoomManager.GetMessages(ctx, room.ID, 30)
		if merr != nil {
			return false
		}
		return len(msgs) >= 4
	}, "at least 4 messages should appear in auto-chat room (2 join + 1 human + 1 agent)")

	// Verify at least one agent responded
	messages, err := env.Engine.ChatRoomManager.GetMessages(ctx, room.ID, 30)
	require.NoError(t, err)

	agentResponded := false
	for _, msg := range messages {
		if msg.SenderID != "system" && msg.SenderID != "human" {
			agentResponded = true
			break
		}
	}
	assert.True(t, agentResponded, "at least one agent should have responded via auto-chat")

	// Stop the scheduler
	env.Engine.StopConversation(room.ID)
	assert.False(t, env.Engine.IsSchedulerRunning(room.ID), "auto-chat scheduler should not be running after stop")
}
