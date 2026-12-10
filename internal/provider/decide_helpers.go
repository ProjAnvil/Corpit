package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
)

// The decide stage is a single decision-only, no-tools model call. It is
// deliberately NOT a state graph: Corpit owns prompt assembly and the
// answer stage runs on the woca engine's own graph through Session.Ask.
// Keeping the decision as a bare model call removes the last Corpit-owned
// graph while preserving the REPLY/SILENCE gate schedulers depend on.
//
// Degradation contract: an LLM error or unparseable output yields a SILENCE
// decision, never an error. The decide stage is auxiliary and must not fail
// the pipeline.

// runDecide executes the decide stage against the chat model. WoCAProvider
// is the only caller.
func runDecide(ctx context.Context, model language.ChatModel, dc *DecideContext) *ReplyDecision {
	if dc == nil {
		dc = &DecideContext{}
	}
	out, err := model.Invoke(ctx, []messages.Message{messages.Human(buildDecidePrompt(dc))})
	if err != nil {
		return &ReplyDecision{Reply: false, Reason: fmt.Sprintf("LLM error: %v", err)}
	}
	text := langChainMessageText(out)
	dec, err := parseReplyDecision(text)
	if err != nil {
		return &ReplyDecision{
			Reply:    false,
			Reason:   "JSON parse failure",
			Thinking: text,
		}
	}
	return dec
}

// decideJSON is the wire shape the decide prompt asks the model for. It is
// intentionally content-free: drafting is the answer stage's job.
type decideJSON struct {
	Thinking string `json:"thinking"`
	Action   string `json:"action"` // "REPLY" | "SILENCE"
	Reason   string `json:"reason"`
}

// parseReplyDecision parses the decide stage's LLM output into a
// ReplyDecision. It tries a direct JSON parse first, then tolerant
// extraction via ExtractAllJSONObjects (markdown fences, surrounding prose,
// braces inside string literals), preferring blocks that carry a known
// action. Returns ErrNoJSON when nothing parseable exists.
func parseReplyDecision(text string) (*ReplyDecision, error) {
	text = strings.TrimSpace(text)

	toDecision := func(d *decideJSON) *ReplyDecision {
		action := strings.ToUpper(strings.TrimSpace(d.Action))
		return &ReplyDecision{
			Reply:    action == "REPLY",
			Reason:   d.Reason,
			Thinking: d.Thinking,
		}
	}

	direct := &decideJSON{}
	if err := json.Unmarshal([]byte(text), direct); err == nil {
		return toDecision(direct), nil
	}

	var fallback *decideJSON
	var decided *decideJSON
	for _, block := range ExtractAllJSONObjects(text) {
		candidate := &decideJSON{}
		if err := json.Unmarshal([]byte(block), candidate); err != nil {
			continue
		}
		action := strings.ToUpper(strings.TrimSpace(candidate.Action))
		if action == "REPLY" || action == "SILENCE" {
			decided = candidate
		} else if fallback == nil {
			fallback = candidate
		}
	}
	if decided != nil {
		return toDecision(decided), nil
	}
	if fallback != nil {
		return toDecision(fallback), nil
	}
	return nil, ErrNoJSON
}

// buildDecidePrompt assembles the decision-only Chinese prompt. It is
// adapted from the legacy InnerMonologue.buildPrompt (same inputs via
// DecideContext) with the content-drafting instruction removed — the model
// only judges whether to reply; the answer stage writes the actual reply.
func buildDecidePrompt(dc *DecideContext) string {
	var sb strings.Builder

	sb.WriteString("=== 最近群聊上下文 (最近消息) ===\n")
	for _, m := range dc.ContextMessages {
		sb.WriteString(m)
		sb.WriteString("\n")
	}

	if dc.TopicSummary != "" {
		sb.WriteString(fmt.Sprintf("\n=== 当前话题 ===\n%s\n", dc.TopicSummary))
	}

	sb.WriteString("\n=== 发送者画像 ===\n")
	sb.WriteString(fmt.Sprintf("姓名: %s, 角色: %s\n", dc.SenderName, dc.SenderRole))
	sb.WriteString(fmt.Sprintf("与你的关系强度: %.2f\n", dc.GraphScore))

	if len(dc.Memories) > 0 {
		sb.WriteString("\n=== 相关记忆 ===\n")
		for _, m := range dc.Memories {
			sb.WriteString(fmt.Sprintf("- %s\n", m))
		}
	}

	sb.WriteString(fmt.Sprintf("\n=== 新消息 ===\n[%s]: %s\n", dc.SenderName, dc.TriggerMessage))

	sb.WriteString("\n=== 你的身份 ===\n")
	sb.WriteString(fmt.Sprintf("你是 %s, %s", dc.AgentName, dc.AgentRole))
	if dc.Persona != "" {
		sb.WriteString(fmt.Sprintf(", 人设: %s", dc.Persona))
	}

	sb.WriteString("\n\n=== 你的内心独白 ===\n")
	sb.WriteString("请用第一人称思考，判断是否要回复这条消息。只需要做决定，不要撰写回复内容。输出 JSON:\n")
	sb.WriteString(`{"thinking":"你的思考过程...","action":"REPLY或SILENCE","reason":"简短原因"}`)

	return sb.String()
}

// langChainMessageText extracts the text payload of a model response,
// preferring the flat Content and falling back to text content blocks (some
// partners populate only ContentBlocks).
func langChainMessageText(m messages.Message) string {
	if m.Content != "" {
		return m.Content
	}
	var sb strings.Builder
	for _, block := range m.ContentBlocks {
		switch b := block.(type) {
		case messages.TextBlock:
			sb.WriteString(b.Text)
		case messages.PlainTextBlock:
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}
