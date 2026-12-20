package orchestrator

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const githubAPIBase = "https://api.github.com"

// GitHubConfig is the non-secret GitHub App configuration stored in integrations.config.
type GitHubConfig struct {
	AppID          int64  `json:"app_id"`
	Slug           string `json:"slug"`
	ClientID       string `json:"client_id"`
	HTMLURL        string `json:"html_url,omitempty"`
	InstallationID int64  `json:"installation_id,omitempty"`
	Account        string `json:"account,omitempty"`
}

// GitHubSecrets holds decrypted GitHub App secrets.
type GitHubSecrets struct {
	ClientSecret  string `json:"client_secret"`
	PrivateKey    string `json:"private_key"`
	WebhookSecret string `json:"webhook_secret"`
}

// GitHubInstallation is a GitHub App installation summary.
type GitHubInstallation struct {
	ID      int64 `json:"id"`
	Account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
}

// GitHubRepo is a repository accessible to the installation.
type GitHubRepo struct {
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	Description   string `json:"description"`
	HTMLURL       string `json:"html_url"`
	Language      string `json:"language"`
	UpdatedAt     string `json:"updated_at"`
}

// GitHubBranch is a branch with its latest commit.
type GitHubBranch struct {
	Name   string `json:"name"`
	Commit struct {
		SHA string `json:"sha"`
	} `json:"commit"`
}

// GetGitHubIntegration returns the stored GitHub App config and decrypted secrets.
func (o *Orchestrator) GetGitHubIntegration(ctx context.Context) (*GitHubConfig, *GitHubSecrets, error) {
	integ, err := o.st.IntegrationByProvider(ctx, "github")
	if err != nil {
		return nil, nil, errors.New("github integration is not configured")
	}
	var cfg GitHubConfig
	if err := json.Unmarshal(integ.Config, &cfg); err != nil {
		return nil, nil, errors.New("github integration config is corrupted")
	}
	var sec GitHubSecrets
	if integ.SecretsEncrypted != "" {
		if err := o.box.DecryptJSON(integ.SecretsEncrypted, &sec); err != nil {
			return nil, nil, errors.New("failed to decrypt github integration secrets")
		}
	}
	return &cfg, &sec, nil
}

// SaveGitHubIntegration persists the GitHub App configuration.
func (o *Orchestrator) SaveGitHubIntegration(ctx context.Context, cfg GitHubConfig, secrets GitHubSecrets) error {
	// Validate the private key parses.
	if _, err := parseRSAPrivateKey(secrets.PrivateKey); err != nil {
		return errors.New("private key is not a valid RSA PEM key")
	}
	rawCfg, _ := json.Marshal(cfg)
	enc, err := o.box.EncryptJSON(secrets)
	if err != nil {
		return err
	}
	_, err = o.st.UpsertIntegration(ctx, "github", rawCfg, enc)
	o.ghMu.Lock()
	o.ghTokens = map[int64]cachedToken{}
	o.ghMu.Unlock()
	return err
}

// GitHubAppJWT creates an RS256 JWT for authenticating as the GitHub App.
func GitHubAppJWT(cfg *GitHubConfig, secrets *GitHubSecrets) (string, error) {
	key, err := parseRSAPrivateKey(secrets.PrivateKey)
	if err != nil {
		return "", err
	}
	now := time.Now()
	claims := jwt.MapClaims{
		"iat": now.Add(-60 * time.Second).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": strconv.FormatInt(cfg.AppID, 10),
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	return tok.SignedString(key)
}

func parseRSAPrivateKey(pemStr string) (any, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemStr)))
	if block == nil {
		return nil, errors.New("invalid PEM data")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	return k, nil
}

// GitHubInstallationToken returns a cached installation access token.
func (o *Orchestrator) GitHubInstallationToken(ctx context.Context) (string, error) {
	cfg, sec, err := o.GetGitHubIntegration(ctx)
	if err != nil {
		return "", err
	}
	if cfg.InstallationID == 0 {
		return "", errors.New("github app is not installed on any account yet")
	}
	o.ghMu.Lock()
	if t, ok := o.ghTokens[cfg.InstallationID]; ok && time.Until(t.expiry) > 2*time.Minute {
		o.ghMu.Unlock()
		return t.token, nil
	}
	o.ghMu.Unlock()

	appJWT, err := GitHubAppJWT(cfg, sec)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("%s/app/installations/%d/access_tokens", githubAPIBase, cfg.InstallationID), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+appJWT)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "L0wkey-Cloudpanel")
	resp, err := o.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("github token request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github returned HTTP %d while creating an installation token", resp.StatusCode)
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Token == "" {
		return "", errors.New("unexpected github token response")
	}
	o.ghMu.Lock()
	o.ghTokens[cfg.InstallationID] = cachedToken{token: out.Token, expiry: out.ExpiresAt}
	o.ghMu.Unlock()
	return out.Token, nil
}

