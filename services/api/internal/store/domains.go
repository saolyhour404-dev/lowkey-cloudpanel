package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

type Domain struct {
	ID            string          `db:"id" json:"id"`
	Domain        string          `db:"domain" json:"domain"`
	ApplicationID *string         `db:"application_id" json:"application_id"`
	NodeID        *string         `db:"node_id" json:"node_id"`
	UpstreamURL   *string         `db:"upstream_url" json:"upstream_url"`
	UpstreamPort  *int            `db:"upstream_port" json:"upstream_port"`
	SSLMode       string          `db:"ssl_mode" json:"ssl_mode"`
	CertificateID *string         `db:"certificate_id" json:"certificate_id"`
	RedirectTo    *string         `db:"redirect_to" json:"redirect_to"`
	RedirectCode  int             `db:"redirect_code" json:"redirect_code"`
	ProxyConfig   json.RawMessage `db:"proxy_config" json:"proxy_config"`
	DNSStatus     string          `db:"dns_status" json:"dns_status"`
	DNSRecords    json.RawMessage `db:"dns_records" json:"dns_records"`
	DNSCheckedAt  *time.Time      `db:"dns_checked_at" json:"dns_checked_at"`
	Status        string          `db:"status" json:"status"`
	LastError     *string         `db:"last_error" json:"last_error"`
	CertVerified  bool            `db:"cert_verified" json:"cert_verified"`
	CertCheckedAt *time.Time      `db:"cert_checked_at" json:"cert_checked_at"`
	CertIssuer    *string         `db:"cert_issuer" json:"cert_issuer"`
	CreatedAt     time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt     time.Time       `db:"updated_at" json:"updated_at"`
}

type DomainWithMeta struct {
	Domain
	ApplicationName *string    `db:"application_name" json:"application_name"`
	ProjectID       *string    `db:"project_id" json:"project_id"`
	NodeName        *string    `db:"node_name" json:"node_name"`
	NodePublicIP    *string    `db:"node_public_ip" json:"node_public_ip"`
	CertProvider    *string    `db:"cert_provider" json:"cert_provider"`
	CertNotAfter    *time.Time `db:"cert_not_after" json:"cert_not_after"`
	CertStatus      *string    `db:"cert_status" json:"cert_status"`
}

const domainCols = `id, domain, application_id, node_id, upstream_url, upstream_port, ssl_mode, certificate_id, redirect_to, redirect_code,
	proxy_config, dns_status, dns_records, dns_checked_at, status, last_error, cert_verified, cert_checked_at, cert_issuer, created_at, updated_at`

const domainColsPrefixed = `d.id, d.domain, d.application_id, d.node_id, d.upstream_url, d.upstream_port, d.ssl_mode, d.certificate_id, d.redirect_to, d.redirect_code,
	d.proxy_config, d.dns_status, d.dns_records, d.dns_checked_at, d.status, d.last_error, d.cert_verified, d.cert_checked_at, d.cert_issuer, d.created_at, d.updated_at`

func (s *Store) ListDomains(ctx context.Context, applicationID, nodeID, search string) ([]DomainWithMeta, error) {
	q := `SELECT ` + domainColsPrefixed + `, a.name AS application_name, a.project_id AS project_id, n.name AS node_name, n.public_ip AS node_public_ip,
	         c.provider AS cert_provider, c.not_after AS cert_not_after, c.status AS cert_status
	      FROM domains d
	      LEFT JOIN applications a ON a.id = d.application_id
	      LEFT JOIN nodes n ON n.id = d.node_id
	      LEFT JOIN ssl_certificates c ON c.id = d.certificate_id
	      WHERE 1=1`
	var args []any
	if applicationID != "" {
		args = append(args, applicationID)
		q += ` AND d.application_id = $` + itoa(len(args))
	}
	if nodeID != "" {
		args = append(args, nodeID)
		q += ` AND d.node_id = $` + itoa(len(args))
	}
	if search != "" {
		args = append(args, "%"+search+"%")
		q += ` AND d.domain ILIKE $` + itoa(len(args))
	}
	q += ` ORDER BY d.domain ASC`
	return collectAll[DomainWithMeta](s.Pool.Query(ctx, q, args...))
}

