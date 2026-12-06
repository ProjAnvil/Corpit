package engine

import (
	"encoding/json"

	"github.com/ProjAnvil/Corpit/internal/agent"
)

// participationFromConfig resolves an agent's ParticipationConfig from the
// "participation" key of its config JSON.
//
// Absent key → agent.DefaultParticipationConfig(). This is the fix for the
// zero-value trap: bootAgent previously left Profile.Participation at the
// zero struct, so MentionOverride was FALSE — the @mention boost to 0.85
// never actually applied, masked only by Perceive's both-zero fallback
// (which restored the defaults while ReplyNow and Consider were both 0;
// any custom threshold displaced that fallback and silently disabled
// mention gating).
//
// Present key → wholesale replace: the operator owns every field (a
// partial override must set MentionOverride explicitly or mentions stop
// overriding — same explicitness rule as CORPIT_PROVIDER_* env injection).
func participationFromConfig(configJSON string) agent.ParticipationConfig {
	defaults := agent.DefaultParticipationConfig()
	if configJSON == "" {
		return defaults
	}
	var extra struct {
		Participation *agent.ParticipationConfig `json:"participation"`
	}
	if err := json.Unmarshal([]byte(configJSON), &extra); err != nil {
		return defaults
	}
	if extra.Participation != nil {
		return *extra.Participation
	}
	return defaults
}
