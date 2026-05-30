package tunnel

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tunapi/pkg/types"
)

// proxyResponse carries a chunk of an agent's HTTP response back to the waiter.
type proxyResponse struct {
	StatusCode int
	Headers    map[string]string
	Body       []byte
	Err        error
}

func (h *Hub) addStreamWaiter(streamID string, ch chan *proxyResponse) {
	h.streamMu.Lock()
	h.streamResp[streamID] = ch
	h.streamMu.Unlock()
}

func (h *Hub) removeStreamWaiter(streamID string) {
	h.streamMu.Lock()
	delete(h.streamResp, streamID)
	h.streamMu.Unlock()
}

func (h *Hub) deliverStreamData(streamID string, data []byte, opened, more bool, streamErr error) {
	h.streamMu.RLock()
	ch, ok := h.streamResp[streamID]
	h.streamMu.RUnlock()
	if !ok {
		return
	}
	if opened {
		// connection established — nothing to deliver yet
		return
	}
	if streamErr != nil {
		ch <- &proxyResponse{Err: streamErr}
		return
	}
	if data == nil && !more {
		ch <- &proxyResponse{} // clean close
		return
	}
	ch <- &proxyResponse{Body: data}
}

// RouteHTTPViaAgent proxies an HTTP request through the agent's reverse tunnel
// and writes the response to w. headers must include "Host".
func (h *Hub) RouteHTTPViaAgent(agentID string, localPort int, method, path string, headers map[string]string, body []byte, w http.ResponseWriter) {
	streamID := types.GenerateID("st")

	respCh := make(chan *proxyResponse, 1)
	h.addStreamWaiter(streamID, respCh)
	defer h.removeStreamWaiter(streamID)

	req := types.OpenStreamPayload{
		StreamID:  streamID,
		LocalPort: localPort,
		Host:      headers["Host"],
		Method:    method,
		Path:      path,
		Headers:   headers,
	}
	if len(body) > 0 {
		req.Body = base64.StdEncoding.EncodeToString(body)
	}

	payloadJSON, _ := json.Marshal(req)
	msgBytes, _ := json.Marshal(types.WSMessage{Type: "open_stream", Data: payloadJSON})
	if err := h.sendToAgent(agentID, msgBytes); err != nil {
		http.Error(w, "agent unreachable: "+err.Error(), http.StatusBadGateway)
		return
	}

	var respBody []byte
	var statusCode int
	var respHeaders map[string]string
	var headersParsed bool
	var respWritten bool
	var bw *bufio.Writer
	var firstChunkHeaderEnd int

	for {
		select {
		case resp := <-respCh:
			if resp.Err != nil {
				if !respWritten {
					http.Error(w, "agent error: "+resp.Err.Error(), http.StatusBadGateway)
				}
				return
			}
			if resp.StatusCode != 0 {
				statusCode = resp.StatusCode
				respHeaders = resp.Headers
				headersParsed = true
			}
			if len(resp.Body) > 0 {
				if !headersParsed {
					// First chunk may contain the full HTTP response head (headers + body start).
					headerEnd := 0
					for i := 0; i < len(resp.Body)-3; i++ {
						if resp.Body[i] == '\r' && resp.Body[i+1] == '\n' &&
							resp.Body[i+2] == '\r' && resp.Body[i+3] == '\n' {
							headerEnd = i + 4
							break
						}
					}
					if headerEnd > 0 {
						headerStr := string(resp.Body[:headerEnd])
						lines := strings.Split(headerStr, "\r\n")
						if len(lines) > 0 && strings.HasPrefix(lines[0], "HTTP/") {
							parts := strings.Split(lines[0], " ")
							if len(parts) >= 2 {
								if sc, err := strconv.Atoi(parts[1]); err == nil {
									statusCode = sc
								}
							}
							respHeaders = make(map[string]string)
							for _, line := range lines[1:] {
								if idx := strings.Index(line, ": "); idx > 0 {
									respHeaders[strings.ToLower(line[:idx])] = line[idx+2:]
								}
							}
						}
						headersParsed = true
						firstChunkHeaderEnd = headerEnd
					}
				}

				if headersParsed && !respWritten {
					status := statusCode
					if status == 0 {
						status = 200
					}
					for k, v := range respHeaders {
						w.Header().Set(k, v)
					}
					w.WriteHeader(status)
					respWritten = true
					bw = bufio.NewWriter(w)
				}

				if headersParsed {
					bodyStart := firstChunkHeaderEnd
					if bw != nil {
						bw.Write(resp.Body[bodyStart:])
						bw.Flush()
					} else {
						w.Write(resp.Body[bodyStart:])
					}
					firstChunkHeaderEnd = 0 // only strip the head once
				} else {
					respBody = append(respBody, resp.Body...)
				}
			} else if headersParsed {
				if len(respBody) > 0 {
					if bw != nil {
						bw.Write(respBody)
						bw.Flush()
					} else {
						w.Write(respBody)
					}
				}
				return
			}
		case <-time.After(120 * time.Second):
			if len(respBody) > 0 && !respWritten {
				w.Write(respBody)
			}
			return
		}
	}
}
