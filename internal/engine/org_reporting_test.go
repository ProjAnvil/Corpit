package engine

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// orgReportingFixture builds a three-level org: CEO ← VP ← IC.
func orgReportingFixture(t *testing.T) (eng *Engine, ceo, vp, ic *repository.Agent) {
	t.Helper()
	eng, corp, db := ccReadyEngine(t)
	repo := repository.NewAgentRepo(db.DB)

	mk := func(name, role, level, reportsTo string) *repository.Agent {
		ag := &repository.Agent{
			CorpID: corp.ID, Name: name, Role: role, Level: level,
			ReportsTo: reportsTo, Provider: "ccmock", Model: "cc",
			Config: "{}", Status: "idle",
		}
		require.NoError(t, repo.Create(t.Context(), ag))
		return ag
	}
	ceo = mk("Alice", "CEO", "CEO", "")
	vp = mk("Bob", "CTO", "VP", ceo.ID)
	ic = mk("Dan", "SWE", "IC", vp.ID)
	return eng, ceo, vp, ic
}

// TestReportingLineFor_ThreeLevels covers the org-tree read path shared by the
// prompt layer and the corpit_org_tree tool.
func TestReportingLineFor_ThreeLevels(t *testing.T) {
	eng, ceo, vp, ic := orgReportingFixture(t)
	ctx := context.Background()

	ceoLine, err := eng.ReportingLineFor(ctx, ceo.ID)
	require.NoError(t, err)
	assert.Nil(t, ceoLine.Manager, "the CEO reports to the user, not to an agent")
	require.Len(t, ceoLine.DirectReports, 1)
	assert.Equal(t, "Bob", ceoLine.DirectReports[0].Name)
	assert.Empty(t, ceoLine.Chain)

	vpLine, err := eng.ReportingLineFor(ctx, vp.ID)
	require.NoError(t, err)
	require.NotNil(t, vpLine.Manager)
	assert.Equal(t, "Alice", vpLine.Manager.Name)
	require.Len(t, vpLine.DirectReports, 1)
	assert.Equal(t, "Dan", vpLine.DirectReports[0].Name)
	require.Len(t, vpLine.Chain, 1)
	assert.Equal(t, "Alice", vpLine.Chain[0].Name)

	icLine, err := eng.ReportingLineFor(ctx, ic.ID)
	require.NoError(t, err)
	require.NotNil(t, icLine.Manager)
	assert.Equal(t, "Bob", icLine.Manager.Name)
	assert.Empty(t, icLine.DirectReports)
	assert.Equal(t, []string{"Bob", "Alice"}, []string{icLine.Chain[0].Name, icLine.Chain[1].Name})
}

// TestOrgTreeFor_RendersTree covers the tool payload.
func TestOrgTreeFor_RendersTree(t *testing.T) {
	eng, _, vp, _ := orgReportingFixture(t)

	view, err := eng.OrgTreeFor(context.Background(), vp.ID)
	require.NoError(t, err)
	assert.Equal(t, "Bob", view.Name)
	assert.Equal(t, "VP", view.Level)
	assert.Contains(t, view.Manager, "Alice")
	assert.Equal(t, []string{"Dan (SWE, IC)"}, view.DirectReports)
	assert.Contains(t, view.Tree, "Alice")
	assert.Contains(t, view.Tree, "Dan")
}

// TestReportingLineFor_UnknownAgent: a missing agent is an error, not a silent
// empty tree — the caller must not present "nobody" as a fact.
func TestReportingLineFor_UnknownAgent(t *testing.T) {
	eng, _, _, _ := orgReportingFixture(t)
	_, err := eng.ReportingLineFor(context.Background(), "nope")
	require.Error(t, err)
}
