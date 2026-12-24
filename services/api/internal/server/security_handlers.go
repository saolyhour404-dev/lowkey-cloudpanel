package server

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// ---------------------------------------------------------------------------
// Firewall
// ---------------------------------------------------------------------------

// GET /api/v1/firewall?node_id=
func (s *Server) handleListFirewall(c *gin.Context) {
	ctx := c.Request.Context()
	nodeID := c.Query("node_id")
	rules, err := s.st.ListFirewallRules(ctx, nodeID)
	if err != nil {
		s.internal(c, err)
		return
	}
	resp := gin.H{"rules": rules}
	if nodeID != "" {
		if node, err := s.st.NodeByID(ctx, nodeID); err == nil {
			resp["node"] = gin.H{"id": node.ID, "name": node.Name, "ssh_port": node.SSHPort, "connected": s.gw.IsConnected(node.ID)}
			if s.gw.IsConnected(node.ID) {
				if raw, serr := s.o.CallAgentDirect(ctx, node.ID, protocol.MFirewallStatus, nil, 15*time.Second); serr == nil {
					var ufw protocol.FirewallStatusResult
					if json.Unmarshal(raw, &ufw) == nil {
						if len(ufw.Raw) > 8000 {
							ufw.Raw = ufw.Raw[:8000]
						}
						resp["status"] = ufw
					}
				}
			}
		}
	}
	c.JSON(http.StatusOK, resp)
}

