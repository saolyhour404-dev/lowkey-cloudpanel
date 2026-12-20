// Package crypto contains the control plane's cryptographic primitives:
// authenticated encryption for secrets at rest, password hashing, opaque tokens,
// TOTP helpers, and the internal node PKI.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const boxPrefix = "v1:"

// Box encrypts secrets with AES-256-GCM. Ciphertexts are self-describing strings.
type Box struct {
	aead cipher.AEAD
}

// NewBox creates a Box from a 32-byte key.
func NewBox(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, errors.New("encryption key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Encrypt seals plaintext and returns "v1:"+base64(nonce||ciphertext).
func (b *Box) Encrypt(plaintext []byte) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, plaintext, nil)
	return boxPrefix + base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt opens a ciphertext produced by Encrypt.
func (b *Box) Decrypt(sealed string) ([]byte, error) {
	if !strings.HasPrefix(sealed, boxPrefix) {
		return nil, errors.New("unsupported ciphertext format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, boxPrefix))
	if err != nil {
		return nil, fmt.Errorf("decode ciphertext: %w", err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns+b.aead.Overhead() {
		return nil, errors.New("ciphertext too short")
	}
	pt, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return nil, errors.New("decryption failed")
	}
	return pt, nil
}

func (b *Box) EncryptString(s string) (string, error) { return b.Encrypt([]byte(s)) }

func (b *Box) DecryptString(s string) (string, error) {
	pt, err := b.Decrypt(s)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}

// EncryptJSON marshals v and encrypts it.
func (b *Box) EncryptJSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return b.Encrypt(raw)
}

// DecryptJSON decrypts into v.
func (b *Box) DecryptJSON(sealed string, v any) error {
	raw, err := b.Decrypt(sealed)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// EncryptOptional encrypts s unless it is empty (returns "" for empty input).
func (b *Box) EncryptOptional(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	return b.EncryptString(s)
}

// DecryptOptional decrypts s unless it is empty.
func (b *Box) DecryptOptional(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	return b.DecryptString(s)
}
