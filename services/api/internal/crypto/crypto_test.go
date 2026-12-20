package crypto

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func testKey(t *testing.T, fill byte) []byte {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = fill
	}
	return key
}

func TestBoxRoundTrip(t *testing.T) {
	box, err := NewBox(testKey(t, 0x42))
	if err != nil {
		t.Fatalf("NewBox: %v", err)
	}
	sealed, err := box.EncryptString("super-secret-value")
	if err != nil {
		t.Fatalf("EncryptString: %v", err)
	}
	if !strings.HasPrefix(sealed, "v1:") {
		t.Fatalf("ciphertext should carry v1: prefix, got %q", sealed[:min(3, len(sealed))])
	}
	if strings.Contains(sealed, "super-secret-value") {
		t.Fatal("ciphertext leaks plaintext")
	}
	// Randomized nonces: encrypting twice must produce different ciphertexts.
	sealed2, err := box.EncryptString("super-secret-value")
	if err != nil {
		t.Fatalf("EncryptString second: %v", err)
	}
	if sealed == sealed2 {
		t.Fatal("two encryptions of the same plaintext produced identical ciphertexts")
	}
	got, err := box.DecryptString(sealed)
	if err != nil {
		t.Fatalf("DecryptString: %v", err)
	}
	if got != "super-secret-value" {
		t.Fatalf("decrypted %q, want %q", got, "super-secret-value")
	}

	// Wrong key must fail authentication.
	other, _ := NewBox(testKey(t, 0x43))
	if _, err := other.DecryptString(sealed); err == nil {
		t.Fatal("decryption with the wrong key succeeded")
	}

	// Tampered ciphertext must fail authentication (GCM).
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, "v1:"))
	raw[len(raw)-1] ^= 0xff
	tampered := "v1:" + base64.StdEncoding.EncodeToString(raw)
	if _, err := box.DecryptString(tampered); err == nil {
		t.Fatal("tampered ciphertext decrypted successfully")
	}

	// Malformed inputs.
	for _, bad := range []string{"", "v2:abc", "v1:not-base64!!", "v1:AAAA"} {
		if _, err := box.DecryptString(bad); err == nil {
			t.Fatalf("expected error for malformed ciphertext %q", bad)
		}
	}
}

func TestBoxJSONAndOptional(t *testing.T) {
	box, _ := NewBox(testKey(t, 0x11))
	type payload struct {
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	sealed, err := box.EncryptJSON(payload{User: "alice", Pass: "hunter2"})
	if err != nil {
		t.Fatalf("EncryptJSON: %v", err)
	}
	var out payload
	if err := box.DecryptJSON(sealed, &out); err != nil {
		t.Fatalf("DecryptJSON: %v", err)
	}
	if out.User != "alice" || out.Pass != "hunter2" {
		t.Fatalf("unexpected decoded payload %+v", out)
	}
	empty, err := box.EncryptOptional("")
	if err != nil || empty != "" {
		t.Fatalf("EncryptOptional(\"\") = %q, %v; want empty, nil", empty, err)
	}
	plain, err := box.DecryptOptional("")
	if err != nil || plain != "" {
		t.Fatalf("DecryptOptional(\"\") = %q, %v; want empty, nil", plain, err)
	}
	sealedOpt, err := box.EncryptOptional("token")
	if err != nil {
		t.Fatalf("EncryptOptional: %v", err)
	}
	if plain, err = box.DecryptOptional(sealedOpt); err != nil || plain != "token" {
		t.Fatalf("DecryptOptional round trip = %q, %v", plain, err)
	}
}

func TestNewBoxRejectsWrongKeySize(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := NewBox(make([]byte, n)); err == nil {
			t.Fatalf("NewBox accepted a %d-byte key", n)
		}
	}
}

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("CorrectHorseBattery99!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=65536,t=1") {
		t.Fatalf("hash does not look like an Argon2id PHC string: %q", hash)
	}
	if strings.Contains(hash, "CorrectHorseBattery99!") {
		t.Fatal("hash contains plaintext password")
	}
	ok, err := VerifyPassword("CorrectHorseBattery99!", hash)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword(correct) = %v, %v; want true, nil", ok, err)
	}
	ok, err = VerifyPassword("wrong-password", hash)
	if err != nil || ok {
		t.Fatalf("VerifyPassword(wrong) = %v, %v; want false, nil", ok, err)
	}
	// Same password hashed twice must use distinct salts.
	hash2, err := HashPassword("CorrectHorseBattery99!")
	if err != nil {
		t.Fatalf("HashPassword second: %v", err)
	}
	if hash == hash2 {
		t.Fatal("two hashes of the same password are identical (missing salt)")
	}
	if _, err := VerifyPassword("x", "not-a-hash"); err == nil {
		t.Fatal("VerifyPassword accepted a malformed hash")
	}
}

