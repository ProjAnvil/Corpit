package engine

import (
	"context"
	"log/slog"
	"math/rand"
	"sync"
	"time"

	"github.com/ProjAnvil/Corpit/internal/agent"
	"github.com/ProjAnvil/Corpit/internal/memory"
	"github.com/ProjAnvil/Corpit/internal/storage/repository"
)

// SpeakRequest represents a request from an agent to speak in a room.
type SpeakRequest struct {
	AgentID   string
	RoomID    string
	TriggerID string // the message ID that triggered this request
	Content   string
	Score     float64 // composite perception score
	Timestamp time.Time
}

// SpeakingCoordinator arbitrates concurrent agent speak requests.
// It batches requests within a window, deduplicates, and limits per-trigger responses.
type SpeakingCoordinator struct {
	pending        chan *SpeakRequest
	batchWindow    time.Duration
	maxPerTrigger  int
	recentSpeakers *circularBuffer
	loopDetector   *LoopDetector
	chatMgr        *ChatRoomManager
	memMgr         *memory.Manager // optional episodic-write hook (task A P1)
	logger         *slog.Logger
	mu             sync.Mutex
	cancel         context.CancelFunc
	done           chan struct{}
}

// SetMemoryManager wires the episodic-write hook (see memMgr).
func (sc *SpeakingCoordinator) SetMemoryManager(m *memory.Manager) {
	sc.memMgr = m
}

// SpeakingCoordinatorConfig holds configuration for the SpeakingCoordinator.
type SpeakingCoordinatorConfig struct {
	BatchWindow   time.Duration
	MaxPerTrigger int
	BufferSize    int // recent speakers buffer size
}

// DefaultSpeakingCoordinatorConfig returns sensible defaults.
func DefaultSpeakingCoordinatorConfig() SpeakingCoordinatorConfig {
	return SpeakingCoordinatorConfig{
		BatchWindow:   300 * time.Millisecond,
		MaxPerTrigger: 2,
		BufferSize:    10,
	}
}

// NewSpeakingCoordinator creates a new SpeakingCoordinator.
func NewSpeakingCoordinator(cfg SpeakingCoordinatorConfig, chatMgr *ChatRoomManager) *SpeakingCoordinator {
	return &SpeakingCoordinator{
		pending:        make(chan *SpeakRequest, 100),
		batchWindow:    cfg.BatchWindow,
		maxPerTrigger:  cfg.MaxPerTrigger,
		recentSpeakers: newCircularBuffer(cfg.BufferSize),
		loopDetector:   NewLoopDetector(10, 6),
		chatMgr:        chatMgr,
		logger:         slog.With("component", "speaking_coordinator"),
		done:           make(chan struct{}),
	}
}

// Start begins the background batching goroutine.
func (sc *SpeakingCoordinator) Start(ctx context.Context) {
	ctx, sc.cancel = context.WithCancel(ctx)
	go sc.run(ctx)
}

// Stop shuts down the coordinator.
func (sc *SpeakingCoordinator) Stop() {
	if sc.cancel != nil {
		sc.cancel()
	}
	<-sc.done
}

// Submit adds a speak request to the pending queue.
func (sc *SpeakingCoordinator) Submit(req *SpeakRequest) {
	if req.Timestamp.IsZero() {
		req.Timestamp = time.Now()
	}
	select {
	case sc.pending <- req:
	default:
		sc.logger.Warn("speak request dropped, queue full", "agent", req.AgentID)
	}
}

// CheckLoop checks if recent messages indicate a loop. Thread-safe.
func (sc *SpeakingCoordinator) CheckLoop(msgs []*repository.Message) bool {
	return sc.loopDetector.ShouldBreak(msgs)
}

func (sc *SpeakingCoordinator) run(ctx context.Context) {
	defer close(sc.done)

	for {
		select {
		case <-ctx.Done():
			return
		case req := <-sc.pending:
			// Got the first request, start batch window
			batch := []*SpeakRequest{req}
			timer := time.NewTimer(sc.batchWindow)

		collect:
			for {
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case r := <-sc.pending:
					batch = append(batch, r)
				case <-timer.C:
					break collect
				}
			}

			sc.processBatch(ctx, batch)
		}
	}
}

func (sc *SpeakingCoordinator) processBatch(ctx context.Context, batch []*SpeakRequest) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	// Group by trigger ID
	groups := make(map[string][]*SpeakRequest)
	for _, req := range batch {
		groups[req.TriggerID] = append(groups[req.TriggerID], req)
	}

	for triggerID, reqs := range groups {
		sc.processGroup(ctx, triggerID, reqs)
	}
}

