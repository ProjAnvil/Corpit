package agent

// ParticipationConfig controls how an agent decides whether to participate in group chat.
type ParticipationConfig struct {
	ReplyNowThreshold float64 `json:"reply_now_threshold"` // default 0.75
	// ConsiderThreshold defaults to 0.30, deliberately BELOW the fresh-room
	// semantic-only composite ceiling (SemanticWeight .35 x perfect RoleMatch
	// = .35): graph and topic scores are zero in a brand-new room, so the
	// previous 0.40 default made the decide stage mathematically unreachable
	// on cold start (composite capped at 0.35 < 0.40). At 0.30 a strongly
	// role-matched member reaches CONSIDER — and the decide LLM — even with
	// no relationship history; graph weight still dominates established rooms.
	ConsiderThreshold   float64 `json:"consider_threshold"`     // default 0.30
	MentionOverride     bool    `json:"mention_override"`       // default true
	GraphWeight         float64 `json:"graph_weight"`           // default 0.45
	SemanticWeight      float64 `json:"semantic_weight"`        // default 0.35
	TopicWeight         float64 `json:"topic_weight"`           // default 0.20
	MaxRepliesPerMinute int     `json:"max_replies_per_minute"` // default 3
	ProactiveEnabled    bool    `json:"proactive_enabled"`      // default true
	SilenceTriggerMins  int     `json:"silence_trigger_mins"`   // default 30
}

// DefaultParticipationConfig returns a ParticipationConfig with sensible defaults.
func DefaultParticipationConfig() ParticipationConfig {
	return ParticipationConfig{
		ReplyNowThreshold:   0.75,
		ConsiderThreshold:   0.30,
		MentionOverride:     true,
		GraphWeight:         0.45,
		SemanticWeight:      0.35,
		TopicWeight:         0.20,
		MaxRepliesPerMinute: 3,
		ProactiveEnabled:    true,
		SilenceTriggerMins:  30,
	}
}
