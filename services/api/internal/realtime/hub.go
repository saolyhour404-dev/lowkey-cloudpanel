// Package realtime implements the browser-facing WebSocket event hub. Events are
// fanned out through Redis pub/sub so several API instances stay consistent.
package realtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
)

const channelName = "lowkey:events"

// Message is the JSON payload delivered to browser subscribers.
type Message struct {
	Topic string          `json:"topic"`
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data,omitempty"`
	TS    time.Time       `json:"ts"`
}

// Hub manages browser WebSocket connections and Redis fan-out.
type Hub struct {
	rdb           *redis.Client
	log           *slog.Logger
	originAllowed func(string) bool

	mu      sync.RWMutex
	clients map[*Client]struct{}

	upgrader websocket.Upgrader
}

// NewHub creates a Hub.
func NewHub(rdb *redis.Client, log *slog.Logger, originAllowed func(string) bool) *Hub {
	return &Hub{
		rdb:           rdb,
		log:           log,
		originAllowed: originAllowed,
		clients:       map[*Client]struct{}{},
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 16384,
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")
				if origin == "" {
					return false
				}
				return originAllowed(origin)
			},
		},
	}
}

// Client is a single browser event subscriber.
type Client struct {
	hub    *Hub
	conn   *websocket.Conn
	send   chan []byte
	mu     sync.Mutex
	topics map[string]struct{}
	closed bool
}

// Start subscribes to Redis and blocks until ctx is cancelled.
func (h *Hub) Start(ctx context.Context) {
	pubsub := h.rdb.Subscribe(ctx, channelName)
	defer func() { _ = pubsub.Close() }()
	ch := pubsub.Channel(redis.WithChannelSize(1024))
	h.log.Info("realtime hub subscribed", "channel", channelName)
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			h.fanout([]byte(msg.Payload))
		}
	}
}

func (h *Hub) fanout(payload []byte) {
	var m Message
	if err := json.Unmarshal(payload, &m); err != nil {
		return
	}
	h.mu.RLock()
	clients := make([]*Client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.RUnlock()
	for _, c := range clients {
		if c.wants(m.Topic) {
			c.trySend(payload)
		}
	}
}

// Publish broadcasts an event to all API instances and their subscribers.
func (h *Hub) Publish(ctx context.Context, topic, event string, data any) {
	var raw json.RawMessage
	if data != nil {
		b, err := json.Marshal(data)
		if err == nil {
			raw = b
		}
	}
	m := Message{Topic: topic, Event: event, Data: raw, TS: time.Now().UTC()}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	if err := h.rdb.Publish(ctx, channelName, b).Err(); err != nil {
		h.log.Warn("realtime publish failed", "topic", topic, "event", event, "error", err)
		// Fall back to local delivery so dashboards still update if Redis hiccups.
		h.fanout(b)
	}
}

func (c *Client) wants(topic string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.topics["*"]; ok {
		return true
	}
	_, ok := c.topics[topic]
	return ok
}

func (c *Client) trySend(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.send <- b:
	default:
		// Slow consumer: close the connection; the browser reconnects and resyncs.
		c.closed = true
		close(c.send)
	}
}

func (c *Client) sendJSON(v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	select {
	case c.send <- b:
		return true
	default:
		return false
	}
}

// Serve upgrades an authenticated HTTP request to a WebSocket subscription.
// initialTopics are exact topics the client is subscribed to immediately.
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, initialTopics []string) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &Client{hub: h, conn: conn, send: make(chan []byte, 512), topics: map[string]struct{}{}}
	c.mu.Lock()
	for _, t := range initialTopics {
		if t = strings.TrimSpace(t); t != "" {
			c.topics[t] = struct{}{}
		}
	}
	if len(c.topics) == 0 {
		c.topics["*"] = struct{}{}
	}
	c.mu.Unlock()

	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	go c.writePump()
	c.readPump()
}

const (
	writeWait      = 15 * time.Second
	pongWait       = 75 * time.Second
	pingPeriod     = 30 * time.Second
	maxMessageSize = 4096
	maxTopics      = 64
)

func (c *Client) readPump() {
	defer func() {
		c.hub.mu.Lock()
		delete(c.hub.clients, c)
		c.hub.mu.Unlock()
		c.mu.Lock()
		if !c.closed {
			c.closed = true
			close(c.send)
		}
		c.mu.Unlock()
		_ = c.conn.Close()
	}()
	c.conn.SetReadLimit(maxMessageSize)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var req struct {
			Action string   `json:"action"`
			Topics []string `json:"topics"`
		}
		if err := json.Unmarshal(data, &req); err != nil {
			continue
		}
		c.mu.Lock()
		switch req.Action {
		case "subscribe":
			for _, t := range req.Topics {
				if len(c.topics) >= maxTopics {
					break
				}
				if t = strings.TrimSpace(t); t != "" && len(t) < 200 {
					c.topics[t] = struct{}{}
				}
			}
		case "unsubscribe":
			for _, t := range req.Topics {
				delete(c.topics, t)
			}
		case "ping":
			_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
		}
		c.mu.Unlock()
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
