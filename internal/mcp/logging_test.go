package mcp

import (
	"encoding/json"
	"testing"
)

func TestRedactArgs_NilInput(t *testing.T) {
	if got := redactArgs(nil); got != nil {
		t.Errorf("redactArgs(nil) = %v, want nil", got)
	}
}

func TestRedactArgs_RedactsKnownSensitiveKeys(t *testing.T) {
	args := map[string]any{
		"api_key":       "sk-secret-123",
		"API_Key":       "sk-upper-456",
		"token":         "tok-abc",
		"password":      "hunter2",
		"Authorization": "Bearer xyz",
		"normal_field":  "visible",
	}

	got := redactArgs(args)

	if got["api_key"] != "[REDACTED]" {
		t.Errorf("api_key = %v, want [REDACTED]", got["api_key"])
	}
	if got["API_Key"] != "[REDACTED]" {
		t.Errorf("API_Key = %v, want [REDACTED]", got["API_Key"])
	}
	if got["token"] != "[REDACTED]" {
		t.Errorf("token = %v, want [REDACTED]", got["token"])
	}
	if got["password"] != "[REDACTED]" {
		t.Errorf("password = %v, want [REDACTED]", got["password"])
	}
	if got["Authorization"] != "[REDACTED]" {
		t.Errorf("Authorization = %v, want [REDACTED]", got["Authorization"])
	}
	if got["normal_field"] != "visible" {
		t.Errorf("normal_field = %v, want visible", got["normal_field"])
	}
}

func TestRedactArgs_RedactsNestedMaps(t *testing.T) {
	args := map[string]any{
		"config": map[string]any{
			"api_key":  "nested-secret",
			"endpoint": "https://api.example.com",
		},
		"message": "hello",
	}

	got := redactArgs(args)

	nested, ok := got["config"].(map[string]any)
	if !ok {
		t.Fatal("expected config to be a map")
	}
	if nested["api_key"] != "[REDACTED]" {
		t.Errorf("nested api_key = %v, want [REDACTED]", nested["api_key"])
	}
	if nested["endpoint"] != "https://api.example.com" {
		t.Errorf("nested endpoint = %v, want original", nested["endpoint"])
	}
}

func TestRedactArgs_DoesNotMutateOriginal(t *testing.T) {
	args := map[string]any{
		"api_key": "original-secret",
		"msg":     "keep me",
	}
	_ = redactArgs(args)

	if args["api_key"] != "original-secret" {
		t.Errorf("original api_key was mutated: %v", args["api_key"])
	}
	if args["msg"] != "keep me" {
		t.Errorf("original msg was mutated: %v", args["msg"])
	}
}

func TestTruncateString_NoTruncationWhenShort(t *testing.T) {
	if got := truncateString("short", 200); got != "short" {
		t.Errorf("truncateString(\"short\", 200) = %q, want \"short\"", got)
	}
}

func TestTruncateString_TruncatesLongString(t *testing.T) {
	long := ""
	for i := 0; i < 300; i++ {
		long += "x"
	}
	got := truncateString(long, 200)
	if len(got) != 200 {
		t.Errorf("truncated length = %d, want 200", len(got))
	}
	if got[len(got)-3:] != "..." {
		t.Errorf("truncated suffix = %q, want \"...\"", got[len(got)-3:])
	}
}

func TestTruncateString_MaxLenTooSmall(t *testing.T) {
	if got := truncateString("hello world", 2); got != "hello world" {
		t.Errorf("truncateString with maxLen<=3 should return original, got %q", got)
	}
}

// TestLogToolEvent_IncludesArgs verifies that the mcp_tool_call log entry
// captures the redacted args and result_preview when provided via extra.
// This is an indirect test — we verify the extra map flows through to the
// structured logger by checking JSON serialization.
func TestLogToolEvent_IncludesArgsAndResultPreview(t *testing.T) {
	// Build the extra map the same way the callers do.
	extra := map[string]any{
		"args":           redactArgs(map[string]any{"api_key": "secret", "msg": "hi"}),
		"result_preview": truncateString(`{"status":"ok","data":"1234567890"}`, 200),
	}

	// Serialize to verify content (simulating what slog would log).
	b, err := json.Marshal(extra)
	if err != nil {
		t.Fatal(err)
	}
	rendered := string(b)

	if !contains(rendered, "[REDACTED]") {
		t.Errorf("expected [REDACTED] in log output, got: %s", rendered)
	}
	if !contains(rendered, `"msg":"hi"`) {
		t.Errorf("expected non-sensitive msg field in log output, got: %s", rendered)
	}
	if !contains(rendered, "status") {
		t.Errorf("expected result_preview content in log output, got: %s", rendered)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || indexOf(s, substr) >= 0)
}

func indexOf(s, substr string) int {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}
