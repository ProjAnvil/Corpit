package agent

import (
	"fmt"
	"strings"
)

// PromptBuilder constructs the layered system prompt.
//
// Every literal comes from promptStrings (promptstrings.go): a layer must not
// hardcode prose, or the prompt drifts into language mixing. The layer order is
// deliberate — identity first (who am I), then organization (where do I sit),
// then authority (what may I do), then boundaries (where may I do it), then
// behavior (how do I talk).
type PromptBuilder struct {
	profile        Profile
	colleagues     []ColleagueInfo
	reporting      *ReportingLine
	skills         []SkillContent
	memories       []MemorySnippet
	dynamicOffsets *DynamicOffsets
	corpName       string
	corpMission    string
	permissionTier string // "restricted" | "open" | "supervised"
	workspace      *WorkspaceContract
	capabilities   []string // granted capability names
	locale         Locale
}

// ReportingLine is the agent's place in the org tree, injected as its own
// layer and queryable at runtime through the corpit_org_tree tool.
//
// Titles alone do not tell a model who works for it. An executive that cannot
// name its reports has only one way to get work done: do it itself — which is
// the role drift this layer exists to prevent.
type ReportingLine struct {
	// Manager is the direct supervisor. Nil means the agent reports to the
	// user (typically the CEO).
	Manager *ColleagueInfo
	// DirectReports are the agents whose ReportsTo is this agent.
	DirectReports []ColleagueInfo
	// Chain is the full chain of command, nearest first, excluding self.
	Chain []ColleagueInfo
	// DeptDescription is the department's stated purpose, when known.
	DeptDescription string
}

// WorkspaceContract states the agent's filesystem boundaries as ground truth.
type WorkspaceContract struct {
	// ScopeDir is the agent's working directory (CWD).
	ScopeDir string
	// PrivateDir is the agent's personal scratch directory.
	PrivateDir string
	// Narrowed reports whether ScopeDir is stricter than the corp workspace.
	Narrowed bool
}

// SkillContent holds a skill's Level 0 index entry (DSN_33 progressive
// disclosure): Name and Description only. Full instructions are served on
// demand by corpit_skill_view.
type SkillContent struct {
	Name        string
	Description string
	Content     string
}

// MemorySnippet holds a high-importance memory for system prompt injection.
type MemorySnippet struct {
	Category   string
	Content    string
	Importance float64
}

// NewPromptBuilder creates a builder for the given agent profile. The locale
// defaults to the profile's, then to Chinese.
func NewPromptBuilder(profile Profile) *PromptBuilder {
	return &PromptBuilder{profile: profile, locale: ResolveLocale(profile.Locale)}
}

// WithLocale overrides the prompt language.
func (b *PromptBuilder) WithLocale(l Locale) *PromptBuilder {
	b.locale = ResolveLocale(string(l))
	return b
}

// WithCorp sets company context.
func (b *PromptBuilder) WithCorp(name, mission string) *PromptBuilder {
	b.corpName = name
	b.corpMission = mission
	return b
}

// WithColleagues sets the colleague list.
func (b *PromptBuilder) WithColleagues(colleagues []ColleagueInfo) *PromptBuilder {
	b.colleagues = colleagues
	return b
}

// WithReportingLine sets the org-tree slice for this agent.
func (b *PromptBuilder) WithReportingLine(line *ReportingLine) *PromptBuilder {
	b.reporting = line
	return b
}

// WithSkills sets the skill index.
func (b *PromptBuilder) WithSkills(skills []SkillContent) *PromptBuilder {
	b.skills = skills
	return b
}

// WithMemories sets high-importance memories.
func (b *PromptBuilder) WithMemories(memories []MemorySnippet) *PromptBuilder {
	b.memories = memories
	return b
}

// WithDynamicPersonality injects behavioral offsets from the social graph.
func (b *PromptBuilder) WithDynamicPersonality(offsets *DynamicOffsets) *PromptBuilder {
	b.dynamicOffsets = offsets
	return b
}

// WithPermissionTier injects the execution tier as ground truth.
func (b *PromptBuilder) WithPermissionTier(tier string) *PromptBuilder {
	b.permissionTier = tier
	return b
}

// WithCapabilities injects the capability grant set.
func (b *PromptBuilder) WithCapabilities(caps []string) *PromptBuilder {
	b.capabilities = caps
	return b
}

// WithWorkspaceContract injects the filesystem boundary contract.
func (b *PromptBuilder) WithWorkspaceContract(c WorkspaceContract) *PromptBuilder {
	cc := c
	b.workspace = &cc
	return b
}

