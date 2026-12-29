package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// GET /api/v1/templates
func (s *Server) handleListTemplates(c *gin.Context) {
	exts := make([]gin.H, 0, len(ExtensionCatalog))
	for _, e := range ExtensionCatalog {
		exts = append(exts, gin.H{"key": e.Key, "name": e.Name, "category": e.Category, "description": e.Description, "per_app": e.PerApp, "node_install": e.NodeInstall, "note": e.Note, "tools": e.Tools, "paths": e.Paths, "env": e.RuntimeEnv})
	}
	c.JSON(http.StatusOK, gin.H{
		"templates": TemplateCatalog, "runtimes": RuntimeCatalog, "build_methods": BuildMethods, "extensions": exts,
		"database_types": orchestrator.DatabaseCatalog,
	})
}

// templateSecretValue generates a URL-safe random secret for template env vars.
func templateSecretValue() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// POST /api/v1/templates/:key/deploy
func (s *Server) handleDeployTemplate(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	var tpl *TemplateInfo
	for i := range TemplateCatalog {
		if TemplateCatalog[i].Key == c.Param("key") {
			tpl = &TemplateCatalog[i]
			break
		}
	}
	if tpl == nil {
		s.notFound(c, "template")
		return
	}
	var req struct {
		ProjectID     string `json:"project_id"`
		EnvironmentID string `json:"environment_id"`
		Name          string `json:"name"`
		NodeID        string `json:"node_id"`
		Deploy        bool   `json:"deploy"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = tpl.Name
	}
	if len(req.Name) > 80 {
		fields["name"] = "Name must be 80 characters or fewer."
	}
	if req.ProjectID == "" {
		fields["project_id"] = "Choose a project."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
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

	slug, err := uniqueSlug(ctx, slugify(req.Name), func(ctx context.Context, slug string) (bool, error) {
		return s.appSlugExists(ctx, project.ID, slug)
	})
	if err != nil {
		s.internal(c, err)
		return
	}

	// Templates with persistent volumes must be pinned to a node up front.
	var pinnedNode *store.Node
	if tpl.VolumeMount != "" || req.NodeID != "" {
		node, nerr := s.o.SelectNode(ctx, orchestrator.PlacementRequest{
			ManualNodeID: req.NodeID, CPUs: 0.5, MemoryMB: 512,
		})
		if nerr != nil {
			abortErr(c, http.StatusConflict, "no_node", nerr.Error())
			return
		}
		pinnedNode = node
	}

	app := &store.Application{
		ProjectID: project.ID, EnvironmentID: envID, Name: req.Name, Slug: slug, Description: tpl.Description,
		BuildMethod: tpl.BuildMethod, SourceType: tpl.SourceType, RepoBranch: "main", DockerTag: "latest",
		DockerfilePath: "Dockerfile", ComposeFile: "docker-compose.yml", Port: tpl.Port, HealthCheckPath: tpl.HealthCheckPath,
		Replicas: 1, CPULimit: 0.5, MemoryLimitMB: 512, PidsLimit: 512, RestartPolicy: "unless-stopped",
		NodeSelector: json.RawMessage(`{}`), BuildArgs: json.RawMessage(`{}`), Extensions: []string{},
	}
	if tpl.SourceType != "image" {
		app.RunAsUser = "1000:1000"
	}
	if req.NodeID != "" {
		id := req.NodeID
		app.NodeID = &id
	} else if pinnedNode != nil {
		id := pinnedNode.ID
		app.NodeID = &id
	}
	if tpl.RepoURL != "" {
		app.RepoURL = strPtr(tpl.RepoURL)
		app.RepoBranch = tpl.RepoBranch
		app.BaseDirectory = tpl.BaseDirectory
	}
	if tpl.DockerImage != "" {
		app.DockerImage = strPtr(tpl.DockerImage)
		app.DockerTag = tpl.DockerTag
	}
	if tpl.Runtime != "" {
		app.Runtime = strPtr(tpl.Runtime)
		app.RuntimeVersion = strPtr(tpl.RuntimeVersion)
	}
	if tpl.StartCommand != "" {
		app.StartCommand = strPtr(tpl.StartCommand)
	}
	created, err := s.st.CreateApplication(ctx, app)
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}

	// Default environment variables (non-secret).
	for k, v := range tpl.DefaultEnv {
		if enc, eerr := s.box.EncryptString(v); eerr == nil {
			_, _ = s.st.UpsertAppEnvVar(ctx, created.ID, k, enc, false, "runtime")
		}
	}
	// Random per-deployment secrets (for example the Lavalink server password).
	for _, key := range tpl.SecretEnv {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		val := templateSecretValue()
		if val == "" {
			continue
		}
		enc, eerr := s.box.EncryptString(val)
		if eerr != nil {
			continue
		}
		if _, verr := s.st.UpsertAppEnvVar(ctx, created.ID, key, enc, true, "runtime"); verr != nil {
			s.log.Warn("template secret env creation failed", "template", tpl.Key, "key", key, "error", verr)
		}
	}
	// Persistent volume for templates that need one.
	if tpl.VolumeMount != "" {
		vid := uuid.NewString()
		if _, verr := s.st.CreateVolume(ctx, &store.StorageVolume{
			ID: vid, NodeID: created.NodeID, Name: tpl.Name + " data", RelativePath: "volumes/" + vid, ApplicationID: &created.ID, MountPath: tpl.VolumeMount,
		}); verr != nil {
			s.log.Warn("template volume creation failed", "error", verr)
			fields["volume"] = "Application created, but the persistent volume could not be recorded: " + verr.Error()
		}
	}

	s.audit(c, "template.deployed", "application", created.ID, map[string]any{"template": tpl.Key, "name": created.Name})
	resp := gin.H{"application": created}
	if req.Deploy {
		p := principal(c)
		dep, derr := s.o.StartDeployment(ctx, created, orchestrator.DeployOptions{Trigger: "template", CreatedBy: &p.Admin.ID})
		if derr != nil {
			resp["deploy_error"] = derr.Error()
		} else {
			resp["deployment"] = dep
		}
	}
	c.JSON(http.StatusCreated, resp)
}
