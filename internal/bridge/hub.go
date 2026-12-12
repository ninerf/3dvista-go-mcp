package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Hub is a native Go WebSocket RPC server connecting to live 3DVista browser tours via window.TDVH.
type Hub struct {
	mu       sync.Mutex
	server   *http.Server
	listener net.Listener
	addr     string
	clients  map[string]*wsClient
	nextID   atomic.Int64
	pending  map[string]chan rpcReply
}

type wsClient struct {
	id    string
	url   string
	title string
	conn  *websocket.Conn
	mu    sync.Mutex
}

type rpcReply struct {
	OK     bool   `json:"ok"`
	Result any    `json:"result"`
	Error  string `json:"error"`
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

// NewHub creates a live TDVH WebSocket RPC hub.
func NewHub() *Hub {
	return &Hub{
		clients: make(map[string]*wsClient),
		pending: make(map[string]chan rpcReply),
	}
}

// Start listens on 127.0.0.1:port (default 8765; 0 picks an ephemeral port) and accepts /ws browser clients.
func (h *Hub) Start(port int) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listener != nil {
		return fmt.Sprintf("ws://%s/ws", h.addr), nil
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return "", err
	}
	h.listener = ln
	h.addr = ln.Addr().String()

	mux := http.NewServeMux()
	mux.HandleFunc("/ws", h.handleWS)
	h.server = &http.Server{Handler: mux}
	go func() { _ = h.server.Serve(ln) }()
	return fmt.Sprintf("ws://%s/ws", h.addr), nil
}

// Stop closes the WebSocket hub and all connected clients.
func (h *Hub) Stop() {
	h.mu.Lock()
	srv := h.server
	h.server = nil
	h.listener = nil
	for id, c := range h.clients {
		_ = c.conn.Close()
		delete(h.clients, id)
	}
	h.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
}

// Status returns running state and connected browser tour sessions.
func (h *Hub) Status() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	sessions := make([]map[string]any, 0, len(h.clients))
	for _, c := range h.clients {
		sessions = append(sessions, map[string]any{"id": c.id, "url": c.url, "title": c.title})
	}
	wsURL := ""
	if h.addr != "" && h.listener != nil {
		wsURL = "ws://" + h.addr + "/ws"
	}
	return map[string]any{
		"running":  h.listener != nil,
		"ws_url":   wsURL,
		"clients":  sessions,
		"count":    len(sessions),
	}
}

// Call invokes a method (e.g. "status", "eval", or any window.TDVH method) on a connected browser tour.
func (h *Hub) Call(ctx context.Context, clientID, method string, params map[string]any) (any, error) {
	h.mu.Lock()
	var target *wsClient
	if clientID != "" {
		target = h.clients[clientID]
	} else {
		for _, c := range h.clients {
			target = c
			break
		}
	}
	if target == nil {
		h.mu.Unlock()
		return nil, fmt.Errorf("no connected live tour browser sessions (inject bridge via export_inject_tdvh and open tour in browser)")
	}
	reqID := fmt.Sprintf("rpc_%d", h.nextID.Add(1))
	ch := make(chan rpcReply, 1)
	h.pending[reqID] = ch
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.pending, reqID)
		h.mu.Unlock()
	}()

	payload := map[string]any{
		"id":     reqID,
		"method": method,
		"params": params,
	}
	target.mu.Lock()
	err := target.conn.WriteJSON(payload)
	target.mu.Unlock()
	if err != nil {
		return nil, fmt.Errorf("send rpc to browser: %w", err)
	}

	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case rep := <-ch:
		if !rep.OK {
			return nil, fmt.Errorf("browser rpc error: %s", rep.Error)
		}
		return rep.Result, nil
	case <-c.Done():
		return nil, fmt.Errorf("browser rpc timed out waiting for %s", method)
	}
}

func (h *Hub) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	cid := fmt.Sprintf("tour_%d", h.nextID.Add(1))
	client := &wsClient{id: cid, conn: conn}
	h.mu.Lock()
	h.clients[cid] = client
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.clients, cid)
		h.mu.Unlock()
		_ = conn.Close()
	}()

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type   string `json:"type"`
			ID     string `json:"id"`
			URL    string `json:"url"`
			Title  string `json:"title"`
			OK     bool   `json:"ok"`
			Result any    `json:"result"`
			Error  string `json:"error"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "hello":
			h.mu.Lock()
			client.url = msg.URL
			client.title = msg.Title
			h.mu.Unlock()
		case "response":
			h.mu.Lock()
			ch := h.pending[msg.ID]
			h.mu.Unlock()
			if ch != nil {
				ch <- rpcReply{OK: msg.OK, Result: msg.Result, Error: msg.Error}
			}
		}
	}
}
