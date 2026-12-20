package orchestrator

import (
	"context"
	"errors"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// IssueNodeCertificate signs a node's CSR and records the credential.
func (o *Orchestrator) IssueNodeCertificate(ctx context.Context, nodeID, csrPEM string) (certPEM, serial string, expires time.Time, err error) {
	node, err := o.st.NodeByID(ctx, nodeID)
	if err != nil {
		return "", "", time.Time{}, errors.New("node not found")
	}
	if node.Status == "disabled" {
		return "", "", time.Time{}, errors.New("node is disabled")
	}
	certPEM, serial, expires, err = o.ca.SignNodeCSR([]byte(csrPEM), node.ID, o.cfg.NodeCertTTL, time.Now())
	if err != nil {
		return "", "", time.Time{}, err
	}
	if _, err := o.st.CreateNodeCredential(ctx, node.ID, serial, certPEM, expires); err != nil {
		return "", "", time.Time{}, err
	}
	return certPEM, serial, expires, nil
}

// RotateNodeCert issues a fresh certificate for an authenticated agent and revokes
// all older credentials for that node.
func (o *Orchestrator) RotateNodeCert(ctx context.Context, nodeID, csrPEM string) (*protocol.CertRotateResponse, error) {
	certPEM, serial, expires, err := o.IssueNodeCertificate(ctx, nodeID, csrPEM)
	if err != nil {
		return nil, err
	}
	_, _ = o.st.Pool.Exec(ctx, `
		UPDATE node_credentials SET revoked_at = now(), rotated_at = now()
		WHERE node_id = $1 AND cert_serial <> $2 AND revoked_at IS NULL`, nodeID, serial)
	_ = o.st.InsertLog(ctx, "security", "info", &nodeID, nil, "node certificate rotated; previous credentials revoked", nil)
	o.hub.Publish(ctx, "nodes", "node.credentials", map[string]any{"node_id": nodeID, "rotated": true})
	return &protocol.CertRotateResponse{CertificatePEM: certPEM, CertExpiresAt: expires}, nil
}

// RevokeNodeCredentials revokes all active certificates for a node and drops its session.
func (o *Orchestrator) RevokeNodeCredentials(ctx context.Context, nodeID string) (int64, error) {
	n, err := o.st.RevokeNodeCredentials(ctx, nodeID)
	if err != nil {
		return 0, err
	}
	o.gw.Disconnect(nodeID)
	return n, nil
}

// NodeCredentialSummary returns credentials without certificate bodies.
func (o *Orchestrator) NodeCredentialSummary(ctx context.Context, nodeID string) ([]store.NodeCredential, error) {
	return o.st.ListNodeCredentials(ctx, nodeID)
}
