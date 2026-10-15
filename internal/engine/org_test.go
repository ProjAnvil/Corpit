package engine_test

import (
	"context"
	"testing"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/engine"
	"github.com/ProjAnvil/Corpit/internal/storage"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newOrgManager(db *storage.DB, corpID string) (*engine.OrgManager, *engine.EventBus) {
	eventBus := engine.NewEventBus()
	return engine.NewOrgManager(
		repository.NewAgentRepo(db.DB),
		repository.NewDeptRepo(db.DB),
		corpID,
		eventBus,
	), eventBus
}

func TestOrgManager_HireAgent(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newOrgManager(db, corp.ID)
	ctx := context.Background()

	var hired engine.Event
	eventBus.Subscribe(engine.EventAgentHired, func(e engine.Event) {
		hired = e
	})

	ag, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name:     "Alice",
		Role:     "SWE",
		Level:    "IC",
		Provider: "langchain",
		Model:    "sonnet",
	})
	require.NoError(t, err)
	assert.NotEmpty(t, ag.ID)
	assert.Equal(t, "Alice", ag.Name)
	assert.Equal(t, "idle", ag.Status)

	assert.Equal(t, engine.EventAgentHired, hired.Type)
	assert.Equal(t, ag.ID, hired.AgentID)
}

func TestOrgManager_HireAgent_WithDept(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newOrgManager(db, corp.ID)
	ctx := context.Background()

	dept, err := mgr.CreateDepartment(ctx, "Engineering", "Eng team")
	require.NoError(t, err)

	ag, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name:     "Bob",
		Role:     "SWE",
		Level:    "IC",
		DeptName: "Engineering",
		Provider: "langchain",
		Model:    "sonnet",
	})
	require.NoError(t, err)
	assert.Equal(t, dept.ID, ag.DeptID)
}

func TestOrgManager_FireAgent_ReassignsSubordinates(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newOrgManager(db, corp.ID)
	ctx := context.Background()

	var firedEvent engine.Event
	eventBus.Subscribe(engine.EventAgentFired, func(e engine.Event) {
		firedEvent = e
	})

	// Create hierarchy: CEO -> VP -> IC1, IC2
	ceo, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "CEO", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5",
	})
	require.NoError(t, err)

	vp, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "VP", Role: "VP", Level: "VP", Provider: "langchain", Model: "claude-sonnet-4-5",
		ReportsTo: ceo.ID,
	})
	require.NoError(t, err)

	ic1, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "IC1", Role: "SWE", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5",
		ReportsTo: vp.ID,
	})
	require.NoError(t, err)

	ic2, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "IC2", Role: "SWE", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5",
		ReportsTo: vp.ID,
	})
	require.NoError(t, err)

	// Fire the VP -> IC1 and IC2 should now report to CEO
	require.NoError(t, mgr.FireAgent(ctx, vp.ID))
	assert.Equal(t, engine.EventAgentFired, firedEvent.Type)

	agentRepo := repository.NewAgentRepo(db.DB)
	gotIC1, err := agentRepo.GetByID(ctx, ic1.ID)
	require.NoError(t, err)
	assert.Equal(t, ceo.ID, gotIC1.ReportsTo)

	gotIC2, err := agentRepo.GetByID(ctx, ic2.ID)
	require.NoError(t, err)
	assert.Equal(t, ceo.ID, gotIC2.ReportsTo)
}

func TestOrgManager_PromoteAgent(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newOrgManager(db, corp.ID)
	ctx := context.Background()

	var promoted engine.Event
	eventBus.Subscribe(engine.EventAgentPromoted, func(e engine.Event) {
		promoted = e
	})

	ag, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "Alice", Role: "SWE", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5",
	})
	require.NoError(t, err)

	require.NoError(t, mgr.PromoteAgent(ctx, ag.ID, agent.LevelManager, "Tech Lead"))
	assert.Equal(t, engine.EventAgentPromoted, promoted.Type)

	agentRepo := repository.NewAgentRepo(db.DB)
	got, err := agentRepo.GetByID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, "Manager", got.Level)
	assert.Equal(t, "Tech Lead", got.Role)
}