// POST /api/v1/firewall/rules
func (s *Server) handleCreateFirewallRule(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	var req struct {
		NodeID    string `json:"node_id"`
		Name      string `json:"name"`
		Action    string `json:"action"`
		Protocol  string `json:"protocol"`
		PortStart int    `json:"port_start"`
		PortEnd   int    `json:"port_end"`
		Source    string `json:"source"`
		Enabled   *bool  `json:"enabled"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) > 80 {
		fields["name"] = "Rule name must be 80 characters or fewer."
	}
	if req.Action != "allow" && req.Action != "deny" && req.Action != "limit" {
		fields["action"] = "Action must be allow, deny or limit."
	}
	if req.Protocol != "tcp" && req.Protocol != "udp" {
		fields["protocol"] = "Protocol must be tcp or udp."
	}
	if req.PortStart == 0 {
		req.PortStart = req.PortEnd
	}
	if req.PortEnd == 0 {
		req.PortEnd = req.PortStart
	}
	if req.PortStart < 1 || req.PortStart > 65535 || req.PortEnd < 1 || req.PortEnd > 65535 || req.PortStart > req.PortEnd {
		fields["port_start"] = "Ports must be between 1 and 65535 (start <= end)."
	}
	req.Source = strings.TrimSpace(req.Source)
	if req.Source == "" {
		req.Source = "any"
	}
	if req.Source != "any" {
		if net.ParseIP(req.Source) == nil {
			if _, _, err := net.ParseCIDR(req.Source); err != nil {
				fields["source"] = "Source must be 'any', an IP address or a CIDR range."
			}
		}
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	node, err := s.st.NodeByID(ctx, req.NodeID)
	if err != nil {
		abortFieldErrors(c, map[string]string{"node_id": "Node not found."})
		return
	}
	if req.Action != "allow" && req.PortStart <= 22 && req.PortEnd >= 22 || (req.Action != "allow" && req.PortStart <= node.SSHPort && req.PortEnd >= node.SSHPort) {
		abortFieldErrors(c, map[string]string{"port_start": "Rules that block SSH are not allowed (port 22 / node SSH port must stay reachable)."})
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	rule, err := s.st.CreateFirewallRule(ctx, &store.FirewallRule{
		NodeID: node.ID, Name: req.Name, Action: req.Action, Protocol: req.Protocol, PortStart: req.PortStart, PortEnd: req.PortEnd, Source: req.Source, Enabled: enabled,
	})
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "firewall.rule_created", "firewall_rule", rule.ID, map[string]any{"node_id": node.ID, "action": rule.Action, "protocol": rule.Protocol, "port_start": rule.PortStart, "port_end": rule.PortEnd, "source": rule.Source})
	s.publish(c, "firewall", "firewall.updated", map[string]any{"node_id": node.ID})
	c.JSON(http.StatusCreated, gin.H{"rule": rule})
}

// DELETE /api/v1/firewall/rules/:id
func (s *Server) handleDeleteFirewallRule(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	rule, err := s.st.FirewallRuleByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "firewall rule")
		return
	}
	if err := s.st.DeleteFirewallRule(c.Request.Context(), rule.ID); err != nil {
		s.storeErr(c, err, "firewall rule")
		return
	}
	s.audit(c, "firewall.rule_deleted", "firewall_rule", rule.ID, map[string]any{"node_id": rule.NodeID})
	s.publish(c, "firewall", "firewall.updated", map[string]any{"node_id": rule.NodeID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/firewall/nodes/:nodeId/apply
func (s *Server) handleApplyFirewall(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	node, err := s.st.NodeByID(ctx, c.Param("nodeId"))
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	rules, err := s.st.ListFirewallRules(ctx, node.ID)
	if err != nil {
		s.internal(c, err)
		return
	}
	extraPorts := []int{80, 443}
	// Keep the random public ports that serve applications' default access URLs
	// (http://<node ip>:<port>) open when the firewall is re-applied.
	if rows, qerr := s.st.Pool.Query(ctx, `
		SELECT DISTINCT public_port FROM applications
		WHERE node_id = $1 AND deleted_at IS NULL AND public_port IS NOT NULL AND public_port > 0`, node.ID); qerr == nil {
		for rows.Next() {
			var port int
			if rows.Scan(&port) == nil && port >= 1 && port <= 65535 {
				extraPorts = append(extraPorts, port)
			}
		}
		rows.Close()
	}
	req := protocol.FirewallApplyRequest{SSHPort: node.SSHPort, ExtraAllowPorts: extraPorts}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		req.Rules = append(req.Rules, protocol.FirewallRule{Action: r.Action, Protocol: r.Protocol, PortStart: r.PortStart, PortEnd: r.PortEnd, Source: r.Source, Enabled: true})
	}
	if _, err := s.o.CallAgentDirect(ctx, node.ID, protocol.MFirewallApply, req, 60*time.Second); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "firewall.applied", "node", node.ID, map[string]any{"rule_count": len(req.Rules)})
	s.publish(c, "firewall", "firewall.updated", map[string]any{"node_id": node.ID})
	c.JSON(http.StatusOK, gin.H{"ok": true, "applied_rules": len(req.Rules)})
}

// ---------------------------------------------------------------------------
// SSH keys
// ---------------------------------------------------------------------------

// GET /api/v1/ssh-keys
func (s *Server) handleListSSHKeys(c *gin.Context) {
	keys, err := s.st.ListSSHKeys(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	out := make([]gin.H, 0, len(keys))
	for _, k := range keys {
		out = append(out, gin.H{"id": k.ID, "name": k.Name, "public_key": k.PublicKey, "fingerprint": k.Fingerprint, "has_private_key": k.PrivateKeyEncrypted != nil, "created_at": k.CreatedAt, "updated_at": k.UpdatedAt})
	}
	c.JSON(http.StatusOK, gin.H{"ssh_keys": out})
}

// POST /api/v1/ssh-keys
func (s *Server) handleCreateSSHKey(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req struct {
		Name       string `json:"name"`
		PublicKey  string `json:"public_key"`
		PrivateKey string `json:"private_key"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.PublicKey = strings.TrimSpace(req.PublicKey)
	fields := map[string]string{}
	if req.Name == "" || len(req.Name) > 80 {
		fields["name"] = "Key name is required (max 80 characters)."
	}
	if len(req.PublicKey) == 0 || len(req.PublicKey) > 16384 {
		fields["public_key"] = "Paste an OpenSSH public key (ssh-ed25519 / ssh-rsa / ecdsa-sha2-…)."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(req.PublicKey))
	if err != nil {
		abortFieldErrors(c, map[string]string{"public_key": "Public key is not a valid OpenSSH authorized key."})
		return
	}
	fingerprint := ssh.FingerprintSHA256(pub)
	var privEnc *string
	if strings.TrimSpace(req.PrivateKey) != "" {
		if _, perr := ssh.ParseRawPrivateKey([]byte(req.PrivateKey)); perr != nil {
			if _, p2 := ssh.ParseRawPrivateKeyWithPassphrase([]byte(req.PrivateKey), nil); p2 != nil {
				abortFieldErrors(c, map[string]string{"private_key": "Private key is encrypted or not a valid OpenSSH/PEM key (unencrypted keys only)."})
				return
			}
		}
		enc, eerr := s.box.EncryptString(req.PrivateKey)
		if eerr != nil {
			s.internal(c, eerr)
			return
		}
		privEnc = &enc
	}
	key, err := s.st.CreateSSHKey(c.Request.Context(), req.Name, strings.TrimSpace(req.PublicKey), fingerprint, privEnc)
	if err != nil {
		if store.IsUniqueViolation(err) {
			s.conflict(c, "This SSH key has already been added.")
			return
		}
		s.internal(c, err)
		return
	}
	s.audit(c, "sshkey.created", "ssh_key", key.ID, map[string]any{"name": key.Name, "fingerprint": fingerprint})
	s.publish(c, "security", "security.updated", map[string]any{"resource": "ssh_key"})
	c.JSON(http.StatusCreated, gin.H{"ssh_key": gin.H{"id": key.ID, "name": key.Name, "public_key": key.PublicKey, "fingerprint": key.Fingerprint, "has_private_key": privEnc != nil, "created_at": key.CreatedAt}})
}

// DELETE /api/v1/ssh-keys/:id
func (s *Server) handleDeleteSSHKey(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	key, err := s.st.SSHKeyByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "SSH key")
		return
	}
	if err := s.st.DeleteSSHKey(c.Request.Context(), key.ID); err != nil {
		s.storeErr(c, err, "SSH key")
		return
	}
	s.audit(c, "sshkey.deleted", "ssh_key", key.ID, map[string]any{"name": key.Name, "fingerprint": key.Fingerprint})
	s.publish(c, "security", "security.updated", map[string]any{"resource": "ssh_key"})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/ssh-keys/sync  {node_id}
