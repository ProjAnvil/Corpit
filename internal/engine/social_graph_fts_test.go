package engine

// DSN_49 C1: full-text name-search tests over the published snapshot —
// declaration persistence across restarts, the CJK/case-insensitive hit
// matrix, external-endpoint exclusion, and truncation accounting.

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// seedSearchWorld builds an agent mesh with names chosen to exercise the
// FTS hit matrix (CJK substring, case-insensitive Latin) plus a human
// external endpoint, and waits for the publisher.
func seedSearchWorld(t *testing.T) *SocialGraph {
	t.Helper()
	sg := newInternalSocialGraph(t, SocialGraphDeps{})
	ctx := context.Background()
	sg.EnsureAgentNode("zhang", "张伟", "工程师")
	sg.EnsureAgentNode("wei", "Wei Chen", "designer")
	sg.EnsureAgentNode("carol", "CAROL", "pm")
	sg.EnsureAgentNode("dup1", "李backup", "ops")
	sg.EnsureAgentNode("dup2", "王backup", "ops")
	sg.EnsureAgentNode("dup3", "赵backup", "ops")
	require.NoError(t, sg.RecordInteraction(ctx, "human", "zhang", "INVITED"))

	// 6 agent nodes + human external = 7; the FTS buckets build at seal.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sg.mu.Lock()
		pub := sg.published.Load()
		ready := pub != nil && pub.NodeCount() == 7
		sg.mu.Unlock()
		if ready {
			return sg
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("published snapshot never reflected the seeded world")
	return nil
}

func TestSearchByName_HitMatrix(t *testing.T) {
	sg := seedSearchWorld(t)

	cases := []struct {
		substr string
		want   []string // agent IDs expected, sorted by name
	}{
		{"张", []string{"zhang"}},     // CJK substring
		{"伟", []string{"zhang"}},     // single CJK rune
		{"wei", []string{"wei"}},     // case-insensitive Latin (Wei Chen)
		{"CHEN", []string{"wei"}},    // uppercase needle matches lowercase data
		{"carol", []string{"carol"}}, // lowercase needle matches CAROL
		{"zzz", nil},                 // no hit
		{"", nil},                    // empty needle is a client error path
		{"human", nil},               // external endpoints never match
	}
	for _, tc := range cases {
		t.Run(tc.substr, func(t *testing.T) {
			results, total, truncated := sg.SearchByName(tc.substr, 0)
			ids := make([]string, 0, len(results))
			for _, r := range results {
				ids = append(ids, r.ID)
			}
			assert.ElementsMatch(t, tc.want, ids)
			assert.Equal(t, len(tc.want), total)
			assert.False(t, truncated)
		})
	}

	// Hit cards carry name and role.
	results, _, _ := sg.SearchByName("张", 0)
	require.Len(t, results, 1)
	assert.Equal(t, "张伟", results[0].Name)
	assert.Equal(t, "工程师", results[0].Role)
}

func TestSearchByName_Truncation(t *testing.T) {
	sg := seedSearchWorld(t)
	// Three "backup"-suffixed names; limit 2 cuts to 2 of 3.
	results, total, truncated := sg.SearchByName("backup", 2)
	assert.Len(t, results, 2)
	assert.Equal(t, 3, total)
	assert.True(t, truncated)

	// limit clamps: 0 → default 20, negative → default, >50 → 50.
	_, total, truncated = sg.SearchByName("backup", 0)
	assert.Equal(t, 3, total)
	assert.False(t, truncated)
}

func TestFTS_DeclarationSurvivesRestart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CORPIT_HOME", home)

	sg1 := NewSocialGraph(SocialGraphDeps{CorpName: "fts-corp", Logger: discardLogger()})
	sg1.EnsureAgentNode("alice", "Alice", "engineer")
	sg1.Close() // flush carries the FTS declaration (store v7 section)

	sg2 := NewSocialGraph(SocialGraphDeps{CorpName: "fts-corp", Logger: discardLogger()})
	t.Cleanup(sg2.Close)

	// The declaration survived the roundtrip and the resealed published
	// snapshot serves the lookup (buckets build at seal).
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		results, total, _ := sg2.SearchByName("ali", 0)
		if total == 1 {
			assert.Equal(t, "alice", results[0].ID)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("FTS lookup never served after restart — declaration lost or buckets not built")
}
