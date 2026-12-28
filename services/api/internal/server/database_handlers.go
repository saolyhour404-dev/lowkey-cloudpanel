package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// GET /api/v1/databases/types
func (s *Server) handleDatabaseTypes(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"types": orchestrator.DatabaseCatalog})
}

// GET /api/v1/databases
func (s *Server) handleListDatabases(c *gin.Context) {
	items, err := s.st.ListDatabases(c.Request.Context(), c.Query("project_id"), c.Query("node_id"))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"databases": items})
}

// POST /api/v1/databases
func (s *Server) handleCreateDatabase(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req struct {
		ProjectID      string  `json:"project_id"`
		EnvironmentID  string  `json:"environment_id"`
		Name           string  `json:"name"`
		Type           string  `json:"type"`
		Version        string  `json:"version"`
		NodeID         string  `json:"node_id"`
		CPULimit       float64 `json:"cpu_limit"`
		MemoryLimitMB  int     `json:"memory_limit_mb"`
		StorageMB      int     `json:"storage_mb"`
		ExternalAccess bool    `json:"external_access"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	fields := map[string]string{}
	if req.ProjectID == "" {
		fields["project_id"] = "Choose a project."
	}
	if req.Name == "" || len(req.Name) > 64 {
		fields["name"] = "Database name is required (max 64 characters)."
	}
	if _, err := orchestrator.ValidateDatabaseSpec(req.Type, req.Version); err != nil {
		fields["type"] = err.Error()
	}
	if req.CPULimit == 0 {
		req.CPULimit = 0.5
	}
	if req.MemoryLimitMB == 0 {
		req.MemoryLimitMB = 512
	}
	if req.StorageMB == 0 {
		req.StorageMB = 5120
	}
	if req.CPULimit < 0.05 || req.CPULimit > 32 {
		fields["cpu_limit"] = "CPU limit must be between 0.05 and 32 cores."
	}
	if req.MemoryLimitMB < 64 || req.MemoryLimitMB > 262144 {
		fields["memory_limit_mb"] = "Memory limit must be between 64 MB and 262144 MB."
	}
	if req.StorageMB < 128 || req.StorageMB > 1048576 {
		fields["storage_mb"] = "Storage must be between 128 MB and 1048576 MB."
	}
	if info, ok := orchestrator.DatabaseTypeInfoFor(req.Type); ok && req.MemoryLimitMB < info.MinMemoryMB {
		fields["memory_limit_mb"] = fmt.Sprintf("%s needs at least %d MB of memory to start reliably.", info.Label, info.MinMemoryMB)
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	ctx := c.Request.Context()
	project, err := s.st.ProjectByID(ctx, req.ProjectID)
	if err != nil {
		abortFieldErrors(c, map[string]string{"project_id": "Project not found."})
		return
	}
	envID := req.EnvironmentID
	if envID == "" {
		envs, _ := s.st.ListEnvironments(ctx, project.ID)
		if len(envs) == 0 {
			s.internal(c, errors.New("project has no environments"))
			return
		}
		envID = envs[0].ID
	} else if env, eerr := s.st.EnvironmentByID(ctx, envID); eerr != nil || env.ProjectID != project.ID {
		abortFieldErrors(c, map[string]string{"environment_id": "Environment does not belong to the selected project."})
		return
	}
	if req.NodeID != "" {
		if _, nerr := s.st.NodeByID(ctx, req.NodeID); nerr != nil {
			abortFieldErrors(c, map[string]string{"node_id": "Selected node not found."})
			return
		}
	}
	db, err := s.o.StartDatabaseCreation(ctx, orchestrator.CreateDatabaseInput{
		ProjectID: project.ID, EnvironmentID: envID, Name: req.Name, Type: req.Type, Version: req.Version, NodeID: req.NodeID,
		CPULimit: req.CPULimit, MemoryLimitMB: req.MemoryLimitMB, StorageMB: req.StorageMB, ExternalAccess: req.ExternalAccess,
	})
	if err != nil {
		if strings.Contains(err.Error(), "no schedulable node") || strings.Contains(err.Error(), "selected node") {
			abortErr(c, http.StatusConflict, "no_node", err.Error())
			return
		}
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "database.created", "database", db.ID, map[string]any{"name": db.Name, "type": db.Type, "version": db.Version, "node_id": req.NodeID, "external_access": req.ExternalAccess})
	c.JSON(http.StatusAccepted, gin.H{"database": db})
}

func (s *Server) loadDatabase(c *gin.Context) (*store.Database, bool) {
	db, err := s.st.DatabaseByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "database")
		return nil, false
	}
	return db, true
}

// GET /api/v1/databases/:id
func (s *Server) handleGetDatabase(c *gin.Context) {
	ctx := c.Request.Context()
	db, ok := s.loadDatabase(c)
	if !ok {
		return
	}
	resp := gin.H{"database": db}
	if project, err := s.st.ProjectByID(ctx, db.ProjectID); err == nil {
		resp["project"] = project
	}
	if env, err := s.st.EnvironmentByID(ctx, db.EnvironmentID); err == nil {
		resp["environment"] = env
	}
	if db.NodeID != nil {
		if n, err := s.st.NodeByID(ctx, *db.NodeID); err == nil {
			n.Connected = s.gw.IsConnected(n.ID)
			resp["node"] = n
		}
	}
	// Internal connection info (password is never included here).
	conn := gin.H{
		"host": db.InternalHost, "port": db.InternalPort, "database": db.DBName, "username": db.Username,
		"internal": true, "uri": databaseURI(db, db.InternalHost, db.InternalPort, ""),
	}
	if db.ExternalAccess && db.ExternalPort != nil && db.NodeID != nil {
		if n, err := s.st.NodeByID(ctx, *db.NodeID); err == nil {
			conn["external_host"] = n.PublicIP
			conn["external_port"] = *db.ExternalPort
			conn["external_uri"] = databaseURI(db, n.PublicIP, *db.ExternalPort, "")
		}
	}
	resp["connection"] = conn
	backups, _ := s.st.ListBackups(ctx, 200)
	var dbBackups []store.Backup
	for _, b := range backups {
		if b.Type == "database" && b.TargetID != nil && *b.TargetID == db.ID {
			dbBackups = append(dbBackups, b)
		}
	}
	resp["backups"] = dbBackups
	c.JSON(http.StatusOK, resp)
}

func databaseURI(db *store.Database, host string, port int, password string) string {
	cred := db.Username
	if db.Type == "redis" {
		if password != "" {
			return "redis://:" + password + "@" + host + ":" + itoaServer(port)
		}
		return "redis://" + host + ":" + itoaServer(port)
	}
	if password != "" {
		cred = db.Username + ":" + password
	}
	scheme := map[string]string{"postgres": "postgresql", "mysql": "mysql", "mariadb": "mariadb", "mongo": "mongodb"}[db.Type]
	if scheme == "" {
		scheme = "tcp"
	}
	uri := scheme + "://" + cred + "@" + host + ":" + itoaServer(port) + "/" + db.DBName
	if db.Type == "mongo" {
		uri += "?authSource=admin"
	} else if db.Type == "postgres" {
		uri += "?sslmode=disable"
	}
	return uri
}

func itoaServer(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// POST /api/v1/databases/:id/credentials/reveal
func (s *Server) handleRevealDatabasePassword(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	db, ok := s.loadDatabase(c)
	if !ok {
		return
	}
	pw, err := s.box.DecryptString(db.PasswordEncrypted)
	if err != nil {
		s.internal(c, err)
		return
	}
	host := db.InternalHost
	port := db.InternalPort
	if queryBool(c, "external") && db.ExternalAccess && db.ExternalPort != nil && db.NodeID != nil {
		if n, nerr := s.st.NodeByID(c.Request.Context(), *db.NodeID); nerr == nil {
			host, port = n.PublicIP, *db.ExternalPort
		}
	}
	s.audit(c, "database.credentials_revealed", "database", db.ID, map[string]any{"external": queryBool(c, "external")})
	c.JSON(http.StatusOK, gin.H{"password": pw, "uri": databaseURI(db, host, port, pw), "username": db.Username, "host": host, "port": port, "database": db.DBName})
}

// PATCH /api/v1/databases/:id
func (s *Server) handleUpdateDatabase(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	db, ok := s.loadDatabase(c)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 64 {
		abortFieldErrors(c, map[string]string{"name": "Database name is required (max 64 characters)."})
		return
	}
	db.Name = req.Name
	updated, err := s.st.UpdateDatabase(c.Request.Context(), db)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "database.updated", "database", db.ID, map[string]any{"name": db.Name})
	s.publish(c, "databases", "database.updated", map[string]any{"database_id": db.ID})
	c.JSON(http.StatusOK, gin.H{"database": updated})
}

// DELETE /api/v1/databases/:id?delete_volume=true&confirm=<name>
func (s *Server) handleDeleteDatabase(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	db, ok := s.loadDatabase(c)
	if !ok {
		return
	}
	deleteData := queryBool(c, "delete_volume")
	if deleteData && c.Query("confirm") != db.Name {
		s.badRequest(c, "Deleting the data volume requires confirmation: pass confirm=<database name>.")
		return
	}
	p := principal(c)
	if err := s.o.DeleteDatabase(ctx, db, deleteData, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "database.deleted", "database", db.ID, map[string]any{"name": db.Name, "data_deleted": deleteData})
	c.JSON(http.StatusOK, gin.H{"ok": true, "data_deleted": deleteData})
}

// POST /api/v1/databases/:id/actions/:action
func (s *Server) handleDatabaseAction(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	db, ok := s.loadDatabase(c)
	if !ok {
		return
	}
	action := c.Param("action")
	p := principal(c)
	if err := s.o.DatabaseAction(ctx, db, action, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "database."+action, "database", db.ID, map[string]any{"name": db.Name})
	s.publish(c, "databases", "database.updated", map[string]any{"database_id": db.ID, "action": action})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/databases/:id/logs?tail=200
func (s *Server) handleDatabaseLogs(c *gin.Context) {
	ctx := c.Request.Context()
	db, ok := s.loadDatabase(c)
	if !ok {
		return
	}
	if db.NodeID == nil || db.ContainerName == "" {
		s.conflict(c, "Database has not been provisioned.")
		return
	}
	tail := queryInt(c, "tail", 200)
	if tail < 1 || tail > 2000 {
		tail = 200
	}
	raw, err := s.o.CallAgentDirect(ctx, *db.NodeID, protocol.MContainerLogs, protocol.ContainerLogsRequest{Container: db.ContainerName, Tail: tail, Timestamps: true}, 20*time.Second)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	var res protocol.ContainerLogsResponse
	_ = json.Unmarshal(raw, &res)
	c.JSON(http.StatusOK, gin.H{"container": res.Container, "lines": res.Lines})
}

// GET /api/v1/databases/:id/metrics
func (s *Server) handleDatabaseMetrics(c *gin.Context) {
	ctx := c.Request.Context()
	db, ok := s.loadDatabase(c)
	if !ok {
		return
	}
	if db.NodeID == nil || db.ContainerName == "" || !s.gw.IsConnected(*db.NodeID) {
		c.JSON(http.StatusOK, gin.H{"stats": []protocol.ContainerStat{}, "offline": true})
		return
	}
	raw, err := s.o.CallAgentDirect(ctx, *db.NodeID, protocol.MContainerStats, protocol.ContainerStatsRequest{Containers: []string{db.ContainerName}}, 30*time.Second)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	var stats []protocol.ContainerStat
	_ = json.Unmarshal(raw, &stats)
	c.JSON(http.StatusOK, gin.H{"stats": stats, "offline": false})
}
