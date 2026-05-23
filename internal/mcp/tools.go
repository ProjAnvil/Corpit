package mcp

import (
	"context"
	"fmt"
	"sync"
)

// ToolSchema describes the JSON schema for a tool's input.
type ToolSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ToolHandlerFunc processes a tool call and returns a result.
// The session is the authenticated caller; args are the parsed arguments.
type ToolHandlerFunc func(ctx context.Context, session *Session, args map[string]any) (any, error)

// registeredTool bundles schema + handler.
type registeredTool struct {
	schema  ToolSchema
	handler ToolHandlerFunc
}

// ToolRegistry holds all registered MCP tools.
type ToolRegistry struct {
	mu    sync.RWMutex
	tools map[string]*registeredTool // name → tool
}

// NewToolRegistry creates an empty tool registry.
func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools: make(map[string]*registeredTool),
	}
}

// Register adds a tool to the registry.
func (tr *ToolRegistry) Register(schema ToolSchema, handler ToolHandlerFunc) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.tools[schema.Name] = &registeredTool{schema: schema, handler: handler}
}

// List returns schemas for all registered tools.
func (tr *ToolRegistry) List() []ToolSchema {
	tr.mu.RLock()
	defer tr.mu.RUnlock()

	out := make([]ToolSchema, 0, len(tr.tools))
	for _, t := range tr.tools {
		out = append(out, t.schema)
	}
	return out
}

// Call invokes a tool by name.
func (tr *ToolRegistry) Call(ctx context.Context, session *Session, name string, args map[string]any) (any, error) {
	tr.mu.RLock()
	t, ok := tr.tools[name]
	tr.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
	return t.handler(ctx, session, args)
}

// Has checks if a tool is registered.
func (tr *ToolRegistry) Has(name string) bool {
	tr.mu.RLock()
	defer tr.mu.RUnlock()
	_, ok := tr.tools[name]
	return ok
}
