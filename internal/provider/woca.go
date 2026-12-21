package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/projanvil/langchain-golang/core/language"
	"github.com/projanvil/langchain-golang/core/messages"
	lgcheckpoint "github.com/projanvil/langchain-golang/langgraph/checkpoint"
	lgcpsqlite "github.com/projanvil/langchain-golang/langgraph/checkpoint/sqlite"
	"github.com/projanvil/woca/engine"
	wocabuild "github.com/projanvil/woca/engine/agentbuild"
	"github.com/projanvil/woca/engine/cpserde"
	wocaperm "github.com/projanvil/woca/engine/permissions"
	wocatools "github.com/projanvil/woca/engine/tools"

	"github.com/ProjAnvil/Corpit/internal/config"
)

// Compile-time interface assertions. WoCAProvider is the agent runtime: it
// owns the whole turn loop through the woca engine instead of a Corpit-built
// state graph.
var (
	_ AIProvider             = (*WoCAProvider)(nil)
	_ StreamingProvider      = (*WoCAProvider)(nil)
	_ ThinkingStreamProvider = (*WoCAProvider)(nil)
	_ ReplyDecider           = (*WoCAProvider)(nil)
)

// wocaNewEngine assembles one engine. woca engine v0.4.1 guards its
// process-global websearch hook, so concurrent assembly is safe. The wrapper
// keeps one call site for the provider and the tests.
func wocaNewEngine(ctx context.Context, opts ...engine.Option) (*engine.Engine, error) {
	return engine.New(ctx, opts...)
}

// wocaCheckpointSession is the woca session subset the checkpoint seam and
// the Ask loop use. *engine.Session satisfies it; the interface keeps the
// forwarding paths unit-testable without assembling a real engine.
type wocaCheckpointSession interface {
	Ask(ctx context.Context, prompt string, opts ...engine.TurnOption) (<-chan engine.Event, error)
	PendingInterrupts() []engine.Interrupt
	Resume(ctx context.Context, answers ...engine.CardAnswer) error
	ResumeFromCheckpoint(ctx context.Context, answers ...engine.CardAnswer) (<-chan engine.Event, error)
	Close() error
}

// WoCAProvider runs one agent on github.com/projanvil/woca/engine v0.4.6.
// The Engine is assembled once at boot; every query opens a Session and
// drains one Ask event stream. Corpit keeps prompt assembly, capability
// filtering and scheduling above this layer.
type WoCAProvider struct {
	eng       *engine.Engine
	chatModel language.ChatModel
	opts      *QueryOptions

	// resumeTimeout bounds a cross-process continuation; zero uses
	// wocaResumeTimeout. repauseObserver is an optional audit hook for a
	// continuation that pauses again (the engine cannot publish SSE events
	// from the provider package without an import cycle).
	openSession      func(context.Context) (wocaCheckpointSession, error)
	checkpointDir    string
	checkpointFailed bool
	resumeTimeout    time.Duration
	repauseObserver  func(engine.Interrupt)
}

// NewWoCAProvider assembles a woca engine for one agent. The registry keeps
// the "langchain" key so stored agent records and provider_configs rows keep
// resolving credentials; the implementation behind it is the woca runtime.
func NewWoCAProvider(tools []ToolDefinition, opts *QueryOptions) (AIProvider, error) {
	if opts == nil {
		opts = &QueryOptions{}
	}
	partner := strings.TrimSpace(opts.Partner)
	if partner == "" {
		return nil, fmt.Errorf("woca: partner field required (one of: anthropic, openai, ollama, gemini)")
	}
	if partner == PartnerOpenAI {
		switch opts.APIStyle {
		case "", APIStyleResponses, APIStyleChatCompletions:
		default:
			return nil, fmt.Errorf("woca: invalid api_style %q (must be %q or %q)",
				opts.APIStyle, APIStyleResponses, APIStyleChatCompletions)
		}
	}

	chatModel, err := buildPartnerChatModel(partner, opts)
	if err != nil {
		return nil, err
	}
	decls, err := wocaToolDecls(tools)
	if err != nil {
		return nil, err
	}

	base := wocaEngineOptions(chatModel, partner, decls, opts, tools...)
	specs, skipped := wocaMCPSpecs(opts.MCPServers)
	if skipped > 0 {
		slog.Default().Warn("woca: skipped malformed external MCP servers", "skipped", skipped)
	}
	// Every spec is Optional, so a broken server is dropped by
	// ConnectMCPStructured with a warning while the rest stay connected.
	// Validate errors are still hard failures; wocaMCPSpecs pre-validates.
	full := append(append([]engine.Option(nil), base...), wocaMCPOption(specs)...)
	eng, err := wocaNewEngine(context.Background(), full...)
	if err != nil {
		releaseWocaCheckpointSaver(wocaCheckpointDir(opts))
		return nil, fmt.Errorf("woca: assemble engine: %w", err)
	}
	// Inspect the assembled options once so the provider can report a
	// degraded checkpoint seam instead of silently showing "no approvals".
	var spec engine.Options
	for _, fn := range full {
		fn(&spec)
	}
	return &WoCAProvider{
		eng:              eng,
		chatModel:        chatModel,
		opts:             opts,
		checkpointDir:    wocaCheckpointDir(opts),
		checkpointFailed: spec.Storage.Saver == nil,
	}, nil
}

