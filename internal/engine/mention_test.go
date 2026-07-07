package engine

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// makeRegistry builds an AgentRegistry populated with the supplied profiles.
// Each profile is keyed by its ID; nil runtimes are skipped. Aliases are
// taken from the supplied Profile.Aliases field.
func makeRegistry(t *testing.T, profiles ...agent.Profile) *AgentRegistry {
	t.Helper()
	reg := NewAgentRegistry()
	for _, p := range profiles {
		rt := agent.NewRuntime(p, nil, nil)
		require.NoError(t, reg.Register(rt))
	}
	return reg
}

func profile(id, name string, aliases ...string) agent.Profile {
	return agent.Profile{
		ID:      id,
		Name:    name,
		Aliases: aliases,
	}
}

// --- ExtractMentions: layer 1 (agent_id literal) ---

func TestExtractMentions_AgentIDLiteral_ExactMatch(t *testing.T) {
	reg := makeRegistry(t,
		profile("01JTESTBOB001", "Bob Wu"),
		profile("01JTESTALI002", "Alice Lee"),
	)
	got := ExtractMentions("@01JTESTBOB001 what do you think?", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "01JTESTBOB001", got[0].AgentID)
	assert.Equal(t, "agent_id_literal", got[0].MatchedBy)
}

func TestExtractMentions_AgentIDLiteral_ULIDShape(t *testing.T) {
	// ULID-shaped IDs (with digits, ., -) must resolve via the widened regex.
	reg := makeRegistry(t, profile("01J ABC-DEF.XYZ", "Bob Wu"))
	got := ExtractMentions("hey @01J ABC-DEF.XYZ", reg)
	// The regex is @(\w[\w.\-]*) which stops at whitespace, so this token
	// only captures "01J". Confirm it doesn't false-positive on the rest.
	require.Empty(t, got, "whitespace inside ID must not be matched as one token")

	// Use a proper single-token ULID.
	reg2 := makeRegistry(t, profile("01JABCDEFXYZ", "Bob Wu"))
	got = ExtractMentions("hey @01JABCDEFXYZ", reg2)
	require.Len(t, got, 1)
	assert.Equal(t, "01JABCDEFXYZ", got[0].AgentID)
	assert.Equal(t, "agent_id_literal", got[0].MatchedBy)
}

// --- ExtractMentions: layer 2 (full_name) ---
//
// Note: the @-mention regex @(\w[\w.\-]*) captures only a single
// contiguous token (DSN_31 §3.5.1 — identical to the pre-DSN_31 behavior
// of all 4 schedulers). Multi-word full names ("Bob Wu") therefore
// resolve via first_name (layer 4) or alias (layer 3), not via full_name.
// The full_name layer fires for single-token names or when the user
// writes the name with no whitespace.

func TestExtractMentions_FullName_EqualFold_SingleToken(t *testing.T) {
	// Single-token full name "Overseer" — full_name layer can fire.
	reg := makeRegistry(t, profile("agent_overseer_001", "Overseer"))
	got := ExtractMentions("@Overseer can you help?", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "agent_overseer_001", got[0].AgentID)
	assert.Equal(t, "full_name", got[0].MatchedBy)

	// Case-insensitive.
	got = ExtractMentions("@overseer check this", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "full_name", got[0].MatchedBy)

	got = ExtractMentions("@OVERSEER looks good", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "agent_overseer_001", got[0].AgentID)
}

func TestExtractMentions_FullName_MultiWord_ResolvesViaFirstName(t *testing.T) {
	// Documented behavior: multi-word Profile.Name "Bob Wu" cannot be
	// matched by @Bob Wu (regex stops at whitespace). The user must
	// either use agent_id, alias, or rely on first-name resolution.
	reg := makeRegistry(t, profile("bob", "Bob Wu"))

	// @Bob Wu — only "@Bob" is captured; layer 4 (first_name) fires
	// because "Bob" is the first token of "Bob Wu" and unique.
	got := ExtractMentions("@Bob Wu what up", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "bob", got[0].AgentID)
	assert.Equal(t, "first_name", got[0].MatchedBy)
}

