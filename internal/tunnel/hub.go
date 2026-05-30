// Package tunnel implements agent-mode proxying: it keeps the live WebSocket
// sessions opened by tunagents and forwards HTTP requests to them over a simple
// stream protocol. Agent identities and tokens live in the agents package.
package tunnel

import (
	"fmt"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"

	"tunapi/internal/agents"
)

// WebSocketConn abstracts *websocket.Conn so sessions can be unit-tested.
type WebSocketConn interface {
	ReadMessage() (int, []byte, error)
	WriteMessage(int, []byte) error
	Close() error
}

// Session is a live WebSocket connection to one agent.
type Session struct {
	AgentID string
	Name    string
	Conn    WebSocketConn

	writeMu sync.Mutex // gorilla/websocket allows only one concurrent writer
	mu      sync.Mutex
	streams map[string]struct{}
}

// WriteMessage writes a frame to the agent, serializing concurrent writers
// (the request forwarder and the ping keepalive both write to this conn).
func (s *Session) WriteMessage(msgType int, data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.Conn.WriteMessage(msgType, data)
}

func (s *Session) addStream(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.streams[id] = struct{}{}
}

func (s *Session) removeStream(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.streams, id)
}

// StreamCount returns the number of active streams on the session.
func (s *Session) StreamCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.streams)
}

// Hub manages live agent sessions and the per-request stream response registry.
type Hub struct {
	mu       sync.RWMutex
	sessions map[string]*Session // agentID -> session
	agents   *agents.Store
	upgrader websocket.Upgrader

	streamMu   sync.RWMutex
	streamResp map[string]chan *proxyResponse
}

// NewHub creates a Hub bound to the given agent store.
func NewHub(store *agents.Store) *Hub {
	return &Hub{
		sessions:   make(map[string]*Session),
		agents:     store,
		streamResp: make(map[string]chan *proxyResponse),
		upgrader: websocket.Upgrader{
			CheckOrigin:     func(r *http.Request) bool { return true },
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
		},
	}
}

// register adds (replacing any existing) a session for the agent and marks it online.
func (h *Hub) register(agentID string, conn WebSocketConn) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if old, ok := h.sessions[agentID]; ok {
		old.Conn.Close()
	}
	name := ""
	if a := h.agents.Get(agentID); a != nil {
		name = a.Name
	}
	h.sessions[agentID] = &Session{
		AgentID: agentID,
		Name:    name,
		Conn:    conn,
		streams: make(map[string]struct{}),
	}
	h.agents.SetOnline(agentID, true)
}

// unregister removes the agent's session and marks it offline.
func (h *Hub) unregister(agentID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.sessions[agentID]; ok {
		s.Conn.Close()
		delete(h.sessions, agentID)
	}
	h.agents.SetOnline(agentID, false)
}

// Disconnect closes and removes an agent's live session, if any, and marks it
// offline. Safe to call when the agent is not connected.
func (h *Hub) Disconnect(agentID string) {
	h.unregister(agentID)
}

// Session returns the live session for an agent (or nil if offline).
func (h *Hub) Session(agentID string) *Session {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sessions[agentID]
}

func (h *Hub) streamOpened(agentID, streamID string) {
	if s := h.Session(agentID); s != nil {
		s.addStream(streamID)
	}
}

func (h *Hub) removeStream(agentID, streamID string) {
	if s := h.Session(agentID); s != nil {
		s.removeStream(streamID)
	}
}

// sendToAgent writes a text frame to the agent's session.
func (h *Hub) sendToAgent(agentID string, msg []byte) error {
	h.mu.RLock()
	s, ok := h.sessions[agentID]
	h.mu.RUnlock()
	if !ok {
		return fmt.Errorf("agent not connected")
	}
	return s.WriteMessage(websocket.TextMessage, msg)
}
