package server

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "item"
	}
	return s
}

// uniqueSlug finds a free slug with the given uniqueness check.
func uniqueSlug(ctx context.Context, base string, exists func(ctx context.Context, slug string) (bool, error)) (string, error) {
	candidate := base
	for i := 2; i < 200; i++ {
		taken, err := exists(ctx, candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	return "", fmt.Errorf("could not generate a unique slug")
}

func (s *Server) appSlugExists(ctx context.Context, projectID, slug string) (bool, error) {
	var exists bool
	err := s.st.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM applications WHERE project_id = $1 AND slug = $2)`, projectID, slug).Scan(&exists)
	return exists, err
}

// GET /api/v1/projects
func (s *Server) handleListProjects(c *gin.Context) {
	projects, err := s.st.ListProjects(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"projects": projects})
}

// POST /api/v1/projects
func (s *Server) handleCreateProject(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		abortFieldErrors(c, map[string]string{"name": "Project name is required (max 80 characters)."})
		return
	}
	if len(req.Description) > 500 {
		abortFieldErrors(c, map[string]string{"description": "Description is too long (max 500 characters)."})
		return
	}
	ctx := c.Request.Context()
	slug, err := uniqueSlug(ctx, slugify(req.Name), func(ctx context.Context, slug string) (bool, error) {
		_, err := s.st.ProjectBySlug(ctx, slug)
		if err == nil {
			return true, nil
		}
		if err == store.ErrNotFound {
			return false, nil
		}
		return false, err
	})
	if err != nil {
		s.internal(c, err)
		return
	}
	p, err := s.st.CreateProject(ctx, req.Name, slug, strings.TrimSpace(req.Description))
	if err != nil {
		s.storeErr(c, err, "project")
		return
	}
	s.audit(c, "project.created", "project", p.ID, map[string]any{"name": p.Name, "slug": p.Slug})
	s.publish(c, "projects", "projects.updated", map[string]any{"project_id": p.ID})
	c.JSON(http.StatusCreated, gin.H{"project": p})
}

// GET /api/v1/projects/:id
func (s *Server) handleGetProject(c *gin.Context) {
	ctx := c.Request.Context()
	project, err := s.st.ProjectByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "project")
		return
	}
	envs, _ := s.st.ListEnvironments(ctx, project.ID)
	apps, _ := s.st.ListApplications(ctx, store.AppFilter{ProjectID: project.ID})
	dbs, _ := s.st.ListDatabases(ctx, project.ID, "")
	workers, _ := s.st.ListWorkers(ctx, "")
	cronJobs, _ := s.st.ListCronJobs(ctx, "")
	projectWorkers := []store.WorkerWithMeta{}
	for _, w := range workers {
		if w.ProjectID == project.ID {
			projectWorkers = append(projectWorkers, w)
		}
	}
	projectCron := []store.CronJobWithMeta{}
	for _, cj := range cronJobs {
		if cj.ProjectID == project.ID {
			projectCron = append(projectCron, cj)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"project": project, "environments": envs, "applications": apps, "databases": dbs, "workers": projectWorkers, "cron_jobs": projectCron,
	})
}

// PATCH /api/v1/projects/:id
func (s *Server) handleUpdateProject(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		abortFieldErrors(c, map[string]string{"name": "Project name is required (max 80 characters)."})
		return
	}
	if len(req.Description) > 500 {
		abortFieldErrors(c, map[string]string{"description": "Description is too long (max 500 characters)."})
		return
	}
	p, err := s.st.UpdateProject(c.Request.Context(), c.Param("id"), req.Name, strings.TrimSpace(req.Description))
	if err != nil {
		s.storeErr(c, err, "project")
		return
	}
	s.audit(c, "project.updated", "project", p.ID, map[string]any{"name": p.Name})
	s.publish(c, "projects", "projects.updated", map[string]any{"project_id": p.ID})
	c.JSON(http.StatusOK, gin.H{"project": p})
}

// DELETE /api/v1/projects/:id
func (s *Server) handleDeleteProject(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	project, err := s.st.ProjectByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "project")
		return
	}
	var apps int
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM applications WHERE project_id = $1 AND deleted_at IS NULL`, project.ID).Scan(&apps)
	if apps > 0 {
		s.conflict(c, "This project still contains applications. Delete or move them first.")
		return
	}
	var dbs int
	_ = s.st.Pool.QueryRow(ctx, `SELECT count(*) FROM databases WHERE project_id = $1 AND deleted_at IS NULL`, project.ID).Scan(&dbs)
	if dbs > 0 {
		s.conflict(c, "This project still contains databases. Delete them first.")
		return
	}
	if err := s.st.SoftDeleteProject(ctx, project.ID); err != nil {
		s.storeErr(c, err, "project")
		return
	}
	s.audit(c, "project.deleted", "project", project.ID, map[string]any{"name": project.Name})
	s.publish(c, "projects", "projects.updated", map[string]any{"project_id": project.ID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/projects/:id/environments
func (s *Server) handleCreateEnvironment(c *gin.Context) {
	if !s.require(c, authz.PermManage) {
		return
	}
	ctx := c.Request.Context()
	project, err := s.st.ProjectByID(ctx, c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "project")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 60 {
		abortFieldErrors(c, map[string]string{"name": "Environment name is required (max 60 characters)."})
		return
	}
	slug := slugify(req.Name)
	envs, _ := s.st.ListEnvironments(ctx, project.ID)
	for _, e := range envs {
		if e.Slug == slug {
			s.conflict(c, "An environment with this name already exists in the project.")
			return
		}
	}
	env, err := s.st.CreateEnvironment(ctx, project.ID, req.Name, slug)
	if err != nil {
		s.storeErr(c, err, "environment")
		return
	}
	s.audit(c, "environment.created", "project", project.ID, map[string]any{"name": env.Name})
	s.publish(c, "projects", "projects.updated", map[string]any{"project_id": project.ID})
	c.JSON(http.StatusCreated, gin.H{"environment": env})
}