func TestTokens(t *testing.T) {
	full, prefix, hash, err := NewAPIToken()
	if err != nil {
		t.Fatalf("NewAPIToken: %v", err)
	}
	if !strings.HasPrefix(full, "lk_") || !strings.HasPrefix(full, prefix+"_") {
		t.Fatalf("unexpected API token format: %q (prefix %q)", full, prefix)
	}
	if hash != HashToken(full) || strings.Contains(full, hash) {
		t.Fatal("API token hash mismatch")
	}
	gotPrefix, ok := ParseAPITokenPrefix(full)
	if !ok || gotPrefix != prefix {
		t.Fatalf("ParseAPITokenPrefix = %q, %v; want %q, true", gotPrefix, ok, prefix)
	}
	for _, bad := range []string{"", "lk_", "lk_onlyprefix", "nope_x_y", "enr_abcd1234_secret"} {
		if _, ok := ParseAPITokenPrefix(bad); ok {
			t.Fatalf("ParseAPITokenPrefix accepted %q", bad)
		}
	}
	// The prefix is only a lookup hint: the first segment after "lk_" is returned
	// and the full token is still verified against its stored hash by the caller.
	if p, ok := ParseAPITokenPrefix("lk_a_b_c"); !ok || p != "lk_a" {
		t.Fatalf("ParseAPITokenPrefix(lk_a_b_c) = %q, %v; want lk_a, true", p, ok)
	}

	enr, enrPrefix, enrHash, err := NewEnrollmentToken()
	if err != nil {
		t.Fatalf("NewEnrollmentToken: %v", err)
	}
	if !strings.HasPrefix(enr, "enr_") || enrHash != HashToken(enr) {
		t.Fatal("unexpected enrollment token")
	}
	if p, ok := ParseEnrollmentTokenPrefix(enr); !ok || p != enrPrefix {
		t.Fatalf("ParseEnrollmentTokenPrefix = %q, %v", p, ok)
	}
	if _, ok := ParseEnrollmentTokenPrefix(full); ok {
		t.Fatal("API token accepted as enrollment token")
	}

	session, sessionHash, err := NewSessionToken()
	if err != nil || session == "" || sessionHash != HashToken(session) || len(sessionHash) != 64 {
		t.Fatalf("NewSessionToken unexpected result: len=%d hashlen=%d err=%v", len(session), len(sessionHash), err)
	}
	csrf, csrfHash, err := NewCSRFToken()
	if err != nil || csrf == session || csrfHash == sessionHash {
		t.Fatal("CSRF token must differ from session token")
	}
	if !ConstantTimeEqual("abc", "abc") || ConstantTimeEqual("abc", "abd") || ConstantTimeEqual("abc", "abcd") {
		t.Fatal("ConstantTimeEqual misbehaves")
	}
}

func TestTOTP(t *testing.T) {
	secret, url, err := NewTOTPSecret("L0wkey Cloudpanel", "owner@example.com")
	if err != nil {
		t.Fatalf("NewTOTPSecret: %v", err)
	}
	if secret == "" || !strings.HasPrefix(url, "otpauth://totp/") {
		t.Fatalf("unexpected TOTP provisioning data: secret=%q url=%q", secret, url)
	}
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	if !ValidateTOTP(secret, code) {
		t.Fatal("ValidateTOTP rejected a freshly generated code")
	}
	if ValidateTOTP(secret, "000000") && code != "000000" {
		t.Fatal("ValidateTOTP accepted an invalid code")
	}
	if ValidateTOTP(secret, "abcdef") {
		t.Fatal("ValidateTOTP accepted a non-numeric code")
	}
}

