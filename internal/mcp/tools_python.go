package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
)

// scriptWhitelist is the Go-level hardcoded registry of pre-registered
// Python scripts that corpit_run_python_script is allowed to invoke
// (DSN_32 §6.1).
//
// Security invariants (red lines, future-proofing constraints):
//   - Adding a script requires modifying Go source and recompiling — there
//     is NO runtime registration API. This is intentional: it keeps the
//     attack surface closed against Agent-injected script names.
//   - corpit_run_python_script's handler does a strict map lookup; unknown
//     names are rejected. No string concatenation / template rendering is
//     used to build the script path, so path traversal / substitution is
//     structurally impossible.
//   - args is JSON-marshalled into a single argv element passed verbatim
//     to the script's --json-args flag. The args object NEVER reaches a
//     shell, and individual arg values are NEVER spliced into the command
//     line — the script is responsible for json.loads-ing the payload.
var scriptWhitelist = map[string]bool{
	"fetch_url_text": true,
	"hello_world":    true,
	// Future pre-registered scripts go here. Each addition MUST be code-
	// reviewed: scripts ship with Corpit and execute with the agent's
	// privileges, so they are part of the trust boundary.
}

// getScriptWhitelistEnum returns the whitelist keys as a sorted slice,
// suitable for surfacing in the MCP tool schema's `enum` constraint so the
// LLM can see exactly which scripts are callable. Sorted for deterministic
// schema output (avoids spurious "tool changed" diffs in agent sessions).
func getScriptWhitelistEnum() []string {
	out := make([]string, 0, len(scriptWhitelist))
	for name := range scriptWhitelist {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// registerPythonTools registers the corpit_run_python_script MCP tool — the
// Agent execution surface of the uv Python bridge (DSN_32 §4.2.2).
//
// The tool delegates script execution to UvManager.RunScript on the engine's
// shared singleton (s.engine.UvManager). RunScript in turn calls
// GetOrInstallUv so a fresh install bootstraps uv on first use; this path is
// intentionally independent of the management-plane ResolveUvBinary resolver
// so Agent-driven script execution always retains download capability
// (DSN_32 §4.2.1 second-round revision note).
func (s *Server) registerPythonTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_run_python_script",
		Description: "Execute a pre-registered Python script via the uv runtime. Only whitelisted scripts listed in the script_name enum are accepted; arbitrary code or script paths are rejected.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"script_name": map[string]any{
					"type":        "string",
					"description": "Name of the pre-registered script (without .py extension). Must be one of the enum values.",
					"enum":        getScriptWhitelistEnum(),
				},
				"args": map[string]any{
					"type":        "object",
					"description": "Arguments object to pass to the script. Serialized as a single JSON string and delivered via the script's --json-args flag; never reaches a shell.",
				},
			},
			"required": []string{"script_name"},
		},
	}, s.handleRunPythonScript)
}

// handleRunPythonScript implements the corpit_run_python_script tool.
//
// Security checks (in order):
//  1. script_name is required and must be a non-empty string;
//  2. script_name must exist as an exact key in scriptWhitelist — no
//     partial matches, no path separators, no string interpolation;
//  3. args (if provided) is JSON-marshalled into a single argv element.
//
// On a whitelist rejection the error is surfaced back to the LLM so it can
// correct course. The handler MUST NOT construct a file path from the
// rejected name under any circumstance.
func (s *Server) handleRunPythonScript(ctx context.Context, _ *Session, args map[string]any) (any, error) {
	scriptName, ok := args["script_name"].(string)
	if !ok || scriptName == "" {
		return nil, fmt.Errorf("script_name is required")
	}

	// Hard whitelist: exact map lookup only. No fuzzy match, no path
	// normalization — both would expand the attack surface.
	if !scriptWhitelist[scriptName] {
		if s.logger != nil {
			s.logger.Warn("corpit_run_python_script rejected non-whitelisted script",
				"script_name", scriptName)
		}
		return nil, fmt.Errorf("script not whitelisted: %s (allowed: %v)",
			scriptName, getScriptWhitelistEnum())
	}

	// Coerce args into a JSON string. Missing args defaults to an empty
	// object so scripts always receive valid JSON.
	scriptArgs := args["args"]
	if scriptArgs == nil {
		scriptArgs = map[string]any{}
	}
	argsJSON, err := json.Marshal(scriptArgs)
	if err != nil {
		return nil, fmt.Errorf("invalid args (must be JSON-serializable): %w", err)
	}

	// Use the engine-held shared UvManager singleton. The per-corp mutex
	// is an instance field, so a fresh NewUvManager() here would break
	// serialization (DSN_32 §4.4.4) — see engine.UvManager.
	if s.engine == nil || s.engine.UvManager == nil {
		return nil, fmt.Errorf("uv manager not initialized on engine")
	}
	result, err := s.engine.UvManager.RunScript(ctx, scriptName, string(argsJSON))
	if err != nil {
		return nil, fmt.Errorf("script %q execution failed: %w", scriptName, err)
	}
	return result, nil
}
