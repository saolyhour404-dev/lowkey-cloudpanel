package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/crypto"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// DomainProxyOptions is the validated per-domain proxy configuration stored in
// domains.proxy_config.
type DomainProxyOptions struct {
	Headers      map[string]string `json:"headers,omitempty"`
	BodyLimitMB  int               `json:"body_limit_mb,omitempty"`
	TimeoutSec   int               `json:"timeout_sec,omitempty"`
	RateLimitRPS int               `json:"rate_limit_rps,omitempty"`
	BasicAuth    *BasicAuthConfig  `json:"basic_auth,omitempty"`
}

// BasicAuthConfig holds a username and bcrypt hash.
type BasicAuthConfig struct {
	Username string `json:"username"`
	Hash     string `json:"hash"`
}

// RenderNodeProxyConfig builds the desired proxy configuration for a node from
// domains, replicas and certificates.
func (o *Orchestrator) RenderNodeProxyConfig(ctx context.Context, nodeID string) (*protocol.ProxyApplyRequest, map[string]string, map[string]string, error) {
	node, err := o.st.NodeByID(ctx, nodeID)
	if err != nil {
		return nil, nil, nil, err
	}
	domains, err := o.st.DomainsByNode(ctx, node.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	settings := o.GetSettings(ctx)
	req := &protocol.ProxyApplyRequest{AdminEmail: settings.ACMEEmail}
	domainStatus := map[string]string{}
	domainErrors := map[string]string{}

	// Cache replicas per application.
	replicaPorts := map[string][]string{}
	getUpstreams := func(d store.Domain) ([]string, error) {
		if d.UpstreamURL != nil && *d.UpstreamURL != "" {
			return []string{*d.UpstreamURL}, nil
		}
		if d.UpstreamPort != nil && *d.UpstreamPort > 0 {
			return []string{fmt.Sprintf("http://127.0.0.1:%d", *d.UpstreamPort)}, nil
		}
		if d.ApplicationID == nil {
			return nil, errors.New("no upstream configured")
		}
		ports, ok := replicaPorts[*d.ApplicationID]
		if !ok {
			reps, rerr := o.st.ListReplicas(ctx, *d.ApplicationID)
			if rerr != nil {
				return nil, rerr
			}
			for _, r := range reps {
				ports = append(ports, fmt.Sprintf("http://127.0.0.1:%d", r.HostPort))
			}
			replicaPorts[*d.ApplicationID] = ports
		}
		if len(ports) == 0 {
			return nil, errors.New("application has no running replicas on this node yet")
		}
		return ports, nil
	}

	for _, d := range domains {
		route := protocol.ProxyRoute{
			Domain:       d.Domain,
			RedirectTo:   deref(d.RedirectTo),
			RedirectCode: d.RedirectCode,
			SSLMode:      d.SSLMode,
		}
		// Redirect-only routes need no upstream.
		if route.RedirectTo == "" {
			ups, uerr := getUpstreams(d)
			if uerr != nil {
				domainErrors[d.ID] = uerr.Error()
				continue
			}
			route.Upstreams = ups
		}

		// Parse proxy options (already validated at write time; tolerate bad JSON).
		var opts DomainProxyOptions
		if len(d.ProxyConfig) > 0 {
			_ = json.Unmarshal(d.ProxyConfig, &opts)
		}
		route.Headers = opts.Headers
		route.BodyLimitMB = opts.BodyLimitMB
		route.TimeoutSec = opts.TimeoutSec
		route.RateLimitRPS = opts.RateLimitRPS
		if opts.BasicAuth != nil {
			route.BasicAuth = &protocol.ProxyBasicAuth{Username: opts.BasicAuth.Username, Hash: opts.BasicAuth.Hash}
		}

		switch d.SSLMode {
		case "none", "auto", "letsencrypt":
			// handled by Caddy defaults; custom email is passed at apply time.
		case "custom":
			if d.CertificateID == nil {
				domainErrors[d.ID] = "custom SSL mode requires a certificate"
				continue
			}
			cert, cerr := o.st.SSLCertificateByID(ctx, *d.CertificateID)
			if cerr != nil || cert.Provider != "custom" || cert.CertPEM == nil || cert.KeyEncrypted == nil {
				domainErrors[d.ID] = "custom certificate not found"
				continue
			}
			keyPEM, derr := o.box.DecryptString(*cert.KeyEncrypted)
			if derr != nil {
				domainErrors[d.ID] = "failed to decrypt certificate key"
				continue
			}
			certPEM := *cert.CertPEM
			if cert.ChainPEM != nil && *cert.ChainPEM != "" {
				certPEM += "\n" + *cert.ChainPEM
			}
			req.Certificates = append(req.Certificates, protocol.ProxyCertificate{Domain: d.Domain, CertPEM: certPEM, KeyPEM: keyPEM})
			route.SSLMode = "custom"
		}
		req.Routes = append(req.Routes, route)
		domainStatus[d.ID] = "active"
	}
	return req, domainStatus, domainErrors, nil
}

// SyncNodeProxy renders, saves and applies the proxy configuration on a node.
func (o *Orchestrator) SyncNodeProxy(ctx context.Context, nodeID string, requestedBy *string) error {
	req, domainStatus, domainErrors, err := o.RenderNodeProxyConfig(ctx, nodeID)
	if err != nil {
		return err
	}
	cfgJSON, err := json.Marshal(req)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(cfgJSON)
	checksum := hex.EncodeToString(sum[:])
	if _, err := o.st.SaveDesiredProxyConfig(ctx, nodeID, cfgJSON, checksum); err != nil {
		return err
	}

	if !o.gw.IsConnected(nodeID) {
		errMsg := "node agent is offline; configuration saved and will be applied on reconnect"
		_ = o.st.MarkProxyConfigResult(ctx, nodeID, "pending", &errMsg)
		return errors.New(errMsg)
	}

	raw, callErr := o.callAgent(ctx, nodeID, protocol.MProxyApply, req, 90*time.Second, requestedBy)
	if callErr != nil {
		msg := AgentError(callErr).Error()
		_ = o.st.MarkProxyConfigResult(ctx, nodeID, "error", &msg)
		o.hub.Publish(ctx, "proxy", "proxy.error", map[string]any{"node_id": nodeID, "error": msg})
		return fmt.Errorf("apply proxy configuration: %s", msg)
	}
	var res protocol.ProxyApplyResult
	if err := json.Unmarshal(raw, &res); err != nil {
		msg := "invalid proxy.apply result"
		_ = o.st.MarkProxyConfigResult(ctx, nodeID, "error", &msg)
		return errors.New(msg)
	}
	if !res.Applied {
		msg := "agent did not apply the proxy configuration"
		_ = o.st.MarkProxyConfigResult(ctx, nodeID, "error", &msg)
		return errors.New(msg)
	}
	_ = o.st.MarkProxyConfigResult(ctx, nodeID, "applied", nil)
	_, _ = o.st.Pool.Exec(ctx, `UPDATE proxy_configs SET checksum = $2, updated_at = now() WHERE node_id = $1`, nodeID, checksum)
	_, _ = o.st.Pool.Exec(ctx, `UPDATE nodes SET caddy_status = 'running', updated_at = now() WHERE id = $1`, nodeID)

	// Reflect per-domain status.
	for id, status := range domainStatus {
		_ = o.st.SetDomainStatus(ctx, id, status, nil)
	}
	for id, msg := range domainErrors {
		m := msg
		_ = o.st.SetDomainStatus(ctx, id, "error", &m)
	}
	if len(res.Certificates) > 0 {
		o.RecordScannedCertificates(nodeID, res.Certificates)
	}
	o.hub.Publish(ctx, "proxy", "proxy.applied", map[string]any{"node_id": nodeID, "checksum": checksum})
	return nil
}

// RecordScannedCertificates updates managed certificate records with data scanned
// from a node's Caddy data directory.
func (o *Orchestrator) RecordScannedCertificates(nodeID string, certs []protocol.ScannedCert) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, c := range certs {
		if c.Domain == "" {
			continue
		}
		if err := o.st.RecordScannedCertificate(ctx, c.Domain, c.NotBefore, c.NotAfter); err != nil {
			continue
		}
		_, _ = o.st.Pool.Exec(ctx, `
			UPDATE domains SET status = 'active', last_error = NULL, updated_at = now()
			WHERE node_id = $1 AND domain = lower($2) AND ssl_mode IN ('auto','letsencrypt')`, nodeID, c.Domain)
	}
	_ = o.touchCertStatuses(ctx)
}