// CheckpointDegraded reports that no durable saver could be attached. The
// engine's ToolApprovalManager probes this capability so a read-only home
// is distinguishable from a genuinely empty approval queue.
func (p *WoCAProvider) CheckpointDegraded() bool { return p.checkpointFailed }

// wocaEngineOptions maps Corpit's per-agent QueryOptions onto the woca
// host plane. Every host-level path is isolated, every tool is host-owned,
// and each turn is stateless because ContextAssembler already builds the
// full prompt including history. The variadic hostToolDefs carry only the
// ApprovalRequired flags for the supervised ask rules; keeping them
// variadic leaves the option-mapping call sites untouched.
func wocaEngineOptions(model language.ChatModel, partner string, decls []engine.ToolDecl, opts *QueryOptions, hostToolDefs ...ToolDefinition) []engine.Option {
	modelName := opts.Model
	if modelName == "" {
		modelName = DefaultModelFor(partner)
	}
	workdir := opts.WorkingDir
	if workdir == "" {
		workdir = "."
	}
	plugins := []engine.Plugin{wocaHarnessPlugin{
		stop:    opts.StopValidator,
		compact: opts.CompactContextProvider,
	}}
	// Any ToolGuard disables speculative tool execution. Install the
	// PostToolUse guard only when the host needs those observations.
	if opts.PostToolObserver != nil {
		plugins = append(plugins, wocaToolObserverPlugin{observer: opts.PostToolObserver})
	}
	o := []engine.Option{
		// v0.3.0 breaking change: provider and model are explicit. The
		// engine no longer infers either, even when the host supplies a
		// ChatModel. WithModelSpec installs all fields in one step, so the
		// strings that label prompts and drive fallback travel with the
		// host-owned instance. It also keeps the escalation guard off: the
		// engine links a max-token escalator only when ChatModel is nil, so
		// a host model can never be swapped for a provider-built default.
		engine.WithModelSpec(engine.ModelSpec{
			Name:     modelName,
			Provider: partner,
			APIKey:   opts.APIKey,
			BaseURL:  opts.BaseURL,
			Model:    model,
		}),
		engine.WithWorkdir(workdir),
		// v0.2.3 #3: the marketplace plugin root now follows ConfigRoot,
		// and WithoutHostImports loads none. Both stay as defence in depth.
		engine.WithConfigRoot(wocaConfigRoot(opts)),
		engine.WithoutHostImports(),
		// v0.2.3 #1: an empty or nil dynamic tool list stays the empty
		// host-only registry. No woca builtin can be restored silently.
		engine.WithoutBuiltinTools(),
		engine.WithTools(decls...),
		engine.WithStatelessTurns(),
		engine.WithStreamDeltas(),
		engine.WithoutMemory(),
		engine.WithSystemPromptFrom(engine.StaticPrompt(opts.SystemPrompt)),
		engine.WithPlugins(plugins...),
	}
	o = append(o, wocaCheckpointOptions(opts)...)
	o = append(o, wocaPermissionOptions(opts, hostToolDefs...)...)
	if opts.MaxTurns > 0 {
		o = append(o, engine.WithMaxTurns(opts.MaxTurns))
	}
	if opts.Temperature > 0 {
		o = append(o, engine.WithTemperature(opts.Temperature))
	}
	return o
}

