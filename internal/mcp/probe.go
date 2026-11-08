package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ProbeResult reports a connectivity check against one MCP service.
type ProbeResult struct {
	OK      bool
	Message string
}

// probeRequest is the JSON-RPC initialize body shared by both transports.
const probeRequest = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"corpit-probe","version":"1.0"}}}`

// probeTimeout bounds each probe (DSN_40 §6).
const probeTimeout = 5 * time.Second

// ProbeService performs a minimal MCP initialize handshake against a service
// (DSN_40 §6): stdio spawns the command and speaks JSON-RPC over stdin/stdout;
// http POSTs the initialize request to the endpoint. SSE has no cheap
// handshake (GET /sse + separate message channel) and reports unsupported.
// The parent ctx deadline (if any) is respected on top of the 5s bound.
func ProbeService(ctx context.Context, transport, command string, args []string, env map[string]string, url string, headers map[string]string) ProbeResult {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, probeTimeout)
		defer cancel()
	}
	switch transport {
	case "stdio":
		return probeStdio(ctx, command, args, env)
	case "http":
		return probeHTTP(ctx, url, headers)
	case "sse":
		return ProbeResult{OK: false, Message: "SSE 传输暂不支持自动测试，请以 agent 实际调用验证"}
	default:
		return ProbeResult{OK: false, Message: fmt.Sprintf("未知传输方式 %q", transport)}
	}
}

func probeStdio(ctx context.Context, command string, args []string, env map[string]string) ProbeResult {
	if command == "" {
		return ProbeResult{OK: false, Message: "stdio 服务未配置命令"}
	}
	cmd := exec.CommandContext(ctx, command, args...)
	if len(env) > 0 {
		e := cmd.Env
		if e == nil {
			e = os.Environ()
		}
		for k, v := range env {
			e = append(e, k+"="+v)
		}
		cmd.Env = e
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return ProbeResult{OK: false, Message: err.Error()}
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ProbeResult{OK: false, Message: err.Error()}
	}
	if err := cmd.Start(); err != nil {
		return ProbeResult{OK: false, Message: fmt.Sprintf("启动失败：%v", err)}
	}
	defer func() {
		stdin.Close()
		_, _ = cmd.Process.Wait()
	}()

	// A one-shot server may answer and exit before reading stdin, turning
	// the write into EPIPE while its reply is already on stdout — so the
	// response decides, and the write error surfaces only without one.
	_, writeErr := stdin.Write([]byte(probeRequest + "\n"))

	type initResult struct {
		Result struct {
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}

	reader := bufio.NewReader(stdout)
	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		for {
			line, err := reader.ReadString('\n')
			// One-shot responders (printf) exit without a trailing newline,
			// yielding the payload plus EOF — content wins over the error.
			if strings.HasPrefix(strings.TrimSpace(line), "{") {
				lineCh <- line
				return
			}
			if err != nil {
				errCh <- err
				return
			}
		}
	}()

	select {
	case <-ctx.Done():
		return ProbeResult{OK: false, Message: "连接超时（5s）"}
	case err := <-errCh:
		if writeErr != nil {
			return ProbeResult{OK: false, Message: fmt.Sprintf("写入请求失败：%v", writeErr)}
		}
		return ProbeResult{OK: false, Message: fmt.Sprintf("服务未返回 initialize 响应：%v", err)}
	case line := <-lineCh:
		var resp initResult
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			return ProbeResult{OK: false, Message: fmt.Sprintf("响应解析失败：%v", err)}
		}
		if resp.Error != nil {
			return ProbeResult{OK: false, Message: "服务返回错误：" + resp.Error.Message}
		}
		if resp.Result.ServerInfo.Name == "" {
			return ProbeResult{OK: false, Message: "响应缺少 serverInfo，可能不是 MCP 服务"}
		}
		return ProbeResult{OK: true, Message: fmt.Sprintf("连接正常（%s %s）", resp.Result.ServerInfo.Name, resp.Result.ServerInfo.Version)}
	}
}

func probeHTTP(ctx context.Context, url string, headers map[string]string) ProbeResult {
	if url == "" {
		return ProbeResult{OK: false, Message: "未配置服务地址"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader([]byte(probeRequest)))
	if err != nil {
		return ProbeResult{OK: false, Message: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ProbeResult{OK: false, Message: "连接超时（5s）"}
		}
		return ProbeResult{OK: false, Message: fmt.Sprintf("请求失败：%v", err)}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ProbeResult{OK: false, Message: fmt.Sprintf("服务返回 HTTP %d", resp.StatusCode)}
	}

	// Streamable-HTTP servers may answer JSON or an SSE event stream; both
	// carry the initialize result containing serverInfo. Read up to 8KB and
	// substring-match (robust to both framings without a full SSE parser).
	buf := make([]byte, 8192)
	n, _ := resp.Body.Read(buf)
	body := string(buf[:n])
	if strings.Contains(body, `"serverInfo"`) {
		return ProbeResult{OK: true, Message: fmt.Sprintf("连接正常（HTTP %d）", resp.StatusCode)}
	}
	return ProbeResult{OK: false, Message: fmt.Sprintf("响应缺少 serverInfo，可能不是 MCP 服务（HTTP %d）", resp.StatusCode)}
}
