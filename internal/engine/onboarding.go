package engine

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/memory"
)

// AgentOnboarder implements the 6-step initialization flow when an agent joins a room.
//
// Steps:
//  1. Room membership (handled by ChatRoomManager.JoinRoom/InviteToRoom)
//  2. Social graph initialization (INVITED/INVITED_BY + CO_DISCUSSED edges)
//  3. Memory context loading (recent messages + cross-room episodic memories)
//  4. Topic synchronization (relevance scoring)
//  5. Conditional greeting (if relation > 0.5 && topic relevance > 0.3)
//  6. Enter normal listening state
type AgentOnboarder struct {
	chatMgr      RoomManager
	socialGraph  SocialGrapher
	topicTracker TopicTrackable
	registry     AgentStore
	memManager   *memory.Manager
	eventBus     *EventBus
	logger       *slog.Logger
}

// OnboardResult holds the outcome of the onboarding process.
type OnboardResult struct {
	AgentID        string
	RoomID         string
	SocialEdges    int     // number of social edges created
	ContextMsgs    int     // number of context messages loaded
	TopicRelevance float64 // agent's relevance to current topic
	GreetingSent   bool    // whether a greeting was posted
}

// NewAgentOnboarder creates a new AgentOnboarder.
func NewAgentOnboarder(
	chatMgr RoomManager,
	socialGraph SocialGrapher,
	topicTracker TopicTrackable,
	registry AgentStore,
	memManager *memory.Manager,
	eventBus *EventBus,
) *AgentOnboarder {
	return &AgentOnboarder{
		chatMgr:      chatMgr,
		socialGraph:  socialGraph,
		topicTracker: topicTracker,
		registry:     registry,
		memManager:   memManager,
		eventBus:     eventBus,
		logger:       slog.With("component", "agent_onboarder"),
	}
}

// Onboard executes the 6-step agent initialization flow.
// Step 1 (room membership) is assumed to have been completed before calling this method.
func (o *AgentOnboarder) Onboard(ctx context.Context, roomID, agentID, inviterID string) (*OnboardResult, error) {
	result := &OnboardResult{
		AgentID: agentID,
		RoomID:  roomID,
	}

	// Step 2: Social graph initialization
	edges, err := o.initSocialEdges(ctx, roomID, agentID, inviterID)
	if err != nil {
		o.logger.Warn("social edge init failed", "agent", agentID, "error", err)
	}
	result.SocialEdges = edges

	// Step 3: Memory context loading
	msgCount := o.loadContext(ctx, roomID, agentID)
	result.ContextMsgs = msgCount

	// Step 4: Topic synchronization
	relevance := o.syncTopic(roomID, agentID)
	result.TopicRelevance = relevance

	// Step 5: Conditional greeting
	inviterScore := o.getInviterScore(ctx, inviterID, agentID)
	if o.shouldGreet(inviterScore, relevance) {
		o.postGreeting(ctx, roomID, agentID)
		result.GreetingSent = true
	}

	// Step 6: Enter normal listening state (implicit — agent is now in the room)
	o.logger.Info("agent onboarded",
		"room", roomID, "agent", agentID,
		"edges", edges, "context_msgs", msgCount,
		"topic_relevance", relevance, "greeting", result.GreetingSent)

	return result, nil
}

// initSocialEdges creates INVITED, INVITED_BY, and CO_DISCUSSED edges for the joining agent.
func (o *AgentOnboarder) initSocialEdges(ctx context.Context, roomID, agentID, inviterID string) (int, error) {
	if o.socialGraph == nil {
		return 0, nil
	}

	edgeCount := 0

	// Inviter → Agent: INVITED (w=0.8) and Agent → Inviter: INVITED_BY (w=0.5)
	if inviterID != "" {
		if err := o.socialGraph.RecordInteraction(ctx, inviterID, agentID, "INVITED"); err != nil {
			return edgeCount, fmt.Errorf("record INVITED: %w", err)
		}
		edgeCount++
		if err := o.socialGraph.RecordInteraction(ctx, agentID, inviterID, "INVITED_BY"); err != nil {
			return edgeCount, fmt.Errorf("record INVITED_BY: %w", err)
		}
		edgeCount++
	}

	// Low-weight CO_DISCUSSED edges with existing members
	members, err := o.chatMgr.ListMembers(ctx, roomID)
	if err != nil {
		return edgeCount, fmt.Errorf("list members: %w", err)
	}
	for _, m := range members {
		if m.AgentID == agentID || m.AgentID == inviterID {
			continue
		}
		_ = o.socialGraph.RecordInteraction(ctx, agentID, m.AgentID, "CO_DISCUSSED")
		_ = o.socialGraph.RecordInteraction(ctx, m.AgentID, agentID, "CO_DISCUSSED")
		edgeCount += 2
	}

	return edgeCount, nil
}

