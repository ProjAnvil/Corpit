package mcp

// DSN_43: agent-facing social-graph queries. The tools read the DSN_41
// engine's published sealed snapshot through the engine's public query
// surface — always fresh (bounded by the ~100ms publish window), read-only
// by construction (the Cypher subset has no write clauses; the handlers
// touch no mutation path), and riding the standard RBAC/audit/rate-limit
// bridge like every other builtin tool.

import (
	"context"
	"fmt"
)

const (
	socialQueryMaxLength   = 4 << 10 // 4 KiB — guard against pathological prompts
	socialQueryMaxRows     = 500
	socialQueryDefRows     = 50
	socialConnMaxRows      = 100
	socialConnDefRows      = 20
	socialSearchMaxLength  = 256
	socialSearchMaxRows    = 50
	socialSearchDefRows    = 20
	socialSimilarMaxLength = 512
	socialSimilarMaxRows   = 20
	socialSimilarDefRows   = 5
)

// registerSocialTools registers the eighth builtin group: relationship
// self-service for agents (DSN_43).
func (s *Server) registerSocialTools() {
	s.tools.Register(ToolSchema{
		Name: "corpit_social_query",
		Description: "Query the company social graph (agent relationships) with a read-only Cypher-subset query. " +
			"Nodes are agents (label 'agent', props: name/role) and external endpoints (label 'external', e.g. the human user); " +
			"edge labels are interaction types (INVITED, INVITED_BY, MENTIONED, REPLIED_TO, CO_DISCUSSED, REACTED, IGNORED) with " +
			"props weight/event_count. Examples: " +
			`2nd-degree contacts: MATCH (a {key:"<your_agent_id>"})-[:CO_DISCUSSED|MENTIONED*1..2]->(b:agent) RETURN b ` +
			`; strong direct ties: MATCH (a {key:"<your_agent_id>"})-[e]->(b) WHERE e.weight > 1.0 RETURN b, e ORDER BY e.weight DESC ` +
			"; who mentions whom: MATCH (a:agent)-[e:MENTIONED]->(b:agent) RETURN a.key, b.key, e.weight. " +
			"Get your own key from corpit_whoami. Clause pipeline: repeated MATCH clauses join on shared variables, " +
			"WITH projects into a new scope (WITH ... WHERE filters after the projection), OPTIONAL MATCH keeps unmatched rows " +
			"(missed variables read null), SKIP lands in RETURN/WITH trailers. " +
			"LIMITS: write clauses (CREATE/SET/DELETE/DETACH DELETE/MERGE/INDEX/CONSTRAINT DDL) are rejected — this tool is read-only; " +
			"edge-property filters (e.weight) only work on fixed single-hop edges — " +
			"variable-length hops (*1..3) cannot filter edge properties. Very recent interactions (sub-second) may not be reflected yet.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Read-only Cypher query starting with MATCH or OPTIONAL MATCH; write clauses are rejected.",
				},
				"limit": map[string]any{
					"type":        "number",
					"description": "Max rows returned (default 50, max 500); total reports the full result size.",
				},
			},
			"required": []string{"query"},
		},
	}, s.handleSocialQuery)

	s.tools.Register(ToolSchema{
		Name: "corpit_social_search",
		Description: "Find colleagues by name without writing Cypher (DSN_49): substring match over agent names, " +
			"case-insensitive and friendly to CJK — e.g. query \"张\" matches 张伟, query \"wei\" matches 张伟/Wei Chen. " +
			"Returns each agent's id, name and role. Use this for \"who is X / find the person called Y\"; " +
			"for relationship questions (who knows whom) use corpit_social_query, " +
			"for meaning-based team-mate discovery use corpit_social_similar.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "Name substring to search for (case-insensitive).",
				},
				"limit": map[string]any{
					"type":        "number",
					"description": "Max results returned (default 20, max 50); total reports the full match count.",
				},
			},
			"required": []string{"query"},
		},
	}, s.handleSocialSearch)

	s.tools.Register(ToolSchema{
		Name: "corpit_social_connections",
		Description: "List one hop of relationships for an agent (or external endpoint) without writing Cypher — " +
			"each connection carries the peer's name, the interaction type, cumulative weight and event count. " +
			"Omit agent_id to list your own relationships.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{
					"type":        "string",
					"description": "Agent ID or external endpoint ID (defaults to the calling agent).",
				},
				"direction": map[string]any{
					"type":        "string",
					"enum":        []string{"out", "in"},
					"description": "\"out\" (relationships initiated by the agent, default) or \"in\" (relationships pointing at the agent).",
				},
				"limit": map[string]any{
					"type":        "number",
					"description": "Max connections returned (default 20, max 100).",
				},
			},
		},
	}, s.handleSocialConnections)

	s.tools.Register(ToolSchema{
		Name: "corpit_social_similar",
		Description: "Find colleagues by MEANING rather than name (DSN_49): describe what you are looking for — " +
			"e.g. \"someone who does visual design\" or \"data analysis expert\" — and get the semantically nearest " +
			"agents with similarity scores. Requires the corp to have a real embedding provider configured " +
			"(memory settings); when unavailable it returns an explicit not-ready error — fall back to " +
			"corpit_social_search (exact name substring) instead.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "What you are looking for, in natural language (matched against each agent's name and role).",
				},
				"limit": map[string]any{
					"type":        "number",
					"description": "Max results returned (default 5, max 20).",
				},
			},
			"required": []string{"query"},
		},
	}, s.handleSocialSimilar)
}