// wocaConfigRoot derives a stable, per-agent root without creating it.
// WithoutHostImports already drops all host layers; ConfigRoot is kept as a
// second isolation boundary if upstream adds another host-level read.
func wocaConfigRoot(opts *QueryOptions) string {
	seed := opts.SystemPrompt + "|" + opts.Model + "|" + opts.WorkingDir
	sum := sha256.Sum256([]byte(seed))
	return filepath.Join(os.TempDir(), "corpit-woca-"+hex.EncodeToString(sum[:8]))
}

// wocaCheckpointDir resolves the durable checkpoint root. ConfigRoot (a
// per-corp root) wins; otherwise CORPIT_HOME (via config.HomeDir) carries
// one shared checkpoints directory for every agent engine in the process.
func wocaCheckpointDir(opts *QueryOptions) string {
	if opts != nil && opts.ConfigRoot != "" {
		return filepath.Join(opts.ConfigRoot, "checkpoints")
	}
	return filepath.Join(config.HomeDir(), "checkpoints")
}

// wocaThreadID pins every session of one agent onto the same checkpoint
// thread: DSN_55 §4.2 requires the stable key to be the agent id itself.
// Callers outside agent boot (tests, one-shot probes) have no agent id; they
// fall back to the same seed as the isolated ConfigRoot so they still get a
// stable thread rather than a freshly minted one per session.
func wocaThreadID(opts *QueryOptions) string {
	if opts != nil && opts.AgentID != "" {
		return opts.AgentID
	}
	seed := ""
	if opts != nil {
		seed = opts.SystemPrompt + "|" + opts.Model + "|" + opts.WorkingDir
	}
	sum := sha256.Sum256([]byte("thread|" + seed))
	return "corpit-agent-" + hex.EncodeToString(sum[:8])
}

// wocaCheckpointSavers holds the process-level checkpoint savers: one
// checkpoints.db per directory, shared by every agent engine. Refcounts let
// provider Close release the saver only after its last user goes away.
var wocaCheckpointSavers = struct {
	sync.Mutex
	savers map[string]*wocaCheckpointSaver
}{savers: make(map[string]*wocaCheckpointSaver)}

type wocaCheckpointSaver struct {
	saver lgcheckpoint.Saver
	refs  int
}

// acquireWocaCheckpointSaver builds (or reuses) the durable saver. woca's
// cpserde supplies the typed serializer that can round-trip pause cards;
// langgraph's sqlite companion is the durable backend. This is the exact
// construction woca/partners/sqlite.Saver wraps, done in the host so Corpit
// does not inherit that partner module's LadyM v0.11.0 requirement.
func acquireWocaCheckpointSaver(dir string) (lgcheckpoint.Saver, error) {
	wocaCheckpointSavers.Lock()
	defer wocaCheckpointSavers.Unlock()
	if entry := wocaCheckpointSavers.savers[dir]; entry != nil {
		entry.refs++
		return entry.saver, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	saver, err := lgcpsqlite.New(filepath.Join(dir, "checkpoints.db"), cpserde.NewSerializer())
	if err != nil {
		return nil, err
	}
	wocaCheckpointSavers.savers[dir] = &wocaCheckpointSaver{saver: saver, refs: 1}
	return saver, nil
}

// releaseWocaCheckpointSaver drops one reference and closes the underlying
// sqlite database when the process has no users left.
func releaseWocaCheckpointSaver(dir string) {
	if dir == "" {
		return
	}
	wocaCheckpointSavers.Lock()
	entry := wocaCheckpointSavers.savers[dir]
	if entry == nil {
		wocaCheckpointSavers.Unlock()
		return
	}
	entry.refs--
	if entry.refs > 0 {
		wocaCheckpointSavers.Unlock()
		return
	}
	delete(wocaCheckpointSavers.savers, dir)
	wocaCheckpointSavers.Unlock()
	if closer, ok := entry.saver.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			slog.Default().Warn("woca: close checkpoint saver failed", "dir", dir, "error", err)
		}
	}
}

