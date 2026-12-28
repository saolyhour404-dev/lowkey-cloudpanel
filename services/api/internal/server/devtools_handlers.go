package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// ---------------------------------------------------------------------------
// GitHub integration
// ---------------------------------------------------------------------------

func (s *Server) githubWebhookURL(c *gin.Context) string {
	return s.publicBaseURL(c) + "/api/v1/webhooks/github"
}

// GET /api/v1/integrations/github
func (s *Server) handleGetGitHubIntegration(c *gin.Context) {
	ctx := c.Request.Context()
	cfg, sec, err := s.o.GetGitHubIntegration(ctx)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"configured": false, "webhook_url": s.githubWebhookURL(c)})
		return
	}
	var installURL string
	if u, uerr := s.o.GitHubInstallURL(ctx); uerr == nil {
		installURL = u
	}
	c.JSON(http.StatusOK, gin.H{
		"configured":         true,
		"config":             gin.H{"app_id": cfg.AppID, "slug": cfg.Slug, "client_id": cfg.ClientID, "installation_id": cfg.InstallationID, "account": cfg.Account},
		"secrets_configured": gin.H{"client_secret": sec.ClientSecret != "", "private_key": sec.PrivateKey != "", "webhook_secret": sec.WebhookSecret != ""},
		"installed":          cfg.InstallationID != 0,
		"install_url":        installURL,
		"webhook_url":        s.githubWebhookURL(c),
		"callback_url":       s.publicBaseURL(c) + "/api/v1/integrations/github/callback",
	})
}

