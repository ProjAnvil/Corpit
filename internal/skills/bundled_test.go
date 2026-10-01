package skills

import (
	"regexp"
	"strings"
	"testing"
)

func TestListBundledSkills(t *testing.T) {
	got, err := List()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"divergent-thinking":      false,
		"structured-breakdown":    false,
		"five-whys":               false,
		"stakeholder-perspective": false,
	}
	for _, s := range got {
		if _, ok := want[s.Name]; !ok {
			t.Errorf("unexpected bundled skill %q", s.Name)
			continue
		}
		want[s.Name] = true
		if s.Description == "" {
			t.Errorf("%s: empty description", s.Name)
		}
		if len(s.Description) > 1024 {
			t.Errorf("%s: description %d chars > 1024 (open-spec limit)", s.Name, len(s.Description))
		}
		if s.Content == "" || !strings.Contains(s.Content, "---") {
			t.Errorf("%s: content missing or lacks frontmatter", s.Name)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("missing bundled skill %q", name)
		}
	}
}

func TestContent(t *testing.T) {
	c, err := Content("five-whys")
	if err != nil {
		t.Fatal(err)
	}
	if len(c) == 0 {
		t.Fatal("empty content")
	}
	if !strings.Contains(c, "name: five-whys") {
		t.Error("content should retain its frontmatter")
	}
}

func TestContentRejectsUnknownAndTraversal(t *testing.T) {
	if _, err := Content("no-such-skill"); err == nil {
		t.Fatal("want error for unknown skill")
	}
	if _, err := Content("../bundled"); err == nil {
		t.Fatal("want error for traversal attempt")
	}
	if _, err := Content("a_b"); err == nil {
		t.Fatal("want error for invalid name charset")
	}
	if _, err := Content(""); err == nil {
		t.Fatal("want error for empty name")
	}
}

func TestNameMatchesDirAndCharset(t *testing.T) {
	nameRe := regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if !nameRe.MatchString(s.Name) {
			t.Errorf("%s: name violates open-spec charset", s.Name)
		}
		if len(s.Name) > 64 {
			t.Errorf("%s: name longer than 64 chars", s.Name)
		}
		// Directory-name agreement (agentskills.io rule): Content must resolve
		// every listed name, proving dir == frontmatter name.
		if _, err := Content(s.Name); err != nil {
			t.Errorf("%s: directory mismatch: %v", s.Name, err)
		}
	}
}

func TestParseFrontmatterIgnoresUnknownKeys(t *testing.T) {
	name, desc := parseFrontmatter("---\nlicense: MIT\nname: x-skill\nmetadata:\n  author: someone\ndescription: does things\n---\nbody")
	if name != "x-skill" || desc != "does things" {
		t.Fatalf("got name=%q desc=%q", name, desc)
	}
	name, desc = parseFrontmatter("no frontmatter here")
	if name != "" || desc != "" {
		t.Fatalf("non-frontmatter content should yield empty fields, got %q/%q", name, desc)
	}
}