// Build assembles the system prompt.
func (b *PromptBuilder) Build() string {
	var sb strings.Builder

	b.appendLayer(&sb, b.buildRoleLayer())
	b.appendLayer(&sb, b.buildOrgLayer())
	b.appendLayer(&sb, b.buildReportingLayer())
	b.appendLayer(&sb, b.buildSkillsLayer())
	b.appendLayer(&sb, b.buildMemoryLayer())
	b.appendLayer(&sb, b.buildDynamicLayer())
	b.appendLayer(&sb, b.buildPermissionLayer())
	b.appendLayer(&sb, b.buildAuthorityLayer())
	b.appendLayer(&sb, b.buildWorkspaceLayer())
	b.appendLayer(&sb, b.buildGuidelinesLayer())

	return strings.TrimRight(sb.String(), "\n") + "\n"
}

// appendLayer writes a layer plus a blank separator, skipping empty layers.
func (b *PromptBuilder) appendLayer(sb *strings.Builder, layer string) {
	if strings.TrimSpace(layer) == "" {
		return
	}
	sb.WriteString(layer)
	sb.WriteString("\n\n")
}

func (b *PromptBuilder) buildRoleLayer() string {
	t := stringsFor(b.locale)
	p := b.profile

	var sb strings.Builder
	sb.WriteString(t.RoleHeading + "\n\n")
	sb.WriteString(fmt.Sprintf(t.RoleIntro, p.Name, p.Role, b.corpName))
	sb.WriteString("\n\n")
	sb.WriteString(t.IdentityHeading + "\n")
	sb.WriteString(fmt.Sprintf("- **%s**: %s\n", t.NameLabel, p.Name))
	sb.WriteString(fmt.Sprintf("- **%s**: %s\n", t.PositionLabel, p.Role))
	sb.WriteString(fmt.Sprintf("- **%s**: %s\n", t.DeptLabel, p.Department))
	sb.WriteString(fmt.Sprintf("- **%s**: %s\n", t.LevelLabel, string(p.Level)))
	sb.WriteString(fmt.Sprintf("- **%s**: %s\n", t.ReportsToLabel, b.reportsToDisplay()))

	if p.Personality.Persona != "" {
		sb.WriteString("\n")
		sb.WriteString(t.PersonaHeading + "\n")
		sb.WriteString(p.Personality.Persona)
	}
	return sb.String()
}

// reportsToDisplay resolves the manager from the reporting line (the source of
// truth) rather than the raw ID in the profile.
func (b *PromptBuilder) reportsToDisplay() string {
	t := stringsFor(b.locale)
	if b.reporting != nil && b.reporting.Manager != nil {
		return fmt.Sprintf("%s (%s, %s)", b.reporting.Manager.Name, b.reporting.Manager.Role, b.reporting.Manager.Level)
	}
	if b.profile.ReportsTo != "" {
		return b.profile.ReportsTo
	}
	return t.NoManager
}

func (b *PromptBuilder) buildOrgLayer() string {
	t := stringsFor(b.locale)

	var sb strings.Builder
	sb.WriteString(t.OrgHeading + "\n\n")
	sb.WriteString(fmt.Sprintf(t.CompanyLabel, b.corpName) + "\n")
	if b.corpMission != "" {
		sb.WriteString(fmt.Sprintf(t.MissionLabel, b.corpMission) + "\n")
	}

	if len(b.colleagues) > 0 {
		sb.WriteString("\n" + t.ColleaguesHeading + "\n")
		for _, c := range b.colleagues {
			sb.WriteString(fmt.Sprintf(t.ColleagueLine, c.Name, c.Role, c.Department, string(c.Level)) + "\n")
		}
	}
	return sb.String()
}

// buildReportingLayer renders the agent's position in the org tree. This is the
// "who reports to me" fact an agent needs in order to delegate instead of
// executing — the prompt-level half of the role-drift fix.
func (b *PromptBuilder) buildReportingLayer() string {
	if b.reporting == nil {
		return ""
	}
	t := stringsFor(b.locale)
	r := b.reporting

	var sb strings.Builder
	sb.WriteString(t.ReportingHeading + "\n\n")
	if r.DeptDescription != "" {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", t.DeptLabel, r.DeptDescription))
	}

	sb.WriteString(fmt.Sprintf("- %s: ", t.ManagerLabel))
	if r.Manager == nil {
		sb.WriteString(t.NoManager + "\n")
	} else {
		sb.WriteString(fmt.Sprintf("%s (%s, %s)\n", r.Manager.Name, r.Manager.Role, r.Manager.Level))
	}

	sb.WriteString(fmt.Sprintf("- %s: ", t.ReportsLabel))
	if len(r.DirectReports) == 0 {
		sb.WriteString(t.NoReports + "\n")
	} else {
		sb.WriteString("\n")
		for _, d := range r.DirectReports {
			sb.WriteString(fmt.Sprintf("  - %s — %s (%s)\n", d.Name, d.Role, d.Level))
		}
	}

	if len(r.Chain) > 1 {
		names := make([]string, 0, len(r.Chain))
		for _, c := range r.Chain {
			names = append(names, c.Name)
		}
		sb.WriteString(fmt.Sprintf("- %s: %s\n", t.ChainLabel, strings.Join(names, " → ")))
	}
	return sb.String()
}