// --- ExtractMentions: layer 3 (alias) ---

func TestExtractMentions_Alias_EqualFold(t *testing.T) {
	reg := makeRegistry(t,
		profile("bob", "Bob Wu", "Bobby", "BW"),
		profile("alice", "Alice Lee", "Al"),
	)
	got := ExtractMentions("@Bobby thoughts?", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "bob", got[0].AgentID)
	assert.Equal(t, "alias", got[0].MatchedBy)

	got = ExtractMentions("@al can you review?", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "alice", got[0].AgentID)
	assert.Equal(t, "alias", got[0].MatchedBy)
}

func TestExtractMentions_Alias_Ambiguous_NotMentioned(t *testing.T) {
	// Two agents share the same alias "Bob" — multi-match → not mentioned.
	reg := makeRegistry(t,
		profile("bob1", "Bob Wu", "Bob"),
		profile("bob2", "Bob Smith", "Bob"),
	)
	got := ExtractMentions("@Bob please reply", reg)
	assert.Empty(t, got, "ambiguous alias must not trigger a mention")
}

// --- ExtractMentions: layer 4 (first_name, must be unique) ---

func TestExtractMentions_FirstName_UniqueTriggers(t *testing.T) {
	// "Bob" is unique as a first name across the corp.
	reg := makeRegistry(t,
		profile("bob", "Bob Wu"),
		profile("alice", "Alice Lee"),
	)
	got := ExtractMentions("@Bob thoughts?", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "bob", got[0].AgentID)
	assert.Equal(t, "first_name", got[0].MatchedBy)
}

func TestExtractMentions_FirstName_Ambiguous_NotMentioned(t *testing.T) {
	// Two agents share the first name "Bob" → not unique → not mentioned.
	reg := makeRegistry(t,
		profile("bob1", "Bob Wu"),
		profile("bob2", "Bob Smith"),
	)
	got := ExtractMentions("@Bob please reply", reg)
	assert.Empty(t, got, "ambiguous first-name must not trigger a mention")
}

// --- ExtractMentions: first-name suppression (the headline DSN_31 case) ---

func TestExtractMentions_FirstName_SuppressedWhenFullNamePresent(t *testing.T) {
	// Agent "Alice" (single-token full name) + agent "Bob Wu".
	// User @mentions Alice by full_name (hi-fi hit) and "Bob" by first_name.
	// The first-name layer must be suppressed entirely because a hi-fi
	// hit exists in the same message — otherwise "@Bob" could misfire on
	// an unrelated agent when the sender's actual intent was a different
	// @-mention in the same message.
	reg := makeRegistry(t,
		profile("agent_alice_001", "Alice"),
		profile("agent_bob_002", "Bob Wu"),
	)
	got := ExtractMentions("@Alice is right, what does @Bob think?", reg)
	require.Len(t, got, 1, "first-name layer must be suppressed when a hi-fi hit exists")
	assert.Equal(t, "agent_alice_001", got[0].AgentID)
	assert.Equal(t, "full_name", got[0].MatchedBy)
}

func TestExtractMentions_FirstName_SuppressedWhenAgentIDPresent(t *testing.T) {
	reg := makeRegistry(t,
		profile("bob_wu", "Bob Wu"),
		profile("bob_smith", "Bob Smith"),
	)
	// Agent-id literal for Bob Smith + first-name for Bob Wu → suppression.
	got := ExtractMentions("@bob_smith what about @Bob?", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "bob_smith", got[0].AgentID)
	assert.Equal(t, "agent_id_literal", got[0].MatchedBy)
}

// --- ExtractMentions: "Bob Smith" prose must NOT trigger "Bob Wu" ---

