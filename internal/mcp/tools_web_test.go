package mcp

// DSN_42 W3: corpit_read_url tests — HTML parsing, PDF extraction (smoke on
// error path; a real PDF fixture would couple the test to the parser's
// output shape), size capping, scheme guard, and RBAC registration.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ProjAnvil/Corpit/internal/engine"
)

func newTestMCPServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(nil)
	return s
}

func TestReadURL_HTMLParsedToText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Doc</title></head><body><h1>Hello</h1><p>World of docs</p></body></html>`))
	}))
	t.Cleanup(srv.Close)

	s := newTestMCPServer(t)
	out, err := s.handleReadURL(context.Background(), nil, map[string]any{"url": srv.URL})
	require.NoError(t, err)

	res := out.(map[string]any)
	assert.Contains(t, res["content"], "Hello")
	assert.Contains(t, res["content"], "World of docs")
	assert.NotContains(t, res["content"], "<html>", "HTML markup must be stripped")
	assert.Equal(t, false, res["truncated"])
	assert.Equal(t, "text/html; charset=utf-8", res["content_type"])
}

func TestReadURL_PlainTextPassthrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("plain bytes verbatim"))
	}))
	t.Cleanup(srv.Close)

	s := newTestMCPServer(t)
	out, err := s.handleReadURL(context.Background(), nil, map[string]any{"url": srv.URL})
	require.NoError(t, err)
	assert.Equal(t, "plain bytes verbatim", out.(map[string]any)["content"])
}

func TestReadURL_TruncatesAtCap(t *testing.T) {
	big := strings.Repeat("a", readURLMaxBytes+4096)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(big))
	}))
	t.Cleanup(srv.Close)

	s := newTestMCPServer(t)
	out, err := s.handleReadURL(context.Background(), nil, map[string]any{"url": srv.URL})
	require.NoError(t, err)

	res := out.(map[string]any)
	assert.Equal(t, true, res["truncated"])
	assert.Equal(t, readURLMaxBytes, res["bytes"])
	assert.Len(t, res["content"], readURLMaxBytes)
}

func TestReadURL_RejectsNonHTTPAndBadStatus(t *testing.T) {
	s := newTestMCPServer(t)
	ctx := context.Background()

	_, err := s.handleReadURL(ctx, nil, map[string]any{"url": "ftp://example.com/x"})
	assert.ErrorContains(t, err, "only http and https")

	_, err = s.handleReadURL(ctx, nil, map[string]any{})
	assert.ErrorContains(t, err, "url is required")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	_, err = s.handleReadURL(ctx, nil, map[string]any{"url": srv.URL})
	assert.ErrorContains(t, err, "status 404")
}

func TestReadURL_RegisteredWithRBAC(t *testing.T) {
	s := newTestMCPServer(t)
	names := make(map[string]bool)
	for _, tool := range s.ListTools() {
		names[tool.Name] = true
	}
	assert.True(t, names["corpit_read_url"], "tool must be registered")

	perm, ok := toolPermissionMap["corpit_read_url"]
	require.True(t, ok, "tool must carry an explicit RBAC entry (not exempt)")
	assert.Equal(t, engine.ResourceFile, perm.Resource)
	assert.Equal(t, engine.ActionRead, perm.Action)
}

func TestExtractReadableText_PDFErrorPath(t *testing.T) {
	_, err := extractReadableText([]byte("definitely not a pdf"), "application/pdf")
	require.Error(t, err, "garbage PDF bytes must surface the parser error")
}

func TestExtractReadableText_HTMLAndDefault(t *testing.T) {
	html, err := extractReadableText([]byte("<p>x</p>"), "text/html")
	require.NoError(t, err)
	assert.Contains(t, html, "x")

	raw, err := extractReadableText([]byte("bytes"), "application/octet-stream")
	require.NoError(t, err)
	assert.Equal(t, "bytes", raw)
}
