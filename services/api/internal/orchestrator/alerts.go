package orchestrator

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hibiken/asynq"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

func hmacEqual(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}

// ---------------------------------------------------------------------------
// Notifications
// ---------------------------------------------------------------------------

// Notify creates an in-app notification, pushes it to dashboards and fans it out
// to configured notification channels (webhook, Slack, Discord, email).
func (o *Orchestrator) Notify(ctx context.Context, typ, category, title, message, link string) {
	n, err := o.st.CreateNotification(ctx, typ, category, title, message, link)
	if err != nil {
		o.log.Warn("create notification failed", "error", err)
		return
	}
	if o.hub != nil {
		o.hub.Publish(ctx, "notifications", "notification.new", n)
	}
	go o.dispatchChannels(context.WithoutCancel(ctx), category, title, message, link)
}

// ChannelConfig is the decrypted per-channel configuration.
type ChannelConfig struct {
	URL        string   `json:"url,omitempty"`         // generic webhook
	WebhookURL string   `json:"webhook_url,omitempty"` // slack/discord
	Secret     string   `json:"secret,omitempty"`      // generic webhook HMAC secret
	SMTPHost   string   `json:"smtp_host,omitempty"`
	SMTPPort   int      `json:"smtp_port,omitempty"`
	Username   string   `json:"username,omitempty"`
	Password   string   `json:"password,omitempty"`
	From       string   `json:"from,omitempty"`
	To         []string `json:"to,omitempty"`
	UseTLS     bool     `json:"use_tls,omitempty"`
}

func (o *Orchestrator) dispatchChannels(ctx context.Context, event, title, message, link string) {
	channels, err := o.st.ListNotificationChannels(ctx)
	if err != nil {
		return
	}
	settings := o.GetSettings(ctx)
	for i := range channels {
		ch := channels[i]
		if !ch.Enabled || !eventMatches(ch.Events, event) {
			continue
		}
		select {
		case o.hookSem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		go func(ch store.NotificationChannel) {
			defer func() { <-o.hookSem }()
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			err := o.sendChannel(cctx, &ch, event, title, message, link, settings.AllowPrivateWebhooks)
			status := "ok"
			if err != nil {
				status = "error: " + truncate(err.Error(), 180)
				o.log.Warn("notification channel failed", "channel", ch.Name, "kind", ch.Kind, "error", err)
			}
			_ = o.st.SetChannelStatus(ctx, ch.ID, status)
		}(ch)
	}
}

// TestChannel sends a synchronous test notification through one channel.
func (o *Orchestrator) TestChannel(ctx context.Context, ch *store.NotificationChannel) error {
	settings := o.GetSettings(ctx)
	return o.sendChannel(ctx, ch, "test", "Test notification", "This is a test notification from L0wkey Cloudpanel. Your notification channel is working.", "", settings.AllowPrivateWebhooks)
}

func eventMatches(events []string, event string) bool {
	if len(events) == 0 {
		return true
	}
	for _, e := range events {
		e = strings.TrimSpace(e)
		if e == "*" || e == event {
			return true
		}
		if strings.HasSuffix(e, ".*") && strings.HasPrefix(event, strings.TrimSuffix(e, "*")) {
			return true
		}
	}
	return false
}

func (o *Orchestrator) sendChannel(ctx context.Context, ch *store.NotificationChannel, event, title, message, link string, allowPrivate bool) error {
	var cfg ChannelConfig
	if err := o.box.DecryptJSON(ch.ConfigEncrypted, &cfg); err != nil {
		return errors.New("failed to decrypt channel configuration")
	}
	switch ch.Kind {
	case "webhook":
		if cfg.URL == "" {
			return errors.New("webhook URL is not configured")
		}
		payload, _ := json.Marshal(map[string]any{"event": event, "title": title, "message": message, "link": link, "timestamp": time.Now().UTC()})
		_, err := o.postJSON(ctx, cfg.URL, payload, cfg.Secret, allowPrivate, nil)
		return err
	case "slack":
		if cfg.WebhookURL == "" {
			return errors.New("Slack webhook URL is not configured")
		}
		text := fmt.Sprintf("*%s*\n%s", title, message)
		if link != "" {
			text += "\n" + link
		}
		payload, _ := json.Marshal(map[string]any{"text": text})
		_, err := o.postJSON(ctx, cfg.WebhookURL, payload, "", allowPrivate, nil)
		return err
	case "discord":
		if cfg.WebhookURL == "" {
			return errors.New("Discord webhook URL is not configured")
		}
		content := fmt.Sprintf("**%s**\n%s", title, message)
		if link != "" {
			content += "\n" + link
		}
		payload, _ := json.Marshal(map[string]any{"content": content})
		_, err := o.postJSON(ctx, cfg.WebhookURL, payload, "", allowPrivate, nil)
		return err
	case "email":
		return o.sendEmail(ctx, &cfg, title, message, link)
	default:
		return fmt.Errorf("unsupported channel kind %q", ch.Kind)
	}
}

func (o *Orchestrator) sendEmail(ctx context.Context, cfg *ChannelConfig, title, message, link string) error {
	if cfg.SMTPHost == "" || len(cfg.To) == 0 || cfg.From == "" {
		return errors.New("email channel requires smtp_host, from and to")
	}
	port := cfg.SMTPPort
	if port == 0 {
		port = 587
	}
	if _, err := mail.ParseAddress(cfg.From); err != nil {
		return errors.New("invalid from address")
	}
	for _, to := range cfg.To {
		if _, err := mail.ParseAddress(to); err != nil {
			return fmt.Errorf("invalid recipient %q", to)
		}
	}
	// Basic header-injection guard.
	clean := func(s string) string {
		return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
	}
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n\r\n%s\r\n",
		clean(cfg.From), clean(strings.Join(cfg.To, ", ")), clean(title), message, link)
	var auth smtp.Auth
	if cfg.Username != "" {
		auth = smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.SMTPHost)
	}
	addr := net.JoinHostPort(cfg.SMTPHost, strconv.Itoa(port))
	return smtp.SendMail(addr, auth, cfg.From, cfg.To, []byte(body))
}

