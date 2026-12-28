// Package agent implements the L0wkey worker agent runtime.
package agent

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/config"
)

// RPC handler for control-plane requests.
type rpcHandler func(ctx context.Context, method string, params json.RawMessage) (any, error)

// Gateway is the outbound mTLS WebSocket client to the control-plane agent gateway.
type Gateway struct {
	cfg     *config.Config
	log     *slog.Logger
	handler rpcHandler
	onEvent func(evt *protocol.Envelope)
	onReady func(ctx context.Context)

	mu        sync.Mutex
	tlsCert   *tls.Certificate
	caPool    *x509.CertPool
	conn      *websocket.Conn
	writeMu   sync.Mutex
	pending   map[string]chan *protocol.Envelope
	connected bool
	closedCh  chan struct{}
}

// NewGateway creates a gateway client.
func NewGateway(cfg *config.Config, log *slog.Logger, handler rpcHandler, onEvent func(*protocol.Envelope), onReady func(context.Context)) *Gateway {
	return &Gateway{cfg: cfg, log: log, handler: handler, onEvent: onEvent, onReady: onReady, pending: map[string]chan *protocol.Envelope{}}
}

// ReloadTLS reloads the node certificate, key and CA from disk (after rotation).
func (g *Gateway) ReloadTLS() error {
	cert, err := tls.LoadX509KeyPair(g.cfg.CertPath("agent.crt"), g.cfg.CertPath("agent.key"))
	if err != nil {
		return fmt.Errorf("load node certificate: %w", err)
	}
	caPEM, err := os.ReadFile(g.cfg.CertPath("ca.crt"))
	if err != nil {
		return fmt.Errorf("load CA certificate: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return errors.New("invalid CA certificate PEM")
	}
	g.mu.Lock()
	g.tlsCert = &cert
	g.caPool = pool
	g.mu.Unlock()
	return nil
}

// CertExpiry returns the notAfter time of the current node certificate.
func (g *Gateway) CertExpiry() time.Time {
	g.mu.Lock()
	cert := g.tlsCert
	g.mu.Unlock()
	if cert == nil || len(cert.Certificate) == 0 {
		return time.Time{}
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return time.Time{}
	}
	return leaf.NotAfter
}

// Connected reports whether the gateway connection is currently up.
func (g *Gateway) Connected() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.connected
}

// Run maintains the connection until ctx is cancelled.
func (g *Gateway) Run(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := g.connectAndServe(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			g.log.Warn("agent gateway disconnected", "error", err, "reconnect_in", backoff.String())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff + jitter(2*time.Second)):
		}
		backoff *= 2
		if backoff > 45*time.Second {
			backoff = 45 * time.Second
		}
	}
}

func jitter(max time.Duration) time.Duration {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return time.Duration(n.Int64())
}

func (g *Gateway) connectAndServe(ctx context.Context) error {
	if g.tlsCert == nil {
		if err := g.ReloadTLS(); err != nil {
			return err
		}
	}
	g.mu.Lock()
	tlsCert := *g.tlsCert
	caPool := g.caPool
	g.mu.Unlock()

	dialer := websocket.Dialer{
		HandshakeTimeout: 20 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{tlsCert},
			RootCAs:      caPool,
		},
	}
	conn, _, err := dialer.DialContext(ctx, g.cfg.GatewayURL, nil)
	if err != nil {
		return err
	}
	closedCh := make(chan struct{})
	g.mu.Lock()
	g.conn = conn
	g.connected = true
	g.pending = map[string]chan *protocol.Envelope{}
	g.closedCh = closedCh
	g.mu.Unlock()
	g.log.Info("connected to control plane gateway", "url", g.cfg.GatewayURL)

	pingCtx, cancelPing := context.WithCancel(ctx)
	go g.pingLoop(pingCtx, conn)
	// Close the websocket when the run context is cancelled so readLoop returns
	// immediately on SIGTERM; otherwise a connected agent blocks shutdown until
	// the peer closes the connection and systemd has to SIGKILL it.
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()

	if g.onReady != nil {
		go g.onReady(context.Background())
	}

	readErr := g.readLoop(conn)
	cancelPing()

	g.mu.Lock()
	if g.conn == conn {
		g.connected = false
		g.conn = nil
	}
	close(closedCh)
	pending := g.pending
	g.pending = map[string]chan *protocol.Envelope{}
	g.mu.Unlock()
	_ = pending
	_ = conn.Close()
	if readErr != nil && !errors.Is(readErr, websocket.ErrCloseSent) {
		return readErr
	}
	return errors.New("connection closed")
}

