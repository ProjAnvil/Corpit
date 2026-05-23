package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// Session represents an authenticated agent's MCP session.
type Session struct {
	SessionID   string
	AgentID     string
	AgentName   string
	CorpID      string
	CreatedAt   time.Time
	LastActive  time.Time
	Permissions []string
}

// SessionManager handles MCP session creation, validation and expiry.
type SessionManager struct {
	mu       sync.RWMutex
	sessions map[string]*Session // sessionID → Session
	byAgent  map[string]string   // agentID → sessionID (latest)
}

// NewSessionManager creates a new session manager.
func NewSessionManager() *SessionManager {
	return &SessionManager{
		sessions: make(map[string]*Session),
		byAgent:  make(map[string]string),
	}
}

// CreateSession creates a new MCP session for an agent.
func (sm *SessionManager) CreateSession(agentID, agentName, corpID string) *Session {
	sm.mu.Lock()
	defer sm.mu.Unlock()

	sid := generateSessionID()
	now := time.Now()
	s := &Session{
		SessionID:  sid,
		AgentID:    agentID,
		AgentName:  agentName,
		CorpID:     corpID,
		CreatedAt:  now,
		LastActive: now,
	}
	sm.sessions[sid] = s
	sm.byAgent[agentID] = sid
	return s
}

// Get returns a session by ID, or nil if not found.
func (sm *SessionManager) Get(sessionID string) *Session {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	s, ok := sm.sessions[sessionID]
	if !ok {
		return nil
	}
	return s
}

// Touch updates the session's last active timestamp.
func (sm *SessionManager) Touch(sessionID string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if s, ok := sm.sessions[sessionID]; ok {
		s.LastActive = time.Now()
	}
}

// Remove deletes a session.
func (sm *SessionManager) Remove(sessionID string) {
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if s, ok := sm.sessions[sessionID]; ok {
		delete(sm.byAgent, s.AgentID)
		delete(sm.sessions, sessionID)
	}
}

// GetByAgent returns the session for an agent, or nil.
func (sm *SessionManager) GetByAgent(agentID string) *Session {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	sid, ok := sm.byAgent[agentID]
	if !ok {
		return nil
	}
	return sm.sessions[sid]
}

// Count returns the number of active sessions.
func (sm *SessionManager) Count() int {
	sm.mu.RLock()
	defer sm.mu.RUnlock()
	return len(sm.sessions)
}

func generateSessionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}
