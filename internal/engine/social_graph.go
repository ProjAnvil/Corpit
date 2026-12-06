package engine

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"path/filepath"
	"cmp"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/projanvil/vectra"

	"github.com/ProjAnvil/Corpit/internal/config"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// EdgeWeights defines the weight increment for each social interaction type.
var EdgeWeights = map[string]float64{
	"INVITED":      0.80,
	"INVITED_BY":   0.50,
	"MENTIONED":    0.60,
	"REPLIED_TO":   0.40,
	"CO_DISCUSSED": 0.30,
	"REACTED":      0.20,
	"IGNORED":      -0.10,
}

// MaxEdgeWeight is the upper bound for edge weight to prevent infinite accumulation.
const MaxEdgeWeight = 5.0

// socialLayerCompactMax caps the live graph's unmerged layer stack: every
// write method publishes one layer via Batch, and vectra's governor folds
// the stack back into one layer once it reaches this many (v0.8
// SetAutoCompact; 0 disables).
const socialLayerCompactMax = 32

// ErrSocialQueryReadOnly rejects Cypher write statements before they reach
// the published snapshot. vectra v0.14 grew a write grammar (CREATE / SET /
// DELETE / DETACH DELETE / MERGE / index & constraint DDL) and v0.7
// dissolved the sealed-mutation gates, so the DSN_43 "no write clauses
// exist" guarantee now has to be enforced here instead of inherited from
// the engine.
var ErrSocialQueryReadOnly = fmt.Errorf("social graph query is read-only; write clauses (CREATE/SET/DELETE/MERGE/INDEX/CONSTRAINT) are rejected")

// ErrVectorIndexNotReady reports that the DSN_49 C2 vector feature cannot
// answer right now: no embedding provider was configured (or it is the
// deterministic 'hashing' kind, which carries no semantics), the embedding
// call failed, or the model dimension drifted from the persisted index
// declaration. Callers fall back to SearchByName / corpit_social_search.
var ErrVectorIndexNotReady = fmt.Errorf("social graph vector index not ready (no embedding provider, hashing provider, or model changed); try corpit_social_search")

