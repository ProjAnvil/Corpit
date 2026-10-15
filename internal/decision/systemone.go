package decision

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// systemonePath is the shared wire endpoint: TypeSafe's cloud API and
// Ollama >=0.40.3 both serve it with the same request/response shape.
const systemonePath = "/v1/systemone"

// maxResponseBytes bounds the response body read (answers are tiny).
const maxResponseBytes = 1 << 20

// sharedHTTPClient backs every systemone call so connection pooling and
// timeouts are configured once.
var sharedHTTPClient = &http.Client{}

// KeyFunc resolves the TypeSafe API key at call time (from the encrypted
// provider_configs table). Returning an error fails the Decide call — which
// the scheduler maps to SILENCE with an error record.
type KeyFunc func(ctx context.Context) (string, error)

// SystemOneEngine calls a Jev-style decision model with one noul question
// ("should this agent reply?") built from the curated state.
type SystemOneEngine struct {
	cfg     *EngineConfig
	keyFunc KeyFunc
}

// NewSystemOneEngine builds an engine from a normalized config. keyFunc may
// be nil for the ollama backend (keyless).
func NewSystemOneEngine(cfg *EngineConfig, keyFunc KeyFunc) *SystemOneEngine {
	return &SystemOneEngine{cfg: cfg.Normalized(), keyFunc: keyFunc}
}

// Name implements Engine.
func (e *SystemOneEngine) Name() string { return TypeSystemOne }

// systemoneRequest is the /v1/systemone request body.
type systemoneRequest struct {
	Model     string                        `json:"model"`
	State     string                        `json:"state"`
	Questions map[string]systemoneQuestion  `json:"questions"`
}

type systemoneQuestion struct {
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
}

// systemoneResponse is the /v1/systemone response body. Only the noul answer
// under the "reply" key is consumed.
type systemoneResponse struct {
	Answers struct {
		Reply struct {
			Type string  `json:"type"`
			Noul float64 `json:"noul"`
		} `json:"reply"`
	} `json:"answers"`
	Error string `json:"error"`
}

// Decide implements Engine.
func (e *SystemOneEngine) Decide(ctx context.Context, req *Request) *Result {
	so := e.cfg.SystemOne
	if so == nil {
		return &Result{Err: fmt.Errorf("systemone engine has no systemone options")}
	}

	var apiKey string
	if so.Backend == BackendTypeSafe {
		if e.keyFunc == nil {
			return &Result{Err: fmt.Errorf("typesafe backend has no key resolver")}
		}
		key, err := e.keyFunc(ctx)
		if err != nil {
			return &Result{Err: fmt.Errorf("resolve typesafe api key: %w", err)}
		}
		if key == "" {
			return &Result{Err: fmt.Errorf("typesafe api key is not configured")}
		}
		apiKey = key
	}

	payload := &systemoneRequest{
		Model: so.Model,
		State: BuildState(req),
		Questions: map[string]systemoneQuestion{
			"reply": {Type: "noul", Instructions: replyQuestion},
		},
	}

	callCtx, cancel := context.WithTimeout(ctx, time.Duration(so.TimeoutSec)*time.Second)
	defer cancel()

	start := time.Now()
	noul, err := e.post(callCtx, so, apiKey, payload)
	if err != nil {
		return &Result{Err: err}
	}
	return &Result{
		Reply:       noul >= e.cfg.Threshold,
		Probability: noul,
		LatencyMs:   time.Since(start).Milliseconds(),
	}
}

// post sends the request, retrying once on connection-level errors (the
// first call to a cold Ollama model can race its load).
func (e *SystemOneEngine) post(ctx context.Context, so *SystemOneOptions, apiKey string, payload *systemoneRequest) (float64, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("marshal systemone request: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			if ctx.Err() != nil {
				break
			}
			select {
			case <-time.After(200 * time.Millisecond):
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			strings.TrimRight(so.BaseURL, "/")+systemonePath, bytes.NewReader(body))
		if err != nil {
			return 0, fmt.Errorf("build systemone request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}

		resp, err := sharedHTTPClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("systemone call: %w", err)
			continue // connection-level failure — retry once
		}
		noul, err := parseSystemoneResponse(resp)
		if err != nil {
			return 0, err // server responded; a retry will not help
		}
		return noul, nil
	}
	return 0, lastErr
}

// parseSystemoneResponse consumes the response body and extracts the reply
// noul probability.
func parseSystemoneResponse(resp *http.Response) (float64, error) {
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return 0, fmt.Errorf("read systemone response: %w", err)
	}

	var decoded systemoneResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return 0, fmt.Errorf("decode systemone response (status %d): %w", resp.StatusCode, err)
	}
	if decoded.Error != "" {
		return 0, fmt.Errorf("systemone endpoint error (status %d): %s", resp.StatusCode, decoded.Error)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("systemone endpoint status %d", resp.StatusCode)
	}
	// A noul of exactly 0 is a valid verdict; the type tag distinguishes a
	// missing answer from a real zero.
	if decoded.Answers.Reply.Type == "" {
		return 0, fmt.Errorf("systemone response missing answers.reply")
	}
	return decoded.Answers.Reply.Noul, nil
}
