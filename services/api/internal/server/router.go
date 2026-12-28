package server

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Router builds the complete HTTP route table.
func (s *Server) Router() *gin.Engine {
	if s.cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.MaxMultipartMemory = 16 << 20
	r.HandleMethodNotAllowed = true
	// Only trust forwarded headers when explicitly configured.
	if len(s.cfg.TrustedProxies) > 0 {
		_ = r.SetTrustedProxies(s.cfg.TrustedProxies)
	} else {
		_ = r.SetTrustedProxies(nil)
	}
	r.Use(s.recovery(), s.securityHeaders(), s.requestLogger())

	r.NoRoute(func(c *gin.Context) {
		abortErr(c, http.StatusNotFound, "not_found", "Endpoint not found.")
	})
	r.NoMethod(func(c *gin.Context) {
		abortErr(c, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
	})

	// Installer scripts served for the documented one-liners.
	r.GET("/node.sh", s.serveInstallerScript("install-node.sh"))
	r.GET("/install.sh", s.serveInstallerScript("install.sh"))
	r.GET("/install/node.sh", s.serveInstallerScript("install-node.sh"))
	r.GET("/install/install.sh", s.serveInstallerScript("install.sh"))
	r.GET("/install.sh/", s.serveInstallerScript("install.sh"))

	v1 := r.Group("/api/v1")
	v1.Use(s.authenticate(), s.apiRateLimit())

	// ----- Public endpoints -------------------------------------------------
	v1.GET("/healthz", s.handleHealthz)
	v1.GET("/openapi.yaml", s.handleOpenAPI)
	v1.GET("/auth/setup-status", s.handleSetupStatus)
	v1.POST("/auth/setup", s.handleSetup)
	v1.POST("/auth/login", s.handleLogin)
	v1.POST("/auth/login/2fa", s.handleLogin2FA)
	v1.POST("/agent/enroll", s.handleAgentEnroll)
	v1.GET("/agent/download/:arch", s.handleAgentDownload)
	v1.GET("/agent/artifacts/:appID", s.handleAgentArtifact)
	v1.POST("/webhooks/github", s.handleGitHubWebhook)
	v1.GET("/integrations/github/callback", s.handleGitHubCallback)

	// ----- Authenticated API ------------------------------------------------
	api := v1.Group("")
	api.Use(s.requireAuth(), s.csrfProtect())

	// Account & auth
	api.POST("/auth/logout", s.handleLogout)
	api.GET("/auth/me", s.handleMe)
	api.PATCH("/auth/profile", s.handleUpdateProfile)
	api.POST("/auth/password", s.handleChangePassword)
	api.POST("/auth/2fa/setup", s.handleTOTPSetup)
	api.POST("/auth/2fa/enable", s.handleTOTPEnable)
	api.POST("/auth/2fa/disable", s.handleTOTPDisable)
	api.GET("/auth/sessions", s.handleListSessions)
	api.DELETE("/auth/sessions", s.handleRevokeOtherSessions)
	api.DELETE("/auth/sessions/:id", s.handleRevokeSession)
	api.GET("/auth/api-tokens", s.handleListAPITokens)
	api.POST("/auth/api-tokens", s.handleCreateAPIToken)
	api.DELETE("/auth/api-tokens/:id", s.handleRevokeAPIToken)

	// Dashboard & system
	api.GET("/dashboard/summary", s.handleDashboardSummary)
	api.GET("/monitoring/series", s.handleMonitoringSeries)
	api.GET("/search", s.handleSearch)
	api.GET("/activity", s.handleActivity)
	api.GET("/notifications", s.handleListNotifications)
	api.POST("/notifications/read-all", s.handleReadAllNotifications)
	api.POST("/notifications/:id/read", s.handleReadNotification)
	api.DELETE("/notifications/:id", s.handleDeleteNotification)
	api.GET("/system/info", s.handleSystemInfo)
	api.POST("/system/check-updates", s.handleCheckUpdates)
	api.GET("/settings", s.handleGetSettings)
	api.PUT("/settings", s.handlePutSettings)
	api.GET("/administrators", s.handleListAdmins)
	api.POST("/administrators", s.handleCreateAdmin)
	api.PATCH("/administrators/:id", s.handleUpdateAdmin)
	api.DELETE("/administrators/:id", s.handleDeleteAdmin)

	// Projects
	api.GET("/projects", s.handleListProjects)
	api.POST("/projects", s.handleCreateProject)
	api.GET("/projects/:id", s.handleGetProject)
	api.PATCH("/projects/:id", s.handleUpdateProject)
	api.DELETE("/projects/:id", s.handleDeleteProject)
	api.POST("/projects/:id/environments", s.handleCreateEnvironment)

	// Applications
	api.GET("/applications", s.handleListApplications)
	api.POST("/applications", s.handleCreateApplication)
	api.GET("/applications/:id", s.handleGetApplication)
	api.PATCH("/applications/:id", s.handleUpdateApplication)
	api.DELETE("/applications/:id", s.handleDeleteApplication)
	api.POST("/applications/:id/deploy", s.handleDeployApplication)
	api.POST("/applications/:id/rollback", s.handleRollbackApplication)
	api.POST("/applications/:id/scale", s.handleScaleApplication)
	api.POST("/applications/:id/actions/:action", s.handleAppAction)
	api.POST("/applications/:id/source", s.handleUploadSource)
	api.GET("/applications/:id/files", s.handleAppFileList)
	api.GET("/applications/:id/files/read", s.handleAppFileRead)
	api.PUT("/applications/:id/files/write", s.handleAppFileWrite)
	api.POST("/applications/:id/files/mkdir", s.handleAppFileMkdir)
	api.POST("/applications/:id/files/rename", s.handleAppFileRename)
	api.DELETE("/applications/:id/files", s.handleAppFileDelete)
	api.GET("/applications/:id/logs", s.handleAppLogs)
	api.GET("/applications/:id/metrics", s.handleAppMetrics)
	api.GET("/applications/:id/replicas", s.handleAppReplicas)
	api.GET("/applications/:id/env", s.handleListAppEnv)
	api.POST("/applications/:id/env", s.handleUpsertAppEnv)
	api.PATCH("/env/:envId", s.handleUpdateEnvVar)
	api.DELETE("/env/:envId", s.handleDeleteEnvVar)
	api.POST("/env/:envId/reveal", s.handleRevealEnvVar)
	api.POST("/applications/:id/volumes", s.handleCreateAppVolume)
	api.DELETE("/applications/:id/volumes/:volumeId", s.handleDeleteAppVolume)

	// Deployments
	api.GET("/deployments", s.handleListDeployments)
	api.GET("/deployments/:id", s.handleGetDeployment)
	api.GET("/deployments/:id/logs", s.handleDeploymentLogs)
	api.POST("/deployments/:id/cancel", s.handleCancelDeployment)
	api.POST("/deployments/:id/rollback", s.handleRollbackToDeployment)

	// Workers
	api.GET("/workers", s.handleListWorkers)
	api.POST("/workers", s.handleCreateWorker)
	api.GET("/workers/:id", s.handleGetWorker)
	api.PATCH("/workers/:id", s.handleUpdateWorker)
	api.DELETE("/workers/:id", s.handleDeleteWorker)
	api.POST("/workers/:id/actions/:action", s.handleWorkerAction)
	api.POST("/workers/:id/env", s.handleSetWorkerEnv)
	api.GET("/workers/:id/logs", s.handleWorkerLogs)
	api.GET("/workers/:id/metrics", s.handleWorkerMetrics)

	// Cron jobs
	api.GET("/cron-jobs", s.handleListCronJobs)
	api.POST("/cron-jobs", s.handleCreateCronJob)
	api.GET("/cron-jobs/:id", s.handleGetCronJob)
	api.PATCH("/cron-jobs/:id", s.handleUpdateCronJob)
	api.DELETE("/cron-jobs/:id", s.handleDeleteCronJob)
	api.POST("/cron-jobs/:id/run", s.handleRunCronJob)
	api.GET("/cron-jobs/:id/runs", s.handleCronJobRuns)
	api.GET("/cron-runs/recent", s.handleRecentCronRuns)
	api.GET("/cron-runs/:id", s.handleCronRun)

	// Nodes
	api.GET("/nodes", s.handleListNodes)
	api.POST("/nodes", s.handleCreateNode)
	api.GET("/nodes/:id", s.handleGetNode)
	api.PATCH("/nodes/:id", s.handleUpdateNode)
	api.DELETE("/nodes/:id", s.handleDeleteNode)
	api.POST("/nodes/:id/enrollment-token", s.handleCreateEnrollmentToken)
	api.POST("/nodes/:id/actions/:action", s.handleNodeAction)
	api.GET("/nodes/:id/metrics", s.handleNodeMetrics)
	api.GET("/nodes/:id/containers", s.handleNodeContainers)
	api.GET("/nodes/:id/commands", s.handleNodeCommands)
	api.GET("/nodes/:id/logs", s.handleNodeLogs)

	// Containers
	api.GET("/containers", s.handleListContainers)
	api.POST("/containers/stats", s.handleContainerStats)
	api.POST("/containers/:nodeId/:container/actions/:action", s.handleContainerAction)

	// Databases
	api.GET("/databases/types", s.handleDatabaseTypes)
	api.GET("/databases", s.handleListDatabases)
	api.POST("/databases", s.handleCreateDatabase)
	api.GET("/databases/:id", s.handleGetDatabase)
	api.PATCH("/databases/:id", s.handleUpdateDatabase)
	api.DELETE("/databases/:id", s.handleDeleteDatabase)
	api.POST("/databases/:id/actions/:action", s.handleDatabaseAction)
	api.GET("/databases/:id/logs", s.handleDatabaseLogs)
	api.GET("/databases/:id/metrics", s.handleDatabaseMetrics)
	api.POST("/databases/:id/credentials/reveal", s.handleRevealDatabasePassword)

	// Domains, SSL, proxy
	api.GET("/domains", s.handleListDomains)
	api.POST("/domains", s.handleCreateDomain)
	api.GET("/domains/:id", s.handleGetDomain)
	api.PATCH("/domains/:id", s.handleUpdateDomain)
	api.DELETE("/domains/:id", s.handleDeleteDomain)
	api.POST("/domains/:id/verify-dns", s.handleVerifyDomainDNS)
	api.POST("/domains/:id/verify-certificate", s.handleVerifyDomainCertificate)
	api.POST("/domains/:id/apply", s.handleApplyDomain)
	api.GET("/ssl/certificates", s.handleListSSLCertificates)
	api.POST("/ssl/certificates", s.handleImportCertificate)
	api.GET("/ssl/certificates/:id", s.handleGetCertificate)
	api.DELETE("/ssl/certificates/:id", s.handleDeleteCertificate)
	api.POST("/ssl/certificates/:id/renew", s.handleRenewCertificate)
	api.POST("/ssl/certificates/:id/verify", s.handleVerifyCertificate)
	api.GET("/proxy/configs", s.handleListProxyConfigs)
	api.GET("/proxy/nodes/:nodeId/config", s.handleGetProxyConfig)
	api.POST("/proxy/nodes/:nodeId/apply", s.handleApplyProxyConfig)
	api.GET("/networking", s.handleNetworkingOverview)

	// Security
	api.GET("/firewall", s.handleListFirewall)
	api.POST("/firewall/rules", s.handleCreateFirewallRule)
	api.DELETE("/firewall/rules/:id", s.handleDeleteFirewallRule)
	api.POST("/firewall/nodes/:nodeId/apply", s.handleApplyFirewall)
	api.GET("/ssh-keys", s.handleListSSHKeys)
	api.POST("/ssh-keys", s.handleCreateSSHKey)
	api.DELETE("/ssh-keys/:id", s.handleDeleteSSHKey)
	api.POST("/ssh-keys/sync", s.handleSyncSSHKeys)
	api.GET("/security/events", s.handleSecurityEvents)

	// Developer tools
	api.GET("/integrations/github", s.handleGetGitHubIntegration)
	api.PUT("/integrations/github", s.handlePutGitHubIntegration)
	api.DELETE("/integrations/github", s.handleDeleteGitHubIntegration)
	api.GET("/integrations/github/install-url", s.handleGitHubInstallURL)
	api.GET("/integrations/github/repos", s.handleGitHubRepos)
	api.GET("/integrations/github/repos/:owner/:repo/branches", s.handleGitHubBranches)
	api.GET("/registries", s.handleListRegistries)
	api.POST("/registries", s.handleCreateRegistry)
	api.PATCH("/registries/:id", s.handleUpdateRegistry)
	api.DELETE("/registries/:id", s.handleDeleteRegistry)
	api.POST("/registries/:id/test", s.handleTestRegistry)
	api.GET("/extensions", s.handleListExtensions)
	api.POST("/extensions/install", s.handleInstallExtension)
	api.GET("/files/volumes", s.handleFileVolumes)
	api.GET("/files/list", s.handleFileList)
	api.GET("/files/read", s.handleFileRead)
	api.PUT("/files/write", s.handleFileWrite)
	api.POST("/files/mkdir", s.handleFileMkdir)
	api.POST("/files/rename", s.handleFileRename)
	api.POST("/files/chmod", s.handleFileChmod)
	api.DELETE("/files", s.handleFileDelete)
	api.GET("/webhooks", s.handleListWebhooks)
	api.POST("/webhooks", s.handleCreateWebhook)
	api.GET("/webhooks/deliveries", s.handleWebhookDeliveries)
	api.PATCH("/webhooks/:id", s.handleUpdateWebhook)
	api.DELETE("/webhooks/:id", s.handleDeleteWebhook)
	api.POST("/webhooks/:id/test", s.handleTestWebhook)

	// Operations
	api.GET("/monitoring/overview", s.handleMonitoringOverview)
	api.GET("/alerts", s.handleListAlerts)
	api.POST("/alerts/:id/acknowledge", s.handleAcknowledgeAlert)
	api.POST("/alerts/:id/resolve", s.handleResolveAlert)
	api.GET("/logs", s.handleListLogs)
	api.GET("/logs/export", s.handleExportLogs)
	api.GET("/backups", s.handleListBackups)
	api.POST("/backups", s.handleCreateBackup)
	api.GET("/backups/:id", s.handleGetBackup)
	api.DELETE("/backups/:id", s.handleDeleteBackup)
	api.POST("/backups/:id/verify", s.handleVerifyBackup)
	api.POST("/backups/:id/restore", s.handleRestoreBackup)
	api.GET("/backups/:id/download", s.handleDownloadBackup)
	api.GET("/backup-schedules", s.handleListBackupSchedules)
	api.POST("/backup-schedules", s.handleCreateBackupSchedule)
	api.PATCH("/backup-schedules/:id", s.handleUpdateBackupSchedule)
	api.DELETE("/backup-schedules/:id", s.handleDeleteBackupSchedule)
	api.GET("/notification-channels", s.handleListChannels)
	api.POST("/notification-channels", s.handleCreateChannel)
	api.PATCH("/notification-channels/:id", s.handleUpdateChannel)
	api.DELETE("/notification-channels/:id", s.handleDeleteChannel)
	api.POST("/notification-channels/:id/test", s.handleTestChannel)

	// Templates
	api.GET("/templates", s.handleListTemplates)
	api.POST("/templates/:key/deploy", s.handleDeployTemplate)

	// WebSockets
	api.GET("/ws/events", s.handleWSEvents)
	api.GET("/ws/logs", s.handleWSLogs)
	api.GET("/ws/terminal", s.handleWSTerminal)

	return r
}