func (g *Gateway) pingLoop(ctx context.Context, conn *websocket.Conn) {
	t := time.NewTicker(25 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			g.writeMu.Lock()
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			err := conn.WriteMessage(websocket.PingMessage, nil)
			g.writeMu.Unlock()
			if err != nil {
				_ = conn.Close()
				return
			}
		}
	}
}

func (g *Gateway) readLoop(conn *websocket.Conn) error {
	conn.SetReadLimit(16 << 20)
	_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	})
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		var env protocol.Envelope
		if err := json.Unmarshal(data, &env); err != nil {
			g.log.Warn("malformed gateway frame", "error", err)
			continue
		}
		switch env.Type {
		case protocol.TypeResponse:
			g.mu.Lock()
			ch := g.pending[env.ID]
			g.mu.Unlock()
			if ch != nil {
				select {
				case ch <- &env:
				default:
				}
			}
		case protocol.TypeEvent:
			if g.onEvent != nil {
				g.onEvent(&env)
			}
		case protocol.TypeRequest:
			go g.handleRequest(conn, &env)
		}
	}
}

func (g *Gateway) handleRequest(conn *websocket.Conn, env *protocol.Envelope) {
	write := func(result any, perr *protocol.Error) {
		var raw json.RawMessage
		if result != nil {
			raw, _ = json.Marshal(result)
		}
		if len(raw) == 0 {
			raw = json.RawMessage(`{}`)
		}
		resp := &protocol.Envelope{ID: env.ID, Type: protocol.TypeResponse, Result: raw, Error: perr}
		if err := g.writeEnvelope(resp); err != nil {
			g.log.Warn("failed to write gateway response", "error", err)
		}
	}
	defer func() {
		if r := recover(); r != nil {
			g.log.Error("handler panic", "method", env.Method, "panic", r, "stack", string(debug.Stack()))
			write(nil, &protocol.Error{Code: "panic", Message: fmt.Sprintf("agent panic: %v", r)})
		}
	}()
	if g.handler == nil {
		write(nil, &protocol.Error{Code: "unsupported", Message: "no handler"})
		return
	}
	// Certificate rotation replaces this connection's certificate: complete the
	// request, send the response, then reconnect with the new certificate.
	if env.Method == protocol.MCertRotate {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := g.handler(ctx, env.Method, env.Params)
		if err != nil {
			write(nil, &protocol.Error{Code: "rotate_failed", Message: err.Error()})
			return
		}
		// Reload the certificate before replying so the next handshake uses it.
		if rerr := g.ReloadTLS(); rerr != nil {
			write(nil, &protocol.Error{Code: "reload_failed", Message: rerr.Error()})
			return
		}
		write(res, nil)
		go func() {
			time.Sleep(300 * time.Millisecond)
			_ = conn.Close()
		}()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	res, err := g.handler(ctx, env.Method, env.Params)
	if err != nil {
		write(nil, &protocol.Error{Code: "failed", Message: err.Error()})
		return
	}
	write(res, nil)
}

func (g *Gateway) writeEnvelope(env *protocol.Envelope) error {
	data, err := json.Marshal(env)
	if err != nil {
		return err
	}
	g.mu.Lock()
	conn := g.conn
	g.mu.Unlock()
	if conn == nil {
		return errors.New("not connected")
	}
	g.writeMu.Lock()
	defer g.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return conn.WriteMessage(websocket.TextMessage, data)
}

// SendEvent pushes a one-way event to the control plane.
func (g *Gateway) SendEvent(event string, params any) error {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	return g.writeEnvelope(&protocol.Envelope{ID: uuid.NewString(), Type: protocol.TypeEvent, Method: event, Params: raw})
}

// Call performs an agent-initiated request to the control plane (e.g. cert.rotate).
func (g *Gateway) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	id := uuid.NewString()
	ch := make(chan *protocol.Envelope, 1)
	g.mu.Lock()
	if !g.connected {
		g.mu.Unlock()
		return nil, errors.New("gateway is not connected")
	}
	closedCh := g.closedCh
	g.pending[id] = ch
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.pending, id)
		g.mu.Unlock()
	}()
	if err := g.writeEnvelope(&protocol.Envelope{ID: id, Type: protocol.TypeRequest, Method: method, Params: raw}); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-closedCh:
		return nil, errors.New("gateway connection closed")
	case resp := <-ch:
		if resp.Error != nil {
			return nil, errors.New(resp.Error.Message)
		}
		return resp.Result, nil
	}
}
