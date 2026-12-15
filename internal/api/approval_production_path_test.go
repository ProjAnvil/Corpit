package api

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	wocaengine "github.com/projanvil/woca/engine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/api/handlers"
	"github.com/ProjAnvil/Corpit/internal/engine"
)

// This file proves the approval chain through the *production* API surface:
// a checkpoint-rehydrated pause (the state recoverAgentCheckpoints hands to
// RegisterCheckpointProvider in internal/engine/boot.go:175) becomes an SSE
// approval card, is listed by GET /api/v1/tool-approvals, and is resolved by
// POST /api/v1/tool-approvals/:id (internal/api/server.go:274) with the exact
// woca CardAnswer. No LLM, no network and no test-only Ask rules are injected.

// e2eCheckpointProvider is an input-driven stand-in for a booted WoCAProvider
// whose durable saver rehydrated a deferred interrupt. It satisfies the same
// engine.CheckpointResumeProvider capability the boot probe looks for.
type e2eCheckpointProvider struct {
	mu        sync.Mutex
	pending   []wocaengine.Interrupt
	answers   []wocaengine.CardAnswer
	calls     int
	resumeErr error
}

func (p *e2eCheckpointProvider) CheckpointDegraded() bool { return false }

func (p *e2eCheckpointProvider) PendingInterrupts() []wocaengine.Interrupt {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]wocaengine.Interrupt(nil), p.pending...)
}

func (p *e2eCheckpointProvider) ResumeFromCheckpoint(_ context.Context, answers ...wocaengine.CardAnswer) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.resumeErr != nil {
		return p.resumeErr
	}
	p.answers = append(p.answers, answers...)
	return nil
}

func (p *e2eCheckpointProvider) recordedAnswers() []wocaengine.CardAnswer {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]wocaengine.CardAnswer(nil), p.answers...)
}

func (p *e2eCheckpointProvider) resumeCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *e2eCheckpointProvider) failResumes(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.resumeErr = err
}

// e2eEventLog records event-bus publications (the channel the SSE handler
// subscribes to) without sharing a bare slice with the HTTP handler goroutine.
type e2eEventLog struct {
	mu     sync.Mutex
	events []engine.Event
}

func (l *e2eEventLog) record(ev engine.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, ev)
}

func (l *e2eEventLog) ofType(typ engine.EventType) []engine.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []engine.Event
	for _, ev := range l.events {
		if ev.Type == typ {
			out = append(out, ev)
		}
	}
	return out
}

func e2eProductionServer(t *testing.T) (*engine.Engine, *fiber.App) {
	t.Helper()
	eng := svNewStartedEngine(t)
	srv := NewServer(eng, "127.0.0.1:0", nil)
	t.Cleanup(func() { _ = srv.Stop() })
	return eng, srv.App()
}

// e2eAssertProductionResolveRoute checks the route registered by setupRoutes
// and the handler it is wired to, rather than a fixture-only test route.
func e2eAssertProductionResolveRoute(t *testing.T, eng *engine.Engine, app *fiber.App) {
	t.Helper()
	for _, r := range app.GetRoutes() {
		if r.Method == http.MethodPost && r.Path == "/api/v1/tool-approvals/:id" {
			require.NotEmpty(t, r.Handlers, "the production resolve route must have a handler")
			got := reflect.ValueOf(r.Handlers[len(r.Handlers)-1]).Pointer()
			want := reflect.ValueOf(handlers.New(eng).ResolveToolApproval).Pointer()
			assert.Equal(t, want, got, "production route must be wired to handlers.ResolveToolApproval")
			return
		}
	}
	t.Fatal("production POST /api/v1/tool-approvals/:id is not registered (internal/api/server.go:274)")
}

func e2eListCards(t *testing.T, app *fiber.App) []map[string]any {
	t.Helper()
	resp := svDoGet(t, app, "/api/v1/tool-approvals")
	require.Equal(t, http.StatusOK, resp.StatusCode, "GET /tool-approvals must be served")
	raw, ok := svReadJSON(t, resp)["approvals"].([]any)
	require.True(t, ok, "response should have an approvals array")
	cards := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		card, ok := v.(map[string]any)
		require.True(t, ok, "each approval must be a JSON object")
		cards = append(cards, card)
	}
	return cards
}

