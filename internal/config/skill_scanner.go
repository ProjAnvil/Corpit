package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ExternalSkillSource identifies which coding CLI a skill originates from.
type ExternalSkillSource string

const (
	// SourceClaude represents skills discovered from Claude Code (~/.claude/skills/).
	SourceClaude ExternalSkillSource = "claude"
	// Future sources: SourceCopilot, SourceCursor, etc.
)

// ExternalSkill represents a skill discovered from an external coding CLI tool.
type ExternalSkill struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Source      ExternalSkillSource `json:"source"`
	Content     string              `json:"-"` // full prompt text, not serialised to API
	FilePath    string              `json:"-"` // resolved absolute path on disk
}

// skillFrontmatter is the YAML front matter in a SKILL.md file.
type skillFrontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// ExternalSkillScanner discovers skills from external coding CLI directories.
type ExternalSkillScanner struct {
	// sources maps a source identifier to its scan root directory.
	sources map[ExternalSkillSource]string
}

// NewExternalSkillScanner creates a scanner. If claudeDir is empty,
// the default ~/.claude/skills path is used.
func NewExternalSkillScanner(claudeDir string) *ExternalSkillScanner {
	if claudeDir == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			claudeDir = filepath.Join(home, ".claude", "skills")
		}
	}
	sources := make(map[ExternalSkillSource]string)
	if claudeDir != "" {
		sources[SourceClaude] = claudeDir
	}
	return &ExternalSkillScanner{sources: sources}
}

// newExternalSkillScannerFromMap creates a scanner from an explicit source map (for testing).
func newExternalSkillScannerFromMap(sources map[ExternalSkillSource]string) *ExternalSkillScanner {
	return &ExternalSkillScanner{sources: sources}
}

// SetSource adds or replaces the scan directory for a given source.
func (s *ExternalSkillScanner) SetSource(src ExternalSkillSource, dir string) {
	s.sources[src] = dir
}

// GetSource returns the configured scan directory for a given source and
// whether that source is configured at all (DSN_47 T31: the sync prune path
// stats the directory to avoid wiping the external library when the dir is
// merely missing — ScanAll treats a missing dir as success with an empty set).
func (s *ExternalSkillScanner) GetSource(src ExternalSkillSource) (string, bool) {
	dir, ok := s.sources[src]
	return dir, ok
}

// ScanAll discovers skills from all configured sources.
func (s *ExternalSkillScanner) ScanAll() ([]ExternalSkill, error) {
	var all []ExternalSkill
	for src, dir := range s.sources {
		skills, err := s.scanDir(dir, src)
		if err != nil {
			return nil, fmt.Errorf("scan %s (%s): %w", src, dir, err)
		}
		all = append(all, skills...)
	}
	return all, nil
}

// ScanSource discovers skills from a single source.
func (s *ExternalSkillScanner) ScanSource(src ExternalSkillSource) ([]ExternalSkill, error) {
	dir, ok := s.sources[src]
	if !ok {
		return nil, fmt.Errorf("source %q not configured", src)
	}
	return s.scanDir(dir, src)
}

// GetSkillContent loads the full content for a skill by name and source.
// It rescans the source directory to find the matching skill.
func (s *ExternalSkillScanner) GetSkillContent(name string, src ExternalSkillSource) (string, error) {
	skills, err := s.ScanSource(src)
	if err != nil {
		return "", err
	}
	for _, sk := range skills {
		if sk.Name == name {
			return sk.Content, nil
		}
	}
	return "", fmt.Errorf("skill %q not found in source %q", name, src)
}

// scanDir reads a skill directory. Each subdirectory (or symlink to a directory)
// is expected to contain a SKILL.md file. Both the subdirectory entry and
// the SKILL.md within may be symlinks; all links are resolved transparently.
func (s *ExternalSkillScanner) scanDir(dir string, src ExternalSkillSource) ([]ExternalSkill, error) {
	// Resolve the root directory itself in case it's a symlink.
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // directory doesn't exist — not an error
		}
		return nil, fmt.Errorf("resolve dir %s: %w", dir, err)
	}

	entries, err := os.ReadDir(resolvedDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read dir %s: %w", resolvedDir, err)
	}

	var skills []ExternalSkill
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue // skip hidden entries like .DS_Store
		}

		entryPath := filepath.Join(dir, name) // use original dir for symlink resolution

		// Resolve symlinks so we can check if the target is a directory.
		resolved, err := filepath.EvalSymlinks(entryPath)
		if err != nil {
			continue // broken symlink or permission error — skip
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			continue // not a directory — skip
		}

		// Look for SKILL.md inside the (resolved) directory.
		skillPath := filepath.Join(resolved, "SKILL.md")
		sk, err := parseExternalSkillFile(skillPath, name, src)
		if err != nil {
			continue // no valid SKILL.md — skip
		}
		skills = append(skills, sk)
	}

	return skills, nil
}

// parseExternalSkillFile reads a SKILL.md file (which may itself be a symlink),
// parses its YAML frontmatter and returns an ExternalSkill.
func parseExternalSkillFile(path string, dirName string, src ExternalSkillSource) (ExternalSkill, error) {
	// Resolve symlinks on the SKILL.md file itself.
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ExternalSkill{}, err
	}

	data, err := os.ReadFile(resolved)
	if err != nil {
		return ExternalSkill{}, err
	}

	content := string(data)
	sk := ExternalSkill{
		Source:   src,
		FilePath: resolved,
	}

	// Parse YAML frontmatter between --- delimiters.
	if strings.HasPrefix(content, "---") {
		scanner := bufio.NewScanner(strings.NewReader(content))
		scanner.Scan() // skip first ---
		var fmLines []string
		for scanner.Scan() {
			line := scanner.Text()
			if line == "---" {
				break
			}
			fmLines = append(fmLines, line)
		}

		var fm skillFrontmatter
		if err := yaml.Unmarshal([]byte(strings.Join(fmLines, "\n")), &fm); err == nil {
			sk.Name = fm.Name
			sk.Description = fm.Description
		}

		// Content is everything after the second --- delimiter.
		idx := strings.Index(content[3:], "---")
		if idx >= 0 {
			sk.Content = strings.TrimSpace(content[3+idx+3:])
		}
	} else {
		sk.Content = content
	}

	// Fallback name from directory name if frontmatter has no name.
	if sk.Name == "" {
		sk.Name = dirName
	}

	return sk, nil
}
