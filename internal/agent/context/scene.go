package ctxasm

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// SceneSpec parameterizes the differences between scheduler paths so that a
// single renderScene implementation can reproduce the output of every
// scheduler's buildContextPrompt / generateReply variant. See DSN §2.1
// (line-level analysis) and §2.4 (difference matrix).
//
// Field semantics are documented inline below; in particular:
//
//   - RoomType / Phase / OrchestrationMode are *content* fields rendered
//     verbatim into the output. An empty string suppresses the element.
//   - ResolveSenderNames / IncludeTimestamp are *style* toggles selecting
//     the message-list format.
//   - InstructionOverride is an escape hatch (P2 migration scaffolding).
type SceneSpec struct {
	// RoomType controls the conversation scene label and PASS instructions.
	//   "direct" → DM scene: "Do NOT use [PASS]"
	//   "group"  → group scene: full PASS instructions
	// Other values fall back to "group" behaviour.
	RoomType string

	// Phase is the current room phase (planning/execution/review). Empty
	// for schedulers that don't track phase. When non-empty and the room
	// is a group, rendered as "[Chat Room Conversation — Phase: {phase}]".
	Phase string

	// OrchestrationMode is the orchestration mode
	// (sequential/handoff/concurrent/groupchat). Empty for
	// non-orchestration schedulers. When non-empty, rendered as an extra
	// "[Orchestration Mode: {mode}]" header line and selects a
	// mode-specific instruction footer (see modeInstruction).
	OrchestrationMode string

	// ResolveSenderNames controls whether senderID is resolved to the
	// agent's display name via AgentResolver before formatting.
	//   true  → RoomScheduler / EventDrivenScheduler behaviour.
	//   false → AutoChat / Orchestration behaviour (raw senderID).
	ResolveSenderNames bool

	// IncludeTimestamp controls whether messages are prefixed with a
	// "[HH:MM]" timestamp. AutoChat and Orchestration set this; the room
	// and event schedulers do not.
	IncludeTimestamp bool

	// IncludeRoomPurpose controls whether the "[Room Purpose: ...]" header
	// line is rendered when room.Purpose is non-empty. Most schedulers
	// (Room/EventDriven/AutoChat group/Orchestration) print it; the DM
	// variants of AutoChat (generateDirectReply / generateDirectReplyStream)
	// suppress it. Default false — callers that want the legacy behaviour
	// must set this explicitly to true.
	//
	// This dimension exists because the DM and group paths of different
	// schedulers diverge on this single line (see DSN §2.1.4 vs §2.1.1);
	// SceneSpec captures the difference as data rather than as a separate
	// render function.
	IncludeRoomPurpose bool

	// InstructionOverride replaces the auto-generated instruction footer.
	// When empty, the footer is derived from RoomType + OrchestrationMode.
	// When set, it is appended verbatim after a "\n\n" separator.
	//
	// This is the P2 escape hatch: schedulers can supply their current
	// instruction text verbatim and migrate to the auto-generated form
	// incrementally.
	InstructionOverride string
}

// Scene room-type constants. Using string constants instead of defining a
// new enum type keeps SceneSpec serialisable and matches the stringly-typed
// OrchestrationMode field.
const (
	// RoomTypeDirect marks a 1-on-1 direct message room.
	RoomTypeDirect = "direct"
	// RoomTypeGroup marks a multi-agent group chat room.
	RoomTypeGroup = "group"
)

// Orchestration mode constants — mirror engine.ChatOrchestrationMode values
// (see orchestration.go). Reproduced here as plain strings so this package
// has no dependency on internal/engine (which would be a cycle, since
// engine will import this package during step 1.3).
const (
	ModeSequential  = "sequential"
	ModeHandoff     = "handoff"
	ModeConcurrent  = "concurrent"
	ModeGroupChat   = "groupchat"
	// ModeFreeform is the empty/non-orchestrated sentinel — mirrors the
	// default OrchestrationMode value used by non-orchestration schedulers.
	ModeFreeform = ""
)