// closeAllWocaCheckpointSavers closes every saver still held by the process.
// Test hosts call it after their run so no sqlite handle or temp database
// outlives the suite.
func closeAllWocaCheckpointSavers() {
	wocaCheckpointSavers.Lock()
	entries := wocaCheckpointSavers.savers
	wocaCheckpointSavers.savers = make(map[string]*wocaCheckpointSaver)
	wocaCheckpointSavers.Unlock()
	for _, entry := range entries {
		if closer, ok := entry.saver.(interface{ Close() error }); ok {
			if err := closer.Close(); err != nil {
				slog.Default().Warn("woca: close checkpoint saver failed", "error", err)
			}
		}
	}
}

// wocaCheckpointOptions wires the durable checkpoint seam onto the host
// plane (DSN_55 §4.2): a process-shared saver, a thread pinned to the agent
// id, and deferred interrupts. WithDeferredInterrupts is mutually exclusive
// with the old WithInterruptHandler, so the Ask loop answers EventInterrupt
// through Session.Resume using the same approval callback. The saver is
// optional on construction failure: boot must not die on a read-only home.
func wocaCheckpointOptions(opts *QueryOptions) []engine.Option {
	dir := wocaCheckpointDir(opts)
	out := []engine.Option{
		engine.WithCheckpointDir(dir),
		engine.WithThreadID(wocaThreadID(opts)),
		engine.WithDeferredInterrupts(),
	}
	saver, err := acquireWocaCheckpointSaver(dir)
	if err != nil {
		slog.Default().Warn("woca: checkpoint persistence DEGRADED; falling back to in-process saver",
			"degraded", true, "dir", dir, "error", err,
			"impact", "deferred interrupts cannot survive a process restart")
		return out
	}
	return append(out, engine.WithCheckpointSaver(saver))
}

// wocaPermissionMode maps Corpit's tiers. Corpit's MCP tool bridge enforces
// the capability grant set inside every tool handler, so the woca permission
// gate must not headless-deny a legitimate Corpit tool call. Supervised mode
// keeps the default gate so its interrupts reach the approval callback.
func wocaPermissionMode(opts *QueryOptions) string {
	if opts.PermissionMode == "supervised" {
		return "default"
	}
	return "bypassPermissions"
}

// wocaPermissionOptions splits the permission plane by mode. An allow rule
// short-circuits evalPermission before the mode arms, so supervising an agent
// with a blanket allow would suppress the permission interrupt that
// ToolApprovalCallback consumes. Only the headless bypass tier gets the
// explicit host and MCP namespace allowlist, as defence in depth.
//
// Supervised mode installs an ask rule for each sensitive tool instead.
// Corpit declares every host tool as CatRead, so the default mode's readOnly
// arm would otherwise allow them all and leave the deferred-interrupt
// checkpoint seam empty. ApprovalRequired is derived from the MCP tool
// permission map's non-read actions, so read tools (and tools with their own
// approval flow) are never gated twice. wocaperm.Rules.Action anchors the
// rule as ^(?:name)$, so tool names are used verbatim.
func wocaPermissionOptions(opts *QueryOptions, tds ...ToolDefinition) []engine.Option {
	mode := wocaPermissionMode(opts)
	out := []engine.Option{engine.WithPermissionMode(mode)}
	switch mode {
	case "bypassPermissions":
		out = append(out, engine.WithPermissionRules(wocaperm.Rules{
			Allow: []string{"corpit_.*", "mcp__.*"},
		}))
	case "default":
		seen := make(map[string]bool, len(tds))
		var ask []string
		for _, td := range tds {
			if !td.ApprovalRequired || td.Name == "" || seen[td.Name] {
				continue
			}
			seen[td.Name] = true
			ask = append(ask, td.Name)
		}
		if len(ask) > 0 {
			out = append(out, engine.WithPermissionRules(wocaperm.Rules{Ask: ask}))
		}
	}
	return out
}

// wocaToolDecls converts Corpit ToolDefinitions into host-owned tools. All
// Corpit tools are declared read-only to woca: authorization lives in the
// MCPToolBridge per-call gate, not in woca's builtin permission categories.
func wocaToolDecls(tds []ToolDefinition) ([]engine.ToolDecl, error) {
	out := make([]engine.ToolDecl, 0, len(tds))
	for _, td := range tds {
		ct, err := convertToolDefinition(td)
		if err != nil {
			return nil, err
		}
		out = append(out, engine.HostTool(ct, wocatools.CatRead))
	}
	return out, nil
}