// AgentCard is one search hit over agent nodes (DSN_49 C1/C2 DTO).
type AgentCard struct {
	ID   string `json:"agent_id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// SimilarAgent is one approximate-nearest-neighbor hit (DSN_49 C2 DTO).
// Scores come from the index metric (cosine similarity for "cosine").
type SimilarAgent struct {
	ID    string  `json:"agent_id"`
	Name  string  `json:"name"`
	Score float64 `json:"score"`
}

// Node labels used in the Vectra graph. Endpoints that are not registered
// agents (the literal "human" inviter, human user senders) are first-class
// nodes with the external label — their edges participate in scoring
// exactly as they did in the legacy social_edges table (DSN_41 §4.1).
const (
	nodeLabelAgent    = "agent"
	nodeLabelExternal = "external"
	nodeLabelMeta     = "meta"
	metaNodeKey       = "__corpit_meta"
)

// edgeKey is the logical identity of a relationship edge; it maps 1:1 to
// the social_edges UNIQUE(from_id, to_id, edge_type) constraint and to
// Vectra's UpsertEdge (src, dst, label) triple.
type edgeKey struct {
	from, to, edgeType string
}

// edgeData is the authoritative sidecar record for one edge (DSN_41 §4.2).
// All point reads, aggregations and the decay pass read this index; the
// Vectra live graph mirrors it as the traversal/persistence projection.
type edgeData struct {
	weight     float64
	eventCount int
	lastUpdate time.Time
	createdAt  time.Time
}

type nodeInfo struct {
	label string
	name  string
	role  string
	// vecEpoch guards the async vector backfill against rename races
	// (DSN_49 §4.2): EnsureAgentNode bumps it on every call, a backfill
	// carrying a stale epoch is dropped instead of overwriting fresher data.
	vecEpoch uint64
}

// SocialGraphDeps carries everything NewSocialGraph needs. CorpName empty
// disables persistence (unit tests); LegacyRepo/AgentInfo drive the one-time
// migration from the frozen social_edges table.
type SocialGraphDeps struct {
	CorpName   string
	CorpID     string
	Cfg        config.SocialConfig
	LegacyRepo *repository.SocialEdgeRepo
	AgentInfo  func(id string) (name, role string, ok bool)
	Logger     *slog.Logger
	// EventBus receives EventSocialGraphUpdated whenever the published
	// snapshot advances. Nil disables the notification — every unit test
	// builds the graph without a bus, and the SSE feed is the only consumer.
	EventBus *EventBus
	// Embed generates a semantic vector for short text (agent name/role or
	// a search query, DSN_49 C2). nil disables the vector feature entirely
	// (no embedding provider configured, or the provider is 'hashing' —
	// deterministic hash vectors carry no semantics and must not silently
	// back a "similar agents" answer). Construction-time snapshot: memory
	// engine hot-reloads do not rewire it; restart to pick up a new model.
	Embed func(ctx context.Context, text string) ([]float32, error)
}

// SocialGraph manages agent-to-agent social relationships on an embedded
// Vectra graph (DSN_41). Single-writer discipline: mu guards the sidecar
// index and the live (never sealed) Vectra graph together, so the two
// representations cannot diverge; the published sealed snapshot is
// lock-free for readers. Public method signatures and scoring semantics
// are unchanged from the SQLite implementation.
type SocialGraph struct {
	mu        sync.Mutex
	idx       map[edgeKey]*edgeData
	byFrom    map[string]map[edgeKey]struct{}
	nodeMeta  map[string]nodeInfo
	live      *vectra.Graph
	published atomic.Pointer[vectra.Graph]
	pub       *graphPublisher
	decayRate float64

	bus              *EventBus // immutable after construction
	corpID           string    // immutable after construction
	version          uint64    // guarded by mu
	publishedVersion uint64    // guarded by mu: last version announced on the bus
	lastDecay        time.Time // guarded by mu

	// DSN_49 C2: construction-time embedding snapshot and the lazy vector
	// index state machine (0=undeclared, 1=declared, 2=unavailable).
	embed       func(ctx context.Context, text string) ([]float32, error) // immutable after construction
	vecState    atomic.Uint32
	vecInFlight map[string]bool // guarded by mu: at most one backfill task per agent
	closeOnce   sync.Once
}

// NewSocialGraph creates the graph engine: restore from snapshot, else
// migrate from the legacy table, else start empty; then publish the first
// sealed snapshot synchronously and start the background publisher.
func NewSocialGraph(deps SocialGraphDeps) *SocialGraph {
	cfg := deps.Cfg.Resolved()
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	sg := &SocialGraph{
		idx:         map[edgeKey]*edgeData{},
		byFrom:      map[string]map[edgeKey]struct{}{},
		nodeMeta:    map[string]nodeInfo{},
		live:        vectra.New(),
		decayRate:   cfg.DecayRate,
		bus:         deps.EventBus,
		corpID:      deps.CorpID,
		embed:       deps.Embed,
		vecInFlight: map[string]bool{},
	}

	snapshotPath := ""
	if deps.CorpName != "" {
		snapshotPath = filepath.Join(config.CorpDir(deps.CorpName), "social_graph.snapshot")
	}
	merge := parseSocialDuration(cfg.PublishDebounce, 100*time.Millisecond, logger)
	sg.pub = newGraphPublisher(sg, merge, logger)

	loaded := false
	if snapshotPath != "" {
		// DSN_49 C3: the single-file ImportSnapshot restore is replaced by a
		// WAL-library session (ModeAlways: every frame fsynced, zero loss
		// window). Adoption of a legacy single-file snapshot checkpoints it
		// behind a manifest immediately (plan-audit B1); loaded means "a
		// library predated this Open", never "Open succeeded" (B2).
		if g, existed, openErr := openSocialGraphWAL(snapshotPath, logger); openErr == nil {
			sg.live = g
			sg.rebuildIndexFromGraph()
			loaded = existed
			logger.Info("social graph opened WAL library", "nodes", g.NodeCount(), "edges", g.EdgeCount(), "restored", existed)
		} else if !isNotExistsError(openErr) {
			// A library that exists but will not open is corrupt (or the
			// storage beneath it is broken): quarantine every artifact and
			// rebuild fresh so this session's legacy re-migration persists;
			// failing that, degrade to an explicit in-memory session (DSN_49
			// spec §4.3 — the old single-file rename loop never applied to a
			// manifest-backed library).
			if g2, recErr := recoverCorruptLibrary(snapshotPath, logger); recErr == nil {
				sg.live = g2
			} else {
				logger.Warn("social graph running in-memory this session (WAL open failed and recovery failed)", "error", openErr, "recovery_error", recErr)
			}
		} else {
			logger.Warn("social graph WAL open failed; running in-memory this session", "error", openErr)
		}
	}
	if !loaded && deps.LegacyRepo != nil {
		if n, err := sg.migrateFromLegacy(deps.LegacyRepo, deps.AgentInfo); err != nil {
			logger.Error("social graph legacy migration failed", "error", err)
		} else if n > 0 {
			logger.Info("social graph migrated from legacy table", "edges", n)
			// DSN_49 C3: no post-migration flush — the migration ran inside
			// one Batch whose boundary already fsynced the WAL frame.
		}
	}

	// DSN_43: declare the property index AFTER the restore/migration
	// branches — the restore path replaces sg.live wholesale and only
	// re-registers index keys carried by the snapshot file, so a
	// declaration made earlier is silently dropped (and re-declaring on a
	// sealed graph is a no-op, never an error). The legacy-migration first
	// flush above therefore writes no declaration; the next flush
	// (debounce/ticker/Close) self-heals the snapshot.
	// DSN_41 adaptation for vectra v0.7+ direct-mode semantics: every write
	// method's live-graph mirror runs inside one Batch, so the boundary
	// materializes it as a single published layer. Without this, writes sit
	// in the absorption window owned by whichever goroutine happened to open
	// it, and the publisher goroutine's Clone() — a non-owner — would keep
	// snapshotting the last published generation (an empty graph after
	// boot). maxLayers caps the resulting per-write layer stack; vectra's
	// governor folds it back into one layer.
	sg.live.SetAutoCompact(socialLayerCompactMax)
	sg.live.IndexProperty("name")
	// DSN_49 C1: same position, same discipline as IndexProperty — declared
	// after the restore/migration branches so a wholesale-replaced live graph
	// cannot silently drop it (idempotent, WAL-framed at the next Batch
	// boundary; a crash before that self-heals via re-declaration).
	sg.live.IndexFullText("name")

	// DSN_49 C2: recover the vector-index state machine from declarations
	// that survived the restart in the library — without this the in-memory
	// vecState starts at zero and SimilarAgents would refuse to serve even
	// though the index and its vectors are right there.
	if sg.embed != nil {
		for _, d := range sg.live.VectorIndexes() {
			if d.Name == vecIndexName {
				sg.vecState.Store(vecStateDeclared)
				break
			}
		}
	}

	sg.pub.publishOnce() // synchronous first publish: no nil-published window
	sg.pub.start()
	return sg
}

// RecordInteraction records a social interaction between two endpoints.
// It upserts an edge with the predefined weight for the given edge type;
// weight is capped at MaxEdgeWeight to prevent infinite accumulation.
func (g *SocialGraph) RecordInteraction(_ context.Context, fromID, toID, edgeType string) error {
	weight, ok := EdgeWeights[edgeType]
	if !ok {
		weight = 0.10 // fallback for unknown edge types
	}

	g.mu.Lock()
	err := g.live.Batch(func(*vectra.Graph) {
		g.ensureNodeLocked(fromID)
		g.ensureNodeLocked(toID)
		key := edgeKey{from: fromID, to: toID, edgeType: edgeType}
		now := time.Now().UTC()
		if d, ok := g.idx[key]; ok {
			d.weight = math.Min(d.weight+weight, MaxEdgeWeight)
			d.eventCount++
			d.lastUpdate = now
			g.setEdgeLocked(key, *d)
		} else {
			g.setEdgeLocked(key, edgeData{weight: weight, eventCount: 1, lastUpdate: now, createdAt: now})
		}
	})
	g.bumpLocked()
	g.mu.Unlock()
	if err != nil {
		return err
	}
	g.pub.Wake()
	return nil
}

// GetRelationScore returns the normalized relation score from senderID to agentID.
// Score is in [0, 1], computed as Sigmoid(W_pair / max(W_total, 1) * gamma).
// gamma defaults to 5.0 to spread the sigmoid curve. Missing nodes or edges
// yield the 0.05 baseline without error, matching the legacy semantics.
func (g *SocialGraph) GetRelationScore(_ context.Context, senderID, agentID string) (float64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	wPair := 0.0
	wTotal := 0.0
	for key := range g.byFrom[senderID] {
		w := g.idx[key].weight
		wTotal += w
		if key.to == agentID {
			wPair += w
		}
	}
	if wPair <= 0 {
		return 0.05, nil // baseline for unknown relationships
	}
	if wTotal <= 0 {
		wTotal = 1
	}

	const gamma = 5.0
	x := (wPair / wTotal) * gamma
	return sigmoid(x), nil
}

// GetGroupEngagement returns the average relation score from a group of senders to an agent.
func (g *SocialGraph) GetGroupEngagement(ctx context.Context, agentID string, senders []string) (float64, error) {
	if len(senders) == 0 {
		return 0, nil
	}

	var total float64
	for _, sid := range senders {
		score, err := g.GetRelationScore(ctx, sid, agentID)
		if err != nil {
			return 0, err
		}
		total += score
	}
	return total / float64(len(senders)), nil
}

// DecayAll applies time-based decay to all edges. Returns the number of
// affected edges. Uses: weight *= decayFactor, where decayFactor = e^(-λ)
// per call period. Event counts and timestamps are preserved.
func (g *SocialGraph) DecayAll(_ context.Context) (int, error) {
	g.mu.Lock()
	factor := math.Exp(-g.decayRate)
	err := g.live.Batch(func(*vectra.Graph) {
		for key, d := range g.idx {
			d.weight *= factor
			g.setEdgeLocked(key, *d)
		}
		g.lastDecay = time.Now().UTC()
		g.writeMetaLocked()
	})
	g.bumpLocked()
	n := len(g.idx)
	g.mu.Unlock()
	if err != nil {
		return 0, err
	}

	g.pub.Wake()
	return n, nil
}

// GetInteractionRatio returns counts of CO_DISCUSSED, IGNORED, and REPLIED_TO
// interactions originating from the given agent. This is used to compute
// collaboration preferences.
func (g *SocialGraph) GetInteractionRatio(_ context.Context, agentID string) (coDiscussed, ignored, repliedTo int, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key := range g.byFrom[agentID] {
		switch key.edgeType {
		case "CO_DISCUSSED":
			coDiscussed += g.idx[key].eventCount
		case "IGNORED":
			ignored += g.idx[key].eventCount
		case "REPLIED_TO":
			repliedTo += g.idx[key].eventCount
		}
	}
	return coDiscussed, ignored, repliedTo, nil
}

// EnsureAgentNode idempotently creates or upgrades a node to the agent
// label with current name/role props. Existing edges are untouched.
func (g *SocialGraph) EnsureAgentNode(id, name, role string) {
	g.mu.Lock()
	info := g.nodeMeta[id]
	info.label, info.name, info.role = nodeLabelAgent, name, role
	info.vecEpoch++ // invalidates any in-flight vector backfill (DSN_49 C2)
	g.nodeMeta[id] = info
	_ = g.live.Batch(func(*vectra.Graph) {
		g.live.AddNode(id, nodeLabelAgent, agentNodeProps(name, role))
	})
	g.bumpLocked()
	epoch := info.vecEpoch
	g.mu.Unlock()
	g.pub.Wake()
	g.maybeGenAgentVector(id, epoch)
}

// MetaLastDecay reports when edges were last decayed (restored from
// snapshots across restarts).
func (g *SocialGraph) MetaLastDecay() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastDecay
}

// notifyPublished announces a newly sealed snapshot on the event bus so the
// relationship page can refetch (DSN_45). Calls with a version at or below
// the last announced one are suppressed: the publisher wakes on every write
// and flushes on a timer, and neither should turn into a refetch storm when
// nothing actually changed. The bus is notified outside the writer lock.
func (g *SocialGraph) notifyPublished(version uint64, nodes, edges int) {
	g.mu.Lock()
	if g.bus == nil || version <= g.publishedVersion {
		g.mu.Unlock()
		return
	}
	g.publishedVersion = version
	g.mu.Unlock()

	g.bus.Publish(Event{
		Type:   EventSocialGraphUpdated,
		CorpID: g.corpID,
		Data: map[string]any{
			"version": version,
			"nodes":   nodes,
			"edges":   edges,
		},
	})
}

// Close stops the publisher, then checkpoints the WAL library synchronously
// (DSN_49 C3/P2.4). The live.Close() must run under mu: it rewrites
// writer-private state (flushPending/forceMerge/publishLayer), so racing a
// concurrent RecordInteraction Batch or a publisher clone (the 5s stop
// timeout can leave one in flight) would be a data race — mu makes both
// mutually exclusive by construction. After Close, write methods return
// ErrClosed (a behavior change from the flush era's "succeed but drop").
// Idempotent.
func (g *SocialGraph) Close() {
	g.closeOnce.Do(func() {
		g.pub.Close()
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.live != nil {
			if err := g.live.Close(); err != nil {
				// A failed checkpoint keeps the WAL for the next recovery
				// attempt (engine contract); surface it, do not panic.
				slog.Warn("social graph WAL close checkpoint failed", "error", err)
			}
		}
	})
}

// SnapshotFilter mirrors the legacy ListAllWithFilter query parameters.
type SnapshotFilter struct {
	Types     []string
	MinWeight float64 // applied as abs(weight) >= MinWeight when > 0
	Since     *time.Time
}

// SnapshotEdges returns filtered edges from the sealed snapshot, ordered by
// most recent update (then id), matching the legacy SQL ordering.
func (g *SocialGraph) SnapshotEdges(f SnapshotFilter) []*repository.SocialEdge {
	pub := g.published.Load()
	if pub == nil {
		return nil
	}
	typeSet := map[string]bool{}
	for _, t := range f.Types {
		if t != "" {
			typeSet[t] = true
		}
	}
	out := make([]*repository.SocialEdge, 0, pub.EdgeCount())
	for id := 0; id < pub.EdgeCount(); id++ {
		se, ok := socialEdgeFromGraph(pub, vectra.EdgeID(id))
		if !ok {
			continue
		}
		if len(typeSet) > 0 && !typeSet[se.EdgeType] {
			continue
		}
		if f.MinWeight > 0 && math.Abs(se.Weight) < f.MinWeight {
			continue
		}
		if f.Since != nil && se.LastUpdate.Before(*f.Since) {
			continue
		}
		out = append(out, se)
	}
	sortSocialEdges(out)
	return out
}

// SnapshotAgentEdges returns outgoing and incoming edges for one endpoint
// from the sealed snapshot, each ordered by most recent update.
func (g *SocialGraph) SnapshotAgentEdges(id string) (outgoing, incoming []*repository.SocialEdge) {
	pub := g.published.Load()
	if pub == nil {
		return nil, nil
	}
	return snapshotEdgesDirected(pub, id, vectra.DirOut), snapshotEdgesDirected(pub, id, vectra.DirIn)
}

// snapshotEdgesDirected lists one direction's edges of one endpoint from a
// sealed snapshot, newest first. EdgesOf errors (unknown endpoint) yield an
// empty list — "no relationship" and "unknown endpoint" share the same
// answer for read paths.
func snapshotEdgesDirected(pub *vectra.Graph, id string, dir vectra.Direction) []*repository.SocialEdge {
	vEdges, err := pub.EdgesOf(id, dir)
	if err != nil {
		return nil
	}
	list := make([]*repository.SocialEdge, 0, len(vEdges))
	for _, ve := range vEdges {
		if se, ok := socialEdgeFromVectraEdge(pub, ve); ok {
			list = append(list, se)
		}
	}
	sortSocialEdges(list)
	return list
}

// SocialConnection is one directed relationship with the peer's resolved
// display name, shaped for the DSN_43 agent-facing MCP tools.
type SocialConnection struct {
	PeerID     string    `json:"agent_id"`
	PeerName   string    `json:"name"`
	EdgeType   string    `json:"edge_type"`
	Weight     float64   `json:"weight"`
	EventCount int       `json:"event_count"`
	LastUpdate time.Time `json:"last_update"`
}

// ConnectionsOf returns one hop of relationships for an endpoint from the
// published snapshot, with peer names resolved (agent nodes carry a name
// prop; external endpoints — e.g. the literal "human" inviter — fall back
// to their endpoint ID). dir is "out" (default) or "in".
func (g *SocialGraph) ConnectionsOf(key, dir string) []SocialConnection {
	pub := g.published.Load()
	if pub == nil {
		return nil
	}
	vDir := vectra.DirOut
	if dir == "in" {
		vDir = vectra.DirIn
	}
	edges := snapshotEdgesDirected(pub, key, vDir)
	out := make([]SocialConnection, 0, len(edges))
	for _, e := range edges {
		peerID := e.ToID
		if vDir == vectra.DirIn {
			peerID = e.FromID
		}
		peerName := peerID
		if n, ok := pub.NodeByKey(peerID); ok {
			if name := propString(n.Props, "name"); name != "" {
				peerName = name
			}
		}
		out = append(out, SocialConnection{
			PeerID: peerID, PeerName: peerName,
			EdgeType: e.EdgeType, Weight: e.Weight,
			EventCount: e.EventCount, LastUpdate: e.LastUpdate,
		})
	}
	return out
}

// SearchByName returns agents whose name prop contains substr, served by
// the published snapshot's full-text index (DSN_49 C1): case-insensitive,
// CJK-friendly bigram substring match — the thing Cypher's CONTAINS (scan,
// case-sensitive) cannot give weak models. total reports the full match
// count and truncated flags the cut. External endpoints never match (they
// carry no meaningful name).
func (g *SocialGraph) SearchByName(substr string, limit int) (results []AgentCard, total int, truncated bool) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	pub := g.published.Load()
	if pub == nil || substr == "" {
		return nil, 0, false
	}
	nodes, ok := pub.LookupByContains("name", substr)
	if !ok {
		return nil, 0, false
	}
	for _, n := range nodes {
		if n.Label != nodeLabelAgent {
			continue
		}
		results = append(results, AgentCard{
			ID:   n.Key,
			Name: propString(n.Props, "name"),
			Role: propString(n.Props, "role"),
		})
	}
	total = len(results)
	slices.SortFunc(results, func(a, b AgentCard) int { return cmp.Compare(a.Name, b.Name) })
	if total > limit {
		results = results[:limit]
		return results, total, true
	}
	return results, total, false
}

// CypherQuery runs a read-only Cypher-subset query against the published
// sealed snapshot (DSN_43). The engine itself has no row cap, so rows are
// truncated here: total reports the full result size and truncated flags
// the cut. Engine errors (parse/semantic, with line:col) propagate as-is
// so callers can surface them for self-correction.
func (g *SocialGraph) CypherQuery(query string, limit int) (columns []string, rows []map[string]any, total int, truncated bool, err error) {
	if limit <= 0 {
		limit = 50
	}
	// DSN_43 read-only gate (see ErrSocialQueryReadOnly): classify before
	// executing. Parse errors surface unchanged, exactly as the engine
	// itself would report them.
	if isWrite, clsErr := vectra.CypherIsWrite(query); clsErr != nil {
		return nil, nil, 0, false, clsErr
	} else if isWrite {
		return nil, nil, 0, false, ErrSocialQueryReadOnly
	}
	pub := g.published.Load()
	if pub == nil {
		return nil, nil, 0, false, nil
	}
	res, err := pub.Cypher(query)
	if err != nil {
		return nil, nil, 0, false, err
	}
	total = len(res.Rows)
	truncated = total > limit
	if truncated {
		rows = res.Rows[:limit]
	} else {
		rows = res.Rows
	}
	return res.Columns, rows, total, truncated, nil
}

// --- locked helpers (single-writer internals; mu must be held) ---

// ensureNodeLocked lazily creates endpoint nodes as external. Agent nodes
// are upgraded explicitly via EnsureAgentNode (hire path) or during
// migration via AgentInfo.
func (g *SocialGraph) ensureNodeLocked(id string) {
	if _, ok := g.nodeMeta[id]; ok {
		return
	}
	g.nodeMeta[id] = nodeInfo{label: nodeLabelExternal}
	g.live.AddNode(id, nodeLabelExternal, nil)
}

// setEdgeLocked is the single mutation funnel (DSN_41 R1): updates the
// sidecar index first, then mirrors the edge into the live graph with a
// freshly built props map. Never mutates maps obtained from Vectra.
func (g *SocialGraph) setEdgeLocked(key edgeKey, d edgeData) {
	g.idx[key] = &d
	if g.byFrom[key.from] == nil {
		g.byFrom[key.from] = map[edgeKey]struct{}{}
	}
	g.byFrom[key.from][key] = struct{}{}
	g.live.UpsertEdge(key.from, key.to, key.edgeType, edgeProps(&d))
}

func (g *SocialGraph) bumpLocked() {
	g.version++
}

// writeMetaLocked persists lastDecay in the synthetic meta node so it
// round-trips through snapshots.
func (g *SocialGraph) writeMetaLocked() {
	g.nodeMeta[metaNodeKey] = nodeInfo{label: nodeLabelMeta}
	g.live.AddNode(metaNodeKey, nodeLabelMeta, map[string]any{
		"last_decay": g.lastDecay.UTC().Format(time.RFC3339),
	})
}

// migrateFromLegacy imports every social_edges row without endpoint
// gating: human/external endpoints participate in scoring exactly as
// before. Returns the number of edges imported.
func (g *SocialGraph) migrateFromLegacy(repo *repository.SocialEdgeRepo, agentInfo func(id string) (string, string, bool)) (int, error) {
	edges, err := repo.ListAll(context.Background())
	if err != nil {
		return 0, fmt.Errorf("list legacy social edges: %w", err)
	}
	if bErr := g.live.Batch(func(*vectra.Graph) {
		for _, le := range edges {
			g.migrateNodeLocked(le.FromID, agentInfo)
			g.migrateNodeLocked(le.ToID, agentInfo)
			g.setEdgeLocked(edgeKey{from: le.FromID, to: le.ToID, edgeType: le.EdgeType}, edgeData{
				weight:     le.Weight,
				eventCount: le.EventCount,
				lastUpdate: le.LastUpdate.UTC(),
				createdAt:  le.CreatedAt.UTC(),
			})
		}
	}); bErr != nil {
		return 0, bErr
	}
	g.bumpLocked()
	return len(edges), nil
}

func (g *SocialGraph) migrateNodeLocked(id string, agentInfo func(id string) (string, string, bool)) {
	if _, ok := g.nodeMeta[id]; ok {
		return
	}
	info := nodeInfo{label: nodeLabelExternal}
	if agentInfo != nil {
		if name, role, ok := agentInfo(id); ok {
			info = nodeInfo{label: nodeLabelAgent, name: name, role: role}
		}
	}
	g.nodeMeta[id] = info
	if info.label == nodeLabelAgent {
		g.live.AddNode(id, info.label, agentNodeProps(info.name, info.role))
	} else {
		g.live.AddNode(id, info.label, nil)
	}
}

// rebuildIndexFromGraph reconstructs the sidecar index from a freshly
// imported snapshot. Valid because ExportSnapshot compacts tombstones and
// renumbers IDs densely, so [0, NodeCount/EdgeCount) enumerates everything.
func (g *SocialGraph) rebuildIndexFromGraph() {
	for id := 0; id < g.live.EdgeCount(); id++ {
		e, ok := g.live.EdgeByID(vectra.EdgeID(id))
		if !ok {
			continue
		}
		from, fromOK := g.live.NodeByID(e.Src)
		to, toOK := g.live.NodeByID(e.Dst)
		if !fromOK || !toOK {
			continue
		}
		d := edgeData{
			weight:     propFloat(e.Props, "weight"),
			eventCount: propInt(e.Props, "event_count"),
			lastUpdate: propTime(e.Props, "last_update"),
			createdAt:  propTime(e.Props, "created_at"),
		}
		key := edgeKey{from: from.Key, to: to.Key, edgeType: e.Label}
		g.idx[key] = &d
		if g.byFrom[key.from] == nil {
			g.byFrom[key.from] = map[edgeKey]struct{}{}
		}
		g.byFrom[key.from][key] = struct{}{}
	}
	for id := 0; id < g.live.NodeCount(); id++ {
		n, ok := g.live.NodeByID(vectra.NodeID(id))
		if !ok {
			continue
		}
		if n.Key == metaNodeKey {
			g.nodeMeta[n.Key] = nodeInfo{label: nodeLabelMeta}
			g.lastDecay = propTime(n.Props, "last_decay")
			continue
		}
		g.nodeMeta[n.Key] = nodeInfo{label: n.Label, name: propString(n.Props, "name"), role: propString(n.Props, "role")}
	}
}

// --- snapshot read helpers ---

func socialEdgeFromGraph(g *vectra.Graph, id vectra.EdgeID) (*repository.SocialEdge, bool) {
	e, ok := g.EdgeByID(id)
	if !ok {
		return nil, false
	}
	return socialEdgeFromVectraEdge(g, e)
}

func socialEdgeFromVectraEdge(g *vectra.Graph, e vectra.Edge) (*repository.SocialEdge, bool) {
	from, fromOK := g.NodeByID(e.Src)
	to, toOK := g.NodeByID(e.Dst)
	if !fromOK || !toOK {
		return nil, false
	}
	return &repository.SocialEdge{
		ID:         from.Key + "|" + to.Key + "|" + e.Label,
		FromID:     from.Key,
		ToID:       to.Key,
		EdgeType:   e.Label,
		Weight:     propFloat(e.Props, "weight"),
		EventCount: propInt(e.Props, "event_count"),
		LastUpdate: propTime(e.Props, "last_update"),
		CreatedAt:  propTime(e.Props, "created_at"),
	}, true
}

func sortSocialEdges(edges []*repository.SocialEdge) {
	slices.SortFunc(edges, func(a, b *repository.SocialEdge) int {
		if !a.LastUpdate.Equal(b.LastUpdate) {
			if a.LastUpdate.After(b.LastUpdate) {
				return -1
			}
			return 1
		}
		if a.ID == b.ID {
			return 0
		}
		if a.ID > b.ID {
			return -1
		}
		return 1
	})
}

// --- props codec helpers ---

func edgeProps(d *edgeData) map[string]any {
	return map[string]any{
		"weight":      d.weight,
		"event_count": d.eventCount,
		"last_update": d.lastUpdate.UTC().Format(time.RFC3339),
		"created_at":  d.createdAt.UTC().Format(time.RFC3339),
	}
}

func agentNodeProps(name, role string) map[string]any {
	return map[string]any{"name": name, "role": role}
}

// propFloat/propInt tolerate the float64-widening that Vectra's snapshot
// codec applies to all numbers on round-trip (upstream store contract).
func propFloat(props map[string]any, key string) float64 {
	switch v := props[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return 0
}

func propInt(props map[string]any, key string) int {
	switch v := props[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	}
	return 0
}

func propString(props map[string]any, key string) string {
	s, _ := props[key].(string)
	return s
}

func propTime(props map[string]any, key string) time.Time {
	s, _ := props[key].(string)
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func sigmoid(x float64) float64 {
	return 1.0 / (1.0 + math.Exp(-x))
}

func parseSocialDuration(raw string, fallback time.Duration, logger *slog.Logger) time.Duration {
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		logger.Warn("invalid social config duration, using fallback", "value", raw, "fallback", fallback.String())
		return fallback
	}
	return d
}