func e2eResolveCard(t *testing.T, app *fiber.App, id, body string) (int, map[string]any) {
	t.Helper()
	resp := svDoRequest(t, app, http.MethodPost, "/api/v1/tool-approvals/"+id, body)
	return resp.StatusCode, svReadJSON(t, resp)
}

func e2eApprovalsInterrupt() wocaengine.Interrupt {
	return wocaengine.Interrupt{
		Kind: "approvals",
		NS:   "e2e-card-round-1",
		Approvals: &wocaengine.ApprovalsInterrupt{Asks: []wocaengine.AskView{
			{CallID: "call-write", ToolName: "Write", ToolArgs: map[string]any{"file_path": "notes.md"}},
			{CallID: "call-bash", ToolName: "Bash", ToolArgs: map[string]any{"command": "ls", "password": "hunter2"}},
		}},
	}
}

// TestE2EProductionApprovalPath_BootRecoveryToHTTPResolve walks the whole
// achievable chain: rehydrated pause -> stable UUIDv5 cards -> one SSE event
// per new card -> REST listing -> production POST resolve -> woca CardAnswer.
func TestE2EProductionApprovalPath_BootRecoveryToHTTPResolve(t *testing.T) {
	eng, app := e2eProductionServer(t)
	e2eAssertProductionResolveRoute(t, eng, app)
	require.NotNil(t, eng.ToolApproval, "the started engine must own the approval manager")

	log := &e2eEventLog{}
	eng.EventBus.Subscribe(engine.EventToolApprovalNeeded, log.record)
	eng.EventBus.Subscribe(engine.EventToolApprovalResolved, log.record)

	p := &e2eCheckpointProvider{pending: []wocaengine.Interrupt{e2eApprovalsInterrupt()}}

	// Boot recovery (internal/engine/boot.go:175) calls exactly this method.
	registered := eng.ToolApproval.RegisterCheckpointProvider("agent-e2e", "Alice", p)
	require.Len(t, registered, 2, "each ask of the rehydrated round must become one card")
	assert.False(t, eng.ToolApproval.CheckpointDegraded(), "a healthy saver must not report degradation")

	for i, callID := range []string{"call-write", "call-bash"} {
		parsed, err := uuid.Parse(registered[i].ID)
		require.NoError(t, err, "card ids must be UUIDs")
		assert.Equal(t, uuid.Version(5), parsed.Version(), "card ids must be UUIDv5")
		assert.Equal(t, uuid.NewSHA1(uuid.Nil, []byte("agent-e2e|e2e-card-round-1|"+callID)).String(),
			registered[i].ID, "ids must be derived from agent id + NS + call id")
		assert.Equal(t, "agent-e2e", registered[i].AgentID)
		assert.Equal(t, "Alice", registered[i].AgentName)
	}
	assert.Equal(t, "[REDACTED]", registered[1].Input["password"], "displayed args must stay sanitized")

	needed := log.ofType(engine.EventToolApprovalNeeded)
	require.Len(t, needed, 2, "SSE approval-card channel must publish exactly once per new card")
	seen := map[string]bool{}
	for _, ev := range needed {
		assert.Equal(t, "agent-e2e", ev.AgentID)
		data, ok := ev.Data.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, true, data["checkpoint"], "checkpoint-originated cards must be marked")
		assert.Equal(t, "e2e-card-round-1", data["card_key"])
		assert.Equal(t, "Alice", data["agent_name"])
		seen[data["approval_id"].(string)] = true
	}
	assert.Equal(t, map[string]bool{registered[0].ID: true, registered[1].ID: true}, seen,
		"SSE approval ids must match the registered cards")

	again := eng.ToolApproval.RegisterCheckpointProvider("agent-e2e", "Alice", p)
	assert.Equal(t, registered[0].ID, again[0].ID, "repeated boot registration must keep the id")
	assert.Len(t, log.ofType(engine.EventToolApprovalNeeded), 2, "repeated registration must not re-publish cards")

	cards := e2eListCards(t, app)
	require.Len(t, cards, 2, "the cards must appear on the production REST surface")
	byTool := map[string]map[string]any{}
	for _, c := range cards {
		byTool[c["tool_name"].(string)] = c
	}
	assert.Equal(t, registered[0].ID, byTool["Write"]["id"])
	assert.Equal(t, registered[1].ID, byTool["Bash"]["id"])

	status, body := e2eResolveCard(t, app, registered[0].ID,
		`{"decision":"always_allow","message":"trusted"}`)
	require.Equal(t, http.StatusOK, status, "production resolve must succeed")
	assert.Equal(t, true, body["ok"])

	answers := p.recordedAnswers()
	require.Len(t, answers, 1, "the HTTP decision must drive exactly one checkpoint resume")
	assert.Equal(t, "e2e-card-round-1", answers[0].Key, "CardAnswer.Key must be the woca NS")
	value, ok := answers[0].Value.(wocaengine.ApprovalAnswer)
	require.True(t, ok, "an approvals card must resume with an ApprovalAnswer")
	assert.Equal(t, wocaengine.ApprovalAnswer{Decisions: map[string]wocaengine.AskDecisionView{
		"call-write": {Outcome: "allow", Grant: "session"},
	}}, value, "only the resolved ask must be decided, with the always_allow grant")

	assert.Empty(t, e2eListCards(t, app), "sibling pause cards must be dropped after resume")
	resolved := log.ofType(engine.EventToolApprovalResolved)
	require.Len(t, resolved, 2, "the resolved card and its dropped sibling must be closed on SSE")
	resolvedByID := map[string]map[string]any{}
	for _, ev := range resolved {
		data := ev.Data.(map[string]any)
		resolvedByID[data["approval_id"].(string)] = data
	}
	assert.Equal(t, "always_allow", resolvedByID[registered[0].ID]["decision"])
	assert.Equal(t, "trusted", resolvedByID[registered[0].ID]["message"])
	assert.Equal(t, "deny", resolvedByID[registered[1].ID]["decision"])
	assert.Equal(t, true, resolvedByID[registered[1].ID]["timed_out"],
		"a dropped sibling must not look like a human decision")

	rulesResp := svDoGet(t, app, "/api/v1/tool-approvals/rules")
	require.Equal(t, http.StatusOK, rulesResp.StatusCode)
	rules := svReadJSON(t, rulesResp)["rules"].([]any)
	require.Len(t, rules, 1, "always_allow must persist a session rule")
	assert.Equal(t, "Write", rules[0].(map[string]any)["tool_name"])
}