// ValidateOutboundURL blocks SSRF targets: loopback, private, link-local and metadata ranges.
func ValidateOutboundURL(ctx context.Context, raw string, allowPrivate bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return errors.New("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("URL scheme must be http or https")
	}
	if allowPrivate {
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var ips []net.IP
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(rctx, u.Hostname())
		if err != nil {
			return errors.New("hostname could not be resolved")
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	if len(ips) == 0 {
		return errors.New("hostname resolved to no addresses")
	}
	for _, ip := range ips {
		if IsBlockedIP(ip) {
			return errors.New("destination resolves to a private, loopback or link-local address (blocked to prevent SSRF; enable 'allow_private_webhooks' to permit private destinations)")
		}
	}
	return nil
}

// IsBlockedIP reports whether an IP is in a range that must not be reached by webhooks.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	// Carrier-grade NAT 100.64.0.0/10
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
		return true
	}
	// Benchmark / documentation special ranges
	if ip4 := ip.To4(); ip4 != nil && ip4[0] == 192 && ip4[1] == 0 && ip4[2] == 0 {
		return true
	}
	return false
}

func (o *Orchestrator) postJSON(ctx context.Context, rawURL string, payload []byte, secret string, allowPrivate bool, headers map[string]string) (int, error) {
	if err := ValidateOutboundURL(ctx, rawURL, allowPrivate); err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "L0wkey-Cloudpanel/1.0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(payload)
		req.Header.Set("X-Lowkey-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	client := &http.Client{
		Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // never follow redirects (SSRF pivot protection)
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("endpoint returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

// ---------------------------------------------------------------------------
// Outgoing webhooks
// ---------------------------------------------------------------------------

type webhookJobPayload struct {
	WebhookID string          `json:"webhook_id"`
	Event     string          `json:"event"`
	Data      json.RawMessage `json:"data,omitempty"`
}

// FireWebhook enqueues signed deliveries for subscribed outgoing webhooks.
func (o *Orchestrator) FireWebhook(ctx context.Context, event string, data any) {
	if o.q == nil {
		return
	}
	hooks, err := o.st.ListWebhooks(ctx)
	if err != nil {
		return
	}
	raw, _ := json.Marshal(data)
	for _, h := range hooks {
		if !h.Enabled || !eventMatches(h.Events, event) {
			continue
		}
		payload := webhookJobPayload{WebhookID: h.ID, Event: event, Data: raw}
		if err := o.Enqueue(ctx, queue.TaskWebhookDeliver, payload, asynq.Queue("low"), asynq.MaxRetry(2)); err != nil {
			o.log.Warn("enqueue webhook delivery failed", "webhook", h.Name, "error", err)
		}
	}
}

// DeliverWebhook performs one outgoing webhook delivery attempt.
func (o *Orchestrator) DeliverWebhook(ctx context.Context, webhookID, event string, data json.RawMessage) error {
	hook, err := o.st.WebhookByID(ctx, webhookID)
	if err != nil {
		return nil // webhook deleted
	}
	if !hook.Enabled {
		return nil
	}
	secret, _ := o.box.DecryptOptional(hook.SecretEncrypted)
	settings := o.GetSettings(ctx)
	body, _ := json.Marshal(map[string]any{
		"event": event, "timestamp": time.Now().UTC(), "data": data, "platform": "lowkey-cloudpanel",
	})
	deliveryID := ""
	if id, err := randomHex(12); err == nil {
		deliveryID = id
	}
	headers := map[string]string{
		"X-Lowkey-Event":    event,
		"X-Lowkey-Delivery": deliveryID,
	}
	start := time.Now()
	status, perr := o.postJSON(ctx, hook.URL, body, secret, settings.AllowPrivateWebhooks, headers)
	dur := int(time.Since(start).Milliseconds())
	delivery := &store.WebhookDelivery{WebhookID: hook.ID, Event: event, URL: hook.URL, Success: perr == nil, DurationMs: &dur}
	if status > 0 {
		delivery.StatusCode = &status
	}
	if perr != nil {
		msg := truncate(perr.Error(), 300)
		delivery.Error = &msg
		_ = o.st.SetWebhookStatus(ctx, hook.ID, "error: "+msg)
	} else {
		_ = o.st.SetWebhookStatus(ctx, hook.ID, "ok")
	}
	_ = o.st.RecordWebhookDelivery(ctx, delivery)
	return perr
}

// SendTestWebhook sends a synchronous test payload and returns the outcome.
func (o *Orchestrator) SendTestWebhook(ctx context.Context, hook *store.Webhook) error {
	secret, _ := o.box.DecryptOptional(hook.SecretEncrypted)
	settings := o.GetSettings(ctx)
	body, _ := json.Marshal(map[string]any{"event": "test.ping", "timestamp": time.Now().UTC(), "data": map[string]string{"message": "This is a test delivery from L0wkey Cloudpanel"}})
	start := time.Now()
	status, err := o.postJSON(ctx, hook.URL, body, secret, settings.AllowPrivateWebhooks, map[string]string{"X-Lowkey-Event": "test.ping", "X-Lowkey-Delivery": "test"})
	dur := int(time.Since(start).Milliseconds())
	d := &store.WebhookDelivery{WebhookID: hook.ID, Event: "test.ping", URL: hook.URL, Success: err == nil, DurationMs: &dur}
	if status > 0 {
		d.StatusCode = &status
	}
	if err != nil {
		msg := truncate(err.Error(), 300)
		d.Error = &msg
	}
	_ = o.st.RecordWebhookDelivery(ctx, d)
	return err
}

// ---------------------------------------------------------------------------
// Alert evaluation
// ---------------------------------------------------------------------------

type alertCondition struct {
	Key      string
	Type     string
	Severity string
	Title    string
	Message  string
	NodeID   *string
	AppID    *string
	Extra    string
	Metadata map[string]any
}

func alertKey(typ string, nodeID, appID *string, extra string) string {
	return typ + "|" + deref(nodeID) + "|" + deref(appID) + "|" + extra
}

// EvaluateAlerts checks thresholds and node/certificate/application health, then
// creates, refreshes or resolves alerts and emits notifications.
func (o *Orchestrator) EvaluateAlerts(ctx context.Context) error {
	settings := o.GetSettings(ctx)
	th := settings.AlertThresholds
	var conds []alertCondition

	nodes, err := o.st.ListNodes(ctx)
	if err != nil {
		return err
	}
	for i := range nodes {
		n := nodes[i]
		nid := n.ID
		if n.Status == "offline" && n.EnrolledAt != nil {
			conds = append(conds, alertCondition{
				Key: alertKey("node_offline", &nid, nil, ""), Type: "node_offline", Severity: "critical", NodeID: &nid,
				Title:    fmt.Sprintf("Node offline: %s", n.Name),
				Message:  fmt.Sprintf("Node %s (%s) has stopped reporting to the control plane.", n.Name, n.PublicIP),
				Metadata: map[string]any{"node_name": n.Name},
			})
		}
		if n.Status != "online" {
			continue
		}
		m, merr := o.st.LatestNodeMetric(ctx, n.ID)
		if merr != nil || m == nil || time.Since(m.TS) > 5*time.Minute {
			continue
		}
		if m.CPUPercent >= th.CPUPercent {
			conds = append(conds, alertCondition{
				Key: alertKey("high_cpu", &nid, nil, ""), Type: "high_cpu", Severity: "warning", NodeID: &nid,
				Title:    fmt.Sprintf("High CPU usage on %s", n.Name),
				Message:  fmt.Sprintf("CPU usage is %.1f%% (threshold %.0f%%).", m.CPUPercent, th.CPUPercent),
				Metadata: map[string]any{"cpu_percent": m.CPUPercent, "threshold": th.CPUPercent},
			})
		}
		if m.MemTotalMB > 0 {
			pct := float64(m.MemUsedMB) / float64(m.MemTotalMB) * 100
			if pct >= th.MemoryPercent {
				conds = append(conds, alertCondition{
					Key: alertKey("high_memory", &nid, nil, ""), Type: "high_memory", Severity: "warning", NodeID: &nid,
					Title:    fmt.Sprintf("High memory usage on %s", n.Name),
					Message:  fmt.Sprintf("Memory usage is %.1f%% (threshold %.0f%%).", pct, th.MemoryPercent),
					Metadata: map[string]any{"memory_percent": pct, "threshold": th.MemoryPercent},
				})
			}
		}
		if m.DiskTotalMB > 0 {
			pct := float64(m.DiskUsedMB) / float64(m.DiskTotalMB) * 100
			if pct >= th.DiskPercent {
				conds = append(conds, alertCondition{
					Key: alertKey("disk_full", &nid, nil, ""), Type: "disk_full", Severity: "warning", NodeID: &nid,
					Title:    fmt.Sprintf("Disk almost full on %s", n.Name),
					Message:  fmt.Sprintf("Disk usage is %.1f%% (threshold %.0f%%).", pct, th.DiskPercent),
					Metadata: map[string]any{"disk_percent": pct, "threshold": th.DiskPercent},
				})
			}
		}
	}

	// Unhealthy applications (no successful deployment yet).
	apps, aerr := o.st.ListApplications(ctx, store.AppFilter{Status: "failed"})
	if aerr == nil {
		for i := range apps {
			a := apps[i]
			aid := a.ID
			msg := "The latest deployment failed and no working version is running."
			if a.StatusMessage != nil {
				msg = *a.StatusMessage
			}
			conds = append(conds, alertCondition{
				Key: alertKey("app_unhealthy", nil, &aid, ""), Type: "app_unhealthy", Severity: "warning", AppID: &aid,
				Title: fmt.Sprintf("Application unhealthy: %s", a.Name), Message: msg,
				Metadata: map[string]any{"application_name": a.Name},
			})
		}
	}

	// SSL certificates nearing expiry or expired.
	certs, cerr := o.st.ListSSLCertificates(ctx, "")
	if cerr == nil {
		now := time.Now()
		for i := range certs {
			c := certs[i]
			if c.NotAfter == nil || c.Provider != "letsencrypt" {
				continue
			}
			expiringAt := c.NotAfter.AddDate(0, 0, -th.SSLExpiryDays)
			if !now.Before(expiringAt) {
				sev := "warning"
				title := fmt.Sprintf("SSL certificate expiring soon: %s", c.Domain)
				msg := fmt.Sprintf("Certificate for %s expires on %s.", c.Domain, c.NotAfter.Format("2006-01-02"))
				if c.NotAfter.Before(now) {
					sev = "critical"
					title = fmt.Sprintf("SSL certificate expired: %s", c.Domain)
				}
				conds = append(conds, alertCondition{
					Key: alertKey("ssl_expiring", nil, nil, c.Domain), Type: "ssl_expiring", Severity: sev, Extra: c.Domain,
					Title: title, Message: msg,
					Metadata: map[string]any{"domain": c.Domain, "not_after": c.NotAfter},
				})
			}
		}
	}

	active, err := o.st.ListAlerts(ctx, "active", 500)
	if err != nil {
		return err
	}
	existing := map[string]*store.Alert{}
	for i := range active {
		a := active[i]
		extra := ""
		if len(a.Metadata) > 0 {
			var meta map[string]any
			if json.Unmarshal(a.Metadata, &meta) == nil {
				if d, ok := meta["domain"].(string); ok {
					extra = d
				}
			}
		}
		key := alertKey(a.Type, a.NodeID, a.ApplicationID, extra)
		existing[key] = &a
	}

	autoResolvable := map[string]bool{"node_offline": true, "high_cpu": true, "high_memory": true, "disk_full": true, "app_unhealthy": true, "ssl_expiring": true}
	seen := map[string]bool{}
	changed := false
	for _, c := range conds {
		seen[c.Key] = true
		if cur, ok := existing[c.Key]; ok {
			if cur.Message != c.Message {
				_ = o.st.TouchAlert(ctx, cur.ID, c.Message)
			}
			continue
		}
		meta, _ := json.Marshal(c.Metadata)
		created, cerr := o.st.CreateAlert(ctx, &store.Alert{
			Type: c.Type, Severity: c.Severity, NodeID: c.NodeID, ApplicationID: c.AppID, Title: c.Title, Message: c.Message, Metadata: meta,
		})
		if cerr != nil {
			o.log.Warn("create alert failed", "error", cerr)
			continue
		}
		changed = true
		typ := "warning"
		if c.Severity == "critical" {
			typ = "error"
		}
		link := ""
		if c.AppID != nil {
			link = "/applications/" + *c.AppID
		} else if c.NodeID != nil {
			link = "/nodes/" + *c.NodeID
		}
		o.Notify(ctx, typ, "alert", c.Title, c.Message, link)
		o.FireWebhook(ctx, "alert.triggered", map[string]any{"alert_id": created.ID, "type": c.Type, "severity": c.Severity, "title": c.Title, "message": c.Message})
	}
	for key, a := range existing {
		if seen[key] || !autoResolvable[a.Type] {
			continue
		}
		if err := o.st.ResolveAlert(ctx, a.ID); err == nil {
			changed = true
			o.Notify(ctx, "info", "alert", "Resolved: "+a.Title, "The condition has cleared.", "")
			o.FireWebhook(ctx, "alert.resolved", map[string]any{"alert_id": a.ID, "type": a.Type, "title": a.Title})
		}
	}
	if changed {
		o.hub.Publish(ctx, "alerts", "alerts.updated", map[string]any{"changed": true})
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