func makeCSR(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "evil.example.com", Organization: []string{"attacker"}},
	}, key)
	if err != nil {
		t.Fatalf("CreateCertificateRequest: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
}

func TestPKI(t *testing.T) {
	dir := t.TempDir()
	ca, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateCA: %v", err)
	}
	if ca.Cert == nil || len(ca.CertPEM) == 0 {
		t.Fatal("CA was not initialised")
	}
	if !ca.Cert.IsCA {
		t.Fatal("CA certificate is not marked as a CA")
	}
	// Reloading must reuse the persisted CA.
	ca2, err := LoadOrCreateCA(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateCA reload: %v", err)
	}
	if string(ca2.CertPEM) != string(ca.CertPEM) {
		t.Fatal("CA was regenerated instead of loaded from disk")
	}

	csrPEM := makeCSR(t)
	now := time.Now()
	certPEM, serial, notAfter, err := ca.SignNodeCSR(csrPEM, "node-123", 24*time.Hour, now)
	if err != nil {
		t.Fatalf("SignNodeCSR: %v", err)
	}
	if serial == "" || !notAfter.After(now) {
		t.Fatalf("unexpected serial/expiry: %q %v", serial, notAfter)
	}
	cert, err := ParseCertificate([]byte(certPEM))
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	// CSR subject/SANs must be ignored: CN is forced to the node ID.
	if cert.Subject.CommonName != "node-123" {
		t.Fatalf("certificate CN = %q, want node-123", cert.Subject.CommonName)
	}
	if len(cert.DNSNames) != 0 || cert.Subject.Organization[0] == "attacker" {
		t.Fatal("CSR-controlled subject fields leaked into the issued certificate")
	}
	if err := cert.CheckSignatureFrom(ca.Cert); err != nil {
		t.Fatalf("certificate was not signed by the CA: %v", err)
	}
	hasClientAuth := false
	for _, u := range cert.ExtKeyUsage {
		if u == x509.ExtKeyUsageClientAuth {
			hasClientAuth = true
		}
	}
	if !hasClientAuth {
		t.Fatal("node certificate lacks ClientAuth extended key usage")
	}
	if len(cert.ExtKeyUsage) != 1 {
		t.Fatalf("node certificate has unexpected extended key usages: %v", cert.ExtKeyUsage)
	}
	if SerialHex(cert.SerialNumber) != serial {
		t.Fatalf("serial mismatch: cert=%s returned=%s", SerialHex(cert.SerialNumber), serial)
	}

	// Invalid CSRs must be rejected.
	if _, _, _, err := ca.SignNodeCSR([]byte("not a csr"), "node-x", time.Hour, now); err == nil {
		t.Fatal("SignNodeCSR accepted garbage input")
	}
	if _, err := ParseCSR([]byte("-----BEGIN CERTIFICATE REQUEST-----\nAAAA\n-----END CERTIFICATE REQUEST-----\n")); err == nil {
		t.Fatal("ParseCSR accepted a malformed CSR")
	}

	// Gateway server certificate.
	gwCert, err := ca.EnsureGatewayCert(dir, []string{"panel.example.com"}, []string{"203.0.113.10"})
	if err != nil {
		t.Fatalf("EnsureGatewayCert: %v", err)
	}
	leaf, err := x509.ParseCertificate(gwCert.Certificate[0])
	if err != nil {
		t.Fatalf("parse gateway certificate: %v", err)
	}
	if leaf.Subject.CommonName != "panel.example.com" {
		t.Fatalf("gateway CN = %q", leaf.Subject.CommonName)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "panel.example.com" {
		t.Fatalf("gateway DNS SANs = %v", leaf.DNSNames)
	}
	if len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "203.0.113.10" {
		t.Fatalf("gateway IP SANs = %v", leaf.IPAddresses)
	}
	if err := leaf.CheckSignatureFrom(ca.Cert); err != nil {
		t.Fatalf("gateway certificate not signed by CA: %v", err)
	}
	// Re-issuing for the same hosts must reuse the existing certificate.
	again, err := ca.EnsureGatewayCert(dir, []string{"panel.example.com"}, []string{"203.0.113.10"})
	if err != nil {
		t.Fatalf("EnsureGatewayCert reuse: %v", err)
	}
	leafAgain, _ := x509.ParseCertificate(again.Certificate[0])
	if leafAgain.SerialNumber.Cmp(leaf.SerialNumber) != 0 {
		t.Fatal("gateway certificate was regenerated even though the existing one covers the hosts")
	}
	// A new host name forces re-issuance.
	reissued, err := ca.EnsureGatewayCert(dir, []string{"panel.example.com", "new.example.com"}, []string{"203.0.113.10"})
	if err != nil {
		t.Fatalf("EnsureGatewayCert reissue: %v", err)
	}
	leafRe, _ := x509.ParseCertificate(reissued.Certificate[0])
	if leafRe.SerialNumber.Cmp(leaf.SerialNumber) == 0 {
		t.Fatal("gateway certificate was not reissued for an additional host name")
	}
}

func TestVerifyEd25519(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	msg := []byte("release manifest bytes")
	sig := ed25519.Sign(priv, msg)
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	sigB64 := base64.StdEncoding.EncodeToString(sig)
	if !VerifyEd25519(pubB64, msg, sigB64) {
		t.Fatal("VerifyEd25519 rejected a valid signature")
	}
	if VerifyEd25519(pubB64, []byte("tampered manifest bytes"), sigB64) {
		t.Fatal("VerifyEd25519 accepted a signature for a different message")
	}
	if VerifyEd25519(pubB64, msg, base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))) {
		t.Fatal("VerifyEd25519 accepted an all-zero signature")
	}
	if VerifyEd25519("not-base64", msg, sigB64) || VerifyEd25519(pubB64, msg, "not-base64") {
		t.Fatal("VerifyEd25519 accepted malformed base64 input")
	}
}
