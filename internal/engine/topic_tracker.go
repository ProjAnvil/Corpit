package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// RoomTopic holds the current topic state of a room.
type RoomTopic struct {
	Summary  string
	Keywords []string
	MsgCount int // messages since last update
}

// TopicTracker tracks topic evolution in chat rooms.
type TopicTracker struct {
	roomTopics     map[string]*RoomTopic
	shiftThreshold int // messages before triggering re-evaluation
	prov           provider.AIProvider
	snapshotRepo   *repository.TopicSnapshotRepo
	eventBus       *EventBus
	logger         *slog.Logger
	mu             sync.RWMutex
}

// NewTopicTracker creates a new TopicTracker.
// prov can be nil if LLM-based topic extraction is not needed (keywords only).
func NewTopicTracker(shiftThreshold int, prov provider.AIProvider, snapshotRepo *repository.TopicSnapshotRepo, eventBus *EventBus) *TopicTracker {
	if shiftThreshold <= 0 {
		shiftThreshold = 5
	}
	return &TopicTracker{
		roomTopics:     make(map[string]*RoomTopic),
		shiftThreshold: shiftThreshold,
		prov:           prov,
		snapshotRepo:   snapshotRepo,
		eventBus:       eventBus,
		logger:         slog.With("component", "topic_tracker"),
	}
}

// SetProvider attaches the first booted agent's provider. Agent runtimes
// assemble asynchronously, so the tracker starts with a nil provider.
func (t *TopicTracker) SetProvider(prov provider.AIProvider) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.prov == nil {
		t.prov = prov
	}
}

// OnMessage processes a new message and updates the topic state.
// Returns true if a topic shift was detected.
func (t *TopicTracker) OnMessage(ctx context.Context, roomID string, msg *repository.Message) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	topic, ok := t.roomTopics[roomID]
	if !ok {
		topic = &RoomTopic{}
		t.roomTopics[roomID] = topic
	}

	topic.MsgCount++

	if topic.MsgCount < t.shiftThreshold {
		return false, nil
	}

	// Extract keywords from the message content using simple heuristic
	// (or LLM if available)
	oldKeywords := topic.Keywords
	newKeywords, newSummary, err := t.extractTopicInfo(ctx, roomID, msg.Content)
	if err != nil {
		t.logger.Warn("failed to extract topic info", "error", err)
		topic.MsgCount = 0 // reset counter even on failure
		return false, nil
	}

	// Detect topic shift by comparing keyword overlap
	shifted := false
	if len(oldKeywords) > 0 && len(newKeywords) > 0 {
		similarity := keywordJaccard(oldKeywords, newKeywords)
		if similarity < 0.4 {
			shifted = true
		}
	} else if len(oldKeywords) == 0 && len(newKeywords) > 0 {
		shifted = true // first topic established
	}

	topic.Keywords = newKeywords
	topic.Summary = newSummary
	topic.MsgCount = 0

	// Persist snapshot if repo is available
	if t.snapshotRepo != nil {
		snap := &repository.TopicSnapshot{
			RoomID:   roomID,
			Summary:  newSummary,
			Keywords: newKeywords,
			MsgCount: 0,
		}
		if err := t.snapshotRepo.Upsert(ctx, snap); err != nil {
			t.logger.Warn("failed to persist topic snapshot", "error", err)
		}
	}

	// Publish topic shift event
	if shifted && t.eventBus != nil {
		t.eventBus.Publish(Event{
			Type:   EventTopicShifted,
			RoomID: roomID,
			Data: map[string]any{
				"summary":  newSummary,
				"keywords": newKeywords,
			},
		})
	}

	return shifted, nil
}

// GetRelevance returns how relevant an agent is to the current room topic [0.0, 1.0].
func (t *TopicTracker) GetRelevance(roomID string, profile *agent.Profile) float64 {
	t.mu.RLock()
	defer t.mu.RUnlock()

	topic, ok := t.roomTopics[roomID]
	if !ok || len(topic.Keywords) == 0 {
		return 0
	}

	if len(profile.Personality.Persona) == 0 && profile.Role == "" {
		return 0
	}

	// Build keywords from role and persona
	personaWords := strings.Fields(strings.ToLower(profile.Role + " " + profile.Personality.Persona))
	if len(personaWords) == 0 {
		return 0
	}

	matched := 0
	for _, pw := range personaWords {
		if len(pw) < 3 {
			continue
		}
		for _, kw := range topic.Keywords {
			if strings.Contains(strings.ToLower(kw), pw) || strings.Contains(pw, strings.ToLower(kw)) {
				matched++
				break
			}
		}
	}

	return float64(matched) / float64(len(personaWords))
}