// TestE2EProductionApprovalPath_PermissionCardsResumeWithYN covers the other
// woca interrupt kind: CardAnswer.Value is the string "y"/"n", not a map.
func TestE2EProductionApprovalPath_PermissionCardsResumeWithYN(t *testing.T) {
	for _, tc := range []struct {
		decision string
		want     string
	}{
		{decision: "always_allow", want: "y"},
		{decision: "deny", want: "n"},
	} {
		t.Run(tc.decision, func(t *testing.T) {
			eng, app := e2eProductionServer(t)
			e2eAssertProductionResolveRoute(t, eng, app)
			p := &e2eCheckpointProvider{pending: []wocaengine.Interrupt{{
				Kind: "permission",
				NS:   "perm-card-1",
				Permission: &wocaengine.PermissionInterrupt{
					ToolName: "Bash", ToolArgs: map[string]any{"command": "ls"}, Reason: "sensitive",
				},
			}}}
			registered := eng.ToolApproval.RegisterCheckpointProvider("agent-perm", "Bob", p)
			require.Len(t, registered, 1, "a permission pause must become one card")
			require.Len(t, e2eListCards(t, app), 1)

			status, _ := e2eResolveCard(t, app, registered[0].ID, `{"decision":"`+tc.decision+`"}`)
			require.Equal(t, http.StatusOK, status)
			answers := p.recordedAnswers()
			require.Len(t, answers, 1)
			assert.Equal(t, wocaengine.CardAnswer{Key: "perm-card-1", Value: tc.want}, answers[0])
			assert.Empty(t, e2eListCards(t, app))
		})
	}
}