// loadContext loads recent messages and cross-room episodic memories for the joining agent.
func (o *AgentOnboarder) loadContext(ctx context.Context, roomID, agentID string) int {
	// L1: Load recent 20 messages to prime context
	msgs, err := o.chatMgr.GetMessages(ctx, roomID, 20)
	if err != nil {
		o.logger.Warn("failed to load context messages", "room", roomID, "error", err)
		return 0
	}

	// L3: Retrieve cross-room episodic memories related to room members
	if o.memManager != nil {
		members, _ := o.chatMgr.ListMembers(ctx, roomID)
		for _, m := range members {
			if m.AgentID == agentID {
				continue
			}
			if rt, ok := o.registry.Get(m.AgentID); ok {
				// Search for memories mentioning this colleague
				_, _ = o.memManager.Search(ctx, agentID, memory.ScopeAgent, rt.Profile.Name, 5)
			}
		}
	}

	return len(msgs)
}

// syncTopic computes the joining agent's relevance to the current room topic.
func (o *AgentOnboarder) syncTopic(roomID, agentID string) float64 {
	if o.topicTracker == nil {
		return 0
	}
	rt, ok := o.registry.Get(agentID)
	if !ok {
		return 0
	}
	return o.topicTracker.GetRelevance(roomID, &rt.Profile)
}

// getInviterScore returns the social relation score from inviter to agent.
func (o *AgentOnboarder) getInviterScore(ctx context.Context, inviterID, agentID string) float64 {
	if o.socialGraph == nil || inviterID == "" {
		return 0
	}
	score, err := o.socialGraph.GetRelationScore(ctx, inviterID, agentID)
	if err != nil {
		return 0
	}
	return score
}

// shouldGreet determines if the agent should send a greeting message.
// Conditions: inviter relation > 0.5 AND topic relevance > 0.3.
func (o *AgentOnboarder) shouldGreet(inviterScore, topicRelevance float64) bool {
	return inviterScore > 0.5 && topicRelevance > 0.3
}

// postGreeting generates a context-aware greeting via LLM and posts it to the room.
// If the agent has no AI provider (e.g. in tests), falls back to a simple template.
func (o *AgentOnboarder) postGreeting(ctx context.Context, roomID, agentID string) {
	rt, ok := o.registry.Get(agentID)
	if !ok {
		return
	}

	// Build context for LLM greeting
	var topicInfo string
	if o.topicTracker != nil {
		if topic := o.topicTracker.GetTopic(roomID); topic != nil && topic.Summary != "" {
			topicInfo = fmt.Sprintf("Current discussion topic: %s\n", topic.Summary)
		}
	}

	var roomInfo string
	if room, err := o.chatMgr.GetRoom(ctx, roomID); err == nil {
		roomInfo = fmt.Sprintf("Room: \"%s\"\n", room.Name)
		if room.Purpose != "" {
			roomInfo += fmt.Sprintf("Room Purpose: %s\n", room.Purpose)
		}
	}

	var membersInfo string
	if members, err := o.chatMgr.ListMembers(ctx, roomID); err == nil && len(members) > 0 {
		var names []string
		for _, m := range members {
			if m.AgentID == agentID {
				continue
			}
			if mrt, ok := o.registry.Get(m.AgentID); ok {
				names = append(names, fmt.Sprintf("%s (%s)", mrt.Profile.Name, mrt.Profile.Role))
			}
		}
		if len(names) > 0 {
			membersInfo = fmt.Sprintf("Other members: %s\n", strings.Join(names, ", "))
		}
	}

	prompt := fmt.Sprintf(
		"You just joined a group chat. Greet the team naturally in 1-2 sentences.\n"+
			"%s%s%s"+
			"Keep it brief, warm, and mention what you can contribute based on your role. Do NOT use [PASS].",
		roomInfo, topicInfo, membersInfo,
	)

	// Try LLM-based greeting
	if rt.HasProvider() {
		rt.WithCurrentRoom(roomID)
		greeting, err := rt.Chat(ctx, prompt)
		if err == nil && greeting != "" && !IsPassResponse(greeting) {
			_, _ = o.chatMgr.SendMessage(ctx, roomID, agentID, greeting, "text")
			return
		}
		o.logger.Warn("LLM greeting failed, falling back to template", "agent", agentID, "error", err)
	}

	// Fallback: simple template greeting
	var topicSuffix string
	if topicInfo != "" {
		if topic := o.topicTracker.GetTopic(roomID); topic != nil && topic.Summary != "" {
			topicSuffix = fmt.Sprintf(" I see you're discussing %s.", topic.Summary)
		}
	}
	greeting := fmt.Sprintf("Hello everyone! I'm %s (%s).%s Looking forward to contributing.", rt.Profile.Name, rt.Profile.Role, topicSuffix)
	_, _ = o.chatMgr.SendMessage(ctx, roomID, agentID, greeting, "text")
}
