//go:build integration

package integration

import (
	"fmt"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/provider"
)

func makeQueryOpts(systemPrompt string) *provider.QueryOptions {
	return &provider.QueryOptions{
		SystemPrompt: systemPrompt,
		MaxTurns:     1,
	}
}

func extractText(msgs []provider.ProviderMessage) string {
	var sb strings.Builder
	for _, m := range msgs {
		for _, c := range m.Content {
			if c.Type == provider.ContentText {
				sb.WriteString(c.Text)
			}
		}
	}
	return sb.String()
}

type memorySnippet struct {
	Category   string
	Content    string
	Importance float64
}

func buildSystemPromptWithMemories(env *TestEnv, memories []memorySnippet) string {
	var mems []agent.MemorySnippet
	for _, m := range memories {
		mems = append(mems, agent.MemorySnippet{
			Category:   m.Category,
			Content:    m.Content,
			Importance: m.Importance,
		})
	}

	profile := agent.Profile{
		ID:       env.AgentIDs["Alice"],
		Name:     "Alice",
		Role:     "Senior Engineer",
		Provider: "claude",
	}

	return agent.NewPromptBuilder(profile).
		WithCorp(env.CorpName, fmt.Sprintf("Integration testing corp: %s", env.CorpName)).
		WithMemories(mems).
		Build()
}
