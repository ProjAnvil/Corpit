package config

import (
	"os"
	"path/filepath"
	"testing"
)

// helper: create a SKILL.md with frontmatter
func writeSkillMD(t *testing.T, dir, name, desc, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n" + body
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanDir_NormalSkills(t *testing.T) {
	tmp := t.TempDir()
	writeSkillMD(t, filepath.Join(tmp, "api-design"), "api-design", "API design expertise", "# API Design\nYou are an API expert.")
	writeSkillMD(t, filepath.Join(tmp, "testing"), "testing", "Testing skills", "# Testing\nYou write tests.")

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: tmp,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 {
		t.Fatalf("expected 2 skills, got %d", len(skills))
	}

	// Verify fields
	found := map[string]bool{}
	for _, sk := range skills {
		found[sk.Name] = true
		if sk.Source != SourceClaude {
			t.Errorf("expected source claude, got %s", sk.Source)
		}
		if sk.Content == "" {
			t.Errorf("skill %s has empty content", sk.Name)
		}
		if sk.Description == "" {
			t.Errorf("skill %s has empty description", sk.Name)
		}
	}
	if !found["api-design"] {
		t.Error("api-design skill not found")
	}
	if !found["testing"] {
		t.Error("testing skill not found")
	}
}

func TestScanDir_SymlinkDirectory(t *testing.T) {
	tmp := t.TempDir()

	// Create actual skill in a "source" directory outside the scan root.
	srcDir := filepath.Join(tmp, "source", "my-skill")
	writeSkillMD(t, srcDir, "my-skill", "A symlinked skill", "# My Skill\nSymlinked content.")

	// Create scan root with a symlink pointing to the source directory.
	scanRoot := filepath.Join(tmp, "skills")
	if err := os.MkdirAll(scanRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(srcDir, filepath.Join(scanRoot, "my-skill")); err != nil {
		t.Fatal(err)
	}

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: scanRoot,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(skills))
	}
	if skills[0].Name != "my-skill" {
		t.Errorf("expected name my-skill, got %s", skills[0].Name)
	}
	if skills[0].Content == "" {
		t.Error("symlinked skill has empty content")
	}
}

func TestScanDir_SymlinkSKILLFile(t *testing.T) {
	tmp := t.TempDir()

	// Create the actual SKILL.md somewhere else.
	actualFile := filepath.Join(tmp, "actual-skills", "go-dev.md")
	if err := os.MkdirAll(filepath.Dir(actualFile), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: go-development\ndescription: Go expert\n---\n\n# Go Development\nYou write Go."
	if err := os.WriteFile(actualFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// In the scan root, create a directory with a symlinked SKILL.md.
	skillDir := filepath.Join(tmp, "skills", "go-development")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actualFile, filepath.Join(skillDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: filepath.Join(tmp, "skills"),
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(skills))
	}
	if skills[0].Name != "go-development" {
		t.Errorf("expected go-development, got %s", skills[0].Name)
	}
}

func TestScanDir_NestedSymlinks(t *testing.T) {
	// Scenario: scan root itself is a symlink, containing a subdirectory
	// that is also a symlink, whose SKILL.md is also a symlink.
	tmp := t.TempDir()

	// Actual content
	actualFile := filepath.Join(tmp, "deep", "skill.md")
	if err := os.MkdirAll(filepath.Dir(actualFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(actualFile, []byte("---\nname: nested\ndescription: nested test\n---\n\n# Nested\nDeep content."), 0o644); err != nil {
		t.Fatal(err)
	}

	// Intermediate real directory containing a symlinked SKILL.md
	intermediateDir := filepath.Join(tmp, "intermediate", "nested")
	if err := os.MkdirAll(intermediateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actualFile, filepath.Join(intermediateDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}

	// Scan root is a symlink to the intermediate directory's parent
	realRoot := filepath.Join(tmp, "intermediate")
	symlinkRoot := filepath.Join(tmp, "symlink-root")
	if err := os.Symlink(realRoot, symlinkRoot); err != nil {
		t.Fatal(err)
	}

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: symlinkRoot,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(skills))
	}
	if skills[0].Name != "nested" {
		t.Errorf("expected nested, got %s", skills[0].Name)
	}
}

func TestScanDir_EmptyDirectory(t *testing.T) {
	tmp := t.TempDir()
	scanRoot := filepath.Join(tmp, "empty-skills")
	if err := os.MkdirAll(scanRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: scanRoot,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 0 {
		t.Fatalf("expected 0 skills, got %d", len(skills))
	}
}

func TestScanDir_NonexistentDirectory(t *testing.T) {
	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: "/nonexistent/path/that/does/not/exist",
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 0 {
		t.Fatalf("expected 0 skills for nonexistent dir, got %d", len(skills))
	}
}

func TestScanDir_NoFrontmatter(t *testing.T) {
	tmp := t.TempDir()
	skillDir := filepath.Join(tmp, "simple-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Write SKILL.md without YAML frontmatter
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Simple Skill\n\nNo frontmatter here."), 0o644); err != nil {
		t.Fatal(err)
	}

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: tmp,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(skills))
	}
	// Name should fall back to directory name
	if skills[0].Name != "simple-skill" {
		t.Errorf("expected name simple-skill, got %s", skills[0].Name)
	}
	if skills[0].Content != "# Simple Skill\n\nNo frontmatter here." {
		t.Errorf("unexpected content: %q", skills[0].Content)
	}
}

func TestScanDir_SkipHiddenEntries(t *testing.T) {
	tmp := t.TempDir()
	// Hidden directory should be skipped
	writeSkillMD(t, filepath.Join(tmp, ".hidden-skill"), "hidden", "hidden", "hidden")
	writeSkillMD(t, filepath.Join(tmp, "visible-skill"), "visible", "visible", "visible")

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: tmp,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill (hidden skipped), got %d", len(skills))
	}
	if skills[0].Name != "visible" {
		t.Errorf("expected visible, got %s", skills[0].Name)
	}
}