// TestE2EProductionApprovalPath_NegativePaths pins that unknown ids do not
// resume anything, and that a failed resume keeps the card actionable so the
// production route can be retried.
func TestE2EProductionApprovalPath_NegativePaths(t *testing.T) {
	eng, app := e2eProductionServer(t)
	e2eAssertProductionResolveRoute(t, eng, app)
	// A single-ask interrupt keeps the negative cases isolated.
	p := &e2eCheckpointProvider{pending: []wocaengine.Interrupt{{
		Kind: "approvals", NS: "neg-card-1",
		Approvals: &wocaengine.ApprovalsInterrupt{Asks: []wocaengine.AskView{
			{CallID: "call-1", ToolName: "Write"},
		}},
	}}}
	registered := eng.ToolApproval.RegisterCheckpointProvider("agent-neg", "Carol", p)
	require.Len(t, registered, 1, "the isolated fixture reports one ask")
	id := e2eListCards(t, app)[0]["id"].(string)
	assert.Equal(t, registered[0].ID, id)

	status, _ := e2eResolveCard(t, app, uuid.New().String(), `{"decision":"allow"}`)
	assert.Equal(t, http.StatusNotFound, status, "an unknown/expired card id must 404")
	assert.Equal(t, 0, p.resumeCalls(), "an invalid id must not resume any checkpoint")
	require.Len(t, e2eListCards(t, app), 1, "the real card must survive an invalid id")

	status, _ = e2eResolveCard(t, app, id, `{"decision":"not-a-decision"}`)
	assert.Equal(t, http.StatusBadRequest, status, "an invalid decision must 400")
	assert.Equal(t, 0, p.resumeCalls(), "an invalid decision must not resume any checkpoint")

	p.failResumes(errors.New("checkpoint disappeared"))
	status, _ = e2eResolveCard(t, app, id, `{"decision":"deny"}`)
	assert.Equal(t, http.StatusInternalServerError, status, "a resume failure must surface on the production route")
	assert.Equal(t, 1, p.resumeCalls())
	assert.Empty(t, p.recordedAnswers(), "a failing resume must not record a successful answer")
	require.Len(t, e2eListCards(t, app), 1, "a failed resume must keep the card pending")

	p.failResumes(nil)
	status, _ = e2eResolveCard(t, app, id, `{"decision":"allow"}`)
	require.Equal(t, http.StatusOK, status, "the same production route must be retryable")
	require.Len(t, p.recordedAnswers(), 1)
	assert.Equal(t, wocaengine.CardAnswer{
		Key: "neg-card-1",
		Value: wocaengine.ApprovalAnswer{Decisions: map[string]wocaengine.AskDecisionView{
			"call-1": {Outcome: "allow"},
		}},
	}, p.recordedAnswers()[0])
	assert.Empty(t, e2eListCards(t, app), "the card must leave /tool-approvals after a successful retry")
}

// TestE2EProductionApprovalPath_SSECardRoundTrip proves the card actually
// reaches an SSE client through GET /api/v1/ws (the whitelist in
// internal/api/handlers/ws.go:71), not only an EventBus subscriber.
func TestE2EProductionApprovalPath_SSECardRoundTrip(t *testing.T) {
	eng, app := e2eProductionServer(t)
	p := &e2eCheckpointProvider{pending: []wocaengine.Interrupt{e2eApprovalsInterrupt()}}

	registered := make(chan []engine.PendingApproval, 1)
	go func() {
		// Wait until the SSE handler has installed its subscriptions, then
		// register the rehydrated pause so exactly one card event is pushed.
		for range 60 {
			if eng.EventBus.SubscriberCount(engine.EventToolApprovalNeeded) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		registered <- eng.ToolApproval.RegisterCheckpointProvider("agent-sse", "Dave", p)
	}()

	req, err := http.NewRequest(http.MethodGet, "/api/v1/ws?types=tool.approval_needed", nil)
	require.NoError(t, err)
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 400 * time.Millisecond, FailOnTimeout: false})
	if err != nil {
		t.Skipf("SSE streaming not supported by the fiber test adapter: %v", err)
	}
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))
	// The test adapter ends a streaming response with an EOF-ish read error;
	// collect the bytes it produced before that, as the existing SSE tests do.
	buf := new(strings.Builder)
	chunk := make([]byte, 4096)
	for total := 0; total < 64*1024; {
		n, readErr := resp.Body.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			total += n
		}
		if readErr != nil {
			break
		}
	}
	body := buf.String()
	cards := <-registered
	require.Len(t, cards, 2, "the SSE fixture reports both asks of the round")
	assert.Contains(t, body, ": connected")
	assert.Contains(t, body, `"type":"tool.approval_needed"`,
		"the approval card must be forwarded on the production SSE route")
	assert.Contains(t, body, cards[0].ID, "the SSE payload must carry the card id")
	assert.Contains(t, body, `"checkpoint":true`, "the SSE card must be marked as checkpoint-originated")
}
