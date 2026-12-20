package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// cliConfig is stored at <user config dir>/lowkey/config.json with mode 0600.
type cliConfig struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

func configPath() string {
	if v := os.Getenv("LOWKEY_CLI_CONFIG"); v != "" {
		return v
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "lowkey", "config.json")
}

func loadConfig() cliConfig {
	var c cliConfig
	if b, err := os.ReadFile(configPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if v := os.Getenv("LOWKEY_API_URL"); v != "" {
		c.URL = v
	}
	if v := os.Getenv("LOWKEY_API_TOKEN"); v != "" {
		c.Token = v
	}
	if flagURL != "" {
		c.URL = flagURL
	}
	if flagToken != "" {
		c.Token = flagToken
	}
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	return c
}

func saveConfig(c cliConfig) error {
	p := configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return err
	}
	return os.Chmod(p, 0o600)
}

// apiClient talks to the Control Plane REST API.
type apiClient struct {
	base   string
	token  string
	client *http.Client
	// cookie session (used only during interactive login)
	jarCookies []*http.Cookie
	csrf       string
}

func newAPIClient(c cliConfig) *apiClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if os.Getenv("LOWKEY_INSECURE") == "1" {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // explicit opt-in for lab use
	}
	return &apiClient{base: strings.TrimRight(c.URL, "/"), token: c.Token, client: &http.Client{Timeout: 0, Transport: transport}}
}

func (a *apiClient) requireAuth() error {
	if a.base == "" {
		return errors.New("no control plane URL configured: run 'lowkey login --url https://panel.example.com' or pass --url")
	}
	if a.token == "" {
		return errors.New("not logged in: run 'lowkey login --url https://panel.example.com'")
	}
	return nil
}

type apiError struct {
	Status  int
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields"`
}

func (e *apiError) Error() string {
	if len(e.Fields) > 0 {
		parts := []string{}
		for k, v := range e.Fields {
			parts = append(parts, k+": "+v)
		}
		return fmt.Sprintf("%s (%s)", e.Message, strings.Join(parts, "; "))
	}
	return e.Message
}

func (a *apiClient) do(method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.base+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	for _, c := range a.jarCookies {
		req.AddCookie(c)
	}
	if a.csrf != "" {
		req.Header.Set("X-CSRF-Token", a.csrf)
	}
	req.Header.Set("User-Agent", "lowkey-cli/"+version+" ("+runtime.GOOS+"/"+runtime.GOARCH+")")
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if jar := resp.Cookies(); len(jar) > 0 {
		a.jarCookies = jar
		for _, c := range jar {
			if c.Name == "lk_csrf" {
				a.csrf = c.Value
			}
		}
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if resp.StatusCode >= 400 {
		var wrap struct {
			Error apiError `json:"error"`
		}
		_ = json.Unmarshal(raw, &wrap)
		if wrap.Error.Message == "" {
			wrap.Error.Message = strings.TrimSpace(string(raw))
		}
		wrap.Error.Status = resp.StatusCode
		return &wrap.Error
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// uploadSource uploads a ZIP archive for an application and optionally triggers a deployment.
func (a *apiClient) uploadSource(appID string, zipPath string, deploy bool) (map[string]any, error) {
	f, err := os.Open(zipPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		part, err := mw.CreateFormFile("file", "source.zip")
		if err == nil {
			_, err = io.Copy(part, f)
		}
		if err == nil {
			err = mw.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	u := a.base + "/api/v1/applications/" + url.PathEscape(appID) + "/source"
	if deploy {
		u += "?deploy=true"
	}
	req, err := http.NewRequest(http.MethodPost, u, pr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	req.Header.Set("User-Agent", "lowkey-cli/"+version)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upload failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 400 {
		var wrap struct {
			Error apiError `json:"error"`
		}
		_ = json.Unmarshal(raw, &wrap)
		if wrap.Error.Message == "" {
			wrap.Error.Message = strings.TrimSpace(string(raw))
		}
		return nil, &wrap.Error
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (a *apiClient) poll(fn func() (bool, error), interval, timeout time.Duration, desc string) error {
	deadline := time.Now().Add(timeout)
	for {
		done, err := fn()
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for %s", desc)
		}
		time.Sleep(interval)
	}
}
