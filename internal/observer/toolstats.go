package observer

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

// maxStatsSamples caps the durations kept per tool for percentile
// estimation. Long-running processes must not grow unbounded; once the
// reservoir is full the oldest sample is dropped ( FIFO is sufficient —
// p95 is a coarse efficiency signal, not an exact order statistic).
const maxStatsSamples = 1024

// ToolStatsSnapshot is a point-in-time view of one tool's efficiency
// counters.
type ToolStatsSnapshot struct {
	Tool    string
	Calls   int64
	Errors  int64 // status != ok (handler errors + rejections)
	Replays int64 // settled from the idempotency cache, no handler execution
	Total   time.Duration
	Max     time.Duration
	Mean    time.Duration
	P95     time.Duration
	Started int64 // OnToolStart count — calls attempted, including in-flight
}

// ToolStats is a ToolObserver that aggregates per-tool efficiency: call
// counts, error counts, and latency (mean/max/p95) of handler execution.
// It observes both bridge paths and never mutates the observed call.
//
// The zero value is NOT ready; construct with NewToolStats.
type ToolStats struct {
	mu      sync.Mutex
	perTool map[string]*toolStatsAccumulator
}

type toolStatsAccumulator struct {
	calls    int64
	errors   int64
	replays  int64
	total    time.Duration
	max      time.Duration
	started  int64
	samples  []time.Duration // capped ring for p95
	sampleAt int
}

// NewToolStats creates an empty aggregator.
func NewToolStats() *ToolStats {
	return &ToolStats{perTool: make(map[string]*toolStatsAccumulator)}
}

// OnToolStart counts the attempted call (in-flight until the matching end).
func (t *ToolStats) OnToolStart(start ToolCallStart) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	acc := t.acc(start.Tool)
	acc.started++
}

// OnToolEnd folds one settled call into the aggregates.
func (t *ToolStats) OnToolEnd(end ToolCallEnd) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	acc := t.acc(end.Tool)
	acc.calls++
	if end.Status == ToolStatusIdempotentReplay {
		acc.replays++
		return // cached result: no execution, no error, no latency
	}
	if end.Status != ToolStatusOK {
		acc.errors++
		return // rejections carry no execution latency
	}
	if end.Duration > acc.max {
		acc.max = end.Duration
	}
	acc.total += end.Duration
	if len(acc.samples) < maxStatsSamples {
		acc.samples = append(acc.samples, end.Duration)
	} else {
		acc.samples[acc.sampleAt] = end.Duration
		acc.sampleAt = (acc.sampleAt + 1) % maxStatsSamples
	}
}

func (t *ToolStats) acc(tool string) *toolStatsAccumulator {
	acc, ok := t.perTool[tool]
	if !ok {
		acc = &toolStatsAccumulator{samples: make([]time.Duration, 0, 64)}
		t.perTool[tool] = acc
	}
	return acc
}

// Snapshot returns per-tool aggregates sorted by tool name.
func (t *ToolStats) Snapshot() []ToolStatsSnapshot {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]ToolStatsSnapshot, 0, len(t.perTool))
	for tool, acc := range t.perTool {
		snap := ToolStatsSnapshot{
			Tool:    tool,
			Calls:   acc.calls,
			Errors:  acc.errors,
			Replays: acc.replays,
			Total:   acc.total,
			Max:     acc.max,
			Started: acc.started,
		}
		executed := acc.calls - acc.errors - acc.replays
		if executed > 0 {
			snap.Mean = acc.total / time.Duration(executed)
		}
		snap.P95 = percentile(acc.samples, 0.95)
		out = append(out, snap)
	}
	slices.SortFunc(out, func(a, b ToolStatsSnapshot) int { return cmp.Compare(a.Tool, b.Tool) })
	return out
}

// percentile returns the q-quantile of a duration slice via nearest-rank.
// An empty slice yields 0.
func percentile(ds []time.Duration, q float64) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	sorted := slices.Clone(ds)
	slices.Sort(sorted)
	rank := int(q * float64(len(sorted)))
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	if rank < 0 {
		rank = 0
	}
	return sorted[rank]
}