// SenderResolver looks up an agent's display name for a given senderID.
// Implemented by AgentResolver in this package (wrapping AgentRepo).
//
// The contract intentionally returns just (name, ok): callers fall back to
// the raw senderID when ok=false. This keeps the rendering path mockable
// without depending on repository.AgentRepo directly during tests.
type SenderResolver interface {
	// ResolveSenderName returns the display name for senderID and true if
	// found. The ok=false path lets the caller render a sensible fallback
	// (raw senderID, or "Human (CEO/Observer)" for the magic human sender).
	ResolveSenderName(ctx context.Context, senderID string) (name string, ok bool)
}

// RenderOptions carries optional per-call overrides into renderScene. The
// zero value is always valid; callers set only the fields they need.
type RenderOptions struct {
	// Resolver is consulted when SceneSpec.ResolveSenderNames is true.
	// When nil, ResolveSenderNames is treated as false (raw senderID).
	Resolver SenderResolver

	// Now controls the timestamp reference for messages that do not carry
	// their own CreatedAt (none today, but the option is reserved). When
	// zero, time.Now() is used.
	Now time.Time

	// SummaryPrefix, when non-empty, is rendered before the message list
	// as a compacted-history block (see ConversationCompactor). Format:
	//
	//   "[Summary of earlier conversation]\n{summary}\n\n"
	//
	// Empty means no summary is prepended.
	SummaryPrefix string

	// MemoryBlock, when non-empty, is rendered after the message list and
	// before the instruction footer. Format:
	//
	//   "\n[Relevant memory]\n{memory}\n"
	//
	// Empty means no memory block is rendered.
	MemoryBlock string
}

// roomHeader renders the "[Current Room: ...]" and optional
// "[Room Purpose: ...]" block that every scheduler emits at the top of
// the prompt. Matches scheduler.go:567-571 / event_scheduler.go:843-848 /
// auto_chat_scheduler.go:772-777 / orchestration_scheduler.go:523-526
// byte-for-byte.
//
// The room name is interpolated with the literal-escaped-quote form
// `\"%s\"` (NOT Go's %q verb) because the legacy schedulers use %s with
// explicit quote characters. %q would additionally backslash-escape any
// embedded quotes in the name, diverging from the byte-equal contract
// required by step 1.3.
//
// The "[Room Purpose: ...]" line is gated by SceneSpec.IncludeRoomPurpose:
// most schedulers print it whenever room.Purpose is non-empty, but the DM
// variants of AutoChat (generateDirectReply / generateDirectReplyStream)
// suppress it (auto_chat_scheduler.go:802-805 emit only the room name line).
func roomHeader(scene SceneSpec, room *repository.ChatRoom) string {
	if room == nil {
		return ""
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Current Room: \"%s\" (ID: %s)]\n", room.Name, room.ID)
	if scene.IncludeRoomPurpose && room.Purpose != "" {
		fmt.Fprintf(&sb, "[Room Purpose: %s]\n", room.Purpose)
	}
	return sb.String()
}

// isDirect returns true when the scene is a 1-on-1 DM (RoomType == "direct"
// or, when SceneSpec.RoomType is empty, the room itself reports IsDirect).
func (s SceneSpec) isDirect(room *repository.ChatRoom) bool {
	switch s.RoomType {
	case RoomTypeDirect:
		return true
	case RoomTypeGroup:
		return false
	case "":
		// Fall back to the authoritative room data when the scheduler
		// didn't pin a RoomType. This is the common case — schedulers
		// leave RoomType empty and let the assembler derive it.
		return room != nil && room.IsDirect()
	default:
		return false
	}
}

