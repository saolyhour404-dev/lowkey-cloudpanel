// Package gateway implements the mutual-TLS WebSocket gateway that worker agents
// connect to. The control plane calls allow-listed RPC methods on agents and
// receives events (metrics, deployment progress, log/terminal streams).
package gateway

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/config"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/realtime"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// ErrNodeOffline is returned when the target node has no active agent connection.
var ErrNodeOffline = errors.New("node is offline")

// EventHandler handles an event pushed by an agent. It must not block for long.
type EventHandler func(nodeID string, evt *protocol.Envelope)

// CertRotator issues a new node certificate for an authenticated node.
type CertRotator func(ctx context.Context, nodeID, csrPEM string) (*protocol.CertRotateResponse, error)

// Gateway owns the mTLS listener and active agent connections.
type Gateway struct {
	cfg *config.Config
	st  *store.Store
	ca  *crypto.CA
	hub *realtime.Hub
	log *slog.Logger

	mu    sync.RWMutex
	conns map[string]*Conn

	onConnect    func(nodeID string)
	onDisconnect func(nodeID string)
	onEvent      EventHandler
	certRotator  CertRotator

	server *http.Server
	// gwMu guards tlsCert, which can be re-issued at runtime by EnsureHost so
	// the gateway certificate also covers the current panel web domain.
	gwMu    sync.Mutex
	tlsCert tls.Certificate
}

// New creates a gateway. Call SetHandlers before Start.
func New(cfg *config.Config, st *store.Store, ca *crypto.CA, hub *realtime.Hub, log *slog.Logger) *Gateway {
	return &Gateway{cfg: cfg, st: st, ca: ca, hub: hub, log: log, conns: map[string]*Conn{}}
}

// SetHandlers wires callbacks.
func (g *Gateway) SetHandlers(onConnect, onDisconnect func(nodeID string), onEvent EventHandler, rotator CertRotator) {
	g.onConnect = onConnect
	g.onDisconnect = onDisconnect
	g.onEvent = onEvent
	g.certRotator = rotator
}

// Start binds the mTLS listener and serves connections until Shutdown.
func (g *Gateway) Start() error {
	hosts := uniqueStrings([]string{g.cfg.GatewayHost, "localhost"})
	// Filter IP literals out of DNS names.
	dnsNames := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if net.ParseIP(h) == nil && h != "" {
			dnsNames = append(dnsNames, h)
		}
	}
	gwCert, err := g.ca.EnsureGatewayCert(g.cfg.ConfigDir, dnsNames, g.cfg.GatewayIPs)
	if err != nil {
		return fmt.Errorf("prepare gateway certificate: %w", err)
	}
	if gwCert.Leaf == nil && len(gwCert.Certificate) > 0 {
		if leaf, err := x509.ParseCertificate(gwCert.Certificate[0]); err == nil {
			gwCert.Leaf = leaf
		}
	}
	g.gwMu.Lock()
	g.tlsCert = gwCert
	g.gwMu.Unlock()

	pool := x509.NewCertPool()
	pool.AddCert(g.ca.Cert)

	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		// GetCertificate (rather than a static Certificates slice) lets
		// EnsureHost swap in a re-issued certificate covering the panel's
		// current web domain for new handshakes without restarting the listener.
		GetCertificate: g.currentCertificate,
		ClientAuth:     tls.RequireAndVerifyClientCert,
		ClientCAs:      pool,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("client certificate required")
			}
			leaf, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("parse client certificate: %w", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err = g.authorizeSerial(ctx, leaf)
			return err
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/agent/v1/connect", g.handleConnect)
	mux.HandleFunc("/agent/v1/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	ln, err := net.Listen("tcp", g.cfg.GatewayAddr)
	if err != nil {
		return fmt.Errorf("listen agent gateway %s: %w", g.cfg.GatewayAddr, err)
	}
	tlsLn := tls.NewListener(ln, tlsCfg)
	g.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          nil,
	}
	go func() {
		g.log.Info("agent gateway listening", "addr", g.cfg.GatewayAddr, "url", g.cfg.GatewayPublicURL)
		if err := g.server.Serve(tlsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			g.log.Error("agent gateway stopped unexpectedly", "error", err)
		}
	}()
	return nil
}

// Shutdown stops the listener and closes all agent connections.
func (g *Gateway) Shutdown(ctx context.Context) {
	g.mu.RLock()
	conns := make([]*Conn, 0, len(g.conns))
	for _, c := range g.conns {
		conns = append(conns, c)
	}
	g.mu.RUnlock()
	for _, c := range conns {
		c.close()
	}
	if g.server != nil {
		_ = g.server.Shutdown(ctx)
	}
}

