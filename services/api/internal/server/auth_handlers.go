package server

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/authz"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

const (
	sessionCookie = "lk_session"
	csrfCookie    = "lk_csrf"
)

func validEmail(email string) bool {
	email = strings.TrimSpace(email)
	if len(email) < 5 || len(email) > 254 || strings.ContainsAny(email, "\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(email)
	return err == nil && strings.EqualFold(addr.Address, email)
}

func (s *Server) setSessionCookies(c *gin.Context, token, csrf string, expires time.Time) {
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge, Expires: expires,
	})
	http.SetCookie(c.Writer, &http.Cookie{
		Name: csrfCookie, Value: csrf, Path: "/", HttpOnly: false, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge, Expires: expires,
	})
}

func (s *Server) clearSessionCookies(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	http.SetCookie(c.Writer, &http.Cookie{Name: csrfCookie, Value: "", Path: "/", HttpOnly: false, Secure: s.cfg.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

// startSession creates a session row and sets cookies. Returns the raw CSRF token.
func (s *Server) startSession(c *gin.Context, admin *store.Administrator) (string, error) {
	token, tokenHash, err := crypto.NewSessionToken()
	if err != nil {
		return "", err
	}
	csrf, csrfHash, err := crypto.NewCSRFToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	expires := now.Add(s.cfg.SessionTTL)
	if expires.After(now.Add(s.cfg.SessionMaxTTL)) {
		expires = now.Add(s.cfg.SessionMaxTTL)
	}
	absolute := now.Add(s.cfg.SessionMaxTTL)
	if _, err := s.st.CreateSession(c.Request.Context(), admin.ID, tokenHash, csrfHash, c.ClientIP(), truncateStr(c.Request.UserAgent(), 300), expires, absolute); err != nil {
		return "", err
	}
	s.setSessionCookies(c, token, csrf, absolute)
	return csrf, nil
}

// GET /api/v1/auth/setup-status
func (s *Server) handleSetupStatus(c *gin.Context) {
	n, err := s.st.CountAdmins(c.Request.Context())
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"needs_setup": n == 0, "secure_transport": s.cfg.IsHTTPS()})
}

type setupRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// POST /api/v1/auth/setup — one-time owner creation; disabled once an admin exists.
func (s *Server) handleSetup(c *gin.Context) {
	ctx := c.Request.Context()
	if !s.rateLimit(c, "setup", c.ClientIP(), 10, 15*time.Minute, true) {
		return
	}
	n, err := s.st.CountAdmins(ctx)
	if err != nil {
		s.internal(c, err)
		return
	}
	if n > 0 {
		s.conflict(c, "Setup has already been completed. Sign in instead.")
		return
	}
	var req setupRequest
	if !bindJSON(c, &req) {
		return
	}
	fields := map[string]string{}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if req.Name == "" || len(req.Name) > 100 {
		fields["name"] = "Name is required (max 100 characters)."
	}
	if !validEmail(req.Email) {
		fields["email"] = "Enter a valid email address."
	}
	if len(req.Password) < 12 {
		fields["password"] = "Password must be at least 12 characters."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	hash, err := crypto.HashPassword(req.Password)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	admin, err := s.st.CreateFirstAdmin(ctx, req.Email, req.Name, hash)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.conflict(c, "Setup has already been completed. Sign in instead.")
			return
		}
		s.internal(c, err)
		return
	}
	csrf, err := s.startSession(c, admin)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.auditWith(nil, "admin", admin, "auth.setup_completed", "administrator", admin.ID, c, map[string]any{"email": admin.Email})
	_ = s.st.InsertLog(ctx, "security", "info", nil, nil, "initial administrator account created: "+admin.Email, nil)
	c.JSON(http.StatusCreated, gin.H{"admin": admin, "csrf_token": csrf})
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Code     string `json:"code"`
}