func (s *Store) DomainByID(ctx context.Context, id string) (*Domain, error) {
	return collectOne[Domain](s.Pool.Query(ctx, `SELECT `+domainCols+` FROM domains WHERE id = $1`, id))
}

func (s *Store) DomainByName(ctx context.Context, name string) (*Domain, error) {
	return collectOne[Domain](s.Pool.Query(ctx, `SELECT `+domainCols+` FROM domains WHERE domain = lower($1)`, name))
}

func (s *Store) CreateDomain(ctx context.Context, d *Domain) (*Domain, error) {
	if len(d.ProxyConfig) == 0 {
		d.ProxyConfig = json.RawMessage(`{}`)
	}
	if d.RedirectCode == 0 {
		d.RedirectCode = 308
	}
	return collectOne[Domain](s.Pool.Query(ctx, `
		INSERT INTO domains (domain, application_id, node_id, upstream_url, upstream_port, ssl_mode, certificate_id, redirect_to, redirect_code, proxy_config)
		VALUES (lower($1),$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING `+domainCols,
		d.Domain, d.ApplicationID, d.NodeID, d.UpstreamURL, d.UpstreamPort, d.SSLMode, d.CertificateID, d.RedirectTo, d.RedirectCode, d.ProxyConfig))
}

func (s *Store) UpdateDomain(ctx context.Context, d *Domain) (*Domain, error) {
	if len(d.ProxyConfig) == 0 {
		d.ProxyConfig = json.RawMessage(`{}`)
	}
	return collectOne[Domain](s.Pool.Query(ctx, `
		UPDATE domains SET domain = lower($2), application_id = $3, node_id = $4, upstream_url = $5, upstream_port = $6, ssl_mode = $7,
		       certificate_id = $8, redirect_to = $9, redirect_code = $10, proxy_config = $11,
		       cert_verified = false, cert_checked_at = NULL, cert_issuer = NULL, updated_at = now()
		WHERE id = $1 RETURNING `+domainCols,
		d.ID, d.Domain, d.ApplicationID, d.NodeID, d.UpstreamURL, d.UpstreamPort, d.SSLMode, d.CertificateID, d.RedirectTo, d.RedirectCode, d.ProxyConfig))
}

func (s *Store) SetDomainDNS(ctx context.Context, id, dnsStatus string, records json.RawMessage) error {
	if len(records) == 0 {
		records = json.RawMessage(`[]`)
	}
	_, err := s.Pool.Exec(ctx, `UPDATE domains SET dns_status = $2, dns_records = $3, dns_checked_at = now(), updated_at = now() WHERE id = $1`, id, dnsStatus, records)
	return err
}

func (s *Store) SetDomainStatus(ctx context.Context, id, status string, lastError *string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE domains SET status = $2, last_error = $3, updated_at = now() WHERE id = $1`, id, status, lastError)
	return err
}

// SetDomainCertCheck stores the outcome of the live TLS certificate check
// (handshake against the domain on port 443) for a domain.
func (s *Store) SetDomainCertCheck(ctx context.Context, id string, verified bool, issuer string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE domains SET cert_verified = $2, cert_checked_at = now(), cert_issuer = NULLIF($3, ''), updated_at = now()
		WHERE id = $1`, id, verified, issuer)
	return err
}