func (s *Server) handleSyncSSHKeys(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	var req struct {
		NodeID string `json:"node_id"`
	}
	if !bindJSON(c, &req) {
		return
	}
	node, err := s.st.NodeByID(ctx, req.NodeID)
	if err != nil {
		s.storeErr(c, err, "node")
		return
	}
	keys, err := s.st.ListSSHKeys(ctx)
	if err != nil {
		s.internal(c, err)
		return
	}
	pubKeys := make([]string, 0, len(keys))
	for _, k := range keys {
		pubKeys = append(pubKeys, k.PublicKey)
	}
	if _, err := s.o.CallAgentDirect(ctx, node.ID, protocol.MSSHKeysSync, protocol.SSHKeysSyncRequest{Keys: pubKeys}, 30*time.Second); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "sshkey.synced", "node", node.ID, map[string]any{"key_count": len(pubKeys)})
	c.JSON(http.StatusOK, gin.H{"ok": true, "synced_keys": len(pubKeys), "target_user": "lowkey"})
}

// ---------------------------------------------------------------------------
// Security events
// ---------------------------------------------------------------------------

// GET /api/v1/security/events
func (s *Server) handleSecurityEvents(c *gin.Context) {
	ctx := c.Request.Context()
	limit := queryInt(c, "limit", 50)
	offset := queryInt(c, "offset", 0)
	if limit < 1 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ` WHERE (action LIKE 'auth.%' OR action LIKE 'security.%' OR action LIKE 'node.credentials%' OR action LIKE 'firewall.%' OR action LIKE 'sshkey.%' OR action LIKE 'agent.enroll%' OR action LIKE 'ssl.%' OR action LIKE 'admin.%')`
	args := []any{}
	if q := strings.TrimSpace(c.Query("q")); q != "" {
		args = append(args, "%"+q+"%")
		where += ` AND (action ILIKE $1 OR actor_label ILIKE $1 OR ip ILIKE $1)`
	}
	var total int
	if err := s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs`+where, args...).Scan(&total); err != nil {
		s.internal(c, err)
		return
	}
	args = append(args, limit, offset)
	rows, err := s.st.Pool.Query(ctx, `
		SELECT id, ts, admin_id, actor_type, actor_label, action, resource_type, resource_id, metadata, ip, user_agent
		FROM audit_logs`+where+` ORDER BY ts DESC, id DESC LIMIT $`+itoaServer(len(args)-1)+` OFFSET $`+itoaServer(len(args)), args...)
	if err != nil {
		s.internal(c, err)
		return
	}
	defer rows.Close()
	items := []store.AuditLog{}
	for rows.Next() {
		var a store.AuditLog
		if err := rows.Scan(&a.ID, &a.TS, &a.AdminID, &a.ActorType, &a.ActorLabel, &a.Action, &a.ResourceType, &a.ResourceID, &a.Metadata, &a.IP, &a.UserAgent); err != nil {
			s.internal(c, err)
			return
		}
		items = append(items, a)
	}
	// Security posture summary.
	var failed24h, sessionsActive, admins2fa, revokedCreds, activeCreds int
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE action = 'auth.login_failed' AND ts > now() - interval '24 hours'`).Scan(&failed24h)
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE revoked_at IS NULL AND expires_at > now() AND absolute_expires_at > now()`).Scan(&sessionsActive)
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM administrators WHERE totp_enabled = true AND is_active = true`).Scan(&admins2fa)
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM node_credentials WHERE revoked_at IS NOT NULL`).Scan(&revokedCreds)
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM node_credentials WHERE revoked_at IS NULL AND cert_expires_at > now()`).Scan(&activeCreds)
	c.JSON(http.StatusOK, gin.H{
		"items": items, "total": total, "limit": limit, "offset": offset,
		"summary": gin.H{"failed_logins_24h": failed24h, "active_sessions": sessionsActive, "admins_with_2fa": admins2fa,
			"revoked_node_credentials": revokedCreds, "active_node_credentials": activeCreds, "secure_transport": s.cfg.IsHTTPS()},
	})
}

var _ = time.Now