func (s *Server) handleSocialQuery(_ context.Context, _ *Session, args map[string]any) (any, error) {
	if s.engine == nil || s.engine.SocialGraph == nil {
		return nil, fmt.Errorf("social graph not ready")
	}
	query, ok := args["query"].(string)
	if !ok || query == "" {
		return nil, fmt.Errorf("query is required")
	}
	if len(query) > socialQueryMaxLength {
		return nil, fmt.Errorf("query too long (max %d bytes)", socialQueryMaxLength)
	}
	limit := socialQueryDefRows
	if v, ok := args["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}
	if limit > socialQueryMaxRows {
		limit = socialQueryMaxRows
	}

	columns, rows, total, truncated, err := s.engine.SocialGraph.CypherQuery(query, limit)
	if err != nil {
		// Parse/semantic errors carry line:col — surface them verbatim so
		// the agent can self-correct the query.
		return nil, err
	}
	return map[string]any{
		"columns":   columns,
		"rows":      rows,
		"total":     total,
		"truncated": truncated,
	}, nil
}

func (s *Server) handleSocialConnections(_ context.Context, sess *Session, args map[string]any) (any, error) {
	if s.engine == nil || s.engine.SocialGraph == nil {
		return nil, fmt.Errorf("social graph not ready")
	}
	agentID, _ := args["agent_id"].(string)
	if agentID == "" {
		if sess == nil || sess.AgentID == "" {
			return nil, fmt.Errorf("agent_id is required when not called from an agent session")
		}
		agentID = sess.AgentID
	}
	direction, _ := args["direction"].(string)
	if direction != "in" {
		direction = "out"
	}
	limit := socialConnDefRows
	if v, ok := args["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}
	if limit > socialConnMaxRows {
		limit = socialConnMaxRows
	}

	conns := s.engine.SocialGraph.ConnectionsOf(agentID, direction)
	if len(conns) > limit {
		conns = conns[:limit]
	}
	return map[string]any{
		"agent_id":    agentID,
		"direction":   direction,
		"connections": conns,
		"total":       len(conns),
	}, nil
}

func (s *Server) handleSocialSearch(_ context.Context, _ *Session, args map[string]any) (any, error) {
	if s.engine == nil || s.engine.SocialGraph == nil {
		return nil, fmt.Errorf("social graph not ready")
	}
	query, ok := args["query"].(string)
	if !ok || query == "" {
		return nil, fmt.Errorf("query is required")
	}
	if len(query) > socialSearchMaxLength {
		return nil, fmt.Errorf("query too long (max %d bytes)", socialSearchMaxLength)
	}
	limit := socialSearchDefRows
	if v, ok := args["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}
	if limit > socialSearchMaxRows {
		limit = socialSearchMaxRows
	}

	results, total, truncated := s.engine.SocialGraph.SearchByName(query, limit)
	return map[string]any{
		"results":   results,
		"total":     total,
		"truncated": truncated,
	}, nil
}

func (s *Server) handleSocialSimilar(ctx context.Context, _ *Session, args map[string]any) (any, error) {
	if s.engine == nil || s.engine.SocialGraph == nil {
		return nil, fmt.Errorf("social graph not ready")
	}
	query, ok := args["query"].(string)
	if !ok || query == "" {
		return nil, fmt.Errorf("query is required")
	}
	if len(query) > socialSimilarMaxLength {
		return nil, fmt.Errorf("query too long (max %d bytes)", socialSimilarMaxLength)
	}
	limit := socialSimilarDefRows
	if v, ok := args["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}
	if limit > socialSimilarMaxRows {
		limit = socialSimilarMaxRows
	}

	results, total, truncated, err := s.engine.SocialGraph.SimilarAgents(ctx, query, limit)
	if err != nil {
		// ErrVectorIndexNotReady verbatim: agents self-correct toward
		// corpit_social_search instead of retrying blindly.
		return nil, err
	}
	return map[string]any{
		"results":   results,
		"total":     total,
		"truncated": truncated,
	}, nil
}