// PUT /api/v1/integrations/github
func (s *Server) handlePutGitHubIntegration(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	ctx := c.Request.Context()
	var req struct {
		AppID         int64  `json:"app_id"`
		Slug          string `json:"slug"`
		ClientID      string `json:"client_id"`
		ClientSecret  string `json:"client_secret"`
		PrivateKey    string `json:"private_key"`
		WebhookSecret string `json:"webhook_secret"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Slug = strings.TrimSpace(req.Slug)
	fields := map[string]string{}
	if req.AppID <= 0 {
		fields["app_id"] = "GitHub App ID is required."
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,98}$`).MatchString(req.Slug) {
		fields["slug"] = "Enter the GitHub App slug (lowercase letters, digits and dashes)."
	}
	if len(req.ClientID) > 128 {
		fields["client_id"] = "Client ID is too long."
	}
	existingCfg, existingSec, existingErr := s.o.GetGitHubIntegration(ctx)
	secrets := orchestrator.GitHubSecrets{ClientSecret: req.ClientSecret, PrivateKey: req.PrivateKey, WebhookSecret: req.WebhookSecret}
	if existingErr == nil && existingSec != nil && existingCfg != nil && existingCfg.AppID == req.AppID {
		if secrets.ClientSecret == "" {
			secrets.ClientSecret = existingSec.ClientSecret
		}
		if secrets.PrivateKey == "" {
			secrets.PrivateKey = existingSec.PrivateKey
		}
		if secrets.WebhookSecret == "" {
			secrets.WebhookSecret = existingSec.WebhookSecret
		}
	}
	if strings.TrimSpace(secrets.PrivateKey) == "" {
		fields["private_key"] = "The GitHub App private key (.pem) is required."
	}
	if strings.TrimSpace(secrets.WebhookSecret) == "" {
		fields["webhook_secret"] = "A webhook secret is required to verify push events."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	cfg := orchestrator.GitHubConfig{AppID: req.AppID, Slug: req.Slug, ClientID: req.ClientID}
	if existingErr == nil && existingCfg != nil && existingCfg.AppID == req.AppID {
		cfg.InstallationID = existingCfg.InstallationID
		cfg.Account = existingCfg.Account
	}
	if err := s.o.SaveGitHubIntegration(ctx, cfg, secrets); err != nil {
		abortFieldErrors(c, map[string]string{"private_key": err.Error()})
		return
	}
	s.audit(c, "integration.github_configured", "integration", "github", map[string]any{"app_id": req.AppID, "slug": req.Slug})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// DELETE /api/v1/integrations/github
func (s *Server) handleDeleteGitHubIntegration(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	if err := s.st.DeleteIntegration(c.Request.Context(), "github"); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "integration.github_removed", "integration", "github", nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/integrations/github/install-url
func (s *Server) handleGitHubInstallURL(c *gin.Context) {
	u, err := s.o.GitHubInstallURL(c.Request.Context())
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": u})
}

// GET /api/v1/integrations/github/callback
func (s *Server) handleGitHubCallback(c *gin.Context) {
	redirect := func(query string) {
		c.Redirect(http.StatusFound, s.publicBaseURL(c)+"/github?"+query)
	}
	if !s.o.VerifyGitHubState(c.Query("state")) {
		redirect("error=" + url.QueryEscape("Invalid or expired installation state. Start the installation again."))
		return
	}
	var installationID int64
	if _, err := fmtSscan(c.Query("installation_id"), &installationID); err != nil || installationID <= 0 {
		redirect("error=" + url.QueryEscape("GitHub did not return an installation ID."))
		return
	}
	cfg, err := s.o.CompleteGitHubInstallation(c.Request.Context(), installationID)
	if err != nil {
		redirect("error=" + url.QueryEscape(err.Error()))
		return
	}
	_ = s.st.InsertAudit(c.Request.Context(), &store.AuditLog{ActorType: "admin", ActorLabel: "github-callback", Action: "integration.github_installed", ResourceType: "integration", ResourceID: "github", Metadata: json.RawMessage(`{"installation_id":` + itoa64(installationID) + `}`)})
	redirect("installed=1&account=" + url.QueryEscape(cfg.Account))
}

func fmtSscan(s string, out *int64) (int, error) {
	var n int64
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int64(ch-'0')
	}
	*out = n
	return 1, nil
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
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

// GET /api/v1/integrations/github/repos
func (s *Server) handleGitHubRepos(c *gin.Context) {
	repos, err := s.o.GitHubListRepos(c.Request.Context())
	if err != nil {
		s.agentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"repos": repos})
}

// GET /api/v1/integrations/github/repos/:owner/:repo/branches
func (s *Server) handleGitHubBranches(c *gin.Context) {
	branches, err := s.o.GitHubListBranches(c.Request.Context(), c.Param("owner"), c.Param("repo"))
	if err != nil {
		s.agentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"branches": branches})
}

// POST /api/v1/webhooks/github — public, verified by HMAC signature.
func (s *Server) handleGitHubWebhook(c *gin.Context) {
	ctx := c.Request.Context()
	secret, err := s.o.GitHubWebhookSecret(ctx)
	if err != nil || secret == "" {
		abortErr(c, http.StatusNotFound, "not_configured", "GitHub integration is not configured.")
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 5<<20))
	if err != nil {
		s.badRequest(c, "Could not read request body.")
		return
	}
	if !orchestrator.VerifyGitHubSignature(secret, body, c.GetHeader("X-Hub-Signature-256")) {
		s.auditSystem(ctx, "webhook.github_invalid_signature", "integration", "github", "system", "github-webhook", map[string]any{"ip": c.ClientIP()})
		abortErr(c, http.StatusUnauthorized, "invalid_signature", "Webhook signature verification failed.")
		return
	}
	event := c.GetHeader("X-GitHub-Event")
	switch event {
	case "ping":
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "pong"})
	case "push":
		var push orchestrator.GitHubPushEvent
		if err := json.Unmarshal(body, &push); err != nil {
			s.badRequest(c, "Invalid push payload.")
			return
		}
		started, ids := s.o.TriggerGitHubPushDeploy(ctx, push)
		s.auditSystem(ctx, "webhook.github_push", "integration", "github", "system", "github-webhook", map[string]any{"repo": push.Repository.FullName, "ref": push.Ref, "deployments_started": started})
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "deployments_started": started, "applications": ids})
	default:
		c.JSON(http.StatusAccepted, gin.H{"ok": true, "ignored": event})
	}
}

// ---------------------------------------------------------------------------
// Registries
// ---------------------------------------------------------------------------

var registryURLRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,251})?(:\d{1,5})?$`)

// GET /api/v1/registries
func (s *Server) handleListRegistries(c *gin.Context) {
	regs, err := s.st.ListRegistries(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	out := make([]gin.H, 0, len(regs))
	for _, r := range regs {
		out = append(out, gin.H{"id": r.ID, "name": r.Name, "url": r.URL, "username": r.Username, "has_password": r.PasswordEncrypted != "", "created_at": r.CreatedAt, "updated_at": r.UpdatedAt})
	}
	c.JSON(http.StatusOK, gin.H{"registries": out})
}

// POST /api/v1/registries
func (s *Server) handleCreateRegistry(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req struct {
		Name     string `json:"name"`
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.URL = strings.TrimSpace(req.URL)
	req.Username = strings.TrimSpace(req.Username)
	fields := map[string]string{}
	if req.Name == "" || len(req.Name) > 80 {
		fields["name"] = "Registry name is required."
	}
	if !registryURLRe.MatchString(req.URL) || strings.Contains(req.URL, "..") {
		fields["url"] = "Enter the registry host, e.g. ghcr.io, docker.io or registry.example.com:5000 (no scheme or path)."
	}
	if req.Username == "" || len(req.Username) > 200 {
		fields["username"] = "Username is required."
	}
	if req.Password == "" || len(req.Password) > 1000 {
		fields["password"] = "Password or access token is required."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	enc, err := s.box.EncryptString(req.Password)
	if err != nil {
		s.internal(c, err)
		return
	}
	reg, err := s.st.CreateRegistry(c.Request.Context(), req.Name, req.URL, req.Username, enc)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "registry.created", "registry", reg.ID, map[string]any{"name": reg.Name, "url": reg.URL})
	s.publish(c, "registries", "registry.updated", map[string]any{"registry_id": reg.ID})
	c.JSON(http.StatusCreated, gin.H{"registry": gin.H{"id": reg.ID, "name": reg.Name, "url": reg.URL, "username": reg.Username, "has_password": true, "created_at": reg.CreatedAt}})
}

// PATCH /api/v1/registries/:id
func (s *Server) handleUpdateRegistry(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	reg, err := s.st.RegistryByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "registry")
		return
	}
	var req struct {
		Name     string `json:"name"`
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	if strings.TrimSpace(req.Name) == "" || len(req.Name) > 80 {
		fields["name"] = "Registry name is required."
	}
	if !registryURLRe.MatchString(strings.TrimSpace(req.URL)) {
		fields["url"] = "Enter a valid registry host."
	}
	if strings.TrimSpace(req.Username) == "" {
		fields["username"] = "Username is required."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	enc := reg.PasswordEncrypted
	if req.Password != "" {
		enc, err = s.box.EncryptString(req.Password)
		if err != nil {
			s.internal(c, err)
			return
		}
	}
	updated, err := s.st.UpdateRegistry(c.Request.Context(), reg.ID, strings.TrimSpace(req.Name), strings.TrimSpace(req.URL), strings.TrimSpace(req.Username), enc)
	if err != nil {
		s.storeErr(c, err, "registry")
		return
	}
	s.audit(c, "registry.updated", "registry", reg.ID, map[string]any{"name": updated.Name})
	s.publish(c, "registries", "registry.updated", map[string]any{"registry_id": reg.ID})
	c.JSON(http.StatusOK, gin.H{"registry": gin.H{"id": updated.ID, "name": updated.Name, "url": updated.URL, "username": updated.Username, "has_password": updated.PasswordEncrypted != ""}})
}

// DELETE /api/v1/registries/:id
func (s *Server) handleDeleteRegistry(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	reg, err := s.st.RegistryByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "registry")
		return
	}
	if err := s.st.DeleteRegistry(c.Request.Context(), reg.ID); err != nil {
		s.storeErr(c, err, "registry")
		return
	}
	s.audit(c, "registry.deleted", "registry", reg.ID, map[string]any{"name": reg.Name})
	s.publish(c, "registries", "registry.deleted", map[string]any{"registry_id": reg.ID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/registries/:id/test — checks registry reachability with the stored credentials.
func (s *Server) handleTestRegistry(c *gin.Context) {
	reg, err := s.st.RegistryByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "registry")
		return
	}
	pw, _ := s.box.DecryptString(reg.PasswordEncrypted)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+reg.URL+"/v2/", nil)
	if reg.Username != "" {
		req.SetBasicAuth(reg.Username, pw)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"reachable": false, "message": "Registry could not be reached: " + err.Error()})
		return
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	msg := "Registry responded with HTTP " + itoaServer(resp.StatusCode) + "."
	reachable := resp.StatusCode == 200 || resp.StatusCode == 401
	if resp.StatusCode == 401 {
		msg = "Registry is reachable and requires authentication (credentials are sent when pulling on nodes)."
	} else if resp.StatusCode == 200 {
		msg = "Registry is reachable and accepted the credentials."
	}
	c.JSON(http.StatusOK, gin.H{"reachable": reachable, "status_code": resp.StatusCode, "message": msg})
}

// ---------------------------------------------------------------------------
// Extensions
// ---------------------------------------------------------------------------

// GET /api/v1/extensions
func (s *Server) handleListExtensions(c *gin.Context) {
	ctx := c.Request.Context()
	installed, _ := s.st.ListNodeExtensions(ctx, "")
	nodes, _ := s.st.ListNodes(ctx)
	nodeList := make([]gin.H, 0, len(nodes))
	for _, n := range nodes {
		nodeList = append(nodeList, gin.H{"id": n.ID, "name": n.Name, "status": n.Status, "connected": s.gw.IsConnected(n.ID)})
	}
	catalog := make([]gin.H, 0, len(ExtensionCatalog))
	for _, e := range ExtensionCatalog {
		catalog = append(catalog, gin.H{
			"key": e.Key, "name": e.Name, "category": e.Category, "description": e.Description, "per_app": e.PerApp,
			"node_install": e.NodeInstall, "note": e.Note, "tools": e.Tools, "paths": e.Paths, "env": e.RuntimeEnv,
		})
	}
	c.JSON(http.StatusOK, gin.H{"catalog": catalog, "installed": installed, "nodes": nodeList})
}

// POST /api/v1/extensions/install  {node_id, key}
func (s *Server) handleInstallExtension(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	var req struct {
		NodeID string `json:"node_id"`
		Key    string `json:"key"`
	}
	if !bindJSON(c, &req) {
		return
	}
	ext, ok := ExtensionByKey(req.Key)
	if !ok {
		abortFieldErrors(c, map[string]string{"key": "Unknown extension."})
		return
	}
	if !ext.NodeInstall {
		abortFieldErrors(c, map[string]string{"key": "This extension is only available inside application runtime images; select it on an application instead."})
		return
	}
	node, err := s.st.NodeByID(ctx, req.NodeID)
	if err != nil {
		abortFieldErrors(c, map[string]string{"node_id": "Node not found."})
		return
	}
	raw, callErr := s.o.CallAgentDirect(ctx, node.ID, protocol.MExtensionInstall, protocol.ExtensionInstallRequest{Key: ext.Key}, 15*time.Minute)
	if callErr != nil {
		msg := callErr.Error()
		_ = s.st.UpsertNodeExtension(ctx, node.ID, ext.Key, "failed", nil, &msg)
		s.agentErr(c, callErr)
		return
	}
	var res protocol.ExtensionStatus
	_ = json.Unmarshal(raw, &res)
	_ = s.st.UpsertNodeExtension(ctx, node.ID, ext.Key, "installed", strPtr(res.Version), nil)
	s.audit(c, "extension.installed", "node", node.ID, map[string]any{"extension": ext.Key})
	s.publish(c, "extensions", "extensions.updated", map[string]any{"node_id": node.ID, "extension": ext.Key})
	c.JSON(http.StatusOK, gin.H{"ok": true, "extension": ext.Key, "node_id": node.ID, "status": res, "note": ext.Note})
}

// ---------------------------------------------------------------------------
// Outgoing webhooks
// ---------------------------------------------------------------------------

var outgoingEvents = map[string]bool{
	"*": true, "deployment.succeeded": true, "deployment.failed": true, "backup.succeeded": true, "backup.failed": true,
	"restore.succeeded": true, "restore.failed": true, "cron.succeeded": true, "cron.failed": true, "alert.triggered": true, "alert.resolved": true,
}

func validateWebhookEvents(events []string) ([]string, string) {
	if len(events) == 0 {
		return []string{}, ""
	}
	seen := map[string]bool{}
	out := []string{}
	for _, e := range events {
		e = strings.TrimSpace(e)
		if !outgoingEvents[e] {
			return nil, "Unknown webhook event: " + e
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out, ""
}

func randomSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "whsec_" + hex.EncodeToString(b)
}

// GET /api/v1/webhooks
func (s *Server) handleListWebhooks(c *gin.Context) {
	hooks, err := s.st.ListWebhooks(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	out := make([]gin.H, 0, len(hooks))
	for _, h := range hooks {
		out = append(out, gin.H{"id": h.ID, "name": h.Name, "url": h.URL, "events": h.Events, "enabled": h.Enabled, "has_secret": h.SecretEncrypted != "",
			"last_triggered_at": h.LastTriggeredAt, "last_status": h.LastStatus, "created_at": h.CreatedAt})
	}
	c.JSON(http.StatusOK, gin.H{"webhooks": out})
}

// POST /api/v1/webhooks
func (s *Server) handleCreateWebhook(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	ctx := c.Request.Context()
	var req struct {
		Name    string   `json:"name"`
		URL     string   `json:"url"`
		Secret  string   `json:"secret"`
		Events  []string `json:"events"`
		Enabled *bool    `json:"enabled"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	req.URL = strings.TrimSpace(req.URL)
	if req.Name == "" || len(req.Name) > 80 {
		fields["name"] = "Name is required (max 80 characters)."
	}
	if err := orchestrator.ValidateOutboundURL(ctx, req.URL, s.o.GetSettings(ctx).AllowPrivateWebhooks); err != nil {
		fields["url"] = err.Error()
	}
	events, evErr := validateWebhookEvents(req.Events)
	if evErr != "" {
		fields["events"] = evErr
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	secret := strings.TrimSpace(req.Secret)
	generated := false
	if secret == "" {
		secret = randomSecret()
		generated = true
	}
	if len(secret) > 256 {
		abortFieldErrors(c, map[string]string{"secret": "Secret is too long (max 256 characters)."})
		return
	}
	enc, err := s.box.EncryptString(secret)
	if err != nil {
		s.internal(c, err)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	hook, err := s.st.CreateWebhook(ctx, &store.Webhook{Name: req.Name, URL: req.URL, SecretEncrypted: enc, Events: events, Enabled: enabled})
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "webhook.created", "webhook", hook.ID, map[string]any{"name": hook.Name, "url": hook.URL, "events": events})
	resp := gin.H{"webhook": gin.H{"id": hook.ID, "name": hook.Name, "url": hook.URL, "events": hook.Events, "enabled": hook.Enabled, "created_at": hook.CreatedAt}}
	if generated {
		resp["secret"] = secret
		resp["secret_note"] = "Store this signing secret now; it is only shown once."
	}
	c.JSON(http.StatusCreated, resp)
}

