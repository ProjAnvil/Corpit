package mcp

import (
	"context"
	"fmt"
	"strings"
)

// registerShellTools registers corpit_run_shell — the agent's bash surface.
//
// The command runs on the host with the corpit process's privileges, in the
// caller's working scope. Confinement is derived from the working directory,
// not enforced by the kernel: a shell can still address absolute paths. The
// absolute command blacklist is the only hard prohibition.
func (s *Server) registerShellTools() {
	s.tools.Register(ToolSchema{
		Name: "corpit_run_shell",
		Description: "Run a bash command. The command executes in your working scope " +
			"(the corp workspace, or your agent workspace when narrowed). Use it for " +
			"builds, tests, formatters, git and file inspection. Pass 'cwd' to run in a " +
			"subdirectory of that scope. Non-zero exits are returned with output, not " +
			"raised as errors. Output is capped at 64 KiB per stream; the default " +
			"timeout is 120s and the maximum is 600s.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{
					"type":        "string",
					"description": "Bash command line, e.g. \"go test ./...\". Runs via bash -c.",
				},
				"cwd": map[string]any{
					"type":        "string",
					"description": "Optional subdirectory of your working scope to run in (e.g. \"golang-hello-world\"). Absolute paths and \"..\" are rejected.",
				},
				"timeout_sec": map[string]any{
					"type":        "integer",
					"description": "Optional timeout in seconds (default 120, max 600).",
				},
			},
			"required": []string{"command"},
		},
	}, s.handleRunShell)
}

// handleRunShell implements corpit_run_shell.
func (s *Server) handleRunShell(ctx context.Context, session *Session, args map[string]any) (any, error) {
	command, _ := args["command"].(string)
	if strings.TrimSpace(command) == "" {
		return nil, fmt.Errorf("command is required")
	}
	cwdRel, _ := args["cwd"].(string)
	timeoutSec := 0
	switch v := args["timeout_sec"].(type) {
	case float64:
		timeoutSec = int(v)
	case int:
		timeoutSec = v
	}
	if s.engine == nil {
		return nil, fmt.Errorf("engine not initialized")
	}

	res, err := s.engine.RunShell(ctx, session.AgentID, command, cwdRel, timeoutSec)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("corpit_run_shell rejected or failed",
				"agent", session.AgentID, "command", command, "error", err)
		}
		return nil, err
	}
	if s.logger != nil {
		s.logger.Info("corpit_run_shell",
			"agent", session.AgentID, "cwd", res.Cwd,
			"exit", res.ExitCode, "ms", res.DurationMS, "timed_out", res.TimedOut)
	}
	return res, nil
}
