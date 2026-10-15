package decision

import "context"

// Result carries a single engine verdict. Err != nil means the call failed
// (transport, timeout, missing key, malformed response); the scheduler's
// contract for that case is SILENCE — never a fallback to the main model
// (DSN_44 §4.5, mirroring the legacy decide-stage error contract).
type Result struct {
	// Reply is the applied verdict: noul probability >= threshold.
	Reply bool
	// Probability is the raw noul value in [0,1].
	Probability float64
	// LatencyMs measures the engine call round trip.
	LatencyMs int64
	// Err is set when the call failed; other fields are zero then.
	Err error
}

// Engine judges whether a candidate agent should reply to a triggering
// message. Implementations must be safe for concurrent use and must never
// panic on nil/empty request fields.
type Engine interface {
	// Name reports the engine identifier persisted in DecisionRecord.Engine
	// ("builtin" | "systemone").
	Name() string
	// Decide evaluates the request. The builtin engine returns nil —
	// callers treat that as "do not intercept".
	Decide(ctx context.Context, req *Request) *Result
}

// BuiltinEngine is the default no-op engine: the scheduler falls through to
// the legacy decide paths (LangChain decide node / Claude SDK [PASS] /
// InnerMonologue).
type BuiltinEngine struct{}

// Name implements Engine.
func (BuiltinEngine) Name() string { return TypeBuiltin }

// Decide implements Engine — always nil (no interception).
func (BuiltinEngine) Decide(context.Context, *Request) *Result { return nil }
