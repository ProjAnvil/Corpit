// Package skills ships the bundled skill packages compiled into the binary
// (DSN_39 §5.1). Delivery deviates deliberately from DSN_34's disk
// materialization: bundled skills are pinned role defaults that must stay
// byte-identical to the running binary, so they are read straight from the
// embedded FS and never land in a user-writable directory.
//
// Frontmatter follows the Agent Skills open spec (agentskills.io): `name` and
// `description` are required, unknown keys are ignored for forward
// compatibility.
package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed bundled/*/SKILL.md
var bundledFS embed.FS

// BundledSkill is one embedded skill package. Content is the full SKILL.md
// text including frontmatter — exactly what ReadContent serves at Level 1.
type BundledSkill struct {
	Name        string
	Description string
	Content     string
}

// VirtualPath returns the display-only file path stored in the skills table
// for a bundled skill (there is no real file on disk).
func VirtualPath(name string) string { return "bundled/" + name + "/SKILL.md" }

// List parses every embedded skill package. The directory name is the
// authoritative skill name (open-spec rule: name must match the folder), with
// the frontmatter name as a sanity fallback for hand-authored packages.
func List() ([]BundledSkill, error) {
	paths, err := fs.Glob(bundledFS, "bundled/*/SKILL.md")
	if err != nil {
		return nil, fmt.Errorf("glob bundled skills: %w", err)
	}
	out := make([]BundledSkill, 0, len(paths))
	for _, p := range paths {
		raw, err := bundledFS.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
		dir, _, _ := strings.Cut(strings.TrimPrefix(p, "bundled/"), "/")
		fmName, desc := parseFrontmatter(string(raw))
		name := dir
		if name == "" {
			name = fmName
		}
		out = append(out, BundledSkill{Name: name, Description: desc, Content: string(raw)})
	}
	return out, nil
}

// Content returns the full SKILL.md text for a bundled skill by name.
func Content(name string) (string, error) {
	if !IsValidName(name) {
		return "", fmt.Errorf("bundled skill: invalid name %q", name)
	}
	raw, err := bundledFS.ReadFile(VirtualPath(name))
	if err != nil {
		return "", fmt.Errorf("bundled skill %q not found: %w", name, err)
	}
	return string(raw), nil
}

// IsValidName reports whether name is a valid open-spec skill identifier:
// 1-64 chars of lowercase letters, digits, and non-leading/trailing hyphens.
func IsValidName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	if name[0] == '-' || name[len(name)-1] == '-' {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// parseFrontmatter extracts name/description from the leading `---` block.
// Unknown keys are ignored (open-spec forward compatibility). Returns empty
// strings when the content has no frontmatter block.
func parseFrontmatter(content string) (name, description string) {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", ""
	}
	for _, ln := range lines[1:] {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "---" || trimmed == "..." {
			break
		}
		switch {
		case strings.HasPrefix(trimmed, "name:"):
			name = strings.TrimSpace(strings.TrimPrefix(trimmed, "name:"))
		case strings.HasPrefix(trimmed, "description:"):
			description = strings.TrimSpace(strings.TrimPrefix(trimmed, "description:"))
		}
	}
	return name, description
}
