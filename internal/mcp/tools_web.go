package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/projanvil/langchain-golang/core/documentloaders"
	"github.com/projanvil/langchain-golang/core/documents"
)

// Web fetch guardrails for corpit_read_url (DSN_42 W3): a hard request
// timeout, a body size ceiling with explicit truncation flagging, and
// http/https schemes only.
const (
	readURLTimeout  = 15 * time.Second
	readURLMaxBytes = 1 << 20 // 1 MiB
)

// registerWebTools registers corpit_read_url — the native document-loading
// surface (DSN_42 W3). HTML is parsed to text via the goquery-based loader,
// PDFs are extracted page-by-page, anything else is returned as plain text.
// It replaces the python fetch_url_text whitelist script as the primary
// read-the-web path (the python tool stays for compatibility).
func (s *Server) registerWebTools() {
	s.tools.Register(ToolSchema{
		Name:        "corpit_read_url",
		Description: "Fetch an http(s) URL and return its readable text. HTML pages are parsed to text and PDFs are extracted per page; other content types are returned verbatim. The response is capped at 1 MiB and flagged when truncated.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "Absolute http:// or https:// URL to read.",
				},
			},
			"required": []string{"url"},
		},
	}, s.handleReadURL)
}

// handleReadURL implements corpit_read_url. Errors are surfaced to the LLM
// (bad scheme, fetch failure, size/timeout guards) so it can correct course.
func (s *Server) handleReadURL(_ context.Context, _ *Session, args map[string]any) (any, error) {
	rawURL, ok := args["url"].(string)
	if !ok || rawURL == "" {
		return nil, fmt.Errorf("url is required")
	}
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return nil, fmt.Errorf("only http and https URLs are supported")
	}

	client := &http.Client{Timeout: readURLTimeout}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fetch %s: status %d", rawURL, resp.StatusCode)
	}

	body, truncated := readCapped(resp.Body)
	contentType := resp.Header.Get("Content-Type")

	content, err := extractReadableText(body, contentType)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", contentType, err)
	}
	return map[string]any{
		"content":      content,
		"content_type": contentType,
		"bytes":        len(body),
		"truncated":    truncated,
	}, nil
}

// readCapped reads up to readURLMaxBytes and reports truncation.
func readCapped(r io.Reader) ([]byte, bool) {
	buf := make([]byte, 0, readURLMaxBytes)
	tmp := make([]byte, 32*1024)
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			if len(buf)+n > readURLMaxBytes {
				remaining := readURLMaxBytes - len(buf)
				buf = append(buf, tmp[:remaining]...)
				return buf, true
			}
			buf = append(buf, tmp[:n]...)
		}
		if errors.Is(err, io.EOF) {
			return buf, false
		}
		if err != nil {
			return buf, len(buf) >= readURLMaxBytes
		}
	}
}

// extractReadableText routes by Content-Type into the langchain-golang
// document loaders: HTML → structured text extraction, PDF → per-page text
// merged in order, everything else → verbatim.
func extractReadableText(body []byte, contentType string) (string, error) {
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "text/html"):
		docs, err := documentloaders.Load(context.Background(),
			documentloaders.NewHTMLLoader(bytesReader(body)))
		if err != nil {
			return "", err
		}
		return joinPageContent(docs), nil
	case strings.Contains(ct, "application/pdf"):
		docs, err := documentloaders.Load(context.Background(),
			documentloaders.NewPDFLoader(bytesReader(body)))
		if err != nil {
			return "", err
		}
		return joinPageContent(docs), nil
	default:
		return string(body), nil
	}
}

func joinPageContent(docs []documents.Document) string {
	parts := make([]string, 0, len(docs))
	for _, d := range docs {
		if strings.TrimSpace(d.PageContent) != "" {
			parts = append(parts, d.PageContent)
		}
	}
	return strings.Join(parts, "\n\n")
}

func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }
