package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// Distiller extracts semantic knowledge from episodic memories via LLM.
type Distiller struct {
	memMgr *Manager
	prov   provider.AIProvider
	logger *slog.Logger
}

// NewDistiller creates a new Distiller.
func NewDistiller(memMgr *Manager, prov provider.AIProvider) *Distiller {
	return &Distiller{
		memMgr: memMgr,
		prov:   prov,
		logger: slog.With("component", "memory_distiller"),
	}
}

// DistillResult holds the output of a distillation run.
type DistillResult struct {
	ExtractedCount int
	AgentID        string
}

// distilledFact represents a single extracted knowledge entry.
type distilledFact struct {
	Content    string   `json:"content"`
	Importance float64  `json:"importance"`
	Tags       []string `json:"tags"`
}

// Distill reads recent episodic memories for an agent and extracts semantic knowledge.
// limit controls how many episodic memories to process per run.
func (d *Distiller) Distill(ctx context.Context, agentID string, limit int) (*DistillResult, error) {
	if d.prov == nil {
		return &DistillResult{AgentID: agentID}, nil
	}

	// 1. Read recent episodic memories. Category membership is relational
	// metadata — the LadyM recall path cannot filter on it (the legacy
	// "category:episodic" search query was an FTS5-era filtering trick that
	// became a plain semantic query under LadyM), so read the authoritative
	// SQLite layer directly.
	episodic, err := d.memMgr.ListByCategory(ctx, agentID, ScopeAgent, "episodic", limit)
	if err != nil {
		return nil, fmt.Errorf("list episodic: %w", err)
	}
	if len(episodic) == 0 {
		return &DistillResult{AgentID: agentID}, nil
	}
	episodes := make([]SearchResult, 0, len(episodic))
	for _, mem := range episodic {
		episodes = append(episodes, SearchResult{
			ID: mem.ID, Category: mem.Category, Content: mem.Content,
			Importance: mem.Importance, Tags: mem.Tags,
		})
	}

	// 2. Build LLM prompt for distillation
	prompt := buildDistillPrompt(episodes)

	// 3. Call LLM
	msgs, err := d.prov.QuerySync(ctx, prompt, nil)
	if err != nil {
		return nil, fmt.Errorf("llm distill: %w", err)
	}

	// 4. Extract text response
	var text strings.Builder
	for _, msg := range msgs {
		for _, block := range msg.Content {
			if block.Type == provider.ContentText {
				text.WriteString(block.Text)
			}
		}
	}

	// 5. Parse response into facts
	facts := parseDistillResponse(text.String())

	// 6. Store each fact as a semantic memory
	for _, fact := range facts {
		_, _ = d.memMgr.Store(ctx, agentID, ScopeAgent, "semantic", fact.Content, fact.Importance, fact.Tags)
	}

	d.logger.Info("distillation completed", "agent", agentID, "extracted", len(facts))
	return &DistillResult{ExtractedCount: len(facts), AgentID: agentID}, nil
}

func buildDistillPrompt(episodes []SearchResult) string {
	var sb strings.Builder
	sb.WriteString(`Analyze the following episodic memories and extract structured knowledge facts.
For each distinct piece of knowledge, provide:
- A concise fact statement
- An importance score (0.0-1.0)
- Tags for categorization

Respond ONLY with valid JSON array:
[{"content":"...","importance":0.7,"tags":["tag1","tag2"]},...]

Episodic memories:
`)
	for i, ep := range episodes {
		sb.WriteString(fmt.Sprintf("%d. %s\n", i+1, ep.Content))
	}
	return sb.String()
}

func parseDistillResponse(text string) []distilledFact {
	text = strings.TrimSpace(text)

	// Try to find JSON array in the response
	start := strings.Index(text, "[")
	end := strings.LastIndex(text, "]")
	if start < 0 || end < 0 || end <= start {
		return nil
	}

	var facts []distilledFact
	if err := json.Unmarshal([]byte(text[start:end+1]), &facts); err != nil {
		return nil
	}

	// Filter out empty facts and clamp importance
	var valid []distilledFact
	for _, f := range facts {
		if f.Content == "" {
			continue
		}
		if f.Importance < 0 {
			f.Importance = 0
		}
		if f.Importance > 1 {
			f.Importance = 1
		}
		valid = append(valid, f)
	}
	return valid
}