func (s *Store) DeleteDomain(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM domains WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DomainsByNode(ctx context.Context, nodeID string) ([]Domain, error) {
	return collectAll[Domain](s.Pool.Query(ctx, `SELECT `+domainCols+` FROM domains WHERE node_id = $1 ORDER BY domain`, nodeID))
}

// ---------------------------------------------------------------------------
// SSL certificates
// ---------------------------------------------------------------------------

type SSLCertificate struct {
	ID           string     `db:"id" json:"id"`
	Domain       string     `db:"domain" json:"domain"`
	Provider     string     `db:"provider" json:"provider"`
	Challenge    string     `db:"challenge" json:"challenge"`
	CertPEM      *string    `db:"cert_pem" json:"-"`
	KeyEncrypted *string    `db:"key_encrypted" json:"-"`
	ChainPEM     *string    `db:"chain_pem" json:"-"`
	NotBefore    *time.Time `db:"not_before" json:"not_before"`
	NotAfter     *time.Time `db:"not_after" json:"not_after"`
	AutoRenew    bool       `db:"auto_renew" json:"auto_renew"`
	Status       string     `db:"status" json:"status"`
	LastError    *string    `db:"last_error" json:"last_error"`
	IssuedAt     *time.Time `db:"issued_at" json:"issued_at"`
	Verified     bool       `db:"verified" json:"verified"`
	CheckedAt    *time.Time `db:"checked_at" json:"checked_at"`
	Issuer       *string    `db:"issuer" json:"issuer"`
	CreatedAt    time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt    time.Time  `db:"updated_at" json:"updated_at"`
}

const sslCertCols = `id, domain, provider, challenge, cert_pem, key_encrypted, chain_pem, not_before, not_after, auto_renew, status, last_error, issued_at, verified, checked_at, issuer, created_at, updated_at`

func (s *Store) ListSSLCertificates(ctx context.Context, search string) ([]SSLCertificate, error) {
	if search != "" {
		return collectAll[SSLCertificate](s.Pool.Query(ctx, `SELECT `+sslCertCols+` FROM ssl_certificates WHERE domain ILIKE $1 OR provider ILIKE $1 ORDER BY domain`, "%"+search+"%"))
	}
	return collectAll[SSLCertificate](s.Pool.Query(ctx, `SELECT `+sslCertCols+` FROM ssl_certificates ORDER BY domain`))
}

func (s *Store) SSLCertificateByID(ctx context.Context, id string) (*SSLCertificate, error) {
	return collectOne[SSLCertificate](s.Pool.Query(ctx, `SELECT `+sslCertCols+` FROM ssl_certificates WHERE id = $1`, id))
}

func (s *Store) CreateCustomCertificate(ctx context.Context, domain, certPEM, keyEnc, chainPEM string, notBefore, notAfter time.Time) (*SSLCertificate, error) {
	return collectOne[SSLCertificate](s.Pool.Query(ctx, `
		INSERT INTO ssl_certificates (domain, provider, challenge, cert_pem, key_encrypted, chain_pem, not_before, not_after, status, issued_at, auto_renew)
		VALUES (lower($1), 'custom', 'http-01', $2, $3, NULLIF($4,''), $5, $6, 'issued', now(), false) RETURNING `+sslCertCols,
		domain, certPEM, keyEnc, chainPEM, notBefore, notAfter))
}

// EnsureManagedCertificate creates (or returns) the automatic ACME certificate record for a domain.
func (s *Store) EnsureManagedCertificate(ctx context.Context, domain string) (*SSLCertificate, error) {
	return collectOne[SSLCertificate](s.Pool.Query(ctx, `
		INSERT INTO ssl_certificates (domain, provider, challenge, auto_renew, status)
		VALUES (lower($1), 'letsencrypt', 'http-01', true, 'pending')
		ON CONFLICT (domain) WHERE provider = 'letsencrypt' DO UPDATE SET updated_at = ssl_certificates.updated_at
		RETURNING `+sslCertCols, domain))
}

// RecordScannedCertificate updates a managed certificate with data scanned from the node.
func (s *Store) RecordScannedCertificate(ctx context.Context, domain string, notBefore, notAfter time.Time) error {
	status := "issued"
	now := time.Now()
	if notAfter.Before(now) {
		status = "expired"
	} else if notAfter.Before(now.Add(14 * 24 * time.Hour)) {
		status = "expiring"
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE ssl_certificates SET not_before = $2, not_after = $3, status = $4, issued_at = COALESCE(issued_at, now()), last_error = NULL, updated_at = now()
		WHERE domain = lower($1) AND provider = 'letsencrypt'`, domain, notBefore, notAfter, status)
	return err
}

func (s *Store) UpdateCertificateStatus(ctx context.Context, id, status string, lastError *string, notAfter *time.Time) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE ssl_certificates SET status = $2, last_error = $3, not_after = COALESCE($4, not_after), updated_at = now() WHERE id = $1`,
		id, status, lastError, notAfter)
	return err
}

// RecordCertificateLiveCheck persists the result of a live TLS handshake check
// for a certificate record. On success the served certificate's validity window
// becomes the source of truth (status recomputed as issued/expiring/expired); on
// failure the error message is stored and an existing validity window is kept.
func (s *Store) RecordCertificateLiveCheck(ctx context.Context, id string, verified bool, issuer string, notBefore, notAfter *time.Time, message string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE ssl_certificates SET
			verified = $2,
			checked_at = now(),
			issuer = NULLIF($3, ''),
			not_before = COALESCE($4, not_before),
			not_after = COALESCE($5, not_after),
			status = CASE
				WHEN COALESCE($5, not_after) IS NULL THEN 'pending'
				WHEN COALESCE($5, not_after) < now() THEN 'expired'
				WHEN COALESCE($5, not_after) < now() + interval '14 days' THEN 'expiring'
				ELSE 'issued' END,
			issued_at = CASE WHEN $2 THEN COALESCE(issued_at, now()) ELSE issued_at END,
			last_error = NULLIF($6, ''),
			updated_at = now()
		WHERE id = $1`, id, verified, issuer, notBefore, notAfter, message)
	return err
}

func (s *Store) DeleteSSLCertificate(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM ssl_certificates WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------------------------------------------------------------------------
// Per-node rendered proxy configuration
// ---------------------------------------------------------------------------

type ProxyConfig struct {
	ID        string          `db:"id" json:"id"`
	NodeID    string          `db:"node_id" json:"node_id"`
	Config    json.RawMessage `db:"config" json:"config"`
	Checksum  string          `db:"checksum" json:"checksum"`
	Status    string          `db:"status" json:"status"`
	LastError *string         `db:"last_error" json:"last_error"`
	AppliedAt *time.Time      `db:"applied_at" json:"applied_at"`
	UpdatedAt time.Time       `db:"updated_at" json:"updated_at"`
}

const proxyConfigCols = `id, node_id, config, checksum, status, last_error, applied_at, updated_at`

func (s *Store) ProxyConfigByNode(ctx context.Context, nodeID string) (*ProxyConfig, error) {
	return collectOne[ProxyConfig](s.Pool.Query(ctx, `SELECT `+proxyConfigCols+` FROM proxy_configs WHERE node_id = $1`, nodeID))
}

func (s *Store) ListProxyConfigs(ctx context.Context) ([]ProxyConfig, error) {
	return collectAll[ProxyConfig](s.Pool.Query(ctx, `SELECT `+proxyConfigCols+` FROM proxy_configs ORDER BY updated_at DESC`))
}

// SaveDesiredProxyConfig stores the rendered config prior to applying it.
func (s *Store) SaveDesiredProxyConfig(ctx context.Context, nodeID string, config json.RawMessage, checksum string) (*ProxyConfig, error) {
	if len(config) == 0 {
		config = json.RawMessage(`{}`)
	}
	return collectOne[ProxyConfig](s.Pool.Query(ctx, `
		INSERT INTO proxy_configs (node_id, config, checksum) VALUES ($1,$2,$3)
		ON CONFLICT (node_id) DO UPDATE SET config = EXCLUDED.config, checksum = EXCLUDED.checksum, updated_at = now()
		RETURNING `+proxyConfigCols, nodeID, config, checksum))
}

func (s *Store) MarkProxyConfigResult(ctx context.Context, nodeID, status string, lastError *string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE proxy_configs SET status = $2, last_error = $3, applied_at = CASE WHEN $2 = 'applied' THEN now() ELSE applied_at END, updated_at = now()
		WHERE node_id = $1`, nodeID, status, lastError)
	return err
}

// DomainsNeedingProxy is a helper for building routes; kept for clarity.
func DomainMatches(host, pattern string) bool {
	return strings.EqualFold(host, pattern)
}
