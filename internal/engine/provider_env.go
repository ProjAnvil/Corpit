package engine

import (
	"fmt"
	"os"
	"strings"

	"github.com/ProjAnvil/Corpit/internal/provider"
)

// External env injection for the agent LLM provider profile (12-factor
// override). When set, these variables win over the DB-stored provider
// profile — an explicit operator choice, deliberately NOT a silent
// fallback (DSN_47 AC-11 rejected silent env rescue of broken named
// profiles; an explicitly set variable is the opposite of silent).
//
// Partner-scoped names beat the global ones so mixed-partner corps (one
// agent on anthropic, another on openai) can inject separate credentials:
//
//	CORPIT_PROVIDER_API_KEY            global key override
//	CORPIT_PROVIDER_OPENAI_API_KEY     partner-scoped key override
//	CORPIT_PROVIDER_BASE_URL           global endpoint override
//	CORPIT_PROVIDER_OLLAMA_BASE_URL    partner-scoped endpoint override
//	CORPIT_PROVIDER_MODEL              model override (applies to all agents)
//	CORPIT_PROVIDER_PARTNER            partner override (applied first, so
//	                                   the scoped lookups use the final
//	                                   partner)
//
// Unset variables leave the resolved profile untouched.
func applyProviderEnvOverrides(opts *provider.QueryOptions) {
	if opts == nil {
		return
	}
	if v := strings.TrimSpace(os.Getenv("CORPIT_PROVIDER_PARTNER")); v != "" {
		opts.Partner = v
	}
	partner := providerEnvPartner(opts.Partner)
	if v := envOverride(partner, "API_KEY"); v != "" {
		opts.APIKey = v
	}
	if v := envOverride(partner, "BASE_URL"); v != "" {
		opts.BaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("CORPIT_PROVIDER_MODEL")); v != "" {
		opts.Model = v
	}
}

// envOverride resolves one field's override value: the partner-scoped name
// wins, the global CORPIT_PROVIDER_<FIELD> is the fallback. Both unset →
// "" (no override).
func envOverride(partner, field string) string {
	if partner != "" {
		if v := strings.TrimSpace(os.Getenv(providerEnvVar(partner, field))); v != "" {
			return v
		}
	}
	return strings.TrimSpace(os.Getenv(providerEnvVar("", field)))
}

// providerEnvPartner normalizes a partner name for env-var embedding
// (non-alphanumerics collapse to "_", uppercased). Empty stays empty —
// lookups then hit only the global CORPIT_PROVIDER_* names.
func providerEnvPartner(partner string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		default:
			return '_'
		}
	}, partner))
}

// providerEnvVar builds the override variable name. A non-empty partner
// yields the scoped form CORPIT_PROVIDER_<PARTNER>_<FIELD>; otherwise the
// global CORPIT_PROVIDER_<FIELD>.
func providerEnvVar(partner, field string) string {
	if partner == "" {
		return fmt.Sprintf("CORPIT_PROVIDER_%s", field)
	}
	return fmt.Sprintf("CORPIT_PROVIDER_%s_%s", partner, field)
}
