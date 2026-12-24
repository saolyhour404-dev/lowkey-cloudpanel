package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/orchestrator"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

var (
	envKeyRe         = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	branchRe         = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,120}$`)
	userRe           = regexp.MustCompile(`^\d{1,7}(:\d{1,7})?$`)
	runtimeVersionRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	dockerImageRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:@-]{0,254}$`)
	dockerTagRe      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	relPathRe        = regexp.MustCompile(`^[A-Za-z0-9._/-]*$`)
	mountPathRe      = regexp.MustCompile(`^/[A-Za-z0-9._/-]{0,199}$`)
	labelKeyRe       = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,63}$`)
	labelValueRe     = regexp.MustCompile(`^[A-Za-z0-9._-]{0,63}$`)
)

func validRelativePath(p string) bool {
	if p == "" {
		return true
	}
	if len(p) > 200 || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "-") || !relPathRe.MatchString(p) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func validRepoURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(raw) > 500 {
		return false
	}
	if u.User != nil {
		return false
	}
	return true
}

func validCommand(s string) bool {
	if len(s) > 2000 {
		return false
	}
	return !strings.ContainsAny(s, "\r\n\x00")
}

type applicationRequest struct {
	ProjectID          string            `json:"project_id"`
	EnvironmentID      string            `json:"environment_id"`
	Name               string            `json:"name"`
	Description        string            `json:"description"`
	NodeID             string            `json:"node_id"`
	NodeSelector       map[string]string `json:"node_selector"`
	LocationPreference string            `json:"location_preference"`
	BuildMethod        string            `json:"build_method"`
	SourceType         string            `json:"source_type"`
	RepoURL            string            `json:"repo_url"`
	RepoBranch         string            `json:"repo_branch"`
	GitHubRepo         string            `json:"github_repo"`
	DockerImage        string            `json:"docker_image"`
	DockerTag          string            `json:"docker_tag"`
	DockerfilePath     string            `json:"dockerfile_path"`
	BaseDirectory      string            `json:"base_directory"`
	BuildCommand       string            `json:"build_command"`
	StartCommand       string            `json:"start_command"`
	InstallCommand     string            `json:"install_command"`
	PublishDirectory   string            `json:"publish_directory"`
	Runtime            string            `json:"runtime"`
	RuntimeVersion     string            `json:"runtime_version"`
	Port               int               `json:"port"`
	HealthCheckPath    string            `json:"health_check_path"`
	Replicas           int               `json:"replicas"`
	CPULimit           float64           `json:"cpu_limit"`
	MemoryLimitMB      int               `json:"memory_limit_mb"`
	PidsLimit          int               `json:"pids_limit"`
	RunAsUser          string            `json:"run_as_user"`
	RestartPolicy      string            `json:"restart_policy"`
	AutoDeploy         bool              `json:"auto_deploy"`
	ComposeFile        string            `json:"compose_file"`
	ComposeContent     string            `json:"compose_content"`
	BuildArgs          map[string]string `json:"build_args"`
	Extensions         []string          `json:"extensions"`
	RegistryID         string            `json:"registry_id"`
}

// applyApplicationDefaults fills omitted numeric/string fields before validation.
func applyApplicationDefaults(req *applicationRequest) {
	if req.BuildMethod == "" {
		req.BuildMethod = "auto"
	}
	if req.Port == 0 {
		req.Port = 3000
	}
	if req.Replicas == 0 {
		req.Replicas = 1
	}
	if req.CPULimit == 0 {
		req.CPULimit = 0.5
	}
	if req.MemoryLimitMB == 0 {
		req.MemoryLimitMB = 512
	}
	if req.PidsLimit == 0 {
		req.PidsLimit = 512
	}
	if req.DockerfilePath == "" {
		req.DockerfilePath = "Dockerfile"
	}
	if req.RepoBranch == "" {
		req.RepoBranch = "main"
	}
	if req.DockerTag == "" {
		req.DockerTag = "latest"
	}
	if req.ComposeFile == "" {
		req.ComposeFile = "docker-compose.yml"
	}
}

func validateApplicationRequest(req *applicationRequest) map[string]string {
	f := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		f["name"] = "Name is required (max 80 characters)."
	}
	if len(req.Description) > 500 {
		f["description"] = "Description is too long (max 500 characters)."
	}
	switch req.SourceType {
	case "git", "compose":
		if !validRepoURL(req.RepoURL) {
			f["repo_url"] = "Enter a valid HTTPS Git repository URL (credentials in URLs are not allowed)."
		}
		if req.RepoBranch == "" {
			req.RepoBranch = "main"
		}
		if !branchRe.MatchString(req.RepoBranch) || strings.HasPrefix(req.RepoBranch, "-") || strings.Contains(req.RepoBranch, "..") {
			f["repo_branch"] = "Branch name contains invalid characters."
		}
	case "image":
		if !dockerImageRe.MatchString(req.DockerImage) {
			f["docker_image"] = "Enter a valid image reference, e.g. nginx or ghcr.io/owner/app (lowercase)."
		}
		if req.DockerTag == "" {
			req.DockerTag = "latest"
		}
		if !dockerTagRe.MatchString(req.DockerTag) {
			f["docker_tag"] = "Invalid image tag."
		}
		req.BuildMethod = "image"
	case "upload", "cli", "template":
		// no repository required
	default:
		f["source_type"] = "Choose a source: git, image, compose, upload or cli."
	}
	if req.SourceType == "compose" {
		req.BuildMethod = "compose"
	} else {
		switch req.BuildMethod {
		case "", "auto":
			req.BuildMethod = "auto"
		case "dockerfile", "railpack", "nixpacks", "buildpack":
		case "image":
			if req.SourceType != "image" {
				f["build_method"] = "The image build method requires the image source."
			}
		case "compose":
			f["build_method"] = "The compose build method requires the compose source."
		default:
			f["build_method"] = "Unsupported build method."
		}
	}
	if req.SourceType == "git" && req.BuildMethod == "compose" {
		f["build_method"] = "Use the Docker Compose source type for compose deployments."
	}
	if !validRelativePath(req.DockerfilePath) {
		f["dockerfile_path"] = "Dockerfile path must be a relative path inside the repository."
	}
	if !validRelativePath(req.BaseDirectory) {
		f["base_directory"] = "Base directory must be a relative path inside the repository."
	}
	if !validRelativePath(req.ComposeFile) {
		f["compose_file"] = "Compose file must be a relative path inside the repository."
	}
	if !validCommand(req.BuildCommand) {
		f["build_command"] = "Build command is invalid (max 2000 characters, single line)."
	}
	if !validCommand(req.StartCommand) {
		f["start_command"] = "Start command is invalid (max 2000 characters, single line)."
	}
	if !validCommand(req.InstallCommand) {
		f["install_command"] = "Install command is invalid (max 2000 characters, single line)."
	}
	if !validRelativePath(req.PublishDirectory) {
		f["publish_directory"] = "Publish directory must be a relative path."
	}
	if req.Runtime != "" && !IsValidRuntime(req.Runtime) {
		f["runtime"] = "Unsupported runtime."
	}
	if req.RuntimeVersion != "" && !runtimeVersionRe.MatchString(req.RuntimeVersion) {
		f["runtime_version"] = "Runtime version contains invalid characters."
	}
	if req.Port < 1 || req.Port > 65535 {
		f["port"] = "Port must be between 1 and 65535."
	}
	if req.HealthCheckPath == "" {
		req.HealthCheckPath = "/"
	}
	if !strings.HasPrefix(req.HealthCheckPath, "/") || len(req.HealthCheckPath) > 200 || strings.ContainsAny(req.HealthCheckPath, " \r\n") {
		f["health_check_path"] = "Health check path must start with '/'."
	}
	if req.Replicas < 1 || req.Replicas > 20 {
		f["replicas"] = "Replicas must be between 1 and 20."
	}
	if req.CPULimit < 0.05 || req.CPULimit > 64 {
		f["cpu_limit"] = "CPU limit must be between 0.05 and 64 cores."
	}
	if req.MemoryLimitMB < 32 || req.MemoryLimitMB > 262144 {
		f["memory_limit_mb"] = "Memory limit must be between 32 MB and 262144 MB."
	}
	if req.PidsLimit < 16 || req.PidsLimit > 65536 {
		f["pids_limit"] = "PIDs limit must be between 16 and 65536."
	}
	if req.RunAsUser == "" && req.SourceType != "image" {
		// Built applications run as a non-root user by default. Prebuilt images keep
		// the user defined by the image unless an override is provided explicitly.
		req.RunAsUser = "1000:1000"
	}
	if req.RunAsUser != "" && !userRe.MatchString(req.RunAsUser) {
		f["run_as_user"] = "Run as user must be UID or UID:GID (numeric)."
	}
	switch req.RestartPolicy {
	case "":
		req.RestartPolicy = "unless-stopped"
	case "no", "always", "on-failure", "unless-stopped":
	default:
		f["restart_policy"] = "Invalid restart policy."
	}
	if len(req.NodeSelector) > 10 {
		f["node_selector"] = "Too many node selector labels (max 10)."
	}
	for k, v := range req.NodeSelector {
		if !labelKeyRe.MatchString(k) || !labelValueRe.MatchString(v) {
			f["node_selector"] = "Node selector labels contain invalid characters."
			break
		}
	}
	if len(req.BuildArgs) > 50 {
		f["build_args"] = "Too many build arguments (max 50)."
	}
	for k, v := range req.BuildArgs {
		if !envKeyRe.MatchString(k) || len(v) > 8192 || strings.ContainsRune(v, 0) {
			f["build_args"] = "Build arguments contain invalid keys or values."
			break
		}
	}
	for _, ext := range req.Extensions {
		if _, ok := ExtensionByKey(ext); !ok {
			f["extensions"] = "Unknown extension: " + ext
			break
		}
	}
	if len(req.ComposeContent) > 200_000 {
		f["compose_content"] = "Compose content is too large."
	}
	if len(req.ComposeFile) == 0 {
		req.ComposeFile = "docker-compose.yml"
	}
	if req.GitHubRepo != "" && !regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`).MatchString(req.GitHubRepo) {
		f["github_repo"] = "GitHub repository must be in owner/name format."
	}
	return f
}

