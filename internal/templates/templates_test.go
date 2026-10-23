package templates

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shippedIDs are the templates this build must carry.
var shippedIDs = []string{
	"content-studio", "game-studio", "growth-agency", "it-studio", "research-lab",
}

func TestAll_LoadsEveryEmbeddedTemplate(t *testing.T) {
	all, err := All()
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(all), len(shippedIDs), "the shipped template set must be complete")

	got := make([]string, 0, len(all))
	for _, tmpl := range all {
		got = append(got, tmpl.ID)
	}
	// Adding a template is meant to be a matter of dropping in a YAML file, so
	// this must not break when one more shows up.
	for _, want := range shippedIDs {
		assert.Contains(t, got, want)
	}
	assert.True(t, slices.IsSorted(got), "templates must come back sorted by id")
}

func TestAll_ParsesOnce(t *testing.T) {
	first, err := All()
	require.NoError(t, err)
	second, err := All()
	require.NoError(t, err)

	require.NotEmpty(t, first)
	// Identical pointers prove the YAML was parsed once and cached, not
	// re-parsed on every call — a plain Equal here would pass either way.
	assert.Same(t, first[0], second[0])
}

func TestGet_KnownTemplate(t *testing.T) {
	tmpl, err := Get("game-studio")
	require.NoError(t, err)
	assert.Equal(t, "独立游戏工作室", tmpl.Name)
	assert.NotEmpty(t, tmpl.Mission)
	assert.NotEmpty(t, tmpl.Summary)
	assert.Len(t, tmpl.Departments, 4)
	assert.Len(t, tmpl.Roles, 12)
	assert.Len(t, tmpl.Team, 5)

	// Numbers alone would not catch a template whose roles got swapped out.
	displayNames := make([]string, 0, len(tmpl.Roles))
	for _, r := range tmpl.Roles {
		displayNames = append(displayNames, r.DisplayName)
	}
	for _, want := range []string{"制作人", "主设计师", "客户端工程师", "概念美术"} {
		assert.Contains(t, displayNames, want)
	}
}

func TestGet_UnknownTemplate(t *testing.T) {
	_, err := Get("law-firm")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown corp template")
	assert.Contains(t, err.Error(), "it-studio", "the error must list what is actually available")
}

func TestDefaultID_IsResolvable(t *testing.T) {
	tmpl, err := Get(DefaultID)
	require.NoError(t, err)
	assert.Equal(t, "it-studio", tmpl.ID)
}

// TestITStudio_Contract guards the template every pre-existing corp is pinned
// to. Changing these numbers silently re-seeds companies already on disk.
func TestITStudio_Contract(t *testing.T) {
	tmpl, err := Get("it-studio")
	require.NoError(t, err)

	assert.Len(t, tmpl.Departments, 3)
	assert.Len(t, tmpl.Roles, 16)
	assert.Len(t, tmpl.Team, 4)

	names := make([]string, 0, len(tmpl.Team))
	for _, m := range tmpl.Team {
		names = append(names, m.Name)
	}
	assert.Equal(t, []string{"Alice Chen", "Bob Wu", "Diana Zhang", "Charlie Li"}, names)
	assert.Equal(t, "以 AI 驱动的精英团队，高效交付卓越的软件产品", tmpl.Mission)
}

func TestEveryTemplate_ExactlyOneCEO(t *testing.T) {
	all, err := All()
	require.NoError(t, err)
	for _, tmpl := range all {
		ceos := 0
		for _, r := range tmpl.Roles {
			if r.Level == "CEO" {
				ceos++
			}
		}
		assert.Equal(t, 1, ceos, "template %s must define exactly one CEO", tmpl.ID)
	}
}