// authorizeSerial maps a verified client certificate serial to an active node.
func (g *Gateway) authorizeSerial(ctx context.Context, leaf *x509.Certificate) (*store.Node, error) {
	serial := crypto.SerialHex(leaf.SerialNumber)
	cred, err := g.st.NodeCredentialBySerial(ctx, serial)
	if err != nil {
		return nil, errors.New("unknown node certificate")
	}
	if cred.RevokedAt != nil {
		return nil, errors.New("node certificate revoked")
	}
	if time.Now().After(cred.CertExpiresAt) {
		return nil, errors.New("node certificate expired")
	}
	node, err := g.st.NodeByID(ctx, cred.NodeID)
	if err != nil {
		return nil, errors.New("node not found")
	}
	if node.Status == "disabled" {
		return nil, errors.New("node is disabled")
	}
	return node, nil
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  16384,
	WriteBufferSize: 16384,
	CheckOrigin:     func(r *http.Request) bool { return true }, // non-browser mTLS client
}

func (g *Gateway) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "client certificate required", http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	node, err := g.authorizeSerial(ctx, r.TLS.PeerCertificates[0])
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	serial := crypto.SerialHex(r.TLS.PeerCertificates[0].SerialNumber)

	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	c := newConn(g, node.ID, serial, ws)

	// Replace any previous connection for this node.
	g.mu.Lock()
	old := g.conns[node.ID]
	g.conns[node.ID] = c
	g.mu.Unlock()
	if old != nil {
		old.close()
	}

	g.log.Info("agent connected", "node_id", node.ID, "node", node.Name, "serial", serial, "remote", r.RemoteAddr)
	_ = g.st.SetNodePresence(ctx, node.ID, true)
	_ = g.st.InsertLog(ctx, "agent", "info", &node.ID, nil, "agent connected from "+r.RemoteAddr, nil)
	if g.hub != nil {
		g.hub.Publish(ctx, "nodes", "node.online", map[string]any{"node_id": node.ID, "node_name": node.Name})
	}
	if g.onConnect != nil {
		go g.safeCall(func() { g.onConnect(node.ID) })
	}

	go c.writePump()
	c.readLoop()
}

func (g *Gateway) safeCall(fn func()) {
	defer func() {
		if rec := recover(); rec != nil {
			g.log.Error("gateway handler panic", "panic", rec)
		}
	}()
	fn()
}

// IsConnected reports whether a node has a live agent connection.
func (g *Gateway) IsConnected(nodeID string) bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	_, ok := g.conns[nodeID]
	return ok
}

// ConnectedNodes returns the set of connected node IDs.
func (g *Gateway) ConnectedNodes() map[string]bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make(map[string]bool, len(g.conns))
	for id := range g.conns {
		out[id] = true
	}
	return out
}

// Disconnect closes the active agent connection for a node, if any.
func (g *Gateway) Disconnect(nodeID string) {
	g.mu.RLock()
	c := g.conns[nodeID]
	g.mu.RUnlock()
	if c != nil {
		c.close()
	}
}

// Call performs a request/response RPC against the node's agent. If the agent
// returns a protocol error, the returned error is *protocol.Error.
func (g *Gateway) Call(ctx context.Context, nodeID, method string, params any) (json.RawMessage, error) {
	c := g.conn(nodeID)
	if c == nil {
		return nil, ErrNodeOffline
	}
	return c.call(ctx, method, params)
}

// SendEvent pushes a one-way event envelope to the agent.
func (g *Gateway) SendEvent(ctx context.Context, nodeID, event string, params any) error {
	c := g.conn(nodeID)
	if c == nil {
		return ErrNodeOffline
	}
	raw, err := marshalParams(params)
	if err != nil {
		return err
	}
	return c.writeEnvelope(&protocol.Envelope{ID: uuid.NewString(), Type: protocol.TypeEvent, Method: event, Params: raw})
}

func (g *Gateway) conn(nodeID string) *Conn {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.conns[nodeID]
}