// sceneLabel renders the bracketed conversation label that the
// RoomScheduler/EventDrivenScheduler/AutoChatScheduler-direct paths emit,
// or the "Recent conversation:" prefix that AutoChatScheduler-group and
// OrchestrationScheduler emit. Returns (label, prefix).
//
//   - label is the bracketed line(s) written before the messages (may be "").
//   - prefix replaces the label when non-empty (e.g. "Recent conversation:").
//
// The two return values are mutually exclusive — exactly one is non-empty.
func (s SceneSpec) sceneLabel(room *repository.ChatRoom) (label, prefix string) {
	// Orchestration always uses the "Recent conversation:" prefix.
	if s.OrchestrationMode != "" {
		return "", "Recent conversation:\n"
	}
	if s.isDirect(room) {
		// Every DM path (Room/Event/AutoChat-direct) uses the same label.
		return "[Direct Conversation]\n", ""
	}
	// Group paths diverge: AutoChat uses the prefix, Room/EventDriven
	// use the bracketed label.
	if s.IncludeTimestamp {
		return "", "Recent conversation:\n"
	}
	if s.Phase != "" {
		return fmt.Sprintf("[Chat Room Conversation — Phase: %s]\n", s.Phase), ""
	}
	return "[Chat Room Conversation]\n", ""
}

// formatMessage renders a single message according to SceneSpec style.
//
//   - ResolveSenderNames + !IncludeTimestamp (Room/EventDriven):
//     System → "[SYSTEM] {content}"
//     Other  → "[{senderName}] {content}"
//   - !ResolveSenderNames + IncludeTimestamp (AutoChat/Orchestration):
//     All    → "[{HH:MM}] {senderID}: {content}"
//
// Mixed configurations (ResolveSenderNames + IncludeTimestamp, etc.) are
// handled by preferring the timestamp format when IncludeTimestamp is set —
// this preserves the AutoChat/Orchestration message rendering verbatim.
func (s SceneSpec) formatMessage(ctx context.Context, msg *repository.Message, opts RenderOptions) string {
	if s.IncludeTimestamp {
		ts := msg.CreatedAt
		if ts.IsZero() {
			ts = opts.Now
		}
		return fmt.Sprintf("[%s] %s: %s\n", ts.Format("15:04"), msg.SenderID, msg.Content)
	}

	if msg.Type == repository.MessageTypeSystem {
		return fmt.Sprintf("[SYSTEM] %s\n", msg.Content)
	}

	sender := msg.SenderID
	if s.ResolveSenderNames && opts.Resolver != nil {
		if name, ok := opts.Resolver.ResolveSenderName(ctx, msg.SenderID); ok {
			sender = name
		} else if msg.SenderID == "human" {
			// Mirror scheduler.go:588-589: an unresolved "human"
			// sender gets the human-friendly label.
			sender = "Human (CEO/Observer)"
		}
	}
	return fmt.Sprintf("[%s] %s\n", sender, msg.Content)
}

// instructionFooter returns the trailing instruction block derived from
// SceneSpec.RoomType + OrchestrationMode, or InstructionOverride when set.
// The returned string includes any leading separator ("\n---\n" or "\n\n")
// so the caller can simply append it to the message-list buffer.
func (s SceneSpec) instructionFooter(room *repository.ChatRoom) string {
	if s.InstructionOverride != "" {
		return "\n" + s.InstructionOverride + "\n"
	}

	// Orchestration mode wins over the plain group/DM footer.
	if s.OrchestrationMode != "" {
		// OrchestrationScheduler style: leading "\n\n" + modeInstruction + "\n".
		return "\n" + s.modeInstruction() + "\n"
	}

	if s.isDirect(room) {
		// All DM paths use the same footer.
		return "\n---\n" +
			"This is a private 1-on-1 conversation. Respond directly and helpfully to every message. Do NOT use [PASS].\n"
	}

	if s.IncludeTimestamp {
		// AutoChat group style: trailing "\n\nRespond naturally...".
		return "\nRespond naturally to the conversation. Be concise.\n"
	}

	// RoomScheduler / EventDrivenScheduler group style.
	return "\n---\n" +
		"Respond to the conversation above as yourself. Keep your response focused and relevant.\n" +
		"If you have nothing new or meaningful to add — for example, the topic has been fully discussed, " +
		"a consensus has been reached, or your expertise is not relevant — respond with exactly: [PASS]\n" +
		"Do NOT repeat what others already said. Do NOT add filler like \"I agree\" unless you have a substantive point."
}