// wocaMCPSpecs maps Corpit's stored MCPServerSpec onto woca's structured
// spec. v0.2.4 added MCPSSE, so all three stored transports connect. A spec
// with an unknown transport or a missing URL is skipped with a warning.
// Every accepted spec is Optional: one broken server must not abort the boot
// or drop its peers.
func wocaMCPSpecs(specs []MCPServerSpec) ([]wocabuild.MCPServerSpec, int) {
	out := make([]wocabuild.MCPServerSpec, 0, len(specs))
	skipped := 0
	for _, s := range specs {
		sp := wocabuild.MCPServerSpec{
			Name:     s.Name,
			Command:  s.Command,
			Args:     s.Args,
			Env:      s.Env,
			URL:      s.URL,
			Headers:  s.Headers,
			Optional: true,
		}
		switch strings.ToLower(strings.TrimSpace(s.Transport)) {
		case "stdio":
			sp.Transport = wocabuild.MCPStdio
		case "http":
			sp.Transport = wocabuild.MCPHTTP
		case "sse":
			// v0.2.4: the deprecated 2024-11-05 HTTP+SSE binding has a real
			// client. No auto-sniffing, so the stored transport decides.
			sp.Transport = wocabuild.MCPSSE
		default:
			skipped++
			continue
		}
		if err := sp.Validate(); err != nil {
			skipped++
			continue
		}
		out = append(out, sp)
	}
	return out, skipped
}

func wocaMCPOption(specs []wocabuild.MCPServerSpec) []engine.Option {
	if len(specs) == 0 {
		return nil
	}
	return []engine.Option{engine.WithMCPServerSpecs(specs...)}
}

// wocaHarnessPlugin carries the Go-level stop and compaction gates. The
// PostToolUse seam lives in a separate plugin so agents without an observer
// keep speculative tool execution.
type wocaHarnessPlugin struct {
	stop    StopValidatorFunc
	compact CompactContextProviderFunc
}

func (wocaHarnessPlugin) Name() string { return "corpit-harness" }

func (p wocaHarnessPlugin) ValidateStop(ctx context.Context) string {
	if p.stop == nil {
		return ""
	}
	return p.stop(ctx)
}

func (p wocaHarnessPlugin) CompactContext(ctx context.Context) string {
	if p.compact == nil {
		return ""
	}
	return p.compact(ctx)
}

// Compile-time assertion: the observer plugin is a woca ToolGuard.
var _ engine.ToolGuard = wocaToolObserverPlugin{}

// wocaToolObserverPlugin is the Go-level PostToolUse hook. AfterTool receives
// the full, untruncated result content and the exact call arguments, so no
// CallID map is needed to pair tool_start with tool_end. BeforeTool always
// allows: the permission gate stays the single authorization point.
type wocaToolObserverPlugin struct {
	observer PostToolObserverFunc
}

func (wocaToolObserverPlugin) Name() string { return "corpit-post-tool-observer" }

func (wocaToolObserverPlugin) BeforeTool(_ context.Context, _ engine.ToolCallInfo) engine.ToolDecision {
	return engine.AllowTool()
}

func (p wocaToolObserverPlugin) AfterTool(ctx context.Context, _ engine.ToolCallInfo, result engine.ToolResultInfo) engine.ToolPostDecision {
	if p.observer != nil {
		p.observer(ctx, result.Name, result.Args, result.Content)
	}
	return engine.ToolPostDecision{}
}

func (p *WoCAProvider) Name() string        { return "woca" }
func (p *WoCAProvider) SupportsTools() bool { return true }
func (p *WoCAProvider) Close() error {
	err := error(nil)
	if p.eng != nil {
		err = p.eng.Close()
	}
	releaseWocaCheckpointSaver(p.checkpointDir)
	return err
}

// newSession opens a session on the assembled engine. The engine pins the
// session's thread to the agent id, so a fresh session can read the paused
// checkpoints the previous process left behind.
func (p *WoCAProvider) newSession(ctx context.Context) (wocaCheckpointSession, error) {
	if p.openSession != nil {
		return p.openSession(ctx)
	}
	return p.eng.Session(ctx)
}

// PendingInterrupts exposes checkpoint-rehydrated pause cards without
// widening the AIProvider interface: the engine layer reaches it with a
// capability probe, exactly like the Unwrap/ReplyDecider pattern.
func (p *WoCAProvider) PendingInterrupts() []engine.Interrupt {
	s, err := p.newSession(context.Background())
	if err != nil {
		slog.Default().Warn("woca: checkpoint read DEGRADED; showing no approvals",
			"degraded", true, "error", err)
		return nil
	}
	defer s.Close()
	return s.PendingInterrupts()
}