func applyApplicationRequest(app *store.Application, req *applicationRequest) {
	app.Name = req.Name
	app.Description = strings.TrimSpace(req.Description)
	app.NodeID = nil
	if req.NodeID != "" {
		id := req.NodeID
		app.NodeID = &id
	}
	if b, err := json.Marshal(req.NodeSelector); err == nil && len(req.NodeSelector) > 0 {
		app.NodeSelector = b
	} else {
		app.NodeSelector = json.RawMessage(`{}`)
	}
	app.LocationPreference = strings.TrimSpace(req.LocationPreference)
	app.BuildMethod = req.BuildMethod
	app.SourceType = req.SourceType
	app.RepoURL = strPtr(req.RepoURL)
	app.RepoBranch = req.RepoBranch
	app.GitHubRepo = strPtr(req.GitHubRepo)
	app.DockerImage = strPtr(req.DockerImage)
	app.DockerTag = req.DockerTag
	app.DockerfilePath = req.DockerfilePath
	app.BaseDirectory = req.BaseDirectory
	app.BuildCommand = strPtr(req.BuildCommand)
	app.StartCommand = strPtr(req.StartCommand)
	app.InstallCommand = strPtr(req.InstallCommand)
	app.PublishDirectory = strPtr(req.PublishDirectory)
	app.Runtime = strPtr(req.Runtime)
	app.RuntimeVersion = strPtr(req.RuntimeVersion)
	app.Port = req.Port
	app.HealthCheckPath = req.HealthCheckPath
	app.Replicas = req.Replicas
	app.CPULimit = req.CPULimit
	app.MemoryLimitMB = req.MemoryLimitMB
	app.PidsLimit = req.PidsLimit
	app.RunAsUser = req.RunAsUser
	app.RestartPolicy = req.RestartPolicy
	app.AutoDeploy = req.AutoDeploy
	app.ComposeFile = req.ComposeFile
	app.ComposeContent = strPtr(req.ComposeContent)
	if b, err := json.Marshal(req.BuildArgs); err == nil && len(req.BuildArgs) > 0 {
		app.BuildArgs = b
	} else {
		app.BuildArgs = json.RawMessage(`{}`)
	}
	if req.Extensions == nil {
		req.Extensions = []string{}
	}
	app.Extensions = req.Extensions
	app.RegistryID = nil
	if req.RegistryID != "" {
		id := req.RegistryID
		app.RegistryID = &id
	}
}

