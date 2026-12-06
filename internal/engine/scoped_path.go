package engine

import "fmt"

// ResolveScopedPath resolves a workspace-relative (or scope-internal
// absolute) path against the agent's working scope, applying the same
// containment rule as task artifacts: absolute paths outside the scope and
// ".." traversal are rejected. It is the shared path authority for the
// corpit_write_file / corpit_read_file agent tools so deliverables written
// by tools and artifacts validated by the Stop hook can never disagree
// about what "inside the scope" means.
func ResolveScopedPath(scopeDir, rel string) (string, error) {
	if p := resolveArtifactPath(scopeDir, rel); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("path %q escapes the working scope", rel)
}