// wocaResumeTimeout bounds a cross-process continuation so a stalled run
// cannot keep its session and drain goroutine alive forever.
const wocaResumeTimeout = 5 * time.Minute

// ResumeFromCheckpoint continues one paused run after a process restart.
// The continuation must outlive the caller's context (an HTTP resolve
// returns immediately), so the run keeps values but drops cancellation and
// gets a bounded timeout. A re-pause is observable (structured audit log and
// optional hook) rather than swallowed: the drain goroutine exits and closes
// the session, and boot recovery re-registers the new pause later.
func (p *WoCAProvider) ResumeFromCheckpoint(ctx context.Context, answers ...engine.CardAnswer) error {
	timeout := p.resumeTimeout
	if timeout <= 0 {
		timeout = wocaResumeTimeout
	}
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	s, err := p.newSession(runCtx)
	if err != nil {
		cancel()
		return fmt.Errorf("woca: open checkpoint session: %w", err)
	}
	evs, err := s.ResumeFromCheckpoint(runCtx, answers...)
	if err != nil {
		cancel()
		_ = s.Close()
		return fmt.Errorf("woca: resume from checkpoint: %w", err)
	}
	go func() {
		defer cancel()
		defer s.Close()
		for {
			select {
			case ev, ok := <-evs:
				if !ok {
					return
				}
				if ev.Type != engine.EventInterrupt || ev.Interrupt == nil {
					continue
				}
				view := *ev.Interrupt
				slog.Default().Warn("woca: checkpoint continuation re-paused; approval required after recovery",
					"degraded", true, "card_key", view.NS, "kind", view.Kind)
				if p.repauseObserver != nil {
					p.repauseObserver(view)
				}
				return
			case <-runCtx.Done():
				slog.Default().Warn("woca: checkpoint continuation timed out; session closed",
					"degraded", true, "timeout", timeout)
				return
			}
		}
	}()
	return nil
}

func (p *WoCAProvider) Ping(ctx context.Context) error {
	out, err := p.chatModel.Invoke(ctx, []messages.Message{messages.Human("ping")})
	if err != nil {
		return fmt.Errorf("woca ping: %w", err)
	}
	if langChainMessageText(out) == "" {
		return fmt.Errorf("woca ping: %s", p.emptyResponseError())
	}
	return nil
}

// DecideReply is a single decision-only model call. It is deliberately not a
// state graph: the answer stage is the engine's own graph, driven by Ask.
func (p *WoCAProvider) DecideReply(ctx context.Context, dc *DecideContext) (*ReplyDecision, error) {
	return runDecide(ctx, p.chatModel, dc), nil
}

// QuerySync runs one turn to completion and returns the full trajectory.
func (p *WoCAProvider) QuerySync(ctx context.Context, prompt string, opts *QueryOptions) ([]ProviderMessage, error) {
	return withLangChainRetry(ctx, retryCallbackOf(opts), func(ctx context.Context) ([]ProviderMessage, error) {
		return p.ask(ctx, prompt, opts, nil)
	})
}

// QueryStream delivers text deltas only, matching the legacy contract.
func (p *WoCAProvider) QueryStream(ctx context.Context, prompt string, opts *QueryOptions, callback StreamCallback) ([]ProviderMessage, error) {
	return p.queryStream(ctx, prompt, opts, func(delta string, blockType string) {
		if callback != nil && blockType == BlockTypeText {
			callback(delta)
		}
	})
}

// QueryStreamWithBlocks delivers text and thinking deltas live.
func (p *WoCAProvider) QueryStreamWithBlocks(ctx context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	return p.queryStream(ctx, prompt, opts, cb)
}

func (p *WoCAProvider) queryStream(ctx context.Context, prompt string, opts *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	return withLangChainRetry(ctx, retryCallbackOf(opts), func(ctx context.Context) ([]ProviderMessage, error) {
		return p.ask(ctx, prompt, opts, cb)
	})
}

func retryCallbackOf(opts *QueryOptions) RetryCallback {
	if opts == nil {
		return nil
	}
	return opts.OnRetry
}