func TestEveryTemplate_FirstTeamMemberIsTheCEO(t *testing.T) {
	all, err := All()
	require.NoError(t, err)
	for _, tmpl := range all {
		roleOf := func(name string) string {
			for _, r := range tmpl.Roles {
				if r.Name == name {
					return r.Level
				}
			}
			return ""
		}
		require.NotEmpty(t, tmpl.Team, tmpl.ID)
		assert.Equal(t, "CEO", roleOf(tmpl.Team[0].Role),
			"template %s must seed its CEO first so the reporting chain resolves", tmpl.ID)
		assert.Empty(t, tmpl.Team[0].ReportsTo, "template %s: the CEO reports to nobody", tmpl.ID)
	}
}

func TestEveryTemplate_RolesAndTeamResolve(t *testing.T) {
	all, err := All()
	require.NoError(t, err)
	for _, tmpl := range all {
		roles := make(map[string]Role, len(tmpl.Roles))
		for _, r := range tmpl.Roles {
			_, dup := roles[r.Name]
			require.False(t, dup, "template %s has duplicate role name %s", tmpl.ID, r.Name)
			roles[r.Name] = r
			assert.NotEmpty(t, r.Persona, "template %s role %s needs a persona", tmpl.ID, r.Name)
			assert.NotEmpty(t, r.DisplayName, "template %s role %s needs a display name", tmpl.ID, r.Name)
		}

		depts := make(map[string]struct{}, len(tmpl.Departments))
		for _, d := range tmpl.Departments {
			depts[d.Name] = struct{}{}
		}

		seeded := make(map[string]struct{}, len(tmpl.Team))
		for _, m := range tmpl.Team {
			_, ok := roles[m.Role]
			assert.True(t, ok, "template %s: member %s references unknown role %s", tmpl.ID, m.Name, m.Role)
			_, ok = depts[m.Department]
			assert.True(t, ok, "template %s: member %s references unknown department %s", tmpl.ID, m.Name, m.Department)
			if m.ReportsTo != "" {
				_, ok = seeded[m.ReportsTo]
				assert.True(t, ok, "template %s: member %s reports to %s, seeded too late", tmpl.ID, m.Name, m.ReportsTo)
			}
			seeded[m.Name] = struct{}{}
		}
	}
}

func TestEveryTemplate_TeamCoversMultipleLevels(t *testing.T) {
	all, err := All()
	require.NoError(t, err)
	for _, tmpl := range all {
		levels := make(map[string]struct{})
		for _, m := range tmpl.Team {
			for _, r := range tmpl.Roles {
				if r.Name == m.Role {
					levels[r.Level] = struct{}{}
				}
			}
		}
		assert.Contains(t, levels, "CEO", "template %s must seed a CEO", tmpl.ID)
		assert.True(t, len(levels) >= 3,
			"template %s seeds %d distinct levels; a one-person company still needs a chain to delegate through",
			tmpl.ID, len(levels))
	}
}

// validTemplate is the smallest template validate() should accept.
func validTemplate() CorpTemplate {
	return CorpTemplate{
		ID:          "test",
		Name:        "Test Co",
		Mission:     "m",
		Summary:     "s",
		Departments: []Department{{Name: "D", Description: "d"}},
		Roles: []Role{{
			Name: "ceo", DisplayName: "CEO", Level: "CEO",
			Category: "executive", MaxCount: 1, Persona: "p",
		}},
		Team: []Member{{Name: "A", Role: "ceo", Department: "D", Temperament: "steady"}},
	}
}

