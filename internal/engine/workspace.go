package engine

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// WorkspaceManager manages agent workspace directories.
type WorkspaceManager struct {
	baseDir string
}

// NewWorkspaceManager creates a workspace manager rooted at baseDir.
func NewWorkspaceManager(baseDir string) *WorkspaceManager {
	return &WorkspaceManager{baseDir: baseDir}
}

// AgentWorkspace represents a single agent's workspace on disk.
type AgentWorkspace struct {
	AgentID string
	Path    string
	Skills  []SkillFile
}

// SkillFile represents a parsed skill markdown file.
type SkillFile struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Version     string   `yaml:"version"`
	Depends     []string `yaml:"depends"`
	Content     string   `yaml:"-"`
	FilePath    string   `yaml:"-"`
}

// AgentLocalConfig is the .agent.yaml written to each workspace.
type AgentLocalConfig struct {
	AgentID    string `yaml:"agent_id"`
	Name       string `yaml:"name"`
	Role       string `yaml:"role"`
	Department string `yaml:"department"`
	Provider   string `yaml:"provider"`
	Model      string `yaml:"model"`
}

// CreateWorkspace creates the directory structure for an agent.
// The workspace is located at {baseDir}/{corpName}/agents/{agentName}/.
func (wm *WorkspaceManager) CreateWorkspace(corpName, agentName, role, dept, providerName, model string) (*AgentWorkspace, error) {
	wsPath := filepath.Join(wm.baseDir, corpName, "agents", agentName)

	// Create subdirectories
	dirs := []string{"skills", "memory", "output", "inbox"}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(wsPath, d), 0o755); err != nil {
			return nil, fmt.Errorf("create workspace dir %s: %w", d, err)
		}
	}

	// Write .agent.yaml
	cfg := AgentLocalConfig{
		Name:       agentName,
		Role:       role,
		Department: dept,
		Provider:   providerName,
		Model:      model,
	}
	cfgData, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal agent config: %w", err)
	}
	if err := os.WriteFile(filepath.Join(wsPath, ".agent.yaml"), cfgData, 0o644); err != nil {
		return nil, fmt.Errorf("write .agent.yaml: %w", err)
	}

	return &AgentWorkspace{
		Path: wsPath,
	}, nil
}

// LoadSkills loads and parses all skill files from an agent's workspace.
// Skills are returned in dependency order (topological sort).
func (wm *WorkspaceManager) LoadSkills(wsPath string) ([]SkillFile, error) {
	skillsDir := filepath.Join(wsPath, "skills")
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read skills dir: %w", err)
	}

	var skills []SkillFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		fp := filepath.Join(skillsDir, e.Name())
		s, err := parseSkillFile(fp)
		if err != nil {
			continue // skip unparseable files
		}
		skills = append(skills, s)
	}

	// Topological sort by dependencies
	return topoSortSkills(skills), nil
}

// GetWorkspacePath returns the expected workspace path for an agent.
func (wm *WorkspaceManager) GetWorkspacePath(corpName, agentName string) string {
	return filepath.Join(wm.baseDir, corpName, "agents", agentName)
}

// GetCorpWorkspacePath returns the shared workspace directory for a corp.
// This is the sandbox environment where agents create projects and files.
func (wm *WorkspaceManager) GetCorpWorkspacePath(corpName string) string {
	return filepath.Join(wm.baseDir, corpName, "workspace")
}

// EnsureCorpWorkspace creates the shared workspace directory for a corp.
func (wm *WorkspaceManager) EnsureCorpWorkspace(corpName string) error {
	return os.MkdirAll(wm.GetCorpWorkspacePath(corpName), 0o755)
}

func parseSkillFile(path string) (SkillFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return SkillFile{}, err
	}
	content := string(data)
	sf := SkillFile{FilePath: path}

	// Parse YAML frontmatter between --- delimiters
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
		fm := strings.Join(fmLines, "\n")
		yaml.Unmarshal([]byte(fm), &sf)
		// Content is everything after the second ---
		idx := strings.Index(content[3:], "---")
		if idx >= 0 {
			sf.Content = strings.TrimSpace(content[3+idx+3:])
		}
	} else {
		sf.Content = content
	}

	if sf.Name == "" {
		sf.Name = strings.TrimSuffix(filepath.Base(path), ".md")
	}
	return sf, nil
}

func topoSortSkills(skills []SkillFile) []SkillFile {
	byName := make(map[string]*SkillFile, len(skills))
	for i := range skills {
		byName[skills[i].Name] = &skills[i]
	}

	visited := make(map[string]bool)
	var result []SkillFile
	var visit func(name string)
	visit = func(name string) {
		if visited[name] {
			return
		}
		visited[name] = true
		if s, ok := byName[name]; ok {
			for _, dep := range s.Depends {
				visit(dep)
			}
			result = append(result, *s)
		}
	}
	for _, s := range skills {
		visit(s.Name)
	}
	return result
}

func (wm *WorkspaceManager) writeDefaultSkill(skillsDir, skillName string) {
	content := fmt.Sprintf(`---
name: %s
description: "%s skill"
version: "1.0"
---
# %s

You have expertise in %s.
`, skillName, skillName, skillName, skillName)

	fp := filepath.Join(skillsDir, skillName+".md")
	os.WriteFile(fp, []byte(content), 0o644)
}

var nonAlphaNum = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.ToLower(s)
	s = nonAlphaNum.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	return s
}
