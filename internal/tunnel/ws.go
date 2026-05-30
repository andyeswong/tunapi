package tunnel

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"tunapi/pkg/types"
)

// HandleConnect upgrades an agent's HTTP request to a WebSocket and serves its
// reverse-tunnel session until the connection closes. Auth is via the
// X-Agent-ID / X-Agent-Token headers (validated against the agent store).
func (h *Hub) HandleConnect(w http.ResponseWriter, r *http.Request) {
	agentID := r.Header.Get("X-Agent-ID")
	agentToken := r.Header.Get("X-Agent-Token")
	agentName := r.Header.Get("X-Agent-Name")

	if agentID == "" || agentToken == "" {
		http.Error(w, "missing auth headers", http.StatusUnauthorized)
		return
	}
	if !h.agents.ValidateToken(agentID, agentToken) {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
		return
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade error: %v", err)
		return
	}

	h.register(agentID, conn)
	h.agents.Touch(agentID)
	h.agents.Save()

	session := h.Session(agentID)

	defer func() {
		h.unregister(agentID)
		conn.Close()
	}()

	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	conn.SetReadLimit(65536)
	conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	go func() {
		for range pingTicker.C {
			if session == nil || session.WriteMessage(websocket.PingMessage, nil) != nil {
				return
			}
		}
	}()

	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			if strings.Contains(err.Error(), "close") {
				log.Printf("agent %s disconnected", agentName)
			} else {
				log.Printf("agent read error: %v", err)
			}
			return
		}
		h.handleMsg(agentID, msg)
	}
}

// handleMsg dispatches a single inbound WebSocket message from an agent.
func (h *Hub) handleMsg(agentID string, msg []byte) {
	var m types.WSMessage
	if err := json.Unmarshal(msg, &m); err != nil {
		return
	}

	switch m.Type {
	case "pong":
		// keepalive ack

	case "stream_opened":
		var p types.StreamOpenedPayload
		if json.Unmarshal(m.Data, &p) == nil {
			h.streamOpened(agentID, p.StreamID)
			h.deliverStreamData(p.StreamID, nil, true, false, nil)
		}

	case "stream_data":
		var p types.StreamDataPayload
		if json.Unmarshal(m.Data, &p) == nil {
			data, _ := base64.StdEncoding.DecodeString(p.Data)
			h.deliverStreamData(p.StreamID, data, false, p.More, nil)
			if !p.More {
				h.deliverStreamData(p.StreamID, nil, false, false, nil)
			}
		}

	case "stream_close":
		var p types.StreamClosePayload
		if json.Unmarshal(m.Data, &p) == nil {
			h.deliverStreamData(p.StreamID, nil, false, false, nil)
			h.removeStream(agentID, p.StreamID)
		}

	case "stream_error":
		var p types.StreamErrPayload
		if json.Unmarshal(m.Data, &p) == nil {
			h.deliverStreamData(p.StreamID, nil, false, false, fmt.Errorf("%s", p.Error))
		}
	}
}