func (g *Gateway) removeConn(c *Conn) {
	g.mu.Lock()
	if cur, ok := g.conns[c.nodeID]; ok && cur == c {
		delete(g.conns, c.nodeID)
		replaced := false
		g.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = replaced
		_ = g.st.SetNodePresence(ctx, c.nodeID, false)
		_ = g.st.InsertLog(ctx, "agent", "warn", &c.nodeID, nil, "agent disconnected", nil)
		if g.hub != nil {
			g.hub.Publish(ctx, "nodes", "node.offline", map[string]any{"node_id": c.nodeID})
		}
		if g.onDisconnect != nil {
			go g.safeCall(func() { g.onDisconnect(c.nodeID) })
		}
		return
	}
	g.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Agent connection
// ---------------------------------------------------------------------------

const (
	agentWriteWait  = 15 * time.Second
	agentPongWait   = 90 * time.Second
	agentPingPeriod = 25 * time.Second
	agentMaxMessage = 12 << 20 // 12 MiB (file transfer chunks are base64 in JSON)
)

// Conn represents a single live agent connection.
type Conn struct {
	nodeID string
	serial string
	gw     *Gateway
	ws     *websocket.Conn

	writeMu sync.Mutex
	out     chan []byte

	mu        sync.Mutex
	pending   map[string]chan *protocol.Envelope
	closed    bool
	closedCh  chan struct{}
	closeOnce sync.Once
}

func newConn(gw *Gateway, nodeID, serial string, ws *websocket.Conn) *Conn {
	return &Conn{
		nodeID:   nodeID,
		serial:   serial,
		gw:       gw,
		ws:       ws,
		out:      make(chan []byte, 512),
		pending:  map[string]chan *protocol.Envelope{},
		closedCh: make(chan struct{}),
	}
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return json.RawMessage(`{}`), nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		if len(raw) == 0 {
			return json.RawMessage(`{}`), nil
		}
		return raw, nil
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (c *Conn) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	id := uuid.NewString()
	ch := make(chan *protocol.Envelope, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrNodeOffline
	}
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	env := &protocol.Envelope{ID: id, Type: protocol.TypeRequest, Method: method, Params: raw}
	if err := c.writeEnvelope(env); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closedCh:
		return nil, ErrNodeOffline
	case resp := <-ch:
		if resp.Error != nil {
			return nil, resp.Error
		}
		return resp.Result, nil
	}
}

func (c *Conn) writeEnvelope(env *protocol.Envelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrNodeOffline
	}
	select {
	case c.out <- data:
		c.mu.Unlock()
		return nil
	default:
		c.mu.Unlock()
		return errors.New("agent send queue is full")
	}
}

func (c *Conn) close() {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		close(c.closedCh)
		c.mu.Unlock()
		_ = c.ws.Close()
	})
}

func (c *Conn) writePump() {
	ticker := time.NewTicker(agentPingPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-c.closedCh:
			return
		case data := <-c.out:
			c.writeMu.Lock()
			_ = c.ws.SetWriteDeadline(time.Now().Add(agentWriteWait))
			err := c.ws.WriteMessage(websocket.TextMessage, data)
			c.writeMu.Unlock()
			if err != nil {
				c.close()
				return
			}
		case <-ticker.C:
			c.writeMu.Lock()
			_ = c.ws.SetWriteDeadline(time.Now().Add(agentWriteWait))
			err := c.ws.WriteMessage(websocket.PingMessage, nil)
			c.writeMu.Unlock()
			if err != nil {
				c.close()
				return
			}
		}
	}
}

func (c *Conn) readLoop() {
	defer func() {
		c.close()
		c.gw.removeConn(c)
	}()
	c.ws.SetReadLimit(agentMaxMessage)
	_ = c.ws.SetReadDeadline(time.Now().Add(agentPongWait))
	c.ws.SetPongHandler(func(string) error {
		return c.ws.SetReadDeadline(time.Now().Add(agentPongWait))
	})
	for {
		_, data, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(agentPongWait))
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			c.gw.log.Warn("agent sent malformed frame", "node_id", c.nodeID, "error", err)
			continue
		}
		switch env.Type {
		case protocol.TypeResponse:
			c.mu.Lock()
			ch := c.pending[env.ID]
			c.mu.Unlock()
			if ch != nil {
				select {
				case ch <- &env:
				default:
				}
			}
		case protocol.TypeEvent:
			if c.gw.onEvent != nil {
				c.gw.onEvent(c.nodeID, &env)
			}
		case protocol.TypeRequest:
			go c.handleAgentRequest(&env)
		}
	}
}

// handleAgentRequest processes requests initiated by the agent.
func (c *Conn) handleAgentRequest(env *protocol.Envelope) {
	writeResult := func(res any, perr *protocol.Error) {
		raw, _ := marshalParams(res)
		resp := &protocol.Envelope{ID: env.ID, Type: protocol.TypeResponse, Result: raw, Error: perr}
		_ = c.writeEnvelope(resp)
	}
	switch env.Method {
	case protocol.MCertRotate:
		if c.gw.certRotator == nil {
			writeResult(nil, &protocol.Error{Code: "unavailable", Message: "certificate rotation is not available"})
			return
		}
		var req protocol.CertRotateRequest
		if err := json.Unmarshal(env.Params, &req); err != nil || req.CSRPEM == "" {
			writeResult(nil, &protocol.Error{Code: "invalid_params", Message: "csr_pem is required"})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := c.gw.certRotator(ctx, c.nodeID, req.CSRPEM)
		if err != nil {
			writeResult(nil, &protocol.Error{Code: "rotate_failed", Message: err.Error()})
			return
		}
		writeResult(res, nil)
		// Old certificate is now revoked; the agent reconnects with the new one.
		go func() {
			time.Sleep(750 * time.Millisecond)
			c.close()
		}()
	case "ping":
		writeResult(map[string]any{"ok": true, "ts": time.Now().UTC()}, nil)
	default:
		writeResult(nil, &protocol.Error{Code: "unknown_method", Message: "unsupported method: " + env.Method})
	}
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
