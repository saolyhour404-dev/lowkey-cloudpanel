package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---------------------------------------------------------------------------
// Administrators
// ---------------------------------------------------------------------------

type Administrator struct {
	ID           string     `db:"id" json:"id"`
	Email        string     `db:"email" json:"email"`
	Name         string     `db:"name" json:"name"`
	PasswordHash string     `db:"password_hash" json:"-"`
	Role         string     `db:"role" json:"role"`
	TOTPSecret   *string    `db:"totp_secret" json:"-"`
	TOTPEnabled  bool       `db:"totp_enabled" json:"totp_enabled"`
	IsActive     bool       `db:"is_active" json:"is_active"`
	LastLoginAt  *time.Time `db:"last_login_at" json:"last_login_at"`
	CreatedAt    time.Time  `db:"created_at" json:"created_at"`
	UpdatedAt    time.Time  `db:"updated_at" json:"updated_at"`
}

const adminCols = `id, email, name, password_hash, role, totp_secret, totp_enabled, is_active, last_login_at, created_at, updated_at`

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM administrators`).Scan(&n)
	return n, err
}

func (s *Store) AdminByEmail(ctx context.Context, email string) (*Administrator, error) {
	return collectOne[Administrator](s.Pool.Query(ctx, `SELECT `+adminCols+` FROM administrators WHERE lower(email) = lower($1)`, email))
}

func (s *Store) AdminByID(ctx context.Context, id string) (*Administrator, error) {
	return collectOne[Administrator](s.Pool.Query(ctx, `SELECT `+adminCols+` FROM administrators WHERE id = $1`, id))
}

func (s *Store) ListAdmins(ctx context.Context) ([]Administrator, error) {
	return collectAll[Administrator](s.Pool.Query(ctx, `SELECT `+adminCols+` FROM administrators ORDER BY created_at ASC`))
}

func (s *Store) CreateAdmin(ctx context.Context, email, name, passwordHash, role string) (*Administrator, error) {
	return collectOne[Administrator](s.Pool.Query(ctx,
		`INSERT INTO administrators (email, name, password_hash, role) VALUES ($1, $2, $3, $4) RETURNING `+adminCols,
		email, name, passwordHash, role))
}

// CreateFirstAdmin atomically creates the owner only if no administrator exists.
// Returns ErrConflict when an administrator already exists.
func (s *Store) CreateFirstAdmin(ctx context.Context, email, name, passwordHash string) (*Administrator, error) {
	var admin *Administrator
	err := s.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE administrators IN EXCLUSIVE MODE`); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM administrators`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
		a, err := collectOne[Administrator](tx.Query(ctx,
			`INSERT INTO administrators (email, name, password_hash, role) VALUES ($1, $2, $3, 'owner') RETURNING `+adminCols,
			email, name, passwordHash))
		if err != nil {
			return err
		}
		admin = a
		return nil
	})
	return admin, err
}

func (s *Store) TouchAdminLogin(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE administrators SET last_login_at = now(), updated_at = now() WHERE id = $1`, id)
	return err
}

func (s *Store) UpdateAdminPassword(ctx context.Context, id, hash string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE administrators SET password_hash = $2, updated_at = now() WHERE id = $1`, id, hash)
	return err
}

func (s *Store) UpdateAdminProfile(ctx context.Context, id, name, email string) (*Administrator, error) {
	return collectOne[Administrator](s.Pool.Query(ctx,
		`UPDATE administrators SET name = $2, email = $3, updated_at = now() WHERE id = $1 RETURNING `+adminCols, id, name, email))
}

func (s *Store) SetAdminTOTP(ctx context.Context, id string, secret *string, enabled bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE administrators SET totp_secret = $2, totp_enabled = $3, updated_at = now() WHERE id = $1`, id, secret, enabled)
	return err
}

func (s *Store) SetAdminActive(ctx context.Context, id string, active bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE administrators SET is_active = $2, updated_at = now() WHERE id = $1`, id, active)
	return err
}

func (s *Store) DeleteAdmin(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM administrators WHERE id = $1`, id)
	return err
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

type Session struct {
	ID                string     `db:"id" json:"id"`
	AdminID           string     `db:"admin_id" json:"admin_id"`
	TokenHash         string     `db:"token_hash" json:"-"`
	CSRFTokenHash     string     `db:"csrf_token_hash" json:"-"`
	IP                *string    `db:"ip" json:"ip"`
	UserAgent         *string    `db:"user_agent" json:"user_agent"`
	ExpiresAt         time.Time  `db:"expires_at" json:"expires_at"`
	AbsoluteExpiresAt time.Time  `db:"absolute_expires_at" json:"absolute_expires_at"`
	RevokedAt         *time.Time `db:"revoked_at" json:"revoked_at"`
	LastSeenAt        time.Time  `db:"last_seen_at" json:"last_seen_at"`
	CreatedAt         time.Time  `db:"created_at" json:"created_at"`
}

