package main

import (
	"testing"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/stretchr/testify/assert"
)

// This file is the TDD regression guard for DSN_26 Bug B: the sandbox
// PreToolUse hook was never enabled in production because nothing set
// Engine.EnableSandboxEnforcement to true. The cmd package is the single
// production call site responsible for flipping the flag (gated by an
// emergency config kill-switch), so the regression test lives here.

// TestApplySandboxEnforcementFlag_DefaultEnables is the core Bug B guard:
// with no explicit config (the zero value, which is what every fresh
// deployment ships), applySandboxEnforcementFlag MUST set the engine flag to
// true so the PreToolUse hook is wired at bootAgent. Before the fix the flag
// stayed at its zero value (false) and the sandbox was dead code in prod.
func TestApplySandboxEnforcementFlag_DefaultEnables(t *testing.T) {
	eng := &engine.Engine{}
	cfg := &config.Config{} // Sandbox.EnforcementDisabled zero value == false

	applySandboxEnforcementFlag(eng, cfg)

	assert.True(t, eng.EnableSandboxEnforcement,
		"Bug B: default config MUST enable sandbox enforcement so the PreToolUse "+
			"hook is wired in production (was zero-value false before the fix)")
}

// TestApplySandboxEnforcementFlag_ExplicitDisabledHonored covers the emergency
// kill-switch: when an operator sets sandbox.enforcement_disabled=true the
// flag must be forced to false even though production defaults to on. This is
// the escape hatch for incident response.
func TestApplySandboxEnforcementFlag_ExplicitDisabledHonored(t *testing.T) {
	eng := &engine.Engine{EnableSandboxEnforcement: true}
	cfg := &config.Config{Sandbox: config.SandboxConfig{EnforcementDisabled: true}}

	applySandboxEnforcementFlag(eng, cfg)

	assert.False(t, eng.EnableSandboxEnforcement,
		"explicit sandbox.enforcement_disabled=true must force the flag off "+
			"(emergency kill-switch must be honored)")
}

// TestApplySandboxEnforcementFlag_ExplicitEnabledKeepsOn guards against a
// future refactor that inverts the polarity of the config knob and silently
// breaks the default-on behavior.
func TestApplySandboxEnforcementFlag_ExplicitEnabledKeepsOn(t *testing.T) {
	eng := &engine.Engine{}
	cfg := &config.Config{Sandbox: config.SandboxConfig{EnforcementDisabled: false}}

	applySandboxEnforcementFlag(eng, cfg)

	assert.True(t, eng.EnableSandboxEnforcement,
		"explicit sandbox.enforcement_disabled=false must keep the flag on")
}
