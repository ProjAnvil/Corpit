package engine

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ProjAnvil/Corpit/internal/config"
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

// ResolveWorkingDir resolves the working directory (CWD) for an agent under
// workspace_scope rules: agentScope overrides corpScope; "" and "corp" mean
// the corp-wide shared workspace (the pre-scope behaviour). Any other value
// must be a relative subpath of the corp workspace ("src" →
// {corp}/workspace/src) and is validated by resolveWithin — absolute paths,
// ".." elements and symlink escapes are hard errors so a bad value fails the
// agent boot instead of silently widening (or escaping) the sandbox. On
// success the resolved directory is created.
func (wm *WorkspaceManager) ResolveWorkingDir(corpName, corpScope, agentScope string) (string, error) {
	corpRoot := wm.GetCorpWorkspacePath(corpName)
	scope := strings.TrimSpace(agentScope)
	if scope == "" {
		scope = strings.TrimSpace(corpScope)
	}
	if scope == "" || scope == config.WorkspaceScopeCorp {
		return corpRoot, nil
	}
	return resolveWithin(corpRoot, scope)
}

// resolveWithin returns sub resolved against root, guaranteeing the result
// stays inside root even across symlinks, and creates it. It rejects
// absolute subpaths, "~"-prefixed values and any ".." path element.
func resolveWithin(root, sub string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve corp workspace root: %w", err)
	}
	// Both root and target must live in symlink-resolved space, otherwise a
	// half-existing path (e.g. /var/... vs /private/var/... on macOS) makes
	// the prefix check below compare apples to oranges.
	realRoot, err := realPath(absRoot)
	if err != nil {
		return "", fmt.Errorf("resolve corp workspace root %s: %w", absRoot, err)
	}

	if filepath.IsAbs(sub) {
		return "", fmt.Errorf("workspace_scope %q must be a relative path under the corp workspace", sub)
	}
	if strings.HasPrefix(sub, "~") {
		return "", fmt.Errorf("workspace_scope %q must not start with \"~\"", sub)
	}
	for el := range strings.SplitSeq(filepath.ToSlash(sub), "/") {
		if el == ".." {
			return "", fmt.Errorf("workspace_scope %q must not contain \"..\"", sub)
		}
	}
	target, err := realPath(filepath.Join(realRoot, sub))
	if err != nil {
		return "", fmt.Errorf("resolve workspace_scope %q: %w", sub, err)
	}
	if target != realRoot && !strings.HasPrefix(target, realRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("workspace_scope %q escapes the corp workspace", sub)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", fmt.Errorf("create working dir %s: %w", target, err)
	}
	return target, nil
}

// realPath resolves symlinks on the deepest existing ancestor of p and
// re-attaches the not-yet-existing tail, so a path that doesn't exist yet
// still gets a symlink-resolved prefix.
func realPath(p string) (string, error) {
	tail := ""
	for {
		if rp, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(rp, tail), nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", fmt.Errorf("no existing ancestor of %s can be resolved", p)
		}
		tail = filepath.Join(filepath.Base(p), tail)
		p = parent
	}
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
