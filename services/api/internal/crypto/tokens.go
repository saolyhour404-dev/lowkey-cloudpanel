package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

// RandomBytes returns n cryptographically random bytes.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// RandomToken returns a URL-safe random token with n bytes of entropy.
func RandomToken(n int) (string, error) {
	b, err := RandomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// RandomHex returns a hex string with n bytes of entropy.
func RandomHex(n int) (string, error) {
	b, err := RandomBytes(n)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// HashToken returns the hex SHA-256 of a token. Only hashes are stored.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ConstantTimeEqual compares two strings without leaking length-independent timing
// beyond the lengths themselves.
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// API token format: lk_<prefix(8)>_<secret(43)>
// prefix is used as a lookup hint; secret is stored hashed only.

func NewAPIToken() (full, prefix, hash string, err error) {
	p, err := RandomHex(4)
	if err != nil {
		return "", "", "", err
	}
	s, err := RandomToken(32)
	if err != nil {
		return "", "", "", err
	}
	prefix = "lk_" + p
	full = prefix + "_" + s
	return full, prefix, HashToken(full), nil
}

// ParseAPITokenPrefix extracts the lookup prefix from a presented API token.
func ParseAPITokenPrefix(token string) (string, bool) {
	if !strings.HasPrefix(token, "lk_") {
		return "", false
	}
	rest := token[3:]
	i := strings.IndexByte(rest, '_')
	if i <= 0 {
		return "", false
	}
	return "lk_" + rest[:i], true
}

// Enrollment codes: enr_<prefix(8)>_<secret(43)>
func NewEnrollmentToken() (full, prefix, hash string, err error) {
	p, err := RandomHex(4)
	if err != nil {
		return "", "", "", err
	}
	s, err := RandomToken(32)
	if err != nil {
		return "", "", "", err
	}
	prefix = "enr_" + p
	full = prefix + "_" + s
	return full, prefix, HashToken(full), nil
}

func ParseEnrollmentTokenPrefix(token string) (string, bool) {
	if !strings.HasPrefix(token, "enr_") {
		return "", false
	}
	rest := token[4:]
	i := strings.IndexByte(rest, '_')
	if i <= 0 {
		return "", false
	}
	return "enr_" + rest[:i], true
}

// NewSessionToken returns a session token and its hash.
func NewSessionToken() (token, hash string, err error) {
	token, err = RandomToken(32)
	if err != nil {
		return "", "", err
	}
	return token, HashToken(token), nil
}

// NewCSRFToken returns a CSRF token and its hash.
func NewCSRFToken() (token, hash string, err error) {
	token, err = RandomToken(32)
	if err != nil {
		return "", "", err
	}
	return token, HashToken(token), nil
}

// NewTOTPSecret creates a TOTP secret and provisioning URL.
func NewTOTPSecret(issuer, account string) (secret, url string, err error) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: issuer, AccountName: account, Period: 30, Digits: 6, SecretSize: 20})
	if err != nil {
		return "", "", err
	}
	return key.Secret(), key.URL(), nil
}

// ValidateTOTP checks a 6-digit code allowing ±1 period skew.
func ValidateTOTP(secret, code string) bool {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	ok, err := totp.ValidateCustom(code, secret, time.Now(), totp.ValidateOpts{
		Period: 30, Skew: 1, Digits: 6, Algorithm: otp.AlgorithmSHA1,
	})
	return err == nil && ok
}