func TestOrgManager_ReassignAgent(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, eventBus := newOrgManager(db, corp.ID)
	ctx := context.Background()

	var reassigned engine.Event
	eventBus.Subscribe(engine.EventAgentReassigned, func(e engine.Event) {
		reassigned = e
	})

	dept1, err := mgr.CreateDepartment(ctx, "Eng", "Engineering")
	require.NoError(t, err)
	dept2, err := mgr.CreateDepartment(ctx, "QA", "Quality Assurance")
	require.NoError(t, err)

	ag, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "Alice", Role: "SWE", Level: "IC", DeptID: dept1.ID,
		Provider: "langchain", Model: "claude-sonnet-4-5",
	})
	require.NoError(t, err)

	require.NoError(t, mgr.ReassignAgent(ctx, ag.ID, dept2.ID, ""))
	assert.Equal(t, engine.EventAgentReassigned, reassigned.Type)

	agentRepo := repository.NewAgentRepo(db.DB)
	got, err := agentRepo.GetByID(ctx, ag.ID)
	require.NoError(t, err)
	assert.Equal(t, dept2.ID, got.DeptID)
}

func TestOrgManager_BuildOrgTree(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newOrgManager(db, corp.ID)
	ctx := context.Background()

	ceo, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "CEO", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5",
	})
	require.NoError(t, err)

	_, err = mgr.HireAgent(ctx, engine.HireRequest{
		Name: "VP1", Role: "VP Engineering", Level: "VP", Provider: "langchain", Model: "claude-sonnet-4-5",
		ReportsTo: ceo.ID,
	})
	require.NoError(t, err)

	_, err = mgr.HireAgent(ctx, engine.HireRequest{
		Name: "VP2", Role: "VP Sales", Level: "VP", Provider: "langchain", Model: "claude-sonnet-4-5",
		ReportsTo: ceo.ID,
	})
	require.NoError(t, err)

	tree, err := mgr.BuildOrgTree(ctx)
	require.NoError(t, err)
	assert.Len(t, tree, 1) // single root: CEO
	assert.Equal(t, "CEO", tree[0].Agent.Name)
	assert.Len(t, tree[0].Children, 2)

	rendered := engine.RenderOrgTree(tree, "")
	assert.Contains(t, rendered, "CEO")
	assert.Contains(t, rendered, "VP1")
	assert.Contains(t, rendered, "VP2")
}

func TestOrgManager_GetReportingChain(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newOrgManager(db, corp.ID)
	ctx := context.Background()

	ceo, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "CEO", Role: "CEO", Level: "CEO", Provider: "langchain", Model: "claude-sonnet-4-5",
	})
	require.NoError(t, err)

	vp, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "VP", Role: "VP", Level: "VP", Provider: "langchain", Model: "claude-sonnet-4-5",
		ReportsTo: ceo.ID,
	})
	require.NoError(t, err)

	ic, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "IC", Role: "SWE", Level: "IC", Provider: "langchain", Model: "claude-sonnet-4-5",
		ReportsTo: vp.ID,
	})
	require.NoError(t, err)

	chain, err := mgr.GetReportingChain(ctx, ic.ID)
	require.NoError(t, err)
	assert.Len(t, chain, 3)
	assert.Equal(t, "IC", chain[0].Name)
	assert.Equal(t, "VP", chain[1].Name)
	assert.Equal(t, "CEO", chain[2].Name)
}

func TestOrgManager_CreateDeptAndSetHead(t *testing.T) {
	db, corp := setupChatTestDB(t)
	mgr, _ := newOrgManager(db, corp.ID)
	ctx := context.Background()

	dept, err := mgr.CreateDepartment(ctx, "Engineering", "Build stuff")
	require.NoError(t, err)
	assert.NotEmpty(t, dept.ID)
	assert.Equal(t, "Engineering", dept.Name)

	ag, err := mgr.HireAgent(ctx, engine.HireRequest{
		Name: "Alice", Role: "Tech Lead", Level: "Manager",
		DeptID: dept.ID, Provider: "langchain", Model: "claude-sonnet-4-5",
	})
	require.NoError(t, err)

	require.NoError(t, mgr.SetDepartmentHead(ctx, dept.ID, ag.ID))

	deptRepo := repository.NewDeptRepo(db.DB)
	got, err := deptRepo.GetByID(ctx, dept.ID)
	require.NoError(t, err)
	assert.Equal(t, ag.ID, got.HeadAgentID)
}
