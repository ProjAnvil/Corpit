package decision

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Field truncation budgets (runes). Decision models degrade with context
// bloat (tev1 effective context ~2,000 tokens — Ollama model notes), so the
// state is curated: identity, the trigger, and a sliver of room context.
const (
	maxMessageRunes  = 500
	maxPersonaRunes  = 200
	maxTopicRunes    = 100
	maxContextItems  = 3
	maxContextRunes  = 100
	maxIdentityRunes = 80
)

// Request is the curated input the engine judges. All fields are
// best-effort; the scheduler populates what it has at hand.
type Request struct {
	AgentName     string
	AgentRole     string
	Persona       string
	SenderName    string
	SenderRole    string
	Message       string   // the triggering message content
	TopicSummary  string   // current room topic, if a tracker exists
	GraphScore    float64  // social-graph relation score sender→agent
	RecentContext []string // latest room messages, oldest first
}

// BuildState renders the Chinese state template measured in the DSN_44 spike
// (tev1:0.8b distinguished relevant 0.97 / borderline 0.37 / irrelevant 0.14).
func BuildState(req *Request) string {
	var sb strings.Builder

	sb.WriteString("群聊新消息。")
	fmt.Fprintf(&sb, "发送者: %s", identity(req.SenderName, req.SenderRole))
	sb.WriteString("。\n")
	fmt.Fprintf(&sb, "消息: %q\n", truncate(req.Message, maxMessageRunes))

	fmt.Fprintf(&sb, "你的身份: %s", identity(req.AgentName, req.AgentRole))
	if p := truncate(strings.TrimSpace(req.Persona), maxPersonaRunes); p != "" {
		fmt.Fprintf(&sb, "。%s", p)
	}
	sb.WriteString("。\n")

	fmt.Fprintf(&sb, "与发送者关系强度: %.2f。\n", req.GraphScore)
	if t := truncate(strings.TrimSpace(req.TopicSummary), maxTopicRunes); t != "" {
		fmt.Fprintf(&sb, "当前话题: %s。\n", t)
	}

	if n := len(req.RecentContext); n > 0 {
		sb.WriteString("最近消息:")
		start := n - min(n, maxContextItems)
		for _, line := range req.RecentContext[start:] {
			fmt.Fprintf(&sb, " %s", truncate(strings.TrimSpace(line), maxContextRunes))
		}
		sb.WriteString("。\n")
	}

	return sb.String()
}

// replyQuestion is the single noul question asked on every Decide call.
const replyQuestion = "这条消息是否与你的职责/专长直接相关，你应该参与回复？"

func identity(name, role string) string {
	name = truncate(strings.TrimSpace(name), maxIdentityRunes)
	role = truncate(strings.TrimSpace(role), maxIdentityRunes)
	switch {
	case name != "" && role != "":
		return name + "（" + role + "）"
	case name != "":
		return name
	case role != "":
		return role
	default:
		return "未知"
	}
}

// truncate clips s to at most limit runes (CJK-safe), appending an ellipsis
// when clipping occurred.
func truncate(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	runes := []rune(s)
	return string(runes[:limit]) + "…"
}
