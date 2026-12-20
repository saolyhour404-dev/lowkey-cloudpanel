package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// wsOriginOK enforces that browser WebSocket upgrades come from an allowed origin.
func (s *Server) wsOriginOK(c *gin.Context) bool {
	origin := c.GetHeader("Origin")
	if origin == "" || !s.cfg.OriginAllowed(origin) {
		abortErr(c, http.StatusForbidden, "origin_not_allowed", "WebSocket origin is not allowed.")
		return false
	}
	return true
}

// GET /api/v1/ws/events — multiplexed realtime event subscription for dashboards.
func (s *Server) handleWSEvents(c *gin.Context) {
	if !s.wsOriginOK(c) {
		return
	}
	var topics []string
	if t := c.Query("topics"); t != "" {
		topics = append(topics, splitComma(t)...)
	}
	s.hub.Serve(c.Writer, c.Request, topics)
}

func splitComma(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

type wsWriter struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (w *wsWriter) send(v any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return w.conn.WriteJSON(v)
}

// streamToWebsocket registers a gateway stream handler that forwards agent stream
// events to the browser socket as JSON frames.
func (s *Server) streamToWebsocket(streamID string, w *wsWriter) func() {
	return s.o.RegisterStream(streamID, func(evt *protocol.Envelope) {
		switch evt.Method {
		case protocol.EventStreamData:
			var d protocol.StreamData
			if json.Unmarshal(evt.Params, &d) != nil {
				return
			}
			_ = w.send(map[string]any{"type": "data", "data": d.Data, "text": d.Text})
		case protocol.EventStreamEnd:
			var e protocol.StreamEnd
			if json.Unmarshal(evt.Params, &e) != nil {
				return
			}
			_ = w.send(map[string]any{"type": "end", "error": e.Error})
			_ = w.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			_ = w.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			_ = w.conn.Close()
		}
	})
}

// GET /api/v1/ws/logs?application_id= | worker_id= | database_id= | node_id=&container=
func (s *Server) handleWSLogs(c *gin.Context) {
	if !s.wsOriginOK(c) {
		return
	}
	ctx := c.Request.Context()
	var nodeID string
	var containers []string
	tail := queryInt(c, "tail", 200)
	if tail < 10 || tail > 2000 {
		tail = 200
	}
	switch {
	case c.Query("application_id") != "":
		app, err := s.st.ApplicationByID(ctx, c.Query("application_id"))
		if err != nil {
			s.notFound(c, "application")
			return
		}
		if app.NodeID == nil {
			s.conflict(c, "Application is not deployed to a node yet.")
			return
		}
		nodeID = *app.NodeID
		reps, _ := s.st.ListReplicas(ctx, app.ID)
		for _, r := range reps {
			containers = append(containers, r.ContainerName)
		}
	case c.Query("worker_id") != "":
		w, err := s.st.WorkerByID(ctx, c.Query("worker_id"))
		if err != nil {
			s.notFound(c, "worker")
			return
		}
		app, err := s.st.ApplicationByID(ctx, w.ApplicationID)
		if err != nil || app.NodeID == nil {
			s.conflict(c, "Worker node is not available.")
			return
		}
		nodeID = *app.NodeID
		containers = append(containers, w.ContainerNames...)
	case c.Query("database_id") != "":
		db, err := s.st.DatabaseByID(ctx, c.Query("database_id"))
		if err != nil {
			s.notFound(c, "database")
			return
		}
		if db.NodeID == nil || db.ContainerName == "" {
			s.conflict(c, "Database is not provisioned.")
			return
		}
		nodeID = *db.NodeID
		containers = []string{db.ContainerName}
	case c.Query("node_id") != "" && c.Query("container") != "":
		if !containerRefRe.MatchString(c.Query("container")) {
			s.badRequest(c, "Invalid container reference.")
			return
		}
		nodeID = c.Query("node_id")
		containers = []string{c.Query("container")}
	default:
		s.badRequest(c, "Specify application_id, worker_id, database_id or node_id+container.")
		return
	}
	if len(containers) == 0 {
		s.conflict(c, "No containers are available to stream logs from.")
		return
	}
	if !s.gw.IsConnected(nodeID) {
		s.agentErr(c, errAgentOffline)
		return
	}
	conn, err := s.wsUp.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	w := &wsWriter{conn: conn}
	streamID := uuid.NewString()
	unregister := s.streamToWebsocket(streamID, w)
	defer unregister()

	params := struct {
		StreamID   string   `json:"stream_id"`
		Containers []string `json:"containers"`
		Tail       int      `json:"tail"`
		Timestamps bool     `json:"timestamps"`
	}{StreamID: streamID, Containers: containers, Tail: tail, Timestamps: true}
	openCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	_, callErr := s.gw.Call(openCtx, nodeID, protocol.MLogsSubscribe, params)
	cancel()
	if callErr != nil {
		_ = w.send(map[string]any{"type": "error", "error": callErr.Error()})
		return
	}
	_ = w.send(map[string]any{"type": "started", "containers": containers})

	// Drain client frames (ping/close) until the connection closes.
	for {
		if _, _, rerr := conn.ReadMessage(); rerr != nil {
			break
		}
	}
	_ = s.gw.SendEvent(context.Background(), nodeID, protocol.EventStreamClose, map[string]string{"stream_id": streamID})
}

// GET /api/v1/ws/terminal?node_id=&container=
func (s *Server) handleWSTerminal(c *gin.Context) {
	if !s.require(c, "operate") {
		return
	}
	if !s.wsOriginOK(c) {
		return
	}
	nodeID := c.Query("node_id")
	container := c.Query("container")
	if !containerRefRe.MatchString(container) || nodeID == "" {
		s.badRequest(c, "node_id and container are required.")
		return
	}
	if !s.gw.IsConnected(nodeID) {
		s.agentErr(c, errAgentOffline)
		return
	}
	conn, err := s.wsUp.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	p := principal(c)
	s.audit(c, "terminal.opened", "container", container, map[string]any{"node_id": nodeID})

	w := &wsWriter{conn: conn}
	streamID := uuid.NewString()
	unregister := s.streamToWebsocket(streamID, w)
	defer unregister()

	params := struct {
		StreamID  string   `json:"stream_id"`
		Container string   `json:"container"`
		Cmd       []string `json:"cmd,omitempty"`
		Cols      int      `json:"cols"`
		Rows      int      `json:"rows"`
	}{StreamID: streamID, Container: container, Cols: 100, Rows: 30}
	openCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	_, callErr := s.gw.Call(openCtx, nodeID, protocol.MTerminalOpen, params)
	cancel()
	if callErr != nil {
		_ = w.send(map[string]any{"type": "error", "error": callErr.Error()})
		return
	}
	_ = w.send(map[string]any{"type": "started", "container": container})

	conn.SetReadLimit(1 << 20)
	for {
		_, data, rerr := conn.ReadMessage()
		if rerr != nil {
			break
		}
		var in struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}
		if json.Unmarshal(data, &in) != nil {
			continue
		}
		switch in.Type {
		case "input":
			if _, err := base64.StdEncoding.DecodeString(in.Data); err != nil {
				continue
			}
			_ = s.gw.SendEvent(context.Background(), nodeID, protocol.EventTerminalInput, protocol.TerminalInput{StreamID: streamID, Type: "input", Data: in.Data})
		case "resize":
			if in.Cols < 10 || in.Cols > 500 || in.Rows < 2 || in.Rows > 300 {
				continue
			}
			_ = s.gw.SendEvent(context.Background(), nodeID, protocol.EventTerminalInput, protocol.TerminalInput{StreamID: streamID, Type: "resize", Cols: in.Cols, Rows: in.Rows})
		}
	}
	_ = s.gw.SendEvent(context.Background(), nodeID, protocol.EventTerminalInput, protocol.TerminalInput{StreamID: streamID, Type: "close"})
	_ = s.st.InsertAudit(context.Background(), &store.AuditLog{AdminID: &p.Admin.ID, ActorType: "admin", ActorLabel: p.Admin.Email, Action: "terminal.closed", ResourceType: "container", ResourceID: container, IP: c.ClientIP()})
}

var _ = errors.New
