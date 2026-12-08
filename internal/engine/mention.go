// Package engine
package engine

import (
	"context"
	"regexp"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
)

// FilterRoomMembers drops mention matches whose agent is not an active member
// of roomID. ExtractMentions resolves against the whole registry, which also
// contains agents from other rooms and agents that were fired but never
// unregistered. Every scheduler must filter before dispatching a turn or
// publishing a mention event. A failed membership lookup denies all matches.
func FilterRoomMembers(ctx context.Context, matches []MentionMatch, roomID string, roomMgr RoomManager) []MentionMatch {
	if len(matches) == 0 || roomMgr == nil {
		return matches
	}
	members, err := roomMgr.ListMembers(ctx, roomID)
	if err != nil {
		return nil
	}
	present := make(map[string]bool, len(members))
	for _, m := range members {
		present[m.AgentID] = true
	}
	out := make([]MentionMatch, 0, len(matches))
	for _, mm := range matches {
		if present[mm.AgentID] {
			out = append(out, mm)
		}
	}
	return out
}

// MentionMatch holds a resolved @mention.
type MentionMatch struct {
	AgentID   string
	MatchedBy string // "agent_id_literal" | "full_name" | "alias" | "first_name"
}

// mentionTokenRe captures the bare token after an @ sign. It accepts word
// characters plus "." and "-" so ULID-shaped agent IDs (e.g. "01J…") and
// dotted/dashed handles resolve correctly.
var mentionTokenRe = regexp.MustCompile(`@(\w[\w.\-]*)`)

// firstNameToken returns the leading whitespace-delimited token of a full
// name. Returns "" for an empty/whitespace name so the first-name layer
// never fires on garbage input.
func firstNameToken(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if idx := strings.IndexAny(name, " \t\n"); idx > 0 {
		return name[:idx]
	}
	return name
}

// ExtractMentions parses @-prefixed tokens from content and resolves them
// against the registry. Resolution order per token (first match wins; no
// cross-layer fallback to avoid false positives):
//
//  1. @{agent_id} literal — exact match on Profile.ID
//  2. @{full_name}       — case-insensitive match on Profile.Name
//  3. @{alias}           — case-insensitive match on Profile.Aliases;
//     must resolve uniquely across the corp (multi-match → not mentioned)
//  4. @{first_name}      — case-insensitive match on the first token of
//     Profile.Name; ONLY triggers when that first name resolves uniquely
//     across the corp. Multi-match → not mentioned (sender must be more
//     specific).
//
// The first-name layer (4) is suppressed entirely when any layer-1 or
// layer-2 hit occurs anywhere in the same message — this prevents
// "Bob Smith is wrong" from firing "Bob Wu" via first-name.
//
// The function is pure: it does not touch shared state and is safe to
// call concurrently. Callers own any side-effects (e.g. publishing
// EventAgentMentioned).
//
// Returns nil when registry is nil, empty, or no token resolves.
func ExtractMentions(content string, registry *AgentRegistry) []MentionMatch {
	if registry == nil {
		return nil
	}
	agents := registry.List()
	if len(agents) == 0 {
		return nil
	}

	tokens := mentionTokenRe.FindAllStringSubmatch(content, -1)
	if len(tokens) == 0 {
		return nil
	}

	matched := make(map[string]bool, len(agents))
	var results []MentionMatch
	var firstNameCandidates []string
	hiFiHit := false // any layer-1 or layer-2 hit in this message

	for _, m := range tokens {
		token := m[1]

		// Layer 1: agent_id literal (exact).
		if rt, ok := lookupAgentByID(agents, token); ok {
			hiFiHit = true
			if !matched[rt.Profile.ID] {
				results = append(results, MentionMatch{
					AgentID:   rt.Profile.ID,
					MatchedBy: "agent_id_literal",
				})
				matched[rt.Profile.ID] = true
			}
			continue
		}

		// Layer 2: full_name (case-insensitive).
		if rt, ok := lookupAgentByName(agents, token); ok {
			hiFiHit = true
			if !matched[rt.Profile.ID] {
				results = append(results, MentionMatch{
					AgentID:   rt.Profile.ID,
					MatchedBy: "full_name",
				})
				matched[rt.Profile.ID] = true
			}
			continue
		}

		// Layer 3: alias (case-insensitive, must be unique across corp).
		if rt, count := lookupAgentByAlias(agents, token); count == 1 && rt != nil {
			if !matched[rt.Profile.ID] {
				results = append(results, MentionMatch{
					AgentID:   rt.Profile.ID,
					MatchedBy: "alias",
				})
				matched[rt.Profile.ID] = true
			}
			continue
		}

		// Layer 4 candidate — deferred until we know whether any hi-fi
		// hit occurred in the same message.
		firstNameCandidates = append(firstNameCandidates, token)
	}

	// Suppress the first-name layer entirely if the message already carries
	// a high-fidelity @mention (agent_id or full_name). This is the
	// "Bob Smith is wrong" → "Bob Wu" guard from DSN_31 §3.5.1.
	if hiFiHit {
		return results
	}

	for _, token := range firstNameCandidates {
		rt, count := lookupAgentByFirstName(agents, token)
		if count != 1 || rt == nil {
			continue
		}
		if !matched[rt.Profile.ID] {
			results = append(results, MentionMatch{
				AgentID:   rt.Profile.ID,
				MatchedBy: "first_name",
			})
			matched[rt.Profile.ID] = true
		}
	}

	return results
}

