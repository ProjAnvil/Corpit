// Package decision implements the pluggable reply-decision engine for the
// CONSIDER zone of group-chat participation (DSN_44).
//
// The engine answers one question for a candidate agent and a triggering
// message: "should this agent reply?" The builtin engine is a no-op (the
// scheduler falls through to the legacy decide paths); the systemone engine
// calls a Jev-style System One decision model via the /v1/systemone wire
// format that both TypeSafe's cloud API and Ollama (>=0.40.3) speak.
package decision

import "encoding/json"

// Engine type identifiers (EngineConfig.Type).
const (
	TypeBuiltin   = "builtin"
	TypeSystemOne = "systemone"
)

// Run modes. Shadow records the engine verdict without letting it take
// effect — the scheduler continues down its original decide path, and the
// same DecisionRecord carries both sides for offline agreement analysis.
const (
	ModeActive = "active"
	ModeShadow = "shadow"
)

// SystemOne backends (SystemOneOptions.Backend). Both speak the same
// /v1/systemone wire format; they differ only in base URL and auth.
const (
	BackendOllama   = "ollama"
	BackendTypeSafe = "typesafe"
)

// Defaults applied by Normalized when the corresponding field is empty/zero.
const (
	DefaultThreshold    = 0.6
	DefaultOllamaURL    = "http://localhost:11434"
	DefaultOllamaModel  = "tev1:0.8b"
	DefaultTypeSafeModel = "jev-latest"
	DefaultTimeoutSec   = 8
)

// EngineConfig is the decision_engine segment persisted in Corp.Config. It
// mirrors the memory_engine segment governance (DSN_28/DSN_38): model-facing
// parameters live here; the TypeSafe API key NEVER does — it is resolved at
// runtime from the encrypted provider_configs table.
type EngineConfig struct {
	// Type selects the engine. Empty and "builtin" are equivalent (the
	// scheduler falls through to the legacy decide paths).
	Type string `json:"type,omitempty"`
	// Mode is "active" (default) or "shadow".
	Mode string `json:"mode,omitempty"`
	// SystemOne configures the Jev-style engine. Required when Type is
	// "systemone".
	SystemOne *SystemOneOptions `json:"systemone,omitempty"`
	// Threshold is the reply probability cutoff in [0.1, 0.9]. Default 0.6
	// (calibrated against local tev1:0.8b measurements: irrelevant ≈0.14,
	// borderline ≈0.37, relevant ≈0.97).
	Threshold float64 `json:"threshold,omitempty"`
}

// SystemOneOptions holds the model-facing parameters of the Jev-style engine.
type SystemOneOptions struct {
	// Backend is "ollama" (local, keyless) or "typesafe" (cloud, API key).
	Backend string `json:"backend"`
	// BaseURL overrides the endpoint root. Empty selects the backend default
	// for ollama; typesafe requires an explicit value (the cloud endpoint is
	// tenant-configurable and must not be guessed).
	BaseURL string `json:"base_url,omitempty"`
	// Model overrides the decision model name. Empty selects the backend
	// default (tev1:0.8b / jev-latest).
	Model string `json:"model,omitempty"`
	// TimeoutSec bounds a single Decide call. Default 8.
	TimeoutSec int `json:"timeout_sec,omitempty"`
}

// Normalized returns a copy with defaults filled in and known field values
// canonicalized. The original is never mutated.
func (c *EngineConfig) Normalized() *EngineConfig {
	out := &EngineConfig{}
	if c != nil {
		*out = *c
	}
	if out.Type == "" {
		out.Type = TypeBuiltin
	}
	if out.Mode == "" {
		out.Mode = ModeActive
	}
	if out.Threshold <= 0 {
		out.Threshold = DefaultThreshold
	}
	if out.SystemOne != nil {
		so := *out.SystemOne
		switch so.Backend {
		case BackendOllama:
			if so.BaseURL == "" {
				so.BaseURL = DefaultOllamaURL
			}
			if so.Model == "" {
				so.Model = DefaultOllamaModel
			}
		case BackendTypeSafe:
			if so.Model == "" {
				so.Model = DefaultTypeSafeModel
			}
		}
		if so.TimeoutSec <= 0 {
			so.TimeoutSec = DefaultTimeoutSec
		}
		out.SystemOne = &so
	}
	return out
}

// Validate checks the config for actionable errors (fail-fast on save).
func (c *EngineConfig) Validate() error {
	if c == nil {
		return nil
	}
	switch c.Mode {
	case "", ModeActive, ModeShadow:
	default:
		return errConfig("mode must be one of active|shadow")
	}
	if c.Threshold != 0 && (c.Threshold < 0.1 || c.Threshold > 0.9) {
		return errConfig("threshold must be within [0.1, 0.9]")
	}
	switch c.Type {
	case "", TypeBuiltin:
		return nil
	case TypeSystemOne:
		if c.SystemOne == nil {
			return errConfig("systemone engine requires a systemone section")
		}
		switch c.SystemOne.Backend {
		case BackendOllama, BackendTypeSafe:
		default:
			return errConfig("systemone.backend must be one of ollama|typesafe")
		}
		if c.SystemOne.Backend == BackendTypeSafe && c.SystemOne.BaseURL == "" {
			return errConfig("typesafe backend requires an explicit base_url")
		}
	default:
		return errConfig("type must be one of builtin|systemone")
	}
	return nil
}

// IsBuiltin reports whether the config selects the builtin (fall-through)
// engine.
func (c *EngineConfig) IsBuiltin() bool {
	return c == nil || c.Type == "" || c.Type == TypeBuiltin
}

// IsShadow reports whether the engine verdict must be recorded but not
// applied.
func (c *EngineConfig) IsShadow() bool {
	return c != nil && c.Mode == ModeShadow
}

type configError string

func (e configError) Error() string { return string(e) }

func errConfig(msg string) error { return configError(msg) }

// ParseSegment extracts the decision_engine segment from a Corp.Config JSON
// blob. ok is false when the segment is absent (legacy corps).
func ParseSegment(configJSON string) (*EngineConfig, bool) {
	if configJSON == "" {
		return nil, false
	}
	var raw struct {
		DecisionEngine *EngineConfig `json:"decision_engine"`
	}
	if err := json.Unmarshal([]byte(configJSON), &raw); err != nil {
		return nil, false
	}
	if raw.DecisionEngine == nil {
		return nil, false
	}
	return raw.DecisionEngine, true
}