// TestValidate_RejectsMalformedTemplates covers validate() itself. Without it,
// emptying validate() out would still leave every other test green.
func TestValidate_RejectsMalformedTemplates(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*CorpTemplate)
		wantErr string
	}{
		{
			name:    "missing id",
			mutate:  func(t *CorpTemplate) { t.ID = "" },
			wantErr: "id is required",
		},
		{
			name:    "missing name",
			mutate:  func(t *CorpTemplate) { t.Name = "" },
			wantErr: "name is required",
		},
		{
			name:    "missing mission",
			mutate:  func(t *CorpTemplate) { t.Mission = "" },
			wantErr: "mission is required",
		},
		{
			name:    "missing summary",
			mutate:  func(t *CorpTemplate) { t.Summary = "" },
			wantErr: "summary is required",
		},
		{
			name:    "no roles",
			mutate:  func(t *CorpTemplate) { t.Roles = nil },
			wantErr: "at least one role",
		},
		{
			name:    "no team",
			mutate:  func(t *CorpTemplate) { t.Team = nil },
			wantErr: "at least one team member",
		},
		{
			name:    "invalid level",
			mutate:  func(t *CorpTemplate) { t.Roles[0].Level = "Overlord" },
			wantErr: "invalid level",
		},
		{
			name:    "invalid category",
			mutate:  func(t *CorpTemplate) { t.Roles[0].Category = "vibes" },
			wantErr: "invalid category",
		},
		{
			name:    "missing persona",
			mutate:  func(t *CorpTemplate) { t.Roles[0].Persona = "" },
			wantErr: "persona is required",
		},
		{
			name:    "unknown skill",
			mutate:  func(t *CorpTemplate) { t.Roles[0].Skills = []string{"mind-reading"} },
			wantErr: "unknown skill",
		},
		{
			name:    "negative max_count",
			mutate:  func(t *CorpTemplate) { t.Roles[0].MaxCount = -1 },
			wantErr: "max_count",
		},
		{
			name: "no CEO",
			mutate: func(t *CorpTemplate) {
				t.Roles[0].Level = "IC"
			},
			wantErr: "exactly one CEO-level role",
		},
		{
			name: "two CEOs",
			mutate: func(t *CorpTemplate) {
				t.Roles = append(t.Roles, Role{
					Name: "co-ceo", DisplayName: "联席 CEO", Level: "CEO",
					Category: "executive", Persona: "p",
				})
			},
			wantErr: "exactly one CEO-level role",
		},
		{
			name: "duplicate display name",
			mutate: func(t *CorpTemplate) {
				t.Roles = append(t.Roles, Role{
					Name: "twin", DisplayName: "CEO", Level: "IC",
					Category: "engineering", Persona: "p",
				})
			},
			wantErr: "duplicate display_name",
		},
		{
			name:    "team references unknown role",
			mutate:  func(t *CorpTemplate) { t.Team[0].Role = "wizard" },
			wantErr: "unknown role",
		},
		{
			name:    "team references unknown department",
			mutate:  func(t *CorpTemplate) { t.Team[0].Department = "Narnia" },
			wantErr: "unknown department",
		},
		{
			name:    "invalid temperament",
			mutate:  func(t *CorpTemplate) { t.Team[0].Temperament = "moody" },
			wantErr: "invalid temperament",
		},
		{
			name:    "member reports to themselves",
			mutate:  func(t *CorpTemplate) { t.Team[0].ReportsTo = "A" },
			wantErr: "reports to themselves",
		},
		{
			name: "member reports to someone seeded later",
			mutate: func(t *CorpTemplate) {
				t.Roles = append(t.Roles, Role{
					Name: "ic", DisplayName: "工程师", Level: "IC",
					Category: "engineering", Persona: "p",
				})
				t.Team = []Member{
					{Name: "B", Role: "ic", Department: "D", ReportsTo: "A", Temperament: "steady"},
					{Name: "A", Role: "ceo", Department: "D", Temperament: "steady"},
				}
			},
			wantErr: "not seeded before them",
		},
		{
			name:    "duplicate team member",
			mutate:  func(t *CorpTemplate) { t.Team = append(t.Team, t.Team[0]) },
			wantErr: "duplicate team member",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpl := validTemplate()
			tc.mutate(&tmpl)

			err := validate(&tmpl)
			require.Error(t, err, "validate must reject a template with %s", tc.name)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestValidate_AcceptsTheSmallestValidTemplate(t *testing.T) {
	tmpl := validTemplate()
	require.NoError(t, validate(&tmpl))
}