// PATCH /api/v1/webhooks/:id
func (s *Server) handleUpdateWebhook(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	ctx := c.Request.Context()
	hook, err := s.st.WebhookByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "webhook")
		return
	}
	var req struct {
		Name    string   `json:"name"`
		URL     string   `json:"url"`
		Events  []string `json:"events"`
		Enabled *bool    `json:"enabled"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	if strings.TrimSpace(req.Name) == "" || len(req.Name) > 80 {
		fields["name"] = "Name is required (max 80 characters)."
	}
	if err := orchestrator.ValidateOutboundURL(ctx, strings.TrimSpace(req.URL), s.o.GetSettings(ctx).AllowPrivateWebhooks); err != nil {
		fields["url"] = err.Error()
	}
	events, evErr := validateWebhookEvents(req.Events)
	if evErr != "" {
		fields["events"] = evErr
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	hook.Name, hook.URL, hook.Events = strings.TrimSpace(req.Name), strings.TrimSpace(req.URL), events
	if req.Enabled != nil {
		hook.Enabled = *req.Enabled
	}
	updated, err := s.st.UpdateWebhook(ctx, hook)
	if err != nil {
		s.storeErr(c, err, "webhook")
		return
	}
	s.audit(c, "webhook.updated", "webhook", hook.ID, map[string]any{"name": hook.Name})
	c.JSON(http.StatusOK, gin.H{"webhook": gin.H{"id": updated.ID, "name": updated.Name, "url": updated.URL, "events": updated.Events, "enabled": updated.Enabled}})
}

// DELETE /api/v1/webhooks/:id
func (s *Server) handleDeleteWebhook(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	hook, err := s.st.WebhookByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "webhook")
		return
	}
	if err := s.st.DeleteWebhook(c.Request.Context(), hook.ID); err != nil {
		s.storeErr(c, err, "webhook")
		return
	}
	s.audit(c, "webhook.deleted", "webhook", hook.ID, map[string]any{"name": hook.Name})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/webhooks/:id/test
func (s *Server) handleTestWebhook(c *gin.Context) {
	if !s.require(c, authz.PermAdmin) {
		return
	}
	hook, err := s.st.WebhookByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "webhook")
		return
	}
	if err := s.o.SendTestWebhook(c.Request.Context(), hook); err != nil {
		abortErr(c, http.StatusBadGateway, "delivery_failed", "Test delivery failed: "+err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/webhooks/deliveries
func (s *Server) handleWebhookDeliveries(c *gin.Context) {
	items, err := s.st.ListWebhookDeliveries(c.Request.Context(), c.Query("webhook_id"), queryInt(c, "limit", 50))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"deliveries": items})
}

// ---------------------------------------------------------------------------
// File manager
// ---------------------------------------------------------------------------

// GET /api/v1/files/volumes
func (s *Server) handleFileVolumes(c *gin.Context) {
	vols, err := s.st.ListVolumes(c.Request.Context(), c.Query("node_id"), "")
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"volumes": vols})
}

// GET /api/v1/files/list?volume_id=&path=
func (s *Server) handleFileList(c *gin.Context) {
	volID := c.Query("volume_id")
	if volID == "" {
		s.badRequest(c, "volume_id is required.")
		return
	}
	res, err := s.o.ListFiles(c.Request.Context(), volID, c.Query("path"), nil)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// GET /api/v1/files/read?volume_id=&path=
func (s *Server) handleFileRead(c *gin.Context) {
	res, err := s.o.ReadFile(c.Request.Context(), c.Query("volume_id"), c.Query("path"), nil)
	if err != nil {
		s.agentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

// PUT /api/v1/files/write
func (s *Server) handleFileWrite(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		VolumeID string `json:"volume_id"`
		Path     string `json:"path"`
		Content  string `json:"content"`
		Append   bool   `json:"append"`
	}
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	if err := s.o.WriteFile(c.Request.Context(), req.VolumeID, req.Path, req.Content, req.Append, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "file.written", "volume", req.VolumeID, map[string]any{"path": req.Path})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/files/mkdir
func (s *Server) handleFileMkdir(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		VolumeID string `json:"volume_id"`
		Path     string `json:"path"`
	}
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	if err := s.o.Mkdir(c.Request.Context(), req.VolumeID, req.Path, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "file.directory_created", "volume", req.VolumeID, map[string]any{"path": req.Path})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/files/rename
func (s *Server) handleFileRename(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		VolumeID string `json:"volume_id"`
		From     string `json:"from"`
		To       string `json:"to"`
	}
	if !bindJSON(c, &req) {
		return
	}
	p := principal(c)
	if err := s.o.RenameFile(c.Request.Context(), req.VolumeID, req.From, req.To, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "file.renamed", "volume", req.VolumeID, map[string]any{"from": req.From, "to": req.To})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// DELETE /api/v1/files?volume_id=&path=&recursive=
func (s *Server) handleFileDelete(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	volID, target := c.Query("volume_id"), c.Query("path")
	p := principal(c)
	if err := s.o.DeletePath(c.Request.Context(), volID, target, queryBool(c, "recursive"), &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "file.deleted", "volume", volID, map[string]any{"path": target})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/files/chmod
func (s *Server) handleFileChmod(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	var req struct {
		VolumeID string `json:"volume_id"`
		Path     string `json:"path"`
		Mode     string `json:"mode"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if !regexp.MustCompile(`^0?[0-7]{3,4}$`).MatchString(req.Mode) {
		abortFieldErrors(c, map[string]string{"mode": "Mode must be an octal permission such as 0644 or 755."})
		return
	}
	p := principal(c)
	if err := s.o.Chmod(c.Request.Context(), req.VolumeID, req.Path, req.Mode, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "file.chmod", "volume", req.VolumeID, map[string]any{"path": req.Path, "mode": req.Mode})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