func strPtr(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// GET /api/v1/applications
func (s *Server) handleListApplications(c *gin.Context) {
	items, err := s.st.ListApplications(c.Request.Context(), store.AppFilter{
		ProjectID: c.Query("project_id"), NodeID: c.Query("node_id"), Status: c.Query("status"), Search: c.Query("q"),
	})
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"applications": items})
}

// POST /api/v1/applications
func (s *Server) handleCreateApplication(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req applicationRequest
	if !bindJSON(c, &req) {
		return
	}
	applyApplicationDefaults(&req)
	fields := validateApplicationRequest(&req)
	if req.ProjectID == "" {
		fields["project_id"] = "Choose a project."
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
	} else {
		env, eerr := s.st.EnvironmentByID(ctx, envID)
		if eerr != nil || env.ProjectID != project.ID {
			abortFieldErrors(c, map[string]string{"environment_id": "Environment does not belong to the selected project."})
			return
		}
	}
	if req.NodeID != "" {
		if _, nerr := s.st.NodeByID(ctx, req.NodeID); nerr != nil {
			abortFieldErrors(c, map[string]string{"node_id": "Selected node not found."})
			return
		}
	}
	if req.RegistryID != "" {
		if _, rerr := s.st.RegistryByID(ctx, req.RegistryID); rerr != nil {
			abortFieldErrors(c, map[string]string{"registry_id": "Selected registry not found."})
			return
		}
	}
	slug, err := uniqueSlug(ctx, slugify(req.Name), func(ctx context.Context, slug string) (bool, error) {
		return s.appSlugExists(ctx, project.ID, slug)
	})
	if err != nil {
		s.internal(c, err)
		return
	}
	app := &store.Application{ProjectID: project.ID, EnvironmentID: envID, Slug: slug, Status: "created"}
	if req.BuildMethod == "" {
		req.BuildMethod = "auto"
	}
	applyApplicationRequest(app, &req)
	created, err := s.st.CreateApplication(ctx, app)
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	s.audit(c, "application.created", "application", created.ID, map[string]any{"name": created.Name, "project_id": project.ID, "node_id": req.NodeID})
	s.publish(c, "applications", "application.created", map[string]any{"application_id": created.ID})
	c.JSON(http.StatusCreated, gin.H{"application": created})
}