// ask opens a session, runs one Ask and converts the woca event lanes into
// Corpit's unified message shape. The event stream always ends with one
// EventResult; drain it so the run goroutine does not leak.
func (p *WoCAProvider) ask(ctx context.Context, prompt string, perCall *QueryOptions, cb BlockStreamCallback) ([]ProviderMessage, error) {
	approval := p.opts.ToolApprovalCallback
	if perCall != nil && perCall.ToolApprovalCallback != nil {
		approval = perCall.ToolApprovalCallback
	}

	s, err := p.newSession(ctx)
	if err != nil {
		return nil, fmt.Errorf("woca: open session: %w", err)
	}
	defer s.Close()

	evs, err := s.Ask(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("woca: ask: %w", err)
	}

	var out []ProviderMessage
	var final *engine.Result
	seen := make(map[string]bool)
	for ev := range evs {
		switch ev.Type {
		case engine.EventModelDelta, engine.EventReasoningDelta:
			if cb != nil && ev.Delta != nil && ev.Delta.BlockType != engine.BlockToolCall {
				cb(ev.Delta.Text, string(ev.Delta.BlockType))
			}
		case engine.EventAssistant:
			if ev.Message == nil {
				continue
			}
			key := wocaMessageKey(ev.Message)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, wocaAssistantMessage(ev.Message))
		case engine.EventUser:
			if ev.Message == nil {
				continue
			}
			key := wocaMessageKey(ev.Message)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, wocaToolResultMessage(ev.Message))
		case engine.EventToolEnd:
			// Executed calls reach wocaToolObserverPlugin.AfterTool, which
			// carries the full result and the exact arguments. A denied call
			// never executes, so no AfterTool fires for it; keep the refusal
			// visible on the progress lane instead of dropping it silently.
			if ev.Tool != nil && ev.Tool.Denied {
				slog.Default().Warn("woca: tool call denied by permission gate", "tool", ev.Tool.Name)
			}
		case engine.EventInterrupt:
			// Deferred interrupts park the turn on the Ask channel. Answer
			// the card with the same blocking approval callback the old
			// sync handler used, then keep draining until EventResult.
			if ev.Interrupt == nil {
				continue
			}
			if err := s.Resume(ctx, wocaCardAnswers(*ev.Interrupt, approval)...); err != nil {
				return nil, fmt.Errorf("woca: resume deferred interrupt: %w", err)
			}
		case engine.EventResult:
			final = ev.Result
		}
	}
	if final == nil {
		return nil, fmt.Errorf("woca: event stream closed without a result event")
	}
	if final.IsError {
		reason := final.ErrorText
		if reason == "" {
			reason = final.Subtype
		}
		return nil, fmt.Errorf("woca turn: %s", reason)
	}
	if len(out) == 0 && final.Text != "" {
		out = append(out, ProviderMessage{
			Role:    RoleAssistant,
			Content: []ContentBlock{{Type: ContentText, Text: final.Text}},
		})
	}
	if isEmptyProviderMessages(out) {
		return nil, fmt.Errorf("woca query: %s", p.emptyResponseError())
	}
	return out, nil
}

func wocaMessageKey(m *engine.Message) string {
	var sb strings.Builder
	sb.WriteString(m.Role)
	sb.WriteByte(0)
	sb.WriteString(m.ToolCallID)
	sb.WriteByte(0)
	sb.WriteString(m.Content)
	for _, b := range m.ContentBlocks {
		sb.WriteString(b.Type)
		sb.WriteString(b.Text)
	}
	for _, tc := range m.ToolCalls {
		sb.WriteString(tc.ID)
		sb.WriteString(tc.Name)
	}
	return sb.String()
}

func wocaAssistantMessage(m *engine.Message) ProviderMessage {
	pm := ProviderMessage{Role: RoleAssistant}
	hasText := false
	for _, b := range m.ContentBlocks {
		switch b.Type {
		case "text":
			hasText = true
			pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: b.Text})
		case "thinking":
			pm.Content = append(pm.Content, ContentBlock{Type: ContentThinking, Text: b.Text})
		}
	}
	// Some partners fill both flat Content and ContentBlocks with the same
	// text; emit the flat form only when no text block was supplied.
	if !hasText && m.Content != "" {
		pm.Content = append(pm.Content, ContentBlock{Type: ContentText, Text: m.Content})
	}
	for _, tc := range m.ToolCalls {
		pm.Content = append(pm.Content, ContentBlock{
			Type:     ContentToolUse,
			ToolName: tc.Name,
			ToolArgs: tc.Args,
		})
	}
	return pm
}