func (b *PromptBuilder) buildSkillsLayer() string {
	if len(b.skills) == 0 {
		return ""
	}
	t := stringsFor(b.locale)

	var sb strings.Builder
	sb.WriteString(t.SkillsHeading + "\n\n")
	sb.WriteString(t.SkillsIntro + "\n\n")
	for _, s := range b.skills {
		desc := s.Description
		if desc == "" {
			desc = t.NoDescription
		}
		sb.WriteString(fmt.Sprintf("- **%s** — %s\n", s.Name, desc))
	}
	return sb.String()
}

func (b *PromptBuilder) buildMemoryLayer() string {
	if len(b.memories) == 0 {
		return ""
	}
	t := stringsFor(b.locale)

	var sb strings.Builder
	sb.WriteString(t.MemoryHeading + "\n\n")
	sb.WriteString(t.MemoryIntro + "\n\n")
	for i, m := range b.memories {
		sb.WriteString(fmt.Sprintf(t.MemoryLine, i+1, m.Category, m.Importance, m.Content) + "\n")
	}
	return sb.String()
}

func (b *PromptBuilder) buildDynamicLayer() string {
	if b.dynamicOffsets == nil {
		return ""
	}
	t := stringsFor(b.locale)
	return t.RelationshipHeading + "\n\n" + b.dynamicOffsets.ContextSnippet
}

// buildPermissionLayer states the execution tier as ground truth, so the agent
// does not guess or fabricate approval flows.
func (b *PromptBuilder) buildPermissionLayer() string {
	t := stringsFor(b.locale)
	switch b.permissionTier {
	case "open":
		return t.PermissionHeading + "\n\n" + t.PermissionOpen
	case "restricted":
		return t.PermissionHeading + "\n\n" + t.PermissionRestricted
	case "supervised":
		return t.PermissionHeading + "\n\n" + t.PermissionSupervised
	default:
		return ""
	}
}

// buildAuthorityLayer states the grant set and the explicit prohibitions. The
// "not granted" block is what stops an agent from inventing an execution
// reason from its title.
func (b *PromptBuilder) buildAuthorityLayer() string {
	if len(b.capabilities) == 0 {
		return ""
	}
	t := stringsFor(b.locale)

	granted := make(map[string]bool, len(b.capabilities))
	for _, c := range b.capabilities {
		granted[c] = true
	}

	var sb strings.Builder
	sb.WriteString(t.AuthorityHeading + "\n\n")
	sb.WriteString(t.AuthorityIntro + "\n")
	for _, c := range b.capabilities {
		label := t.CapabilityLabels[c]
		if label == "" {
			label = c
		}
		sb.WriteString(fmt.Sprintf("- `%s` — %s\n", c, label))
	}

	var missing []string
	for _, c := range []string{"exec.shell", "exec.python", "file.write", "task.assign", "room.members"} {
		if granted[c] {
			continue
		}
		missing = append(missing, fmt.Sprintf("`%s` (%s)", c, t.CapabilityLabels[c]))
	}
	if len(missing) > 0 {
		sb.WriteString("\n" + t.AuthorityDeniedHead + "\n")
		for _, m := range missing {
			sb.WriteString("- " + m + "\n")
		}
		sb.WriteString("\n" + t.AuthorityDelegate + "\n")
	}
	return sb.String()
}

func (b *PromptBuilder) buildWorkspaceLayer() string {
	if b.workspace == nil || b.workspace.ScopeDir == "" {
		return ""
	}
	t := stringsFor(b.locale)
	w := b.workspace

	var sb strings.Builder
	sb.WriteString(t.WorkspaceHeading + "\n\n")
	sb.WriteString(fmt.Sprintf(t.WorkspaceScope, w.ScopeDir))
	if w.Narrowed {
		sb.WriteString(t.WorkspaceNarrowed)
	}
	sb.WriteString("\n\n")
	sb.WriteString(t.WorkspaceRule1 + "\n")
	if w.PrivateDir != "" {
		sb.WriteString(fmt.Sprintf(t.WorkspaceRule2, w.PrivateDir) + "\n")
	}
	sb.WriteString(t.WorkspaceRule3 + "\n")
	return sb.String()
}

// buildGuidelinesLayer renders behavior rules only.
//
// Tool usage is deliberately absent: tool descriptions already reach the model
// through the tool schema, and a second copy in prose silently drifts from the
// registry (the previous copy still named Bash years after it was removed).
func (b *PromptBuilder) buildGuidelinesLayer() string {
	t := stringsFor(b.locale)

	var sb strings.Builder
	sb.WriteString(t.GuidelinesHeading + "\n\n")
	if t.GuidelinesIntro != "" {
		sb.WriteString(t.GuidelinesIntro + "\n")
	}
	for _, rule := range t.GuidelineRules {
		sb.WriteString(rule + "\n")
	}
	return sb.String()
}