// GetTopic returns the current topic for a room, or nil if none.
func (t *TopicTracker) GetTopic(roomID string) *RoomTopic {
	t.mu.RLock()
	defer t.mu.RUnlock()
	topic, ok := t.roomTopics[roomID]
	if !ok {
		return nil
	}
	// Return a copy
	cp := *topic
	cp.Keywords = make([]string, len(topic.Keywords))
	copy(cp.Keywords, topic.Keywords)
	return &cp
}

// SetTopic manually sets the topic for a room (used in tests and initialization).
func (t *TopicTracker) SetTopic(roomID string, summary string, keywords []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.roomTopics[roomID] = &RoomTopic{
		Summary:  summary,
		Keywords: keywords,
	}
}

// extractTopicInfo extracts keywords and summary from recent messages.
func (t *TopicTracker) extractTopicInfo(ctx context.Context, _ string, latestContent string) ([]string, string, error) {
	if t.prov != nil {
		return t.extractWithLLM(ctx, latestContent)
	}
	return t.extractWithHeuristic(latestContent), latestContent, nil
}

// extractWithLLM uses the AI provider to extract keywords and summary.
func (t *TopicTracker) extractWithLLM(ctx context.Context, content string) ([]string, string, error) {
	prompt := fmt.Sprintf(
		`Analyze the following conversation content and extract:
1. A one-sentence summary of the current topic
2. 3-5 keywords that best describe the topic

Respond ONLY with valid JSON: {"summary":"...","keywords":["...",...]}

Content: %s`, content)

	msgs, err := t.prov.QuerySync(ctx, prompt, nil)
	if err != nil {
		return nil, "", fmt.Errorf("LLM topic extraction: %w", err)
	}

	// Extract text response
	var text string
	for _, msg := range msgs {
		for _, block := range msg.Content {
			if block.Type == provider.ContentText {
				text += block.Text
			}
		}
	}

	// Parse JSON response
	var result struct {
		Summary  string   `json:"summary"`
		Keywords []string `json:"keywords"`
	}
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		// Fallback to heuristic
		return t.extractWithHeuristic(content), content, nil
	}
	return result.Keywords, result.Summary, nil
}

// extractWithHeuristic does simple keyword extraction by splitting on spaces.
func (t *TopicTracker) extractWithHeuristic(content string) []string {
	words := strings.Fields(strings.ToLower(content))
	// Filter out common stop words and short words
	stopWords := map[string]bool{
		"the": true, "a": true, "an": true, "is": true, "are": true,
		"was": true, "were": true, "be": true, "been": true, "being": true,
		"have": true, "has": true, "had": true, "do": true, "does": true,
		"did": true, "will": true, "would": true, "could": true, "should": true,
		"may": true, "might": true, "can": true, "shall": true, "must": true,
		"to": true, "of": true, "in": true, "for": true, "on": true,
		"with": true, "at": true, "by": true, "from": true, "as": true,
		"it": true, "its": true, "this": true, "that": true, "and": true,
		"or": true, "but": true, "not": true, "no": true, "i": true,
		"we": true, "you": true, "he": true, "she": true, "they": true,
		"me": true, "us": true, "him": true, "her": true, "them": true,
		"的": true, "了": true, "是": true, "在": true, "和": true,
		"我": true, "你": true, "他": true, "她": true, "它": true,
		"们": true, "这": true, "那": true, "不": true, "有": true,
	}

	freq := make(map[string]int)
	for _, w := range words {
		w = strings.Trim(w, ",.!?;:\"'()[]{}"+"\u3002\uff0c\uff01\uff1f\u3001\uff1b\uff1a\u201c\u201d\u2018\u2019\uff08\uff09\u3010\u3011")
		if len(w) < 2 || stopWords[w] {
			continue
		}
		freq[w]++
	}

	// Return top-5 by frequency
	type kv struct {
		key string
		val int
	}
	var sorted []kv
	for k, v := range freq {
		sorted = append(sorted, kv{k, v})
	}
	// Simple sort
	for i := range len(sorted) {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].val > sorted[i].val {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}

	var keywords []string
	for i := range min(len(sorted), 5) {
		keywords = append(keywords, sorted[i].key)
	}
	return keywords
}

// keywordJaccard computes Jaccard similarity between two keyword sets.
func keywordJaccard(a, b []string) float64 {
	setA := make(map[string]bool, len(a))
	for _, k := range a {
		setA[strings.ToLower(k)] = true
	}
	setB := make(map[string]bool, len(b))
	for _, k := range b {
		setB[strings.ToLower(k)] = true
	}

	intersection := 0
	for k := range setA {
		if setB[k] {
			intersection++
		}
	}
	union := len(setA) + len(setB) - intersection
	if union == 0 {
		return 0
	}
	return float64(intersection) / float64(union)
}