func (o *Orchestrator) githubGET(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAPIBase+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "L0wkey-Cloudpanel")
	resp, err := o.http.Do(req)
	if err != nil {
		return fmt.Errorf("github request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github returned HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

// GitHubInstallURL builds the GitHub App installation URL with a signed state.
func (o *Orchestrator) GitHubInstallURL(ctx context.Context) (string, error) {
	cfg, _, err := o.GetGitHubIntegration(ctx)
	if err != nil {
		return "", err
	}
	if cfg.Slug == "" {
		return "", errors.New("github app slug is not configured")
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	state := base64.RawURLEncoding.EncodeToString([]byte(ts)) + "." + o.hmacHex("ghstate", ts)
	return fmt.Sprintf("https://github.com/apps/%s/installations/new?state=%s", url.PathEscape(cfg.Slug), url.QueryEscape(state)), nil
}

// VerifyGitHubState validates the signed OAuth/install state parameter.
func (o *Orchestrator) VerifyGitHubState(state string) bool {
	parts := strings.SplitN(state, ".", 2)
	if len(parts) != 2 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	ts, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)) > 30*time.Minute {
		return false
	}
	return hmacEqual(o.hmacHex("ghstate", string(raw)), parts[1])
}

// CompleteGitHubInstallation stores the installation ID and account after the callback.
func (o *Orchestrator) CompleteGitHubInstallation(ctx context.Context, installationID int64) (*GitHubConfig, error) {
	cfg, sec, err := o.GetGitHubIntegration(ctx)
	if err != nil {
		return nil, err
	}
	appJWT, err := GitHubAppJWT(cfg, sec)
	if err != nil {
		return nil, err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/app/installations/%d", githubAPIBase, installationID), nil)
	req.Header.Set("Authorization", "Bearer "+appJWT)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "L0wkey-Cloudpanel")
	resp, err := o.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github returned HTTP %d for installation lookup", resp.StatusCode)
	}
	var inst GitHubInstallation
	if err := json.Unmarshal(body, &inst); err != nil {
		return nil, errors.New("unexpected github installation response")
	}
	cfg.InstallationID = installationID
	cfg.Account = inst.Account.Login
	if err := o.SaveGitHubIntegration(ctx, *cfg, *sec); err != nil {
		return nil, err
	}
	return cfg, nil
}

// GitHubListRepos lists repositories accessible to the installation.
func (o *Orchestrator) GitHubListRepos(ctx context.Context) ([]GitHubRepo, error) {
	token, err := o.GitHubInstallationToken(ctx)
	if err != nil {
		return nil, err
	}
	var out struct {
		Repositories []GitHubRepo `json:"repositories"`
	}
	if err := o.githubGET(ctx, token, "/installation/repositories?per_page=100", &out); err != nil {
		return nil, err
	}
	return out.Repositories, nil
}

// GitHubListBranches lists branches for a repository.
func (o *Orchestrator) GitHubListBranches(ctx context.Context, owner, repo string) ([]GitHubBranch, error) {
	if owner == "" || repo == "" || strings.ContainsAny(owner+repo, "/?#") {
		return nil, errors.New("invalid repository")
	}
	token, err := o.GitHubInstallationToken(ctx)
	if err != nil {
		return nil, err
	}
	var branches []GitHubBranch
	if err := o.githubGET(ctx, token, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo)+"/branches?per_page=100", &branches); err != nil {
		return nil, err
	}
	return branches, nil
}

// VerifyGitHubSignature validates the X-Hub-Signature-256 header against the body.
func VerifyGitHubSignature(secret string, body []byte, header string) bool {
	if secret == "" || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(strings.TrimPrefix(header, "sha256=")))
}

// GitHubWebhookSecret returns the configured webhook secret.
func (o *Orchestrator) GitHubWebhookSecret(ctx context.Context) (string, error) {
	_, sec, err := o.GetGitHubIntegration(ctx)
	if err != nil {
		return "", err
	}
	return sec.WebhookSecret, nil
}

// GitHubPushEvent is the subset of the push webhook payload we use.
type GitHubPushEvent struct {
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Deleted    bool   `json:"deleted"`
	Repository struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
	} `json:"repository"`
	HeadCommit *struct {
		Message string `json:"message"`
	} `json:"head_commit"`
}

// TriggerGitHubPushDeploy starts deployments for matching auto-deploy applications.
func (o *Orchestrator) TriggerGitHubPushDeploy(ctx context.Context, evt GitHubPushEvent) (int, []string) {
	if evt.Deleted || !strings.HasPrefix(evt.Ref, "refs/heads/") {
		return 0, nil
	}
	branch := strings.TrimPrefix(evt.Ref, "refs/heads/")
	msg := ""
	if evt.HeadCommit != nil {
		msg = evt.HeadCommit.Message
	}
	rows, err := o.st.Pool.Query(ctx, `
		SELECT id FROM applications
		WHERE deleted_at IS NULL AND auto_deploy = true AND github_repo IS NOT NULL AND lower(github_repo) = lower($1)
		  AND repo_branch = $2 AND current_image IS NOT NULL`, evt.Repository.FullName, branch)
	_ = err
	if rows == nil {
		return 0, nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	var started []string
	for _, id := range ids {
		app, err := o.st.ApplicationByID(ctx, id)
		if err != nil {
			continue
		}
		if _, err := o.StartDeployment(ctx, app, DeployOptions{Trigger: "webhook", CommitSHA: evt.After, CommitMessage: msg}); err != nil {
			o.log.Warn("webhook deployment failed to start", "application_id", id, "error", err)
			continue
		}
		started = append(started, id)
	}
	return len(started), started
}