func TestExtractMentions_ProseFullName_NoFalsePositiveOnFirstName(t *testing.T) {
	// "Bob Smith is wrong" (no @ prefix on the prose name) must NOT
	// trigger Bob Wu via first-name — but note: ExtractMentions only
	// inspects @-prefixed tokens, so this case is naturally safe. The
	// real concern is ContainsNameFallback, tested separately.
	reg := makeRegistry(t,
		profile("bob_wu", "Bob Wu"),
		profile("bob_smith", "Bob Smith"),
	)
	got := ExtractMentions("Bob Smith is wrong", reg)
	assert.Empty(t, got, "non-@-prefixed prose must never mention anyone")
}

// --- ExtractMentions: dedupe + multi-mention ---

func TestExtractMentions_DedupesSameAgentAcrossLayers(t *testing.T) {
	// @<agent_id> (layer 1, hi-fi) + @<full_name> (layer 2, hi-fi) both
	// resolve to the same agent. Result must dedupe to one entry, and
	// the layer-1 entry wins because it's processed first per token.
	reg := makeRegistry(t, profile("01JBOB", "Bob"))
	got := ExtractMentions("@01JBOB and @Bob", reg)
	require.Len(t, got, 1, "same agent mentioned twice must dedupe to one entry")
	assert.Equal(t, "01JBOB", got[0].AgentID)
	assert.Equal(t, "agent_id_literal", got[0].MatchedBy,
		"first-processed token's layer wins on dedupe")
}

func TestExtractMentions_MultiAgent_TwoMentions(t *testing.T) {
	reg := makeRegistry(t,
		profile("agent_bob_001", "Bob"),
		profile("agent_alice_002", "Alice"),
	)
	got := ExtractMentions("@Bob and @Alice coordinate", reg)
	require.Len(t, got, 2)
	ids := map[string]string{}
	for _, m := range got {
		ids[m.AgentID] = m.MatchedBy
	}
	assert.Equal(t, "full_name", ids["agent_bob_001"])
	assert.Equal(t, "full_name", ids["agent_alice_002"])
}

// --- ExtractMentions: edge cases ---

func TestExtractMentions_NoTokens_ReturnsNil(t *testing.T) {
	reg := makeRegistry(t, profile("bob", "Bob Wu"))
	assert.Nil(t, ExtractMentions("hello world no mentions", reg))
	assert.Nil(t, ExtractMentions("", reg))
}

func TestExtractMentions_NilRegistry_ReturnsNil(t *testing.T) {
	assert.Nil(t, ExtractMentions("@Bob", (*AgentRegistry)(nil)))
}

func TestExtractMentions_EmptyRegistry_ReturnsNil(t *testing.T) {
	reg := NewAgentRegistry()
	assert.Nil(t, ExtractMentions("@Bob", reg))
}

func TestExtractMentions_NoMatch_ReturnsNil(t *testing.T) {
	reg := makeRegistry(t, profile("bob", "Bob Wu"))
	assert.Nil(t, ExtractMentions("@NobodyHere", reg))
}

func TestExtractMentions_PunctuationAroundToken(t *testing.T) {
	// The regex @(\w[\w.\-]*) consumes only word/.- characters, so
	// surrounding punctuation doesn't become part of the token.
	reg := makeRegistry(t, profile("bob", "Bob Wu"))
	got := ExtractMentions("(@Bob Wu) can you check?", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "bob", got[0].AgentID)
}

// --- MentionIDs helper ---

func TestMentionIDs(t *testing.T) {
	assert.Nil(t, MentionIDs(nil))
	assert.Nil(t, MentionIDs([]MentionMatch{}))
	got := MentionIDs([]MentionMatch{
		{AgentID: "a", MatchedBy: "full_name"},
		{AgentID: "b", MatchedBy: "alias"},
	})
	assert.Equal(t, []string{"a", "b"}, got)
}

// --- ContainsNameFallback ---