// GET /api/v1/applications/:id
func (s *Server) handleGetApplication(c *gin.Context) {
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	resp := gin.H{"application": app}
	if project, err := s.st.ProjectByID(ctx, app.ProjectID); err == nil {
		resp["project"] = project
	}
	if env, err := s.st.EnvironmentByID(ctx, app.EnvironmentID); err == nil {
		resp["environment"] = env
	}
	if app.NodeID != nil {
		if n, err := s.st.NodeByID(ctx, *app.NodeID); err == nil {
			n.Connected = s.gw.IsConnected(n.ID)
			resp["node"] = n
		}
	}
	reps, _ := s.st.ListReplicas(ctx, app.ID)
	resp["replicas"] = reps
	domains, _ := s.st.ListDomains(ctx, app.ID, "", "")
	resp["domains"] = domains
	if app.CurrentDeploymentID != nil {
		if dep, err := s.st.DeploymentByID(ctx, *app.CurrentDeploymentID); err == nil {
			resp["current_deployment"] = dep
		}
	}
	envVars, _ := s.st.ListAppEnvVars(ctx, app.ID)
	resp["env_count"] = len(envVars)
	vols, _ := s.st.ListVolumes(ctx, "", app.ID)
	resp["volumes"] = vols
	workers, _ := s.st.ListWorkers(ctx, app.ID)
	resp["workers"] = workers
	cronJobs, _ := s.st.ListCronJobs(ctx, app.ID)
	resp["cron_jobs"] = cronJobs
	resp["active_deploying"] = app.Status == "deploying"
	c.JSON(http.StatusOK, resp)
}

