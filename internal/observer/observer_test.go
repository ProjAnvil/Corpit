package observer

import (
	"sync"
	"testing"
	"time"
)

func TestCompositeNilAbsorbsCalls(t *testing.T) {
	var c *Composite
	c.Add(nil)
	c.OnToolStart(ToolCallStart{Tool: "x"})
	c.OnToolEnd(ToolCallEnd{Tool: "x"})
	if c.Len() != 0 {
		t.Fatalf("nil composite Len = %d, want 0", c.Len())
	}
}

func TestCompositeAddIgnoresNilObserver(t *testing.T) {
	c := NewComposite()
	c.Add(nil)
	if c.Len() != 0 {
		t.Fatalf("Len = %d, want 0", c.Len())
	}
}

func TestCompositeFansOutInRegistrationOrder(t *testing.T) {
	var order []string
	var mu sync.Mutex
	makeObs := func(name string) ToolObserver {
		return FuncObserver{
			OnStart: func(ToolCallStart) { mu.Lock(); order = append(order, name+":start"); mu.Unlock() },
			OnEnd:   func(ToolCallEnd) { mu.Lock(); order = append(order, name+":end"); mu.Unlock() },
		}
	}
	c := NewComposite()
	c.Add(makeObs("a"))
	c.Add(makeObs("b"))
	c.OnToolStart(ToolCallStart{Tool: "t"})
	c.OnToolEnd(ToolCallEnd{Tool: "t"})
	want := []string{"a:start", "b:start", "a:end", "b:end"}
	if len(order) != len(want) {
		t.Fatalf("callback count = %d, want %d (%v)", len(order), len(want), order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order[%d] = %s, want %s (full: %v)", i, order[i], want[i], order)
		}
	}
}

func TestToolStatsIdempotentReplayIsNotAnError(t *testing.T) {
	stats := NewToolStats()
	stats.OnToolStart(ToolCallStart{Tool: "corpit_create_task"})
	stats.OnToolEnd(ToolCallEnd{Tool: "corpit_create_task", Status: ToolStatusOK, Duration: 100 * time.Millisecond})
	// A replay serves a cached result. It settles a call but executes no tool,
	// so it must not inflate the error counter or the latency aggregates.
	stats.OnToolStart(ToolCallStart{Tool: "corpit_create_task"})
	stats.OnToolEnd(ToolCallEnd{Tool: "corpit_create_task", Status: ToolStatusIdempotentReplay, Duration: 0})

	snap := stats.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot tools = %d, want 1: %+v", len(snap), snap)
	}
	got := snap[0]
	if got.Calls != 2 || got.Errors != 0 || got.Replays != 1 || got.Started != 2 {
		t.Fatalf("calls/errors/replays/started = %d/%d/%d/%d, want 2/0/1/2",
			got.Calls, got.Errors, got.Replays, got.Started)
	}
	if got.Total != 100*time.Millisecond || got.Max != 100*time.Millisecond || got.Mean != 100*time.Millisecond {
		t.Fatalf("total/max/mean = %v/%v/%v, want 100ms/100ms/100ms (replay carries no latency)", got.Total, got.Max, got.Mean)
	}
}

func TestToolStatsAggregatesLatencyAndErrors(t *testing.T) {
	stats := NewToolStats()
	stats.OnToolStart(ToolCallStart{Tool: "corpit_send_message"})
	stats.OnToolEnd(ToolCallEnd{Tool: "corpit_send_message", Status: ToolStatusOK, Duration: 100 * time.Millisecond})
	stats.OnToolStart(ToolCallStart{Tool: "corpit_send_message"})
	stats.OnToolEnd(ToolCallEnd{Tool: "corpit_send_message", Status: ToolStatusOK, Duration: 300 * time.Millisecond})
	stats.OnToolStart(ToolCallStart{Tool: "corpit_send_message"})
	stats.OnToolEnd(ToolCallEnd{Tool: "corpit_send_message", Status: ToolStatusPermissionDenied})
	stats.OnToolStart(ToolCallStart{Tool: "corpit_run_python_script"})
	// Started but never ended — in-flight, must not count as a settled call.

	snap := stats.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot tools = %d, want 2: %+v", len(snap), snap)
	}
	py := snap[0]
	if py.Tool != "corpit_run_python_script" || py.Calls != 0 || py.Started != 1 {
		t.Fatalf("python stats = %+v, want calls=0 started=1", py)
	}
	msg := snap[1]
	if msg.Tool != "corpit_send_message" {
		t.Fatalf("snap[1].Tool = %s, want corpit_send_message", msg.Tool)
	}
	if msg.Calls != 3 || msg.Errors != 1 {
		t.Fatalf("calls/errors = %d/%d, want 3/1", msg.Calls, msg.Errors)
	}
	if msg.Started != 3 {
		t.Fatalf("started = %d, want 3", msg.Started)
	}
	if msg.Total != 400*time.Millisecond || msg.Max != 300*time.Millisecond {
		t.Fatalf("total/max = %v/%v, want 400ms/300ms", msg.Total, msg.Max)
	}
	if msg.Mean != 200*time.Millisecond {
		t.Fatalf("mean = %v, want 200ms", msg.Mean)
	}
	if msg.P95 != 300*time.Millisecond {
		t.Fatalf("p95 = %v, want 300ms", msg.P95)
	}
}

func TestLLMCompositeNilAbsorbsAndFansOut(t *testing.T) {
	var c *LLMComposite
	c.Add(nil)
	c.OnLLMTurnStart(LLMTurnStart{Purpose: LLMPurposeAnswer})
	c.OnLLMTurnEnd(LLMTurnEnd{Purpose: LLMPurposeAnswer})
	if c.Len() != 0 {
		t.Fatalf("nil composite Len = %d, want 0", c.Len())
	}

	var got []string
	var mu sync.Mutex
	real := NewLLMComposite()
	real.Add(FuncLLMObserver{
		OnTurnStart: func(s LLMTurnStart) { mu.Lock(); got = append(got, "start:"+s.Purpose); mu.Unlock() },
		OnTurnEnd:   func(e LLMTurnEnd) { mu.Lock(); got = append(got, "end:"+e.Purpose+":"+e.Status); mu.Unlock() },
	})
	real.OnLLMTurnStart(LLMTurnStart{Purpose: LLMPurposeDecide})
	real.OnLLMTurnEnd(LLMTurnEnd{Purpose: LLMPurposeDecide, Status: LLMStatusOK})
	want := []string{"start:decide", "end:decide:ok"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %s, want %s (%v)", i, got[i], want[i], got)
		}
	}
}

func TestToolStatsReservoirCapsSamples(t *testing.T) {
	stats := NewToolStats()
	total := maxStatsSamples + 100
	for i := 0; i < total; i++ {
		stats.OnToolEnd(ToolCallEnd{Tool: "t", Status: ToolStatusOK, Duration: time.Duration(i)})
	}
	snap := stats.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot tools = %d, want 1", len(snap))
	}
	if snap[0].Calls != int64(total) {
		t.Fatalf("calls = %d, want %d", snap[0].Calls, total)
	}
	// The reservoir must not have grown past the cap.
	stats.mu.Lock()
	sampleLen := len(stats.perTool["t"].samples)
	stats.mu.Unlock()
	if sampleLen > maxStatsSamples {
		t.Fatalf("reservoir = %d samples, cap %d", sampleLen, maxStatsSamples)
	}
}