func TestContainsNameFallback_WordBoundary(t *testing.T) {
	// Tightened from strings.Contains: must respect word boundaries.
	assert.True(t, ContainsNameFallback("hey Bob Wu what up", "Bob Wu"))
	assert.True(t, ContainsNameFallback("Hey BOB WU", "Bob Wu"),
		"match must be case-insensitive")
}

func TestContainsNameFallback_RejectsSubstringInsideWord(t *testing.T) {
	// "Bob Smith" contains the substring "Bob" but as a separate word.
	// The legacy strings.Contains would have matched "Bob" inside any
	// context; the new word-boundary version still matches the standalone
	// token but not when fused into a larger word.
	assert.False(t, ContainsNameFallback("BobSmith is here", "Bob"),
		"'Bob' inside 'BobSmith' must NOT match (word boundary)")
	assert.False(t, ContainsNameFallback("xBobx is here", "Bob"),
		"'Bob' inside 'xBobx' must NOT match")
}

func TestContainsNameFallback_PreventsCrossAgentFalsePositive(t *testing.T) {
	// The headline bug: a message mentions "Bob Smith" but the legacy
	// strings.Contains(content, "Bob Wu") would NOT have matched here
	// because "Bob Wu" is not a substring of "Bob Smith is wrong". But
	// consider the inverse direction: a message mentioning "Bob Wu" must
	// NOT match the profile name "Bob" of a DIFFERENT agent as a substring
	// when "Bob" is actually a separate token elsewhere.
	//
	// Word-boundary matching prevents "Bob" (profile name) from matching
	// "BobWu" written without a space.
	assert.False(t, ContainsNameFallback("BobWu replied", "Bob"),
		"profile name 'Bob' must not match inside 'BobWu'")
	assert.True(t, ContainsNameFallback("Bob replied", "Bob"))
}

func TestContainsNameFallback_EmptyName(t *testing.T) {
	assert.False(t, ContainsNameFallback("anything", ""))
	assert.False(t, ContainsNameFallback("anything", "   "))
}

func TestContainsNameFallback_SpecialRegexCharsInName(t *testing.T) {
	// Names that look like regex metacharacters must be quoted, not
	// interpreted. e.g. an agent named "C++ Dev".
	assert.True(t, ContainsNameFallback("ask C++ Dev about it", "C++ Dev"))
	assert.False(t, ContainsNameFallback("ask Cpp Dev about it", "C++ Dev"))
}

// --- firstNameToken (table-driven) ---

func TestFirstNameToken(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"simple", "Bob Wu", "Bob"},
		{"single", "Bob", "Bob"},
		{"leading_space", "  Bob Wu", "Bob"},
		{"tab_separator", "Bob\tWu", "Bob"},
		{"newline_separator", "Bob\nWu", "Bob"},
		{"empty", "", ""},
		{"whitespace_only", "   ", ""},
		{"three_names", "Mary Jane Watson", "Mary"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, firstNameToken(tc.in))
		})
	}
}

// --- Integration: registry-driven end-to-end ---

func TestExtractMentions_MixedLayers_FirstMatchWins(t *testing.T) {
	// "Bob" is both an alias for Alice AND the first name of Bob Wu.
	// Layer 3 (alias) fires for Alice because layer order is 1→2→3→4 and
	// alias comes before first_name. The token "Bob" resolves to Alice
	// via alias, so it never reaches the first-name candidate list — Bob
	// Wu is NOT mentioned.
	reg := makeRegistry(t,
		profile("agent_alice_001", "Alice Lee", "Bob"), // Alice claims "Bob" as alias
		profile("agent_bob_002", "Bob Wu"),
	)
	got := ExtractMentions("@Bob please reply", reg)
	require.Len(t, got, 1)
	assert.Equal(t, "agent_alice_001", got[0].AgentID)
	assert.Equal(t, "alias", got[0].MatchedBy,
		"layer 3 (alias) must win over layer 4 (first_name) when both could match the same token")
}
