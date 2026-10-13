package provider

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcptransport "github.com/mark3labs/mcp-go/client/transport"
	coretools "github.com/projanvil/langchain-golang/core/tools"
	mcpadapter "github.com/projanvil/langchain-golang/partners/mcp"
)

// mcpConnectTimeout bounds each external server's Start+Initialize
// handshake — a hung stdio child or unreachable HTTP endpoint must not
// stall agent boot (DSN_42 W1).
const mcpConnectTimeout = 15 * time.Second

// mcpToolSource aggregates the external MCP server connections backing a
// langchain provider (DSN_42 W1, lifting the DSN_40 langchain boundary).
//
// Each server gets its own single-member ClientGroup: the adapter's group
// constructor and LoadTools are all-or-nothing across members, so
// per-server groups give failure isolation (a broken server is skipped
// with a warning instead of poisoning the fleet). Elicitation bridging is
// disabled (WithoutElicitation): Corpit agents run non-interactively and
// cannot resume langgraph interrupts, so server-side elicitation requests
// surface as plain tool errors the model can see and route around,
// instead of interrupting the whole run.
type mcpToolSource struct {
	groups []*mcpadapter.ClientGroup
	tools  []coretools.Tool
}

// buildMCPToolSource connects every specced server, loads its tool
// listing, and drops tools whose namespaced name collides with a builtin
// (the adapter names tools {serverKey}_{tool} with a single underscore,
// and a service named e.g. "corpit" could shadow corpit_* builtins).
// Failures degrade: broken servers are skipped, and with no surviving
// server the source is nil (zero tools).
func buildMCPToolSource(ctx context.Context, specs []MCPServerSpec, builtinNames map[string]bool, logger *slog.Logger) *mcpToolSource {
	if len(specs) == 0 || logger == nil {
		return nil
	}
	src := &mcpToolSource{}
	for _, spec := range specs {
		cli, err := newMCPClient(spec)
		if err != nil {
			logger.Warn("external MCP server unsupported, skipping", "server", spec.Name, "error", err)
			continue
		}
		connectCtx, cancel := context.WithTimeout(ctx, mcpConnectTimeout)
		group, err := mcpadapter.NewClientGroup(connectCtx,
			map[string]mcpadapter.Client{spec.Name: cli},
			mcpadapter.WithoutElicitation())
		cancel()
		if err != nil {
			logger.Warn("external MCP server connect failed, skipping", "server", spec.Name, "error", err)
			continue
		}
		tools, err := group.LoadTools(ctx)
		if err != nil {
			logger.Warn("external MCP server tool listing failed, skipping", "server", spec.Name, "error", err)
			_ = group.Close()
			continue
		}
		for _, t := range tools {
			if builtinNames[t.Name()] {
				logger.Warn("external MCP tool collides with a builtin name, dropped", "server", spec.Name, "tool", t.Name())
				continue
			}
			src.tools = append(src.tools, t)
		}
		src.groups = append(src.groups, group)
	}
	if len(src.groups) == 0 {
		return nil
	}
	logger.Info("external MCP services connected", "servers", len(src.groups), "tools", len(src.tools))
	return src
}

// newMCPClient builds the mcp-go client for one server spec. stdio spawns
// the child with the decrypted env appended to os.Environ; http attaches
// header auth; sse has no adapter support yet (consistent with probe.go).
func newMCPClient(spec MCPServerSpec) (*mcpclient.Client, error) {
	switch strings.ToLower(strings.TrimSpace(spec.Transport)) {
	case "stdio":
		if spec.Command == "" {
			return nil, fmt.Errorf("mcp server %q: stdio transport requires command", spec.Name)
		}
		env := make([]string, 0, len(spec.Env))
		for _, k := range slices.Sorted(maps.Keys(spec.Env)) {
			env = append(env, k+"="+spec.Env[k])
		}
		trans := mcptransport.NewStdio(spec.Command, env, spec.Args...)
		return mcpclient.NewClient(trans), nil
	case "http":
		if spec.URL == "" {
			return nil, fmt.Errorf("mcp server %q: http transport requires url", spec.Name)
		}
		trans, err := mcptransport.NewStreamableHTTP(spec.URL, mcptransport.WithHTTPHeaders(spec.Headers))
		if err != nil {
			return nil, fmt.Errorf("mcp server %q: %w", spec.Name, err)
		}
		return mcpclient.NewClient(trans), nil
	case "sse":
		return nil, fmt.Errorf("mcp server %q: sse transport not supported", spec.Name)
	default:
		return nil, fmt.Errorf("mcp server %q: unknown transport %q", spec.Name, spec.Transport)
	}
}

// Close tears down every client group; safe to call repeatedly.
func (m *mcpToolSource) Close() error {
	if m == nil {
		return nil
	}
	for _, g := range m.groups {
		_ = g.Close()
	}
	m.groups = nil
	m.tools = nil
	return nil
}

// builtinToolNames returns the name set of the Corpit builtin tools for
// collision checks.
func builtinToolNames(tools []ToolDefinition) map[string]bool {
	names := make(map[string]bool, len(tools))
	for _, t := range tools {
		names[t.Name] = true
	}
	return names
}