// MentionIDs extracts the agent IDs from a slice of MentionMatch. Convenience
// helper for call sites that previously consumed []string.
func MentionIDs(matches []MentionMatch) []string {
	if len(matches) == 0 {
		return nil
	}
	ids := make([]string, 0, len(matches))
	for _, m := range matches {
		ids = append(ids, m.AgentID)
	}
	return ids
}

// ContainsNameFallback is the legacy "name anywhere in message" check. It is
// kept ONLY for the IGNORED-edge detector in auto_chat_scheduler, and is
// tightened from the original strings.Contains to a case-insensitive
// word-boundary match — fixes "Bob Smith" matching "Bob Wu" via substring.
//
// Do NOT use this for the exclusive-mention gate; use ExtractMentions.
func ContainsNameFallback(content, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	// Anchor the name between word boundaries so "Bob" doesn't match
	// "BobSmith" or "BobWu", and "Bob Wu" doesn't match "Bob Wu Smith".
	pattern := `\b` + regexp.QuoteMeta(name) + `\b`
	re, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return false
	}
	return re.MatchString(content)
}

// --- internal lookup helpers ---

func lookupAgentByID(agents []*agent.Runtime, id string) (*agent.Runtime, bool) {
	for _, rt := range agents {
		if rt == nil {
			continue
		}
		if rt.Profile.ID == id {
			return rt, true
		}
	}
	return nil, false
}

func lookupAgentByName(agents []*agent.Runtime, name string) (*agent.Runtime, bool) {
	for _, rt := range agents {
		if rt == nil {
			continue
		}
		if strings.EqualFold(rt.Profile.Name, name) {
			return rt, true
		}
	}
	return nil, false
}

// lookupAgentByAlias returns the unique agent whose Aliases list contains
// alias (case-insensitive). count > 1 means the alias is ambiguous across
// the corp; callers must treat that as "not mentioned".
func lookupAgentByAlias(agents []*agent.Runtime, alias string) (rt *agent.Runtime, count int) {
	for _, a := range agents {
		if a == nil {
			continue
		}
		for _, al := range a.Profile.Aliases {
			if strings.EqualFold(al, alias) {
				if count == 0 {
					rt = a
				}
				count++
				break // one alias match per agent is enough
			}
		}
	}
	return rt, count
}

// lookupAgentByFirstName returns the unique agent whose Profile.Name first
// token matches first (case-insensitive). count > 1 means ambiguous.
func lookupAgentByFirstName(agents []*agent.Runtime, first string) (rt *agent.Runtime, count int) {
	if first == "" {
		return nil, 0
	}
	for _, a := range agents {
		if a == nil {
			continue
		}
		ft := firstNameToken(a.Profile.Name)
		if ft == "" {
			continue
		}
		if strings.EqualFold(ft, first) {
			if count == 0 {
				rt = a
			}
			count++
		}
	}
	return rt, count
}
