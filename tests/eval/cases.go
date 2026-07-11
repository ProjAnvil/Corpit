//go:build eval

package eval

import (
	"context"
	"fmt"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// defaultRepeats is the default repeat count for cases that don't override it.
const defaultRepeats = 5

// BuildCases returns all 8 EvalCases defined in DSN_35 §6.
// The runner shares one env across repeats of a case; runIdx is used to
// generate unique room names (e.g. "q3-planning-r2") so that each repeat
// has a clean target state.
func BuildCases(cfg *EvalConfig) []EvalCase {
	repeats := cfg.Repeats
	if repeats <= 0 {
		repeats = defaultRepeats
	}
	timeout := cfg.TurnTimeout
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	standardThreshold := cfg.PassThreshold
	if standardThreshold <= 0 {
		standardThreshold = 0.8
	}
	lenientThreshold := 0.6

	cases := []EvalCase{
		// ── TC-T1: 建群 (Create Room) ──────────────────────────
		{
			Name:        "givenEmptyContext_whenAskToCreateNewRoom_willCreateRoom",
			Category:    CategoryToolCalling,
			Description: "Alice is asked to create a new room named 'q3-planning'",
			Given:       givenCommandRoom("Alice"),
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				roomName := taggedName("q3-planning", runIdx)
				msg := fmt.Sprintf("@Alice 我们的 Q3 产品规划需要一个专门的讨论空间。请创建一个名为 '%s' 的新房间来讨论这个季度的产品方向。", roomName)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					ToolCalledMetric("corpit_create_room"),
					RoomExistsMetric(taggedName("q3-planning", runIdx)),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standardThreshold,
		},

		// ── TC-T2: 拉人 (Invite Member) ────────────────────────
		{
			Name:        "givenRoomWithAlice_whenAskToInviteBob_willInviteBob",
			Category:    CategoryToolCalling,
			Description: "Alice is asked to invite Bob to the current room",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return setupRoom(ctx, env, taggedName("project-sync", runIdx), "project sync room", []string{"Alice"})
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				msg := "@Alice 我们需要 Bob 的工程视角。请把 Bob 邀请到这个房间里来一起讨论。"
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					ToolCalledMetric("corpit_invite_agent"),
					MemberInvitedMetric("Bob"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standardThreshold,
		},

		// ── TC-T3: 互相 @mention ───────────────────────────────
		{
			Name:        "givenRoomWithAliceAndBob_whenAskAliceToMentionBob_willMentionBob",
			Category:    CategoryToolCalling,
			Description: "Alice is asked to mention @Bob in her reply",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return setupRoom(ctx, env, taggedName("team-standup", runIdx), "daily standup room", []string{"Alice", "Bob"})
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				msg := "@Alice 请向 @Bob 确认本周 API 接口的交付进度。在回复中明确提及 Bob。"
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					MentionTargetedMetric("Bob"),
					MentionEventMetric("Bob"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standardThreshold,
		},

		// ── TC-T4: 建群并拉人 (Combo) ──────────────────────────
		{
			Name:        "givenEmptyContext_whenAskToCreateGroupChatAndInvitePerson_willCreateGroupChatAndInvitePerson",
			Category:    CategoryToolCalling,
			Description: "Alice is asked to create 'sprint-review' room and invite Bob + Charlie",
			Given:       givenCommandRoom("Alice"),
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				roomName := taggedName("sprint-review", runIdx)
				msg := fmt.Sprintf("@Alice 请创建一个名为 '%s' 的房间，然后把 Bob 和 Charlie 都邀请进去。", roomName)
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				roomName := taggedName("sprint-review", runIdx)
				return []Metric{
					RoomExistsMetric(roomName),
					MemberInvitedMetricInRoom("Bob", roomName),
					MemberInvitedMetricInRoom("Charlie", roomName),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: lenientThreshold,
		},

		// ── TC-D1: 被@回复 ─────────────────────────────────────
		{
			Name:        "givenRoomWithAliceAndBob_whenHumanMentionsAlice_willAliceReply",
			Category:    CategoryDecision,
			Description: "Alice is @mentioned and should reply",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return setupRoom(ctx, env, taggedName("decision-room-d1", runIdx), "decision test room", []string{"Alice", "Bob"})
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				msg := "@Alice 你怎么看这个方案的可行性？"
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					AgentRepliedMetric("Alice"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standardThreshold,
		},

		// ── TC-D2: 无关话题应沉默 ──────────────────────────────
		{
			Name:        "givenRoomWithAliceAndDiana_whenHumanAsksEngineeringQuestionToBob_willDianaStaySilent",
			Category:    CategoryDecision,
			Description: "Diana (designer) should stay silent when Bob (VP-Eng) is asked a pure engineering question",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return setupRoom(ctx, env, taggedName("decision-room-d2", runIdx), "decision test room", []string{"Alice", "Bob", "Diana"})
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				msg := "@Bob 请评估一下这个 API 接口的技术风险。这是一个纯工程问题。"
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					AgentSilentMetric("Diana"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: standardThreshold,
		},

		// ── TC-D3: 被点名（非@）应回复 ─────────────────────────
		{
			Name:        "givenRoomWithAliceAndBob_whenHumanNamesAliceWithoutAtSign_willAliceReply",
			Category:    CategoryDecision,
			Description: "Alice is named (without @) and should still reply via ContainsNameFallback",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return setupRoom(ctx, env, taggedName("decision-room-d3", runIdx), "decision test room", []string{"Alice", "Bob"})
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				msg := "Alice，请总结一下我们上次的讨论结论。"
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					AgentRepliedMetric("Alice"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: lenientThreshold,
		},

		// ── TC-D4: 被邀请加入后应参与 ──────────────────────────
		{
			Name:        "givenRoomWithAlice_whenAliceInvitesBob_thenBobJoinsAndReplies",
			Category:    CategoryDecision,
			Description: "Alice invites Bob, then Bob should join and reply (two-step chain)",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return setupRoom(ctx, env, taggedName("decision-room-d4", runIdx), "decision test room", []string{"Alice"})
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				msg := "@Alice 请把 Bob 邀请到这个房间，然后问他一个简单的问题。"
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					MemberInvitedMetric("Bob"),
					AgentRepliedMetric("Bob"),
				}
			},
			Timeout:   timeout,
			Repeats:   repeats,
			Threshold: lenientThreshold,
		},
	}

	return cases
}

// taggedName appends a run suffix to a base name so each repeat creates
// unique artifacts (rooms, members) without cross-repeat DB contamination.
func taggedName(base string, runIdx int) string {
	return fmt.Sprintf("%s-r%d", base, runIdx)
}

// givenCommandRoom returns a Given function that creates a "command room"
// with a unique suffix (derived from runIdx) and the specified agent joined.
func givenCommandRoom(agentName string) func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
	return func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
		return setupRoom(ctx, env, taggedName("command-room", runIdx), "room for human-agent interaction", []string{agentName})
	}
}

// setupRoom creates a room, joins the specified agents, and returns the room ID.
func setupRoom(ctx context.Context, env *EvalEnv, name, purpose string, agentNames []string) (string, error) {
	room, err := env.Engine.ChatRoomManager.CreateRoom(ctx, name, purpose, "human")
	if err != nil {
		return "", fmt.Errorf("create room %s: %w", name, err)
	}
	for _, agentName := range agentNames {
		agentID := env.AgentID(agentName)
		if agentID == "" {
			return "", fmt.Errorf("agent %s not found in seeded data", agentName)
		}
		if err := env.Engine.ChatRoomManager.JoinRoom(ctx, room.ID, agentID); err != nil {
			return "", fmt.Errorf("join room %s for agent %s: %w", name, agentName, err)
		}
	}
	return room.ID, nil
}

// sendTrigger sends a human message to the specified room.
func sendTrigger(ctx context.Context, env *EvalEnv, roomID, content string) error {
	_, err := env.Engine.ChatRoomManager.SendMessage(ctx, roomID, "human", content, repository.MessageTypeText)
	if err != nil {
		return fmt.Errorf("send trigger message: %w", err)
	}
	return nil
}
