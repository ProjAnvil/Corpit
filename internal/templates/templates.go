// Package templates holds the built-in corp templates. Templates ship as
// embedded YAML resources: adding a template means dropping a new file into
// corps/ with no Go code change, and the binary always carries a template set
// that matches its own build.
package templates

import (
	"embed"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed corps/*.yaml
var corpsFS embed.FS

// DefaultID is the template every pre-existing corp falls back to. Changing it
// would silently re-shape every company already on disk.
const DefaultID = "it-studio"

// Controlled vocabularies. level drives the MCP tool matrix (toolsForLevel),
// category drives UI grouping, temperament maps to LLM temperature, and skills
// must name a bundled soft-skill package.
var (
	validLevels       = []string{"CEO", "VP", "Manager", "IC"}
	validCategories   = []string{"executive", "engineering", "product", "operations"}
	validTemperaments = []string{"steady", "balanced", "lively"}
	validSkills       = []string{"structured-breakdown", "five-whys", "divergent-thinking", "stakeholder-perspective"}
)

// Department is one org unit inside a template.
type Department struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Role is a position template: the blueprint an Agent is hired from.
type Role struct {
	Name        string   `yaml:"name"`
	DisplayName string   `yaml:"display_name"`
	Level       string   `yaml:"level"`
	Category    string   `yaml:"category"`
	MaxCount    int      `yaml:"max_count"`
	Skills      []string `yaml:"skills"`
	Persona     string   `yaml:"persona"`
	// Capabilities narrows or widens the level's default grant set for this
	// position. Omit it to inherit the level default; list it to pin the exact
	// powers (e.g. an executive role that must never run commands simply
	// repeats the executive set without exec.shell).
	Capabilities []string `yaml:"capabilities"`
}

// Member is one pre-seeded employee. ReportsTo names another Member in the
// same Team and must appear earlier in the list, because seeding creates
// members in order and resolves the reporting line as it goes.
type Member struct {
	Name        string `yaml:"name"`
	Role        string `yaml:"role"`
	Department  string `yaml:"department"`
	ReportsTo   string `yaml:"reports_to"`
	Temperament string `yaml:"temperament"`
}

// CorpTemplate is a complete company blueprint.
type CorpTemplate struct {
	ID          string       `yaml:"id"`
	Name        string       `yaml:"name"`
	Mission     string       `yaml:"mission"`
	Summary     string       `yaml:"summary"`
	Departments []Department `yaml:"departments"`
	Roles       []Role       `yaml:"roles"`
	Team        []Member     `yaml:"team"`
}

var (
	once     sync.Once
	cached   []*CorpTemplate
	cacheErr error
)

// All returns every embedded template sorted by ID. The YAML is parsed and
// validated exactly once per process.
func All() ([]*CorpTemplate, error) {
	once.Do(func() { cached, cacheErr = load() })
	return cached, cacheErr
}

// Get returns the template with the given ID.
func Get(id string) (*CorpTemplate, error) {
	all, err := All()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(all))
	for _, t := range all {
		if t.ID == id {
			return t, nil
		}
		ids = append(ids, t.ID)
	}
	return nil, fmt.Errorf("unknown corp template %q (available: %s)", id, strings.Join(ids, ", "))
}

func load() ([]*CorpTemplate, error) {
	entries, err := fs.ReadDir(corpsFS, "corps")
	if err != nil {
		return nil, fmt.Errorf("read embedded template dir: %w", err)
	}

	var out []*CorpTemplate
	seen := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		data, err := corpsFS.ReadFile("corps/" + entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", entry.Name(), err)
		}
		var tmpl CorpTemplate
		if err := yaml.Unmarshal(data, &tmpl); err != nil {
			return nil, fmt.Errorf("parse %s: %w", entry.Name(), err)
		}
		// Block scalars end with a newline by syntax, not by intent. Trim here
		// so no consumer has to remember to do it.
		for i := range tmpl.Roles {
			tmpl.Roles[i].Persona = strings.TrimSpace(tmpl.Roles[i].Persona)
		}
		if err := validate(&tmpl); err != nil {
			return nil, fmt.Errorf("template %s: %w", entry.Name(), err)
		}
		if _, dup := seen[tmpl.ID]; dup {
			return nil, fmt.Errorf("duplicate template id %q in %s", tmpl.ID, entry.Name())
		}
		seen[tmpl.ID] = struct{}{}
		out = append(out, &tmpl)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no corp templates embedded")
	}
	slices.SortFunc(out, func(a, b *CorpTemplate) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func validate(t *CorpTemplate) error {
	if t.ID == "" {
		return fmt.Errorf("id is required")
	}
	if t.Name == "" {
		return fmt.Errorf("name is required")
	}
	if len(t.Roles) == 0 {
		return fmt.Errorf("at least one role is required")
	}
	if len(t.Team) == 0 {
		return fmt.Errorf("at least one team member is required")
	}
	// Mission and Summary are printed by the CLI picker and returned by the
	// templates API, so an empty one renders as a blank line rather than
	// failing where a human would notice.
	if t.Mission == "" {
		return fmt.Errorf("mission is required")
	}
	if t.Summary == "" {
		return fmt.Errorf("summary is required")
	}

	depts := make(map[string]struct{}, len(t.Departments))
	for _, d := range t.Departments {
		if d.Name == "" {
			return fmt.Errorf("department name is required")
		}
		if _, dup := depts[d.Name]; dup {
			return fmt.Errorf("duplicate department %q", d.Name)
		}
		depts[d.Name] = struct{}{}
	}

	roleByName := make(map[string]struct{}, len(t.Roles))
	displayNames := make(map[string]struct{}, len(t.Roles))
	ceos := 0
	for _, r := range t.Roles {
		switch {
		case r.Name == "":
			return fmt.Errorf("role name is required")
		case r.DisplayName == "":
			return fmt.Errorf("role %q: display_name is required", r.Name)
		case r.Persona == "":
			return fmt.Errorf("role %q: persona is required", r.Name)
		}
		if _, dup := roleByName[r.Name]; dup {
			return fmt.Errorf("duplicate role name %q", r.Name)
		}
		roleByName[r.Name] = struct{}{}
		// applyRoleDefaultSkills matches templates to agents by display name,
		// so two roles sharing one would silently collide at boot.
		if _, dup := displayNames[r.DisplayName]; dup {
			return fmt.Errorf("duplicate display_name %q (agents are matched to templates by it)", r.DisplayName)
		}
		displayNames[r.DisplayName] = struct{}{}

		if !slices.Contains(validLevels, r.Level) {
			return fmt.Errorf("role %q: invalid level %q", r.Name, r.Level)
		}
		if r.Level == "CEO" {
			ceos++
		}
		if !slices.Contains(validCategories, r.Category) {
			return fmt.Errorf("role %q: invalid category %q", r.Name, r.Category)
		}
		if r.MaxCount < 0 {
			return fmt.Errorf("role %q: max_count must be >= 0", r.Name)
		}
		for _, s := range r.Skills {
			if !slices.Contains(validSkills, s) {
				return fmt.Errorf("role %q: unknown skill %q", r.Name, s)
			}
		}
	}
	if ceos != 1 {
		return fmt.Errorf("exactly one CEO-level role is required, found %d", ceos)
	}

	seenMembers := make(map[string]struct{}, len(t.Team))
	for _, m := range t.Team {
		if m.Name == "" {
			return fmt.Errorf("team member name is required")
		}
		if _, dup := seenMembers[m.Name]; dup {
			return fmt.Errorf("duplicate team member %q", m.Name)
		}
		if m.ReportsTo == m.Name {
			return fmt.Errorf("team member %q reports to themselves", m.Name)
		}
		// Checked before this member is recorded: seeding walks the list in
		// order, so a manager must already exist — and a self-reference would
		// otherwise slip through by matching the entry inserted just above.
		if m.ReportsTo != "" {
			if _, ok := seenMembers[m.ReportsTo]; !ok {
				return fmt.Errorf("team member %q reports_to %q, which is not seeded before them", m.Name, m.ReportsTo)
			}
		}

		if _, ok := roleByName[m.Role]; !ok {
			return fmt.Errorf("team member %q references unknown role %q", m.Name, m.Role)
		}
		if _, ok := depts[m.Department]; !ok {
			return fmt.Errorf("team member %q references unknown department %q", m.Name, m.Department)
		}
		if !slices.Contains(validTemperaments, m.Temperament) {
			return fmt.Errorf("team member %q: invalid temperament %q", m.Name, m.Temperament)
		}
		seenMembers[m.Name] = struct{}{}
	}
	return nil
}
