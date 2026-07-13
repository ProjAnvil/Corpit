package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// MonologueInput holds all context needed for the inner monologue deliberation.
type MonologueInput struct {
	Agent         *Profile
	Message       *repository.Message
	ContextMsgs   []*repository.Message
	GraphScore    float64
	EpisodicHits  []memory.SearchResult // episodic memory hits (L3)
	SemanticHits  []memory.SearchResult // semantic memory hits (L4)
	WorkingMemory *WorkingMemory
	TopicSummary  string
	SenderName    string
	SenderRole    string
}

// MonologueResult holds the structured output of the inner monologue.
type MonologueResult struct {
	Thinking string `json:"thinking"`
	Action   string `json:"action"` // "REPLY" | "SILENCE"
	Reason   string `json:"reason"`
	Content  string `json:"content"` // reply content if Action == "REPLY"
}

// InnerMonologue handles the CONSIDER-zone deliberation via LLM self-reasoning.
type InnerMonologue struct {
	prov   provider.AIProvider
	memMgr *memory.Manager
	logger *slog.Logger
}

// NewInnerMonologue creates a new InnerMonologue.
func NewInnerMonologue(prov provider.AIProvider, memMgr *memory.Manager, logger *slog.Logger) *InnerMonologue {
	if logger == nil {
		logger = slog.With("component", "inner_monologue")
	}
	return &InnerMonologue{
		prov:   prov,
		memMgr: memMgr,
		logger: logger,
	}
}

// Deliberate executes the inner monologue prompt and returns a structured decision.
func (im *InnerMonologue) Deliberate(ctx context.Context, input *MonologueInput) (*MonologueResult, error) {
	prompt := im.buildPrompt(input)

	msgs, err := im.prov.QuerySync(ctx, prompt, nil)
	if err != nil {
		return &MonologueResult{
			Action: "SILENCE",
			Reason: fmt.Sprintf("LLM error: %v", err),
		}, nil
	}

	// Extract text from response
	var text string
	for _, msg := range msgs {
		for _, block := range msg.Content {
			if block.Type == provider.ContentText {
				text += block.Text
			}
		}
	}

	result, err := parseMonologueResult(text)
	if err != nil {
		im.logger.Warn("failed to parse monologue JSON, falling back to SILENCE",
			"error", err, "raw", text)
		return &MonologueResult{
			Action:   "SILENCE",
			Reason:   "JSON parse failure",
			Thinking: text,
		}, nil
	}

	return result, nil
}

// RetrieveMemories uses the memory manager to retrieve episodic and semantic memories
// relevant to the message and sender.
func (im *InnerMonologue) RetrieveMemories(ctx context.Context, agentID, senderName, msgContent string) (episodic, semantic []memory.SearchResult, err error) {
	if im.memMgr == nil {
		return nil, nil, nil
	}

	// Episodic: search for interactions with this sender
	episodic, err = im.memMgr.Search(ctx, agentID, memory.ScopeAgent, "interaction with "+senderName, 5)
	if err != nil {
		im.logger.Warn("failed to retrieve episodic memories", "error", err)
		episodic = nil
		err = nil
	}

	// Semantic: search by message content for relevant knowledge
	semantic, err = im.memMgr.Search(ctx, agentID, memory.ScopeAgent, msgContent, 5)
	if err != nil {
		im.logger.Warn("failed to retrieve semantic memories", "error", err)
		semantic = nil
		err = nil
	}

	return episodic, semantic, nil
}