// modeInstruction mirrors OrchestrationScheduler.modeSpecificInstruction
// (orchestration_scheduler.go:539-551). Reproduced here to avoid importing
// internal/engine. Update both sites if the wording changes.
func (s SceneSpec) modeInstruction() string {
	switch s.OrchestrationMode {
	case ModeSequential:
		return "You are in a strict sequential turn chain (A→B→C). Speak directly to the topic. Do NOT use [PASS]."
	case ModeHandoff:
		return "You are in handoff mode. The current speaker holds the floor. To pass the floor, end your reply with '@name'. If you have nothing to add, briefly defer with '@<next>' instead of [PASS]."
	case ModeConcurrent:
		return "This is a concurrent round. All members speak in parallel. Provide your independent perspective. Do NOT use [PASS]."
	case ModeGroupChat:
		return "This is an orchestrated group chat. The orchestrator decides who speaks next."
	}
	return ""
}

// renderScene assembles the full per-turn prompt for one agent given a
// fully-populated SceneSpec, the room context, the (already compacted)
// message list, and optional RenderOptions.
//
// The output reproduces — to the byte — the format of every scheduler's
// buildContextPrompt / generateReply variant described in DSN §2.1, modulo
// the optional SummaryPrefix / MemoryBlock decorations which the legacy
// schedulers do not emit.
//
// The function is pure (no I/O) so it can be unit-tested without mocks.
// Sender name resolution (when SceneSpec.ResolveSenderNames is true)
// requires opts.Resolver to be supplied; without it the renderer falls
// back to raw senderIDs.
func renderScene(ctx context.Context, scene SceneSpec, room *repository.ChatRoom, msgs []*repository.Message, opts RenderOptions) string {
	var sb strings.Builder

	// 1. Room header (every scheduler emits this when room info is available).
	if hdr := roomHeader(scene, room); hdr != "" {
		sb.WriteString(hdr)
	}

	// 2. Orchestration mode header (only when OrchestrationMode is set).
	if scene.OrchestrationMode != "" {
		fmt.Fprintf(&sb, "[Orchestration Mode: %s]\n", scene.OrchestrationMode)
	}

	// 3. Scene label or "Recent conversation:" prefix, preceded by a blank
	// line. The blank line is emitted unconditionally when room info was
	// present (matching scheduler.go:571) and also when there was no room
	// info but we still need separation before the label.
	if room != nil {
		sb.WriteString("\n")
	}
	label, prefix := scene.sceneLabel(room)
	if label != "" {
		sb.WriteString(label)
		sb.WriteString("\n")
	} else if prefix != "" {
		// AutoChat/Orchestration style: no blank line between prefix and
		// messages, but we still need the leading blank line that
		// separates the room header from "Recent conversation:".
		sb.WriteString(prefix)
	}

	// 4. Optional summary of compacted earlier conversation. Placed
	// *before* the raw message list so the LLM reads summary → recent.
	if opts.SummaryPrefix != "" {
		sb.WriteString("[Summary of earlier conversation]\n")
		sb.WriteString(opts.SummaryPrefix)
		sb.WriteString("\n\n")
	}

	// 5. Message list.
	for _, msg := range msgs {
		sb.WriteString(scene.formatMessage(ctx, msg, opts))
	}

	// 6. Optional memory block (per-turn memory injection).
	if opts.MemoryBlock != "" {
		sb.WriteString("\n[Relevant memory]\n")
		sb.WriteString(opts.MemoryBlock)
		sb.WriteString("\n")
	}

	// 7. Instruction footer (or override).
	sb.WriteString(scene.instructionFooter(room))

	return sb.String()
}