const sessionCols = `id, admin_id, token_hash, csrf_token_hash, ip, user_agent, expires_at, absolute_expires_at, revoked_at, last_seen_at, created_at`

func (s *Store) CreateSession(ctx context.Context, adminID, tokenHash, csrfHash string, ip, userAgent string, expiresAt, absoluteExpiresAt time.Time) (*Session, error) {
	return collectOne[Session](s.Pool.Query(ctx,
		`INSERT INTO sessions (admin_id, token_hash, csrf_token_hash, ip, user_agent, expires_at, absolute_expires_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+sessionCols,
		adminID, tokenHash, csrfHash, ip, userAgent, expiresAt, absoluteExpiresAt))
}

func (s *Store) SessionByTokenHash(ctx context.Context, hash string) (*Session, error) {
	return collectOne[Session](s.Pool.Query(ctx, `SELECT `+sessionCols+` FROM sessions WHERE token_hash = $1`, hash))
}

func (s *Store) ExtendSession(ctx context.Context, id string, expiresAt time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET last_seen_at = now(), expires_at = $2 WHERE id = $1`, id, expiresAt)
	return err
}

func (s *Store) RevokeSession(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	return err
}

func (s *Store) RevokeSessionByTokenHash(ctx context.Context, hash string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`, hash)
	return err
}

func (s *Store) RevokeAllSessionsForAdmin(ctx context.Context, adminID, exceptSessionID string) error {
	if exceptSessionID == "" {
		_, err := s.Pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE admin_id = $1 AND revoked_at IS NULL`, adminID)
		return err
	}
	_, err := s.Pool.Exec(ctx, `UPDATE sessions SET revoked_at = now() WHERE admin_id = $1 AND id <> $2 AND revoked_at IS NULL`, adminID, exceptSessionID)
	return err
}

func (s *Store) ListSessionsForAdmin(ctx context.Context, adminID string) ([]Session, error) {
	return collectAll[Session](s.Pool.Query(ctx,
		`SELECT `+sessionCols+` FROM sessions WHERE admin_id = $1 AND revoked_at IS NULL AND expires_at > now() AND absolute_expires_at > now() ORDER BY last_seen_at DESC`, adminID))
}

// ---------------------------------------------------------------------------
// API tokens
// ---------------------------------------------------------------------------

type APIToken struct {
	ID          string     `db:"id" json:"id"`
	AdminID     string     `db:"admin_id" json:"admin_id"`
	Name        string     `db:"name" json:"name"`
	TokenPrefix string     `db:"token_prefix" json:"token_prefix"`
	TokenHash   string     `db:"token_hash" json:"-"`
	Scopes      []string   `db:"scopes" json:"scopes"`
	ExpiresAt   *time.Time `db:"expires_at" json:"expires_at"`
	LastUsedAt  *time.Time `db:"last_used_at" json:"last_used_at"`
	RevokedAt   *time.Time `db:"revoked_at" json:"revoked_at"`
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
}

const apiTokenCols = `id, admin_id, name, token_prefix, token_hash, scopes, expires_at, last_used_at, revoked_at, created_at`

func (s *Store) CreateAPIToken(ctx context.Context, adminID, name, prefix, hash string, scopes []string, expiresAt *time.Time) (*APIToken, error) {
	if scopes == nil {
		scopes = []string{"read"}
	}
	return collectOne[APIToken](s.Pool.Query(ctx,
		`INSERT INTO api_tokens (admin_id, name, token_prefix, token_hash, scopes, expires_at) VALUES ($1,$2,$3,$4,$5,$6) RETURNING `+apiTokenCols,
		adminID, name, prefix, hash, scopes, expiresAt))
}

func (s *Store) APITokenByPrefix(ctx context.Context, prefix string) (*APIToken, error) {
	return collectOne[APIToken](s.Pool.Query(ctx, `SELECT `+apiTokenCols+` FROM api_tokens WHERE token_prefix = $1`, prefix))
}

func (s *Store) ListAPITokens(ctx context.Context, adminID string) ([]APIToken, error) {
	return collectAll[APIToken](s.Pool.Query(ctx, `SELECT `+apiTokenCols+` FROM api_tokens WHERE admin_id = $1 AND revoked_at IS NULL ORDER BY created_at DESC`, adminID))
}

func (s *Store) TouchAPIToken(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1`, id)
	return err
}

func (s *Store) RevokeAPIToken(ctx context.Context, adminID, id string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1 AND admin_id = $2 AND revoked_at IS NULL`, id, adminID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