// SyncNodesWithDomains returns the node IDs referenced by any domain or application.
func (o *Orchestrator) nodesForProxy(ctx context.Context) []string {
	rows, err := o.st.Pool.Query(ctx, `SELECT DISTINCT node_id::text FROM domains WHERE node_id IS NOT NULL`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// ResolveDomainNode picks the node a domain should be applied to.
func (o *Orchestrator) ResolveDomainNode(ctx context.Context, appID, explicitNodeID string) (*string, error) {
	if explicitNodeID != "" {
		n, err := o.st.NodeByID(ctx, explicitNodeID)
		if err != nil {
			return nil, errors.New("node not found")
		}
		return &n.ID, nil
	}
	if appID != "" {
		app, err := o.st.ApplicationByID(ctx, appID)
		if err != nil {
			return nil, errors.New("application not found")
		}
		return app.NodeID, nil
	}
	return nil, nil
}

// touchCertStatuses recomputes issued/expiring/expired for managed certificates.
func (o *Orchestrator) touchCertStatuses(ctx context.Context) error {
	_, err := o.st.Pool.Exec(ctx, `
		UPDATE ssl_certificates SET status = CASE
			WHEN not_after < now() THEN 'expired'
			WHEN not_after < now() + interval '14 days' THEN 'expiring'
			ELSE 'issued' END,
			updated_at = now()
		WHERE provider = 'letsencrypt' AND not_after IS NOT NULL AND status IN ('issued','expiring','expired')`)
	return err
}

var _ = crypto.HashToken