func (im *InnerMonologue) buildPrompt(input *MonologueInput) string {
	var sb strings.Builder

	// Context messages
	sb.WriteString("=== 最近群聊上下文 (最近消息) ===\n")
	for _, m := range input.ContextMsgs {
		sb.WriteString(fmt.Sprintf("[%s] %s: %s\n",
			m.CreatedAt.Format("15:04:05"), m.SenderID, m.Content))
	}

	// Current topic
	if input.TopicSummary != "" {
		sb.WriteString(fmt.Sprintf("\n=== 当前话题 ===\n%s\n", input.TopicSummary))
	}

	// Sender info
	sb.WriteString(fmt.Sprintf("\n=== 发送者画像 ===\n"))
	sb.WriteString(fmt.Sprintf("姓名: %s, 角色: %s\n", input.SenderName, input.SenderRole))
	sb.WriteString(fmt.Sprintf("与你的关系强度: %.2f\n", input.GraphScore))

	// Episodic memories (L3)
	if len(input.EpisodicHits) > 0 {
		sb.WriteString("\n=== 与此人的历史互动（情节记忆）===\n")
		for _, hit := range input.EpisodicHits {
			sb.WriteString(fmt.Sprintf("- [%s] %s\n", hit.Category, hit.Content))
		}
	}

	// Semantic memories (L4)
	if len(input.SemanticHits) > 0 {
		sb.WriteString("\n=== 相关知识（语义记忆）===\n")
		for _, hit := range input.SemanticHits {
			sb.WriteString(fmt.Sprintf("- [%s] %s\n", hit.Category, hit.Content))
		}
	}

	// New message
	sb.WriteString(fmt.Sprintf("\n=== 新消息 ===\n[%s] %s: %s\n",
		input.Message.CreatedAt.Format("15:04:05"),
		input.SenderName,
		input.Message.Content))

	// Self-identity
	sb.WriteString(fmt.Sprintf("\n=== 你的身份 ===\n"))
	sb.WriteString(fmt.Sprintf("你是 %s, %s", input.Agent.Name, input.Agent.Role))
	if input.Agent.Personality.Persona != "" {
		sb.WriteString(fmt.Sprintf(", 人设: %s", input.Agent.Personality.Persona))
	}

	sb.WriteString("\n\n=== 你的内心独白 ===\n")
	sb.WriteString("请用第一人称思考，判断是否要回复这条消息。输出 JSON:\n")
	sb.WriteString(`{"thinking":"你的思考过程...","action":"REPLY或SILENCE","reason":"简短原因","content":"如果REPLY则写回复内容，SILENCE则留空"}`)

	return sb.String()
}

// parseMonologueResult parses the LLM response into a MonologueResult.
// It tries direct JSON parse first, then tolerant extraction via
// extractAllJSONObjects (which strips markdown fences and brace-matches
// objects while ignoring braces inside string literals), then falls back to
// SILENCE. When multiple valid JSON blocks exist (e.g. agent self-corrects
// after a failed tool attempt), all REPLY contents are concatenated so the
// user sees the full conversation flow including intermediate and final
// responses.
func parseMonologueResult(text string) (*MonologueResult, error) {
	text = strings.TrimSpace(text)

	// Try direct parse (single JSON object — common fast path)
	result := &MonologueResult{}
	if err := json.Unmarshal([]byte(text), result); err == nil {
		return normalizeResult(result), nil
	}

	// Collect ALL valid JSON blocks from the response using brace-matching
	// extraction. This tolerates markdown code fences, extra prose around the
	// JSON, and braces appearing inside string literals (e.g. code snippets
	// the agent embedded in its content/reason fields).
	blocks := extractAllJSONObjects(text)
	var actionResults []*MonologueResult
	var otherResults []*MonologueResult
	for _, b := range blocks {
		candidate := &MonologueResult{}
		if err := json.Unmarshal([]byte(b), candidate); err != nil {
			continue
		}
		normalized := normalizeResult(candidate)
		if candidate.Action == "REPLY" || candidate.Action == "SILENCE" {
			actionResults = append(actionResults, normalized)
		} else {
			otherResults = append(otherResults, normalized)
		}
	}
	// Prefer monologue-shaped blocks (carrying a known action); fall back to
	// any parseable JSON object so we still surface something useful.
	validResults := actionResults
	if len(validResults) == 0 {
		validResults = otherResults
	}

	if len(validResults) == 0 {
		return nil, errNoJSON
	}

	// Single result — return as-is
	if len(validResults) == 1 {
		return validResults[0], nil
	}

	// Multiple results — merge: concatenate all REPLY contents, use last action
	var contentParts []string
	var thinkingParts []string
	for _, r := range validResults {
		if r.Action == "REPLY" && r.Content != "" {
			contentParts = append(contentParts, r.Content)
		}
		if r.Thinking != "" {
			thinkingParts = append(thinkingParts, r.Thinking)
		}
	}
	last := validResults[len(validResults)-1]
	merged := &MonologueResult{
		Action:   last.Action,
		Reason:   last.Reason,
		Thinking: strings.Join(thinkingParts, "\n"),
	}
	if len(contentParts) > 0 {
		merged.Content = strings.Join(contentParts, "\n\n")
		// If we have REPLY content, the action should be REPLY
		// even if the last block was SILENCE (edge case: partial correction)
		if merged.Action == "SILENCE" && len(contentParts) > 0 {
			merged.Action = last.Action // respect final decision
		}
	}
	return merged, nil
}

func normalizeResult(r *MonologueResult) *MonologueResult {
	r.Action = strings.ToUpper(strings.TrimSpace(r.Action))
	if r.Action != "REPLY" && r.Action != "SILENCE" {
		r.Action = "SILENCE"
	}
	return r
}