func wocaToolResultMessage(m *engine.Message) ProviderMessage {
	pm := ProviderMessage{Role: RoleTool}
	if m.Content != "" {
		pm.Content = append(pm.Content, ContentBlock{
			Type:     ContentToolResult,
			ToolName: m.ToolCallID,
			Text:     m.Content,
		})
	}
	return pm
}

func (p *WoCAProvider) emptyResponseError() string {
	partner, model := "unknown", "unknown"
	if p.opts.Partner != "" {
		partner = p.opts.Partner
	}
	if p.opts.Model != "" {
		model = p.opts.Model
	}
	baseURL := "(default)"
	if p.opts.BaseURL != "" {
		baseURL = fmt.Sprintf("%q", p.opts.BaseURL)
	}
	return fmt.Sprintf("partner %q returned an empty response for model %q (base_url=%s) — likely causes: invalid model id for this endpoint, base_url/partner mismatch, or authentication issue",
		partner, model, baseURL)
}

// wocaInterruptHandler adapts a Corpit approval callback to woca's
// per-turn resume-value contract. A nil callback denies every pause, which
// matches woca's headless non-interactive posture. The host plane no longer
// installs it (deferred interrupts are mutually exclusive with a handler);
// wocaCardAnswers feeds the same answers to Session.Resume instead.
func wocaInterruptHandler(cb ToolApprovalCallback) engine.InterruptHandler {
	return func(_ context.Context, i engine.Interrupt) (any, error) {
		return wocaAnswerInterrupt(i, cb), nil
	}
}

func wocaAnswerInterrupt(i engine.Interrupt, cb ToolApprovalCallback) any {
	switch i.Kind {
	case "permission":
		name, args := "", map[string]any(nil)
		if i.Permission != nil {
			name, args = i.Permission.ToolName, i.Permission.ToolArgs
		}
		return wocaYesNo(cb, name, args)
	case "subagent_permission":
		name, args := "", map[string]any(nil)
		if i.Permission != nil {
			name, args = i.Permission.ToolName, i.Permission.ToolArgs
		}
		return wocaYesNo(cb, name, args)
	case "approvals":
		ans := engine.ApprovalAnswer{Decisions: map[string]engine.AskDecisionView{}}
		if i.Approvals != nil {
			for _, a := range i.Approvals.Asks {
				ans.Decisions[a.CallID] = engine.AskDecisionView{
					Outcome: wocaOutcome(cb, a.ToolName, a.ToolArgs),
				}
			}
		}
		return ans
	case "multi":
		out := make(engine.ListAnswer, 0, len(i.Interrupts))
		for _, sub := range i.Interrupts {
			out = append(out, engine.CardAnswer{Key: sub.NS, Value: wocaAnswerInterrupt(sub, cb)})
		}
		return out
	case "ask_user":
		return engine.AskUserAnswer{Answers: []string{}}
	default:
		return "n"
	}
}

// wocaCardAnswers converts one parked pause view into the CardAnswers that
// Session.Resume expects. A single card addresses its own NS; a multi-card
// pause answers every sub-card with its NS key.
func wocaCardAnswers(i engine.Interrupt, cb ToolApprovalCallback) []engine.CardAnswer {
	value := wocaAnswerInterrupt(i, cb)
	if list, ok := value.(engine.ListAnswer); ok {
		return []engine.CardAnswer(list)
	}
	return []engine.CardAnswer{{Key: i.NS, Value: value}}
}

func wocaApprove(cb ToolApprovalCallback, name string, args map[string]any) bool {
	if cb == nil {
		return false
	}
	allow, err := cb(name, args)
	if err != nil {
		return false
	}
	return allow
}

func wocaYesNo(cb ToolApprovalCallback, name string, args map[string]any) string {
	if wocaApprove(cb, name, args) {
		return "y"
	}
	return "n"
}

func wocaOutcome(cb ToolApprovalCallback, name string, args map[string]any) string {
	if wocaApprove(cb, name, args) {
		return "allow"
	}
	return "deny"
}