// PATCH /api/v1/applications/:id
func (s *Server) handleUpdateApplication(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	var req applicationRequest
	if !bindJSON(c, &req) {
		return
	}
	// Source type cannot be changed after creation except to upload/cli via the upload endpoint.
	req.SourceType = app.SourceType
	if app.SourceType == "compose" {
		req.BuildMethod = "compose"
	}
	if app.SourceType == "image" {
		req.BuildMethod = "image"
	}
	if req.NodeID == "" && app.SourceType != "compose" {
		req.NodeID = derefStr(app.NodeID)
	}
	applyApplicationDefaults(&req)
	fields := validateApplicationRequest(&req)
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	if req.NodeID != "" {
		if _, nerr := s.st.NodeByID(ctx, req.NodeID); nerr != nil {
			abortFieldErrors(c, map[string]string{"node_id": "Selected node not found."})
			return
		}
	}
	if req.RegistryID != "" {
		if _, rerr := s.st.RegistryByID(ctx, req.RegistryID); rerr != nil {
			abortFieldErrors(c, map[string]string{"registry_id": "Selected registry not found."})
			return
		}
	}
	applyApplicationRequest(app, &req)
	updated, err := s.st.UpdateApplication(ctx, app)
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	s.audit(c, "application.updated", "application", updated.ID, map[string]any{"name": updated.Name})
	s.publish(c, "applications", "application.updated", map[string]any{"application_id": updated.ID})
	c.JSON(http.StatusOK, gin.H{"application": updated})
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// DELETE /api/v1/applications/:id
func (s *Server) handleDeleteApplication(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	p := principal(c)
	deleteVolumes := queryBool(c, "delete_volumes")
	if err := s.o.DeleteApplication(ctx, app, deleteVolumes, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "application.deleted", "application", app.ID, map[string]any{"name": app.Name, "delete_volumes": deleteVolumes})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/applications/:id/actions/:action
func (s *Server) handleAppAction(c *gin.Context) {
	if !s.require(c, authz.PermOperate) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	action := c.Param("action")
	p := principal(c)
	if err := s.o.AppAction(ctx, app, action, &p.Admin.ID); err != nil {
		s.agentErr(c, err)
		return
	}
	s.audit(c, "application."+action, "application", app.ID, map[string]any{"name": app.Name})
	c.JSON(http.StatusOK, gin.H{"ok": true, "status": map[string]string{"start": "running", "restart": "running", "stop": "stopped"}[action]})
}

// POST /api/v1/applications/:id/deploy
func (s *Server) handleDeployApplication(c *gin.Context) {
	if !s.require(c, authz.PermDeploy) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	if app.Status == "deploying" {
		s.conflict(c, "A deployment is already in progress for this application.")
		return
	}
	p := principal(c)
	dep, err := s.o.StartDeployment(ctx, app, orchestrator.DeployOptions{Trigger: "manual", CreatedBy: &p.Admin.ID})
	if err != nil {
		if strings.Contains(err.Error(), "no schedulable node") || strings.Contains(err.Error(), "selected node") {
			abortErr(c, http.StatusConflict, "no_node", err.Error())
			return
		}
		s.agentErr(c, err)
		return
	}
	s.audit(c, "application.deploy_started", "application", app.ID, map[string]any{"deployment_id": dep.ID, "node_id": dep.NodeID})
	c.JSON(http.StatusAccepted, gin.H{"deployment": dep})
}

// POST /api/v1/applications/:id/rollback
func (s *Server) handleRollbackApplication(c *gin.Context) {
	if !s.require(c, authz.PermDeploy) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	var req struct {
		DeploymentID string `json:"deployment_id"`
	}
	if c.Request.ContentLength > 0 {
		if !bindJSON(c, &req) {
			return
		}
	}
	p := principal(c)
	dep, err := s.o.RollbackApplication(ctx, app, req.DeploymentID, &p.Admin.ID)
	if err != nil {
		if strings.Contains(err.Error(), "no schedulable node") || strings.Contains(err.Error(), "offline") {
			abortErr(c, http.StatusConflict, "no_node", err.Error())
			return
		}
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "application.rollback_started", "application", app.ID, map[string]any{"deployment_id": dep.ID, "rollback_of": derefStr(dep.RollbackOf)})
	c.JSON(http.StatusAccepted, gin.H{"deployment": dep})
}

// POST /api/v1/applications/:id/scale
func (s *Server) handleScaleApplication(c *gin.Context) {
	if !s.require(c, authz.PermDeploy) {
		return
	}
	var req struct {
		Replicas int `json:"replicas"`
	}
	if !bindJSON(c, &req) {
		return
	}
	if req.Replicas < 1 || req.Replicas > 20 {
		abortFieldErrors(c, map[string]string{"replicas": "Replicas must be between 1 and 20."})
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	if app.Status == "deploying" {
		s.conflict(c, "A deployment is already in progress for this application.")
		return
	}
	p := principal(c)
	dep, err := s.o.ScaleApplication(ctx, app, req.Replicas, &p.Admin.ID)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "application.scaled", "application", app.ID, map[string]any{"replicas": req.Replicas, "deployment_id": dep.ID})
	c.JSON(http.StatusAccepted, gin.H{"deployment": dep})
}

// GET /api/v1/applications/:id/replicas
func (s *Server) handleAppReplicas(c *gin.Context) {
	reps, err := s.st.ListReplicas(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"replicas": reps})
}

// GET /api/v1/applications/:id/logs?tail=200
func (s *Server) handleAppLogs(c *gin.Context) {
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	reps, _ := s.st.ListReplicas(ctx, app.ID)
	if len(reps) == 0 {
		s.conflict(c, "Application has no running containers.")
		return
	}
	if app.NodeID == nil || !s.gw.IsConnected(*app.NodeID) {
		s.agentErr(c, errors.New("node agent is offline"))
		return
	}
	tail := queryInt(c, "tail", 200)
	if tail < 1 || tail > 2000 {
		tail = 200
	}
	out := []gin.H{}
	for _, r := range reps {
		raw, lerr := s.o.CallAgentDirect(ctx, *app.NodeID, protocol.MContainerLogs, protocol.ContainerLogsRequest{Container: r.ContainerName, Tail: tail, Timestamps: true}, 20*time.Second)
		if lerr != nil {
			out = append(out, gin.H{"container": r.ContainerName, "lines": "", "error": lerr.Error()})
			continue
		}
		var res protocol.ContainerLogsResponse
		_ = json.Unmarshal(raw, &res)
		out = append(out, gin.H{"container": r.ContainerName, "lines": res.Lines})
	}
	c.JSON(http.StatusOK, gin.H{"containers": out})
}

// GET /api/v1/applications/:id/metrics
func (s *Server) handleAppMetrics(c *gin.Context) {
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	reps, _ := s.st.ListReplicas(ctx, app.ID)
	names := make([]string, 0, len(reps))
	for _, r := range reps {
		names = append(names, r.ContainerName)
	}
	if len(names) == 0 {
		c.JSON(http.StatusOK, gin.H{"stats": []protocol.ContainerStat{}, "offline": false})
		return
	}
	if app.NodeID == nil || !s.gw.IsConnected(*app.NodeID) {
		c.JSON(http.StatusOK, gin.H{"stats": []protocol.ContainerStat{}, "offline": true})
		return
	}
	raw, cerr := s.o.CallAgentDirect(ctx, *app.NodeID, protocol.MContainerStats, protocol.ContainerStatsRequest{Containers: names}, 30*time.Second)
	if cerr != nil {
		s.agentErr(c, cerr)
		return
	}
	var stats []protocol.ContainerStat
	_ = json.Unmarshal(raw, &stats)
	c.JSON(http.StatusOK, gin.H{"stats": stats, "offline": false})
}

// ---------------------------------------------------------------------------
// Environment variables
// ---------------------------------------------------------------------------

func (s *Server) envVarJSON(v store.EnvVar) gin.H {
	out := gin.H{"id": v.ID, "key": v.Key, "is_secret": v.IsSecret, "scope": v.Scope, "created_at": v.CreatedAt, "updated_at": v.UpdatedAt}
	if v.IsSecret {
		out["value"] = nil
		out["masked"] = "••••••••••••"
	} else if val, err := s.box.DecryptString(v.ValueEncrypted); err == nil {
		out["value"] = val
	}
	return out
}

// GET /api/v1/applications/:id/env
func (s *Server) handleListAppEnv(c *gin.Context) {
	app, err := s.st.ApplicationByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	vars, err := s.st.ListAppEnvVars(c.Request.Context(), app.ID)
	if err != nil {
		s.internal(c, err)
		return
	}
	out := make([]gin.H, 0, len(vars))
	for _, v := range vars {
		out = append(out, s.envVarJSON(v))
	}
	c.JSON(http.StatusOK, gin.H{"env": out})
}

// POST /api/v1/applications/:id/env
func (s *Server) handleUpsertAppEnv(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	var req struct {
		Key      string `json:"key"`
		Value    string `json:"value"`
		IsSecret bool   `json:"is_secret"`
		Scope    string `json:"scope"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Key = strings.TrimSpace(req.Key)
	fields := map[string]string{}
	if !envKeyRe.MatchString(req.Key) {
		fields["key"] = "Key must start with a letter or underscore and contain only letters, digits and underscores."
	}
	if len(req.Value) > 65536 {
		fields["value"] = "Value is too large (max 64 KB)."
	}
	if req.Scope == "" {
		req.Scope = "runtime"
	}
	if req.Scope != "runtime" && req.Scope != "build" && req.Scope != "both" {
		fields["scope"] = "Scope must be runtime, build or both."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	enc, err := s.box.EncryptString(req.Value)
	if err != nil {
		s.internal(c, err)
		return
	}
	v, err := s.st.UpsertAppEnvVar(ctx, app.ID, req.Key, enc, req.IsSecret, req.Scope)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "env.set", "application", app.ID, map[string]any{"key": v.Key, "secret": v.IsSecret, "scope": v.Scope})
	s.publish(c, "applications", "application.updated", map[string]any{"application_id": app.ID})
	c.JSON(http.StatusCreated, gin.H{"env": s.envVarJSON(*v)})
}

func (s *Server) loadEnvVarForApp(c *gin.Context) (*store.EnvVar, bool) {
	v, err := s.st.EnvVarByID(c.Request.Context(), c.Param("envId"))
	if err != nil {
		s.storeErr(c, err, "environment variable")
		return nil, false
	}
	return v, true
}

// PATCH /api/v1/env/:envId
func (s *Server) handleUpdateEnvVar(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	v, ok := s.loadEnvVarForApp(c)
	if !ok {
		return
	}
	var req struct {
		Value    *string `json:"value"`
		IsSecret *bool   `json:"is_secret"`
		Scope    *string `json:"scope"`
	}
	if !bindJSON(c, &req) {
		return
	}
	enc := v.ValueEncrypted
	if req.Value != nil {
		if len(*req.Value) > 65536 {
			abortFieldErrors(c, map[string]string{"value": "Value is too large (max 64 KB)."})
			return
		}
		var err error
		enc, err = s.box.EncryptString(*req.Value)
		if err != nil {
			s.internal(c, err)
			return
		}
	}
	isSecret := v.IsSecret
	if req.IsSecret != nil {
		isSecret = *req.IsSecret
	}
	scope := v.Scope
	if req.Scope != nil {
		if *req.Scope != "runtime" && *req.Scope != "build" && *req.Scope != "both" {
			abortFieldErrors(c, map[string]string{"scope": "Scope must be runtime, build or both."})
			return
		}
		scope = *req.Scope
	}
	updated, err := s.st.UpdateEnvVar(c.Request.Context(), v.ID, enc, isSecret, scope)
	if err != nil {
		s.storeErr(c, err, "environment variable")
		return
	}
	resOwner := v.ApplicationID
	if resOwner == nil {
		resOwner = v.WorkerID
	}
	s.publish(c, "applications", "application.updated", map[string]any{"application_id": derefStr(v.ApplicationID)})
	s.audit(c, "env.updated", "environment_variable", v.ID, map[string]any{"key": v.Key, "secret": isSecret, "scope": scope})
	c.JSON(http.StatusOK, gin.H{"env": s.envVarJSON(*updated)})
}

// DELETE /api/v1/env/:envId
func (s *Server) handleDeleteEnvVar(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	v, ok := s.loadEnvVarForApp(c)
	if !ok {
		return
	}
	if err := s.st.DeleteEnvVar(c.Request.Context(), v.ID); err != nil {
		s.storeErr(c, err, "environment variable")
		return
	}
	s.publish(c, "applications", "application.updated", map[string]any{"application_id": derefStr(v.ApplicationID)})
	s.audit(c, "env.deleted", "environment_variable", v.ID, map[string]any{"key": v.Key})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/env/:envId/reveal
func (s *Server) handleRevealEnvVar(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	v, ok := s.loadEnvVarForApp(c)
	if !ok {
		return
	}
	val, err := s.box.DecryptString(v.ValueEncrypted)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "env.revealed", "environment_variable", v.ID, map[string]any{"key": v.Key})
	c.JSON(http.StatusOK, gin.H{"value": val})
}

// ---------------------------------------------------------------------------
// Volumes
// ---------------------------------------------------------------------------

// POST /api/v1/applications/:id/volumes
func (s *Server) handleCreateAppVolume(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	var req struct {
		Name      string `json:"name"`
		MountPath string `json:"mount_path"`
	}
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 60 {
		fields["name"] = "Volume name is required (max 60 characters)."
	}
	if !mountPathRe.MatchString(req.MountPath) || strings.Contains(req.MountPath, "..") {
		fields["mount_path"] = "Mount path must be an absolute container path (e.g. /data)."
	}
	if app.NodeID == nil {
		fields["node"] = "Select a node for this application before adding volumes."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	// Reject duplicate mount paths.
	existing, _ := s.st.ListVolumes(ctx, "", app.ID)
	for _, v := range existing {
		if v.MountPath == req.MountPath {
			abortFieldErrors(c, map[string]string{"mount_path": "A volume is already mounted at this path."})
			return
		}
	}
	id := uuid.NewString()
	vol, err := s.st.CreateVolume(ctx, &store.StorageVolume{
		ID: id, NodeID: app.NodeID, Name: req.Name, RelativePath: "volumes/" + id, ApplicationID: &app.ID, MountPath: req.MountPath,
	})
	if err != nil {
		s.storeErr(c, err, "volume")
		return
	}
	s.audit(c, "volume.created", "volume", vol.ID, map[string]any{"application_id": app.ID, "mount_path": vol.MountPath})
	s.publish(c, "applications", "application.updated", map[string]any{"application_id": app.ID})
	c.JSON(http.StatusCreated, gin.H{"volume": vol})
}

// DELETE /api/v1/applications/:id/volumes/:volumeId
func (s *Server) handleDeleteAppVolume(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	vol, err := s.st.VolumeByID(ctx, c.Param("volumeId"))
	if err != nil || vol.ApplicationID == nil || *vol.ApplicationID != app.ID {
		s.notFound(c, "volume")
		return
	}
	deleteData := queryBool(c, "delete_data")
	p := principal(c)
	if deleteData {
		if vol.NodeID == nil || !s.gw.IsConnected(*vol.NodeID) {
			s.agentErr(c, errors.New("volume node is offline"))
			return
		}
		if _, err := s.o.CallAgentDirect(ctx, *vol.NodeID, protocol.MFilesDelete, protocol.FileDeleteRequest{Subdir: "volumes", Volume: vol.ID, Path: ".", Recursive: true}, 60*time.Second); err != nil {
			s.agentErr(c, err)
			return
		}
	}
	if err := s.st.SoftDeleteVolume(ctx, vol.ID); err != nil {
		s.storeErr(c, err, "volume")
		return
	}
	s.audit(c, "volume.deleted", "volume", vol.ID, map[string]any{"application_id": app.ID, "data_deleted": deleteData, "actor": p.Admin.ID})
	s.publish(c, "applications", "application.updated", map[string]any{"application_id": app.ID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// ---------------------------------------------------------------------------
// Source upload (ZIP)
// ---------------------------------------------------------------------------

// POST /api/v1/applications/:id/source
func (s *Server) handleUploadSource(c *gin.Context) {
	if !s.require(c, authz.PermDeploy) {
		return
	}
	ctx := c.Request.Context()
	app, err := s.st.ApplicationByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxArtifactUploadBytes)
	if err := c.Request.ParseMultipartForm(16 << 20); err != nil {
		s.badRequest(c, "Upload a ZIP archive using multipart/form-data (field 'file').")
		return
	}
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		s.badRequest(c, "No file was uploaded (expected form field 'file').")
		return
	}
	defer func() { _ = file.Close() }()
	meta, err := s.o.SaveArtifact(app.ID, header.Filename, file)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	// Uploaded artifacts imply an upload source.
	changed := false
	if app.SourceType != "upload" && app.SourceType != "cli" {
		app.SourceType = "upload"
		if app.BuildMethod == "image" || app.BuildMethod == "compose" {
			app.BuildMethod = "auto"
		}
		changed = true
	}
	if changed {
		if _, err := s.st.UpdateApplication(ctx, app); err != nil {
			s.internal(c, err)
			return
		}
	}
	resp := gin.H{"artifact": meta}
	if queryBool(c, "deploy") {
		p := principal(c)
		dep, derr := s.o.StartDeployment(ctx, app, orchestrator.DeployOptions{Trigger: "upload", CreatedBy: &p.Admin.ID})
		if derr != nil {
			s.audit(c, "application.source_uploaded", "application", app.ID, map[string]any{"sha256": meta.SHA256, "size": meta.Size})
			s.agentErr(c, derr)
			return
		}
		resp["deployment"] = dep
	}
	s.publish(c, "applications", "application.updated", map[string]any{"application_id": app.ID})
	s.audit(c, "application.source_uploaded", "application", app.ID, map[string]any{"sha256": meta.SHA256, "size": meta.Size, "filename": meta.Filename})
	c.JSON(http.StatusCreated, resp)
}

const maxArtifactUploadBytes = (512 << 20) + (4 << 20)

var _ = fmt.Sprintf
