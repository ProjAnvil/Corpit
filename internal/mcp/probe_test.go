package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// printf-friendly fixed initialize response: a one-shot stdio "MCP server".
const fakeInitResp = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"fake","version":"1.0"}}}`

func TestProbeStdioOK(t *testing.T) {
	res := ProbeService(context.Background(), "stdio", "printf", []string{fakeInitResp}, nil, "", nil)
	require.True(t, res.OK, "message=%s", res.Message)
	assert.Contains(t, res.Message, "fake")
}

func TestProbeStdioCommandFails(t *testing.T) {
	res := ProbeService(context.Background(), "stdio", "false", nil, nil, "", nil)
	assert.False(t, res.OK)
	assert.NotEmpty(t, res.Message)
}

func TestProbeStdioTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	res := ProbeService(ctx, "stdio", "sleep", []string{"10"}, nil, "", nil)
	assert.False(t, res.OK)
	assert.Contains(t, res.Message, "超时")
}

func TestProbeHTTPOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(fakeInitResp))
	}))
	defer srv.Close()
	res := ProbeService(context.Background(), "http", "", nil, nil, srv.URL, map[string]string{"Authorization": "Bearer x"})
	require.True(t, res.OK, "message=%s", res.Message)
}

func TestProbeHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	res := ProbeService(context.Background(), "http", "", nil, nil, srv.URL, nil)
	assert.False(t, res.OK)
}

func TestProbeSSEUnsupported(t *testing.T) {
	res := ProbeService(context.Background(), "sse", "", nil, nil, "https://x", nil)
	assert.False(t, res.OK)
	assert.Contains(t, res.Message, "SSE")
}

func TestProbeHTTPBadURL(t *testing.T) {
	res := ProbeService(context.Background(), "http", "", nil, nil, "http://127.0.0.1:1/nope", nil)
	assert.False(t, res.OK)
}

func TestProbeStdioGarbageResponse(t *testing.T) {
	// Non-JSON output is skipped until EOF — no crash, clear failure.
	res := ProbeService(context.Background(), "stdio", "printf", []string{"not-json"}, nil, "", nil)
	assert.False(t, res.OK)
	assert.Contains(t, res.Message, "未返回")
}

func TestProbeStdioJSONRPCError(t *testing.T) {
	res := ProbeService(context.Background(), "stdio", "printf",
		[]string{`{"jsonrpc":"2.0","id":1,"error":{"code":-1,"message":"boom"}}`}, nil, "", nil)
	assert.False(t, res.OK)
	assert.Contains(t, res.Message, "boom")
}

func TestProbeStdioMissingServerInfo(t *testing.T) {
	res := ProbeService(context.Background(), "stdio", "printf",
		[]string{`{"jsonrpc":"2.0","id":1,"result":{"capabilities":{}}}`}, nil, "", nil)
	assert.False(t, res.OK)
	assert.Contains(t, res.Message, "serverInfo")
}

func TestProbeUnknownTransportAndEmptyCommand(t *testing.T) {
	assert.Contains(t, ProbeService(context.Background(), "grpc", "", nil, nil, "", nil).Message, "未知传输方式")
	assert.Contains(t, ProbeService(context.Background(), "stdio", "", nil, nil, "", nil).Message, "未配置命令")
	assert.Contains(t, ProbeService(context.Background(), "http", "", nil, nil, "", nil).Message, "未配置服务地址")
}

func TestProbeHTTPNoServerInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello"))
	}))
	defer srv.Close()
	res := ProbeService(context.Background(), "http", "", nil, nil, srv.URL, nil)
	assert.False(t, res.OK)
	assert.Contains(t, res.Message, "serverInfo")
}