func TestScanDir_SkipNonDirectories(t *testing.T) {
	tmp := t.TempDir()
	writeSkillMD(t, filepath.Join(tmp, "real-skill"), "real", "a real skill", "content")
	// Create a regular file at the root level — should be skipped
	os.WriteFile(filepath.Join(tmp, "README.md"), []byte("not a skill"), 0o644)

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: tmp,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(skills))
	}
}

func TestScanDir_BrokenSymlink(t *testing.T) {
	tmp := t.TempDir()
	scanRoot := filepath.Join(tmp, "skills")
	if err := os.MkdirAll(scanRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a broken symlink
	if err := os.Symlink("/nonexistent/target", filepath.Join(scanRoot, "broken")); err != nil {
		t.Fatal(err)
	}
	// Also add a valid skill
	writeSkillMD(t, filepath.Join(scanRoot, "valid"), "valid", "a valid skill", "content")

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: scanRoot,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	// broken symlink should be silently skipped
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill (broken symlink skipped), got %d", len(skills))
	}
	if skills[0].Name != "valid" {
		t.Errorf("expected valid, got %s", skills[0].Name)
	}
}

func TestScanDir_DirectoryWithoutSKILLMD(t *testing.T) {
	tmp := t.TempDir()
	// Directory exists but has no SKILL.md
	if err := os.MkdirAll(filepath.Join(tmp, "empty-skill-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeSkillMD(t, filepath.Join(tmp, "real-skill"), "real", "real", "content")

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: tmp,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(skills))
	}
}

func TestGetSkillContent(t *testing.T) {
	tmp := t.TempDir()
	writeSkillMD(t, filepath.Join(tmp, "my-skill"), "my-skill", "desc", "Full content here.")

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: tmp,
	})

	content, err := scanner.GetSkillContent("my-skill", SourceClaude)
	if err != nil {
		t.Fatal(err)
	}
	if content != "Full content here." {
		t.Errorf("unexpected content: %q", content)
	}
}

func TestGetSkillContent_NotFound(t *testing.T) {
	tmp := t.TempDir()
	writeSkillMD(t, filepath.Join(tmp, "other"), "other", "desc", "body")

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: tmp,
	})

	_, err := scanner.GetSkillContent("nonexistent", SourceClaude)
	if err == nil {
		t.Error("expected error for nonexistent skill")
	}
}

func TestSetSource(t *testing.T) {
	tmp := t.TempDir()
	writeSkillMD(t, filepath.Join(tmp, "sk"), "sk", "d", "c")

	scanner := NewExternalSkillScanner("")
	scanner.SetSource(SourceClaude, tmp)

	skills, err := scanner.ScanSource(SourceClaude)
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 1 {
		t.Fatalf("expected 1 skill, got %d", len(skills))
	}
}

func TestScanSource_Unconfigured(t *testing.T) {
	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{})
	_, err := scanner.ScanSource(SourceClaude)
	if err == nil {
		t.Error("expected error for unconfigured source")
	}
}

func TestScanDir_SimulatesRealClaudeLayout(t *testing.T) {
	// Simulates the real ~/.claude/skills/ layout:
	// - Some directories contain symlinked SKILL.md and references/
	// - Some are themselves symlinks to other directories
	tmp := t.TempDir()

	// 1. Source repository with actual skill content
	repoDir := filepath.Join(tmp, "repo", "skills", "zh-cn", "api-design")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillContent := "---\nname: api-design\ndescription: API design expertise\n---\n\n# API Design\n\nYou are an API design expert."
	if err := os.WriteFile(filepath.Join(repoDir, "SKILL.md"), []byte(skillContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 2. scan root with symlinked SKILL.md inside a real directory
	scanRoot := filepath.Join(tmp, "claude-skills")
	apiDir := filepath.Join(scanRoot, "api-design")
	if err := os.MkdirAll(apiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repoDir, "SKILL.md"), filepath.Join(apiDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repoDir, "references"), filepath.Join(apiDir, "references")); err != nil {
		t.Fatal(err)
	}

	// 3. Another skill as a directory-level symlink
	agentDir := filepath.Join(tmp, "agents", "find-skills")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	findSkillContent := "---\nname: find-skills\ndescription: Find and install skills\n---\n\n# Find Skills\n\nHelps discover skills."
	if err := os.WriteFile(filepath.Join(agentDir, "SKILL.md"), []byte(findSkillContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(agentDir, filepath.Join(scanRoot, "find-skills")); err != nil {
		t.Fatal(err)
	}

	scanner := newExternalSkillScannerFromMap(map[ExternalSkillSource]string{
		SourceClaude: scanRoot,
	})

	skills, err := scanner.ScanAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(skills) != 2 {
		t.Fatalf("expected 2 skills, got %d", len(skills))
	}

	found := map[string]ExternalSkill{}
	for _, sk := range skills {
		found[sk.Name] = sk
	}

	api, ok := found["api-design"]
	if !ok {
		t.Fatal("api-design not found")
	}
	if api.Description != "API design expertise" {
		t.Errorf("wrong description: %s", api.Description)
	}
	if api.Source != SourceClaude {
		t.Errorf("wrong source: %s", api.Source)
	}

	find, ok := found["find-skills"]
	if !ok {
		t.Fatal("find-skills not found")
	}
	if find.Description != "Find and install skills" {
		t.Errorf("wrong description: %s", find.Description)
	}
}