// POST /api/v1/auth/login
func (s *Server) handleLogin(c *gin.Context) {
	ctx := c.Request.Context()
	if !s.rateLimit(c, "login-ip", c.ClientIP(), 30, 15*time.Minute, true) {
		return
	}
	var req loginRequest
	if !bindJSON(c, &req) {
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if req.Email == "" || req.Password == "" || len(req.Email) > 254 || len(req.Password) > 512 {
		s.badRequest(c, "Email and password are required.")
		return
	}
	if !s.rateLimit(c, "login-account", c.ClientIP()+"|"+req.Email, 8, 5*time.Minute, true) {
		return
	}

	admin, err := s.st.AdminByEmail(ctx, req.Email)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.internal(c, err)
			return
		}
		s.recordAuthFailure(c, req.Email, "unknown_account")
		time.Sleep(250 * time.Millisecond)
		abortErr(c, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.")
		return
	}
	if !admin.IsActive {
		s.recordAuthFailure(c, req.Email, "account_disabled")
		abortErr(c, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.")
		return
	}
	ok, verr := crypto.VerifyPassword(req.Password, admin.PasswordHash)
	if verr != nil || !ok {
		s.recordAuthFailure(c, req.Email, "bad_password")
		time.Sleep(250 * time.Millisecond)
		abortErr(c, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.")
		return
	}

	// Optional TOTP second factor.
	if admin.TOTPEnabled && admin.TOTPSecret != nil {
		secret, derr := s.box.DecryptString(*admin.TOTPSecret)
		if derr != nil {
			s.internal(c, errors.New("failed to decrypt TOTP secret"))
			return
		}
		if strings.TrimSpace(req.Code) == "" {
			challenge, _ := crypto.RandomToken(32)
			if err := s.rdb.Set(ctx, "lk:2fa:"+crypto.HashToken(challenge), admin.ID, 5*time.Minute).Err(); err != nil {
				s.internal(c, err)
				return
			}
			c.JSON(http.StatusOK, gin.H{"requires_2fa": true, "challenge_token": challenge})
			return
		}
		if !crypto.ValidateTOTP(secret, req.Code) {
			s.recordAuthFailure(c, req.Email, "bad_totp")
			abortErr(c, http.StatusUnauthorized, "invalid_2fa_code", "Invalid two-factor authentication code.")
			return
		}
	}

	s.completeLogin(c, admin, "password")
}

func (s *Server) completeLogin(c *gin.Context, admin *store.Administrator, method string) {
	csrf, err := s.startSession(c, admin)
	if err != nil {
		s.internal(c, err)
		return
	}
	_ = s.st.TouchAdminLogin(c.Request.Context(), admin.ID)
	s.auditWith(admin, "admin", admin, "auth.login", "administrator", admin.ID, c, map[string]any{"method": method})
	c.JSON(http.StatusOK, gin.H{"admin": admin, "csrf_token": csrf, "requires_2fa": false})
}

func (s *Server) recordAuthFailure(c *gin.Context, email, reason string) {
	ctx := context.WithoutCancel(c.Request.Context())
	_ = s.st.InsertAudit(ctx, &store.AuditLog{
		ActorType: "anonymous", ActorLabel: email, Action: "auth.login_failed", ResourceType: "administrator", ResourceID: email,
		IP: c.ClientIP(), UserAgent: truncateStr(c.Request.UserAgent(), 300), Metadata: []byte(`{"reason":"` + reason + `"}`),
	})
	_ = s.st.InsertLog(ctx, "security", "warn", nil, nil, "failed login attempt for "+email+" ("+reason+")", nil)
}

type login2FARequest struct {
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
}

// POST /api/v1/auth/login/2fa
func (s *Server) handleLogin2FA(c *gin.Context) {
	ctx := c.Request.Context()
	if !s.rateLimit(c, "login-2fa", c.ClientIP(), 20, 5*time.Minute, true) {
		return
	}
	var req login2FARequest
	if !bindJSON(c, &req) {
		return
	}
	if req.ChallengeToken == "" || len(req.Code) != 6 {
		s.badRequest(c, "Challenge token and 6-digit code are required.")
		return
	}
	key := "lk:2fa:" + crypto.HashToken(req.ChallengeToken)
	adminID, err := s.rdb.GetDel(ctx, key).Result()
	if err != nil || adminID == "" {
		abortErr(c, http.StatusUnauthorized, "challenge_expired", "The login challenge has expired. Sign in again.")
		return
	}
	admin, err := s.st.AdminByID(ctx, adminID)
	if err != nil || !admin.IsActive || !admin.TOTPEnabled || admin.TOTPSecret == nil {
		abortErr(c, http.StatusUnauthorized, "invalid_credentials", "Invalid email or password.")
		return
	}
	secret, derr := s.box.DecryptString(*admin.TOTPSecret)
	if derr != nil || !crypto.ValidateTOTP(secret, req.Code) {
		s.recordAuthFailure(c, admin.Email, "bad_totp")
		abortErr(c, http.StatusUnauthorized, "invalid_2fa_code", "Invalid two-factor authentication code.")
		return
	}
	s.completeLogin(c, admin, "password+totp")
}

// POST /api/v1/auth/logout
func (s *Server) handleLogout(c *gin.Context) {
	if cookie, err := c.Cookie(sessionCookie); err == nil && cookie != "" {
		_ = s.st.RevokeSessionByTokenHash(c.Request.Context(), crypto.HashToken(cookie))
	}
	if p := principal(c); p != nil && p.Admin != nil {
		s.audit(c, "auth.logout", "administrator", p.Admin.ID, nil)
	}
	s.clearSessionCookies(c)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/auth/me
func (s *Server) handleMe(c *gin.Context) {
	p := principal(c)
	resp := gin.H{"admin": p.Admin, "auth_method": p.Method}
	if p.Method == "session" && p.Session != nil {
		if csrf, err := c.Cookie(csrfCookie); err == nil {
			resp["csrf_token"] = csrf
		}
		resp["session"] = gin.H{"id": p.Session.ID, "expires_at": p.Session.ExpiresAt, "last_seen_at": p.Session.LastSeenAt}
	}
	perms := []string{}
	for _, perm := range []string{authz.PermRead, authz.PermDeploy, authz.PermOperate, authz.PermManage, authz.PermAdmin} {
		if p.Can(perm) {
			perms = append(perms, perm)
		}
	}
	resp["permissions"] = perms
	resp["csrf_token"] = csrfFor(c)
	c.JSON(http.StatusOK, resp)
}

func csrfFor(c *gin.Context) string {
	if p := principal(c); p != nil && p.Method == "session" && p.Session != nil {
		if csrf, err := c.Cookie(csrfCookie); err == nil {
			return csrf
		}
	}
	return ""
}

type profileRequest struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// PATCH /api/v1/auth/profile
func (s *Server) handleUpdateProfile(c *gin.Context) {
	var req profileRequest
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	fields := map[string]string{}
	if req.Name == "" || len(req.Name) > 100 {
		fields["name"] = "Name is required (max 100 characters)."
	}
	if !validEmail(req.Email) {
		fields["email"] = "Enter a valid email address."
	}
	if len(fields) > 0 {
		abortFieldErrors(c, fields)
		return
	}
	p := principal(c)
	updated, err := s.st.UpdateAdminProfile(c.Request.Context(), p.Admin.ID, req.Name, req.Email)
	if err != nil {
		s.storeErr(c, err, "administrator")
		return
	}
	s.audit(c, "auth.profile_updated", "administrator", p.Admin.ID, map[string]any{"email": updated.Email})
	c.JSON(http.StatusOK, gin.H{"admin": updated})
}

type passwordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// POST /api/v1/auth/password
func (s *Server) handleChangePassword(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	var req passwordRequest
	if !bindJSON(c, &req) {
		return
	}
	if ok, err := crypto.VerifyPassword(req.CurrentPassword, p.Admin.PasswordHash); err != nil || !ok {
		s.audit(c, "auth.password_change_failed", "administrator", p.Admin.ID, nil)
		abortErr(c, http.StatusBadRequest, "invalid_password", "Current password is incorrect.")
		return
	}
	hash, err := crypto.HashPassword(req.NewPassword)
	if err != nil {
		s.badRequest(c, err.Error())
		return
	}
	if err := s.st.UpdateAdminPassword(c.Request.Context(), p.Admin.ID, hash); err != nil {
		s.internal(c, err)
		return
	}
	// Revoke every other session.
	_ = s.st.RevokeAllSessionsForAdmin(c.Request.Context(), p.Admin.ID, p.Session.ID)
	s.audit(c, "auth.password_changed", "administrator", p.Admin.ID, nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// POST /api/v1/auth/2fa/setup
func (s *Server) handleTOTPSetup(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	secret, otpauthURL, err := crypto.NewTOTPSecret("L0wkey Cloudpanel", p.Admin.Email)
	if err != nil {
		s.internal(c, err)
		return
	}
	enc, err := s.box.EncryptString(secret)
	if err != nil {
		s.internal(c, err)
		return
	}
	if err := s.rdb.Set(c.Request.Context(), "lk:totp-pending:"+p.Admin.ID, enc, 15*time.Minute).Err(); err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"secret": secret, "otpauth_url": otpauthURL})
}

// POST /api/v1/auth/2fa/enable
func (s *Server) handleTOTPEnable(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	var req struct {
		Code string `json:"code"`
	}
	if !bindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	enc, err := s.rdb.GetDel(ctx, "lk:totp-pending:"+p.Admin.ID).Result()
	if err != nil || enc == "" {
		s.badRequest(c, "No pending two-factor setup was found. Start the setup again.")
		return
	}
	secret, err := s.box.DecryptString(enc)
	if err != nil {
		s.internal(c, err)
		return
	}
	if !crypto.ValidateTOTP(secret, req.Code) {
		// Allow retry with the same pending secret for a short window.
		_ = s.rdb.Set(ctx, "lk:totp-pending:"+p.Admin.ID, enc, 10*time.Minute).Err()
		s.badRequest(c, "The authentication code is invalid. Check your authenticator app and try again.")
		return
	}
	if err := s.st.SetAdminTOTP(ctx, p.Admin.ID, &enc, true); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "auth.2fa_enabled", "administrator", p.Admin.ID, nil)
	c.JSON(http.StatusOK, gin.H{"ok": true, "totp_enabled": true})
}

// POST /api/v1/auth/2fa/disable
func (s *Server) handleTOTPDisable(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !bindJSON(c, &req) {
		return
	}
	ctx := c.Request.Context()
	if ok, err := crypto.VerifyPassword(req.Password, p.Admin.PasswordHash); err != nil || !ok {
		s.badRequest(c, "Password is incorrect.")
		return
	}
	if p.Admin.TOTPEnabled && p.Admin.TOTPSecret != nil {
		secret, err := s.box.DecryptString(*p.Admin.TOTPSecret)
		if err != nil || !crypto.ValidateTOTP(secret, req.Code) {
			s.badRequest(c, "A valid authentication code is required to disable two-factor authentication.")
			return
		}
	}
	if err := s.st.SetAdminTOTP(ctx, p.Admin.ID, nil, false); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "auth.2fa_disabled", "administrator", p.Admin.ID, nil)
	c.JSON(http.StatusOK, gin.H{"ok": true, "totp_enabled": false})
}

// GET /api/v1/auth/sessions
func (s *Server) handleListSessions(c *gin.Context) {
	p := principal(c)
	sessions, err := s.st.ListSessionsForAdmin(c.Request.Context(), p.Admin.ID)
	if err != nil {
		s.internal(c, err)
		return
	}
	currentID := ""
	if p.Session != nil {
		currentID = p.Session.ID
	}
	c.JSON(http.StatusOK, gin.H{"sessions": sessions, "current_session_id": currentID})
}

// DELETE /api/v1/auth/sessions/:id
func (s *Server) handleRevokeSession(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	id := c.Param("id")
	if id == p.Session.ID {
		s.badRequest(c, "Use sign out to end the current session.")
		return
	}
	sessions, err := s.st.ListSessionsForAdmin(c.Request.Context(), p.Admin.ID)
	if err != nil {
		s.internal(c, err)
		return
	}
	for _, sess := range sessions {
		if sess.ID == id {
			_ = s.st.RevokeSession(c.Request.Context(), id)
			s.audit(c, "auth.session_revoked", "session", id, nil)
			c.JSON(http.StatusOK, gin.H{"ok": true})
			return
		}
	}
	s.notFound(c, "session")
}

// DELETE /api/v1/auth/sessions
func (s *Server) handleRevokeOtherSessions(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	if err := s.st.RevokeAllSessionsForAdmin(c.Request.Context(), p.Admin.ID, p.Session.ID); err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "auth.other_sessions_revoked", "administrator", p.Admin.ID, nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// GET /api/v1/auth/api-tokens
func (s *Server) handleListAPITokens(c *gin.Context) {
	p := principal(c)
	tokens, err := s.st.ListAPITokens(c.Request.Context(), p.Admin.ID)
	if err != nil {
		s.internal(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"api_tokens": tokens})
}

// POST /api/v1/auth/api-tokens
func (s *Server) handleCreateAPIToken(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	var req struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		ExpiresInDays int      `json:"expires_in_days"`
	}
	if !bindJSON(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		abortFieldErrors(c, map[string]string{"name": "Token name is required (max 80 characters)."})
		return
	}
	if len(req.Scopes) == 0 {
		req.Scopes = []string{"read"}
	}
	seen := map[string]bool{}
	var scopes []string
	for _, sc := range req.Scopes {
		sc = strings.TrimSpace(sc)
		if !authz.ValidScope(sc) {
			abortFieldErrors(c, map[string]string{"scopes": "Unknown scope: " + sc})
			return
		}
		if sc == "admin" && !authz.RoleCan(p.Admin.Role, authz.PermAdmin) {
			s.forbidden(c)
			return
		}
		if !seen[sc] {
			seen[sc] = true
			scopes = append(scopes, sc)
		}
	}
	var expiresAt *time.Time
	if req.ExpiresInDays > 0 {
		if req.ExpiresInDays > 3650 {
			req.ExpiresInDays = 3650
		}
		t := time.Now().AddDate(0, 0, req.ExpiresInDays)
		expiresAt = &t
	}
	full, prefix, hash, err := crypto.NewAPIToken()
	if err != nil {
		s.internal(c, err)
		return
	}
	tok, err := s.st.CreateAPIToken(c.Request.Context(), p.Admin.ID, req.Name, prefix, hash, scopes, expiresAt)
	if err != nil {
		s.internal(c, err)
		return
	}
	s.audit(c, "auth.api_token_created", "api_token", tok.ID, map[string]any{"name": tok.Name, "scopes": scopes})
	c.JSON(http.StatusCreated, gin.H{"token": full, "api_token": tok})
}

// DELETE /api/v1/auth/api-tokens/:id
func (s *Server) handleRevokeAPIToken(c *gin.Context) {
	if !s.requireSessionCaller(c) {
		return
	}
	p := principal(c)
	id := c.Param("id")
	if err := s.st.RevokeAPIToken(c.Request.Context(), p.Admin.ID, id); err != nil {
		s.storeErr(c, err, "API token")
		return
	}
	s.audit(c, "auth.api_token_revoked", "api_token", id, nil)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// auditWith writes an audit entry for an explicit admin (used before a session exists).
func (s *Server) auditWith(_ any, _ string, admin *store.Administrator, action, resourceType, resourceID string, c *gin.Context, metadata map[string]any) {
	entry := &store.AuditLog{
		ActorType: "admin", ActorLabel: admin.Email, Action: action, ResourceType: resourceType, ResourceID: resourceID,
		IP: c.ClientIP(), UserAgent: truncateStr(c.Request.UserAgent(), 300),
	}
	if admin != nil {
		entry.AdminID = &admin.ID
	}
	if metadata != nil {
		if raw, err := jsonMarshal(metadata); err == nil {
			entry.Metadata = raw
		}
	}
	_ = s.st.InsertAudit(context.WithoutCancel(c.Request.Context()), entry)
}
