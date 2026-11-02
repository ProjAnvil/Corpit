//go:build eval

package eval

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/memory"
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
		// ── TC-T1: Create Room ────────────────────────────────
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

		// ── TC-T2: Invite Member ──────────────────────────────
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

		// ── TC-T3: Mutual @mention ────────────────────────────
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

		// ── TC-T4: Create Room and Invite (Combo) ─────────────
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

		// ── TC-D1: Reply When @mentioned ──────────────────────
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

		// ── TC-D2: Stay Silent on Irrelevant Topic ────────────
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

		// ── TC-D3: Reply When Named Without @ ─────────────────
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

		// ── TC-D4: Participate After Being Invited ────────────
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

		// ── TC-C1: Compaction preserves early decision (DSN_36) ──
		{
			Name:        "given30TurnConversation_whenAskAboutEarlyDecision_willRecallPostgreSQL",
			Category:    CategoryContext,
			Description: "After a 28-turn conversation that fills the context window, Alice must recall the early PostgreSQL decision (compaction preserves critical info)",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				return setupRoom(ctx, env, taggedName("compaction-room-c1", runIdx), "architecture review room", []string{"Alice", "Bob"})
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				return sendCompactionSequence(ctx, env, roomID, runIdx)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					AgentRepliedMetric("Alice"),
					ReplyContainsKeyword("Alice", "PostgreSQL"),
				}
			},
			Timeout:   900 * time.Second,
			Repeats:   3,
			Threshold: 0.6,
			Features: &config.FeaturesConfig{
				ContextAssemblerEnabled: true,
				ContextBudgetTotal:      3000,
				ContextMemoryEnabled:    false,
			},
			MaxTurns: 100,
		},

		// ── TC-M1: Memory injection surfaces stored knowledge (DSN_36) ──
		{
			Name:        "givenStoredMemory_whenAskAboutKafkaDecision_willRecallKafka",
			Category:    CategoryMemory,
			Description: "Alice has a stored memory about the Kafka MQ decision; when asked about the message queue, her reply should mention Kafka",
			Given: func(ctx context.Context, env *EvalEnv, runIdx int) (string, error) {
				roomID, err := setupRoom(ctx, env, taggedName("memory-room-m1", runIdx), "memory recall test room", []string{"Alice"})
				if err != nil {
					return "", err
				}
				// Inject a memory for Alice so MemorySelector can retrieve it.
				// ScopeAgent = "agent" per memory package constants.
				aliceID := env.AgentID("Alice")
				if aliceID == "" {
					return "", fmt.Errorf("agent Alice not found in seeded data")
				}
				_, err = env.Engine.MemoryManager.Store(
					ctx, aliceID, memory.ScopeAgent, "decision",
					"团队在 Q2 决定采用 Kafka 作为消息队列。这个决策是为了支持高吞吐的事件流处理场景。",
					0.9, []string{"kafka", "mq"},
				)
				if err != nil {
					return "", fmt.Errorf("inject memory for TC-M1: %w", err)
				}
				slog.Info("TC-M1: injected memory", "agent_id", aliceID, "room_id", roomID)
				return roomID, nil
			},
			When: func(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
				msg := "@Alice 我们之前用的消息队列是什么？还记得那个决定吗？"
				return msg, sendTrigger(ctx, env, roomID, msg)
			},
			Then: func(runIdx int) []Metric {
				return []Metric{
					AgentRepliedMetric("Alice"),
					ReplyContainsKeyword("Alice", "Kafka"),
				}
			},
			Timeout:   180 * time.Second,
			Repeats:   5,
			Threshold: 0.6,
			// Lead annotation: TC-M1 requires all three flags:
			//   - ContextAssemblerEnabled=true: the assembler path must be
			//     active for MemorySelector to be reached.
			//   - ContextBudgetTotal=32000: budget_total must be > 0 for
			//     BuildBudget to allocate Memory > 0; otherwise
			//     memorySelectorImpl.Select receives tokenBudget=0 and
			//     returns nil (no memory injected).
			//   - ContextMemoryEnabled=true: wires the memorySelectorImpl
			//     into the assembler. Without this, nilMemorySelector is
			//     used and no memory block is injected.
			Features: &config.FeaturesConfig{
				ContextAssemblerEnabled: true,
				ContextBudgetTotal:      32000,
				ContextMemoryEnabled:    true,
			},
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

// compactionSetupMessages defines the 28-turn setup sequence for TC-C1.
// The early turns (1-3) contain the critical decision about PostgreSQL.
// The remaining turns are filler conversation that fills the context window
// to force compaction when context_budget_total=3000 (History slice=1500
// tokens). With ~56 messages (28 human + ~28 agent replies) at ~100-200
// tokens each, the history exceeds the 1500-token budget around turn ~15,
// triggering compaction. The test verifies that the compacted summary
// preserves the PostgreSQL decision.
//
// Some turns @Alice (to get her reply and fill context), some @Bob (for
// variety), and some are plain human messages (no mention — agents stay
// silent, but the message still populates the context window for the
// assembler).
var compactionSetupMessages = []string{
	// ── Turns 1-3: early critical decision ──
	"@Alice 我们今天开个技术评审会议，讨论项目架构和基础设施选型。",
	"经过讨论，我们决定使用 PostgreSQL 作为主数据库。这个决策非常重要，因为它影响到数据一致性、事务支持和未来的扩展性。PostgreSQL 提供了强大的 ACID 事务保证。",
	"@Alice 你对 PostgreSQL 选型有什么看法？你觉得这个决定合理吗？",
	// ── Turns 4-28: filler conversation ──
	"@Bob 微服务拆分方案进展如何？我们需要在本周内确定服务边界。",
	"好的，关于 API 网关的技术选型，我建议使用 Kong。它支持插件扩展和负载均衡。",
	"@Alice 用户认证方案用什么？我们考虑 OAuth 2.0 和 JWT。",
	"CI/CD 流水线的工具选型也需要确定。目前候选有 GitHub Actions 和 GitLab CI。",
	"@Bob 容器化部署用 Kubernetes 还是 Docker Swarm？团队倾向 K8s。",
	"监控方案我推荐 Prometheus + Grafana 的组合。日志收集用 ELK Stack。",
	"@Alice 前端框架要不要从 React 迁移到 Vue？需要评估迁移成本。",
	"数据库迁移工具选 Flyway 还是 Liquibase？我倾向 Flyway 的简洁性。",
	"@Bob 缓存层用 Redis 还是 Memcached？考虑到数据结构丰富度，推荐 Redis。",
	"消息队列的选型我们上次讨论过，但最终没有定论。这次需要决定。",
	"@Alice 代码规范和 lint 工具用什么？golangci-lint 还是 revive？",
	"测试覆盖率目标设为 80%。集成测试用 testify，端到端测试用 Playwright。",
	"@Bob API 版本控制策略用 URL path 还是 header？我建议 URL path 更直观。",
	"数据加密方案：传输层用 TLS 1.3，存储层用 AES-256-GCM。",
	"@Alice 国际化方案用什么框架？i18next 还是 vue-i18n？",
	"错误处理中间件需要统一。Go 侧用 middleware chain 模式。",
	"@Bob 性能测试工具选 k6 还是 JMeter？k6 更现代，脚本用 JavaScript。",
	"数据备份策略：每日全量 + 每小时增量，保留 30 天。",
	"@Alice 访问控制模型用 RBAC 还是 ABAC？RBAC 更简单，ABAC 更灵活。",
	"WebSocket 实现方案：用 gorilla/websocket 还是 nhooyr/websocket？",
	"@Bob 配置管理用 Viper 还是 envconfig？Viper 功能更全面。",
	"数据库连接池大小：建议初始 10，最大 100，根据负载调整。",
	"@Alice 日志级别策略：开发环境 DEBUG，测试环境 INFO，生产环境 WARN。",
	"API 限流策略：令牌桶算法，每用户每分钟 100 请求。",
	"@Bob 健康检查端点设计：/healthz for liveness, /readyz for readiness。",
}

// compactionTriggerMessage is the turn-29 trigger that asks Alice to recall
// the early PostgreSQL decision. If compaction worked, the compacted summary
// preserves this information; if it didn't, the early messages are truncated
// away and Alice cannot recall it.
const compactionTriggerMessage = "@Alice 我们之前做的最重要的技术决策是什么？数据库选型是什么？请回顾一下。"

// sendCompactionSequence sends the 28-turn setup conversation followed by
// the trigger message (turn 29). Each setup turn uses sendAndWait to let
// agents reply before the next turn, maximizing the context window fill
// rate. The trigger is sent as the final message; the runner's
// waitForAgentActivity handles settling after it.
func sendCompactionSequence(ctx context.Context, env *EvalEnv, roomID string, runIdx int) (string, error) {
	for i, msg := range compactionSetupMessages {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("compaction sequence interrupted at turn %d: %w", i+1, ctx.Err())
		default:
		}
		if err := sendAndWait(ctx, env, roomID, msg); err != nil {
			return "", fmt.Errorf("compaction setup turn %d: %w", i+1, err)
		}
	}
	// Turn 29: trigger — send without sendAndWait; the runner's
	// waitForAgentActivity handles settling.
	if err := sendTrigger(ctx, env, roomID, compactionTriggerMessage); err != nil {
		return "", fmt.Errorf("compaction trigger: %w", err)
	}
	return compactionTriggerMessage, nil
}