func (sc *SpeakingCoordinator) processGroup(ctx context.Context, _ string, reqs []*SpeakRequest) {
	if len(reqs) == 0 {
		return
	}
	roomID := reqs[0].RoomID

	// Check for loops
	msgs, _ := sc.chatMgr.GetMessages(ctx, roomID, 10)
	if sc.loopDetector.ShouldBreak(msgs) {
		sc.logger.Warn("loop detected, dropping all requests", "room", roomID)
		return
	}

	// Add randomness to score and apply recent speaker penalty
	for _, req := range reqs {
		req.Score += rand.Float64() * 0.1 //nolint:gosec // not security-sensitive
		if sc.recentSpeakers.CountRecent(req.AgentID) >= 3 {
			req.Score -= 0.3
		}
	}

	// Sort by score descending (simple selection)
	sortByScore(reqs)

	// Deduplicate by content similarity
	deduped := deduplicateByContent(reqs, 0.85)

	// Take top-N
	limit := sc.maxPerTrigger
	if limit > len(deduped) {
		limit = len(deduped)
	}

	for i := 0; i < limit; i++ {
		req := deduped[i]
		if req.Score <= 0 {
			continue
		}
		// Final safety net: suppress PASS content that slipped through
		if IsPassResponse(req.Content) {
			sc.logger.Info("suppressed PASS message in coordinator", "agent", req.AgentID)
			continue
		}
		_, err := sc.chatMgr.SendMessage(ctx, req.RoomID, req.AgentID, req.Content, repository.MessageTypeText)
		if err != nil {
			sc.logger.Error("failed to send coordinated message", "agent", req.AgentID, "error", err)
			continue
		}
		recordEpisodicReply(ctx, sc.memMgr, sc.chatMgr, sc.logger, req.RoomID, req.AgentID, req.Content)
		sc.recentSpeakers.Push(req.AgentID)
	}
}

// sortByScore sorts requests in-place by descending score (insertion sort for small N).
func sortByScore(reqs []*SpeakRequest) {
	for i := 1; i < len(reqs); i++ {
		key := reqs[i]
		j := i - 1
		for j >= 0 && reqs[j].Score < key.Score {
			reqs[j+1] = reqs[j]
			j--
		}
		reqs[j+1] = key
	}
}

// deduplicateByContent removes requests with content similarity above threshold.
func deduplicateByContent(reqs []*SpeakRequest, threshold float64) []*SpeakRequest {
	if len(reqs) <= 1 {
		return reqs
	}
	var result []*SpeakRequest
	for _, req := range reqs {
		dup := false
		for _, kept := range result {
			if agent.JaccardSimilarity(req.Content, kept.Content) > threshold {
				dup = true
				break
			}
		}
		if !dup {
			result = append(result, req)
		}
	}
	return result
}

// LoopDetector detects agent↔agent conversation loops.
type LoopDetector struct {
	windowSize int
	threshold  int
}

// NewLoopDetector creates a new LoopDetector.
func NewLoopDetector(windowSize, threshold int) *LoopDetector {
	return &LoopDetector{
		windowSize: windowSize,
		threshold:  threshold,
	}
}

// ShouldBreak returns true if recent messages show a back-and-forth loop.
func (ld *LoopDetector) ShouldBreak(recentMsgs []*repository.Message) bool {
	if len(recentMsgs) < ld.windowSize {
		return false
	}

	// Use last windowSize messages
	msgs := recentMsgs
	if len(msgs) > ld.windowSize {
		msgs = msgs[len(msgs)-ld.windowSize:]
	}

	// Count alternating pairs
	pairCounts := make(map[[2]string]int)
	for i := 1; i < len(msgs); i++ {
		// Skip system messages
		if msgs[i].SenderID == "system" || msgs[i-1].SenderID == "system" {
			continue
		}
		a, b := msgs[i-1].SenderID, msgs[i].SenderID
		if a == b {
			continue // same sender, not a loop
		}
		// Normalize pair order
		if a > b {
			a, b = b, a
		}
		pairCounts[[2]string{a, b}]++
	}

	for _, count := range pairCounts {
		if count >= ld.threshold {
			return true
		}
	}
	return false
}

// circularBuffer is a simple circular buffer for tracking recent speakers.
type circularBuffer struct {
	data  []string
	pos   int
	size  int
	count int
}

func newCircularBuffer(size int) *circularBuffer {
	return &circularBuffer{
		data: make([]string, size),
		size: size,
	}
}

func (cb *circularBuffer) Push(val string) {
	cb.data[cb.pos] = val
	cb.pos = (cb.pos + 1) % cb.size
	if cb.count < cb.size {
		cb.count++
	}
}

// CountRecent returns how many times val appears in the buffer.
func (cb *circularBuffer) CountRecent(val string) int {
	n := 0
	limit := cb.count
	for i := 0; i < limit; i++ {
		if cb.data[i] == val {
			n++
		}
	}
	return n
}
