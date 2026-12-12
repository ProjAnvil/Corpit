package agent

// OrgLevel represents the organizational hierarchy level.
type OrgLevel string

const (
	LevelCEO     OrgLevel = "CEO"
	LevelVP      OrgLevel = "VP"
	LevelManager OrgLevel = "Manager"
	LevelIC      OrgLevel = "IC"
)

// AgentStatus represents the current state of an agent.
type AgentStatus string

const (
	StatusIdle      AgentStatus = "idle"
	StatusBooting   AgentStatus = "booting" // runtime assembling after start
	StatusThinking  AgentStatus = "thinking"
	StatusSpeaking  AgentStatus = "speaking"
	StatusWorking   AgentStatus = "working"   // independently working on a task
	StatusReporting AgentStatus = "reporting" // reporting results back to room
	StatusOffline   AgentStatus = "offline"
)

// Profile defines an agent's identity, role, and configuration.
type Profile struct {
	ID            string
	Name          string
	Role          string
	Department    string
	Level         OrgLevel
	ReportsTo     string
	Provider      string
	Model         string
	Personality   PersonalityConfig
	AllowedTools  []string
	MaxTurns      int
	Participation ParticipationConfig
	// Aliases are additional names by which this agent may be @mentioned
	// (DSN_31 §3.5.2). Examples: "Bob" for "Bob Wu", a nickname, or a
	// short handle. Resolution is case-insensitive and must be unique
	// across the corp to fire. Omit or leave nil to disable alias matching.
	Aliases []string `json:"aliases,omitempty"`
	// Locale selects the prompt language ("zh-CN" default, "en").
	Locale string `json:"locale,omitempty"`
}

// Temperament represents the agent's personality style, mapped to a provider temperature.
type Temperament string

const (
	// TemperamentSteady is calm and methodical (temperature 0.3).
	TemperamentSteady Temperament = "steady"
	// TemperamentBalanced is a mix of calm and creative (temperature 0.6).
	TemperamentBalanced Temperament = "balanced"
	// TemperamentLively is playful and creative (temperature 0.9).
	TemperamentLively Temperament = "lively"
)

// Temperature returns the provider temperature for a given temperament.
func (t Temperament) Temperature() float64 {
	switch t {
	case TemperamentSteady:
		return 0.3
	case TemperamentLively:
		return 0.9
	default: // balanced or unknown
		return 0.6
	}
}

// PersonalityConfig holds agent personality configuration.
// Persona is a free-form description that guides the LLM's thinking and communication style.
// Temperament maps to the provider's temperature parameter.
type PersonalityConfig struct {
	Persona     string
	Temperament Temperament
}

// ColleagueInfo is minimal info about a fellow agent for context injection.
type ColleagueInfo struct {
	Name       string
	Role       string
	Department string
	Level      OrgLevel
}
