package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// GET /api/v1/deployments
func (s *Server) handleListDeployments(c *gin.Context) {
	f := store.DeploymentFilter{
		ApplicationID: c.Query("application_id"), ProjectID: c.Query("project_id"), NodeID: c.Query("node_id"), Status: c.Query("status"),
		Limit: queryInt(c, "limit", 25), Offset: queryInt(c, "offset", 0),
	}
	items, total, err := s.st.ListDeployments(c.Request.Context(), f)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": total, "limit": f.Limit, "offset": f.Offset})
}

func (s *Server) deploymentDetail(c *gin.Context) (*store.Deployment, bool) {
	dep, err := s.st.DeploymentByID(c.Request.Context(), c.Param("id"))
	if err != nil {
		s.storeErr(c, err, "deployment")
		return nil, false
	}
	return dep, true
}

// GET /api/v1/deployments/:id
func (s *Server) handleGetDeployment(c *gin.Context) {
	dep, ok := s.deploymentDetail(c)
	if !ok {
		return
	}
	resp := gin.H{"deployment": dep, "logs": dep.LogText}
	if app, err := s.st.ApplicationByID(c.Request.Context(), dep.ApplicationID); err == nil {
		resp["application"] = app
	}
	c.JSON(http.StatusOK, resp)
}

// GET /api/v1/deployments/:id/logs (JSON or plain text with ?download=1)
func (s *Server) handleDeploymentLogs(c *gin.Context) {
	dep, ok := s.deploymentDetail(c)
	if !ok {
		return
	}
	if queryBool(c, "download") {
		c.Header("Content-Disposition", `attachment; filename="deployment-`+dep.ID+`.log"`)
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(dep.LogText))
		return
	}
	c.JSON(http.StatusOK, gin.H{"deployment_id": dep.ID, "status": dep.Status, "logs": dep.LogText})
}

// POST /api/v1/deployments/:id/cancel
func (s *Server) handleCancelDeployment(c *gin.Context) {
	if !s.require(c, authz.PermDeploy) {
		return
	}
	dep, ok := s.deploymentDetail(c)
	if !ok {
		return
	}
	if err := s.o.CancelDeployment(c.Request.Context(), dep); err != nil {
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "deployment.cancelled", "deployment", dep.ID, map[string]any{"application_id": dep.ApplicationID})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/deployments/:id/rollback — roll the application back to this deployment.
func (s *Server) handleRollbackToDeployment(c *gin.Context) {
	if !s.require(c, authz.PermDeploy) {
		return
	}
	ctx := c.Request.Context()
	dep, ok := s.deploymentDetail(c)
	if !ok {
		return
	}
	app, err := s.st.ApplicationByID(ctx, dep.ApplicationID)
	if err != nil {
		s.storeErr(c, err, "application")
		return
	}
	p := principal(c)
	newDep, err := s.o.RollbackApplication(ctx, app, dep.ID, &p.Admin.ID)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	s.audit(c, "application.rollback_started", "application", app.ID, map[string]any{"deployment_id": newDep.ID, "rollback_of": dep.ID})
	c.JSON(http.StatusAccepted, gin.H{"deployment": newDep})
}
