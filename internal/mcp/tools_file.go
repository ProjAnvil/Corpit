package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

// maxReadBytes caps corpit_read_file responses so a runaway file cannot
// blow up the model context or the tool-result trajectory.
const maxReadBytes = 256 * 1024

// registerFileTools registers the agent file-surface tools:
//
//	corpit_write_file — create/overwrite a file inside the caller's
//	                   working scope (parent dirs are created on demand)
//	corpit_read_file  — read a file inside the caller's working scope
//
// Both resolve paths through engine.ResolveScopedPath over
// engine.ResolveAgentScopeDir — the SAME authority the Stop-hook artifact
// validator uses — so a deliverable the agent can write is exactly a
// deliverable the validator can see, and scope escapes (absolute paths
// outside the scope, ".." traversal) are structurally rejected.
func (s *Server) registerFileTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_write_file",
		Description: "Create or overwrite a file inside your working scope (your workspace directory). Parent directories are created automatically. Paths are relative to your scope; absolute paths must already be inside it. Use this to produce task deliverables (expected_artifacts) and personal notes.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "File path relative to your working scope (e.g. \"docs/deploy.md\").",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "Full file content to write (UTF-8).",
				},
			},
			"required": []string{"path", "content"},
		},
	}, s.handleWriteFile)

	s.tools.Register(ToolSchema{
		Name:        "corpit_read_file",
		Description: "Read a text file inside your working scope (your workspace directory). Returns the file content, capped at 256 KiB.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "File path relative to your working scope.",
				},
			},
			"required": []string{"path"},
		},
	}, s.handleReadFile)
}

// resolveSessionScopedPath resolves the requested path against the calling
// agent's working scope with scope-escape rejection.
func (s *Server) resolveSessionScopedPath(ctx context.Context, session *Session, rel string) (string, error) {
	if s.engine == nil {
		return "", fmt.Errorf("engine not initialized")
	}
	scopeDir, err := s.engine.ResolveAgentScopeDir(ctx, session.AgentID)
	if err != nil {
		return "", fmt.Errorf("resolve working scope: %w", err)
	}
	abs, err := engine.ResolveScopedPath(scopeDir, rel)
	if err != nil {
		return "", err
	}
	return abs, nil
}

// handleWriteFile implements corpit_write_file.
func (s *Server) handleWriteFile(ctx context.Context, session *Session, args map[string]any) (any, error) {
	rel, _ := args["path"].(string)
	content, _ := args["content"].(string)
	if rel == "" {
		return nil, fmt.Errorf("path is required")
	}

	abs, err := s.resolveSessionScopedPath(ctx, session, rel)
	if err != nil {
		return nil, err
	}
	if err := s.engine.CheckArtifactType(ctx, session.AgentID, abs); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, fmt.Errorf("create parent dirs: %w", err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		return nil, fmt.Errorf("write file: %w", err)
	}
	if s.logger != nil {
		s.logger.Info("corpit_write_file", "agent", session.AgentID, "path", abs, "bytes", len(content))
	}
	return map[string]any{
		"path":    abs,
		"bytes":   len(content),
		"written": true,
	}, nil
}

// handleReadFile implements corpit_read_file.
func (s *Server) handleReadFile(ctx context.Context, session *Session, args map[string]any) (any, error) {
	rel, _ := args["path"].(string)
	if rel == "" {
		return nil, fmt.Errorf("path is required")
	}

	abs, err := s.resolveSessionScopedPath(ctx, session, rel)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("stat file: %w", err)
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("path is a directory, not a file: %s", rel)
	}
	if fi.Size() > maxReadBytes {
		return nil, fmt.Errorf("file too large: %d bytes (cap %d)", fi.Size(), maxReadBytes)
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}
	return map[string]any{
		"path":    abs,
		"content": string(b),
		"bytes":   len(b),
	}, nil
}
