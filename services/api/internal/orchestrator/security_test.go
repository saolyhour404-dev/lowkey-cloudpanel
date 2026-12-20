package orchestrator

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "127.255.255.254", "::1", // loopback
		"10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.0.1", "fc00::1", "fd12:3456::1", // private
		"169.254.169.254", "169.254.0.1", "fe80::1", // link-local (cloud metadata)
		"0.0.0.0", "::", // unspecified
		"224.0.0.1", "ff02::1", // multicast
		"100.64.0.1", "100.127.255.254", // carrier-grade NAT
		"192.0.0.1", "192.0.0.8", // IETF protocol assignments
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("test bug: %q is not a valid IP", s)
		}
		if !IsBlockedIP(ip) {
			t.Errorf("IsBlockedIP(%s) = false, want true (blocked)", s)
		}
	}
	allowed := []string{
		"8.8.8.8", "1.1.1.1", "93.184.216.34", "203.0.113.10",
		"2606:4700:4700::1111", "2001:4860:4860::8888",
		"100.63.255.255", "100.128.0.0", // just outside 100.64.0.0/10
	}
	for _, s := range allowed {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("test bug: %q is not a valid IP", s)
		}
		if IsBlockedIP(ip) {
			t.Errorf("IsBlockedIP(%s) = true, want false (allowed)", s)
		}
	}
	if !IsBlockedIP(nil) {
		t.Error("IsBlockedIP(nil) = false, want true")
	}
}

func TestValidateOutboundURL(t *testing.T) {
	ctx := context.Background()
	rejected := []string{
		"http://127.0.0.1:8080/hook",
		"http://127.0.0.1.nip.io/hook",
		"http://localhost:9000/hook",
		"http://[::1]:9000/hook",
		"https://169.254.169.254/latest/meta-data/",
		"https://10.0.0.5/internal",
		"https://192.168.1.10/admin",
		"http://172.16.5.4/x",
		"http://0.0.0.0/x",
		"http://100.64.1.1/x",
		"ftp://8.8.8.8/file",
		"file:///etc/passwd",
		"gopher://8.8.8.8/",
		"",
		"   ",
		"not a url",
		"http://",
	}
	for _, raw := range rejected {
		if err := ValidateOutboundURL(ctx, raw, false); err == nil {
			t.Errorf("ValidateOutboundURL(%q, allowPrivate=false) = nil, want error", raw)
		}
	}

	// Public IP literals need no DNS and must be accepted.
	for _, raw := range []string{"https://8.8.8.8/hook", "http://93.184.216.34:8080/x", "https://[2606:4700:4700::1111]/x"} {
		if err := ValidateOutboundURL(ctx, raw, false); err != nil {
			t.Errorf("ValidateOutboundURL(%q, allowPrivate=false) = %v, want nil", raw, err)
		}
	}

	// allowPrivate disables address filtering (scheme/host checks still apply).
	if err := ValidateOutboundURL(ctx, "http://127.0.0.1:9000/hook", true); err != nil {
		t.Errorf("allowPrivate=true should accept loopback targets, got %v", err)
	}
	if err := ValidateOutboundURL(ctx, "ftp://127.0.0.1/x", true); err == nil {
		t.Error("allowPrivate=true must still reject non-HTTP schemes")
	}
	if err := ValidateOutboundURL(ctx, "http://", true); err == nil {
		t.Error("allowPrivate=true must still reject URLs without a host")
	}
}

func TestValidateCronAndNextRun(t *testing.T) {
	loc, err := ValidateCron("0 3 * * *", "")
	if err != nil {
		t.Fatalf("ValidateCron daily: %v", err)
	}
	if loc.String() != "UTC" {
		t.Fatalf("empty timezone should default to UTC, got %s", loc)
	}
	if loc, err = ValidateCron("*/15 * * * *", "Europe/Berlin"); err != nil || loc == nil || loc.String() != "Europe/Berlin" {
		t.Fatalf("ValidateCron with timezone = %v, %v", loc, err)
	}
	if _, err = ValidateCron("@hourly", "UTC"); err != nil {
		t.Fatalf("descriptor schedules should be accepted: %v", err)
	}
	invalid := []struct{ schedule, tz string }{
		{"", "UTC"},
		{"   ", "UTC"},
		{"* * *", "UTC"},
		{"61 * * * *", "UTC"},
		{"not a cron", "UTC"},
		{"0 3 * * *", "Mars/Olympus"},
		{"0 3 * * *", "UTC'; DROP TABLE x;--"},
		{strings.Repeat("* ", 70), "UTC"},
	}
	for _, tc := range invalid {
		if _, err := ValidateCron(tc.schedule, tc.tz); err == nil {
			t.Errorf("ValidateCron(%q, %q) = nil, want error", tc.schedule, tc.tz)
		}
	}

	ref := time.Date(2026, 1, 1, 4, 0, 0, 0, time.UTC)
	next, err := NextCronRun("0 3 * * *", time.UTC, ref)
	if err != nil {
		t.Fatalf("NextCronRun: %v", err)
	}
	want := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	if !next.UTC().Equal(want) {
		t.Fatalf("NextCronRun = %s, want %s", next.UTC(), want)
	}
	if _, err := NextCronRun("bogus", time.UTC, ref); err == nil {
		t.Fatal("NextCronRun accepted an invalid schedule")
	}
}

func TestVerifyGitHubSignature(t *testing.T) {
	secret := "whsec_test_secret"
	body := []byte(`{"ref":"refs/heads/main"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifyGitHubSignature(secret, body, good) {
		t.Fatal("valid signature was rejected")
	}
	if VerifyGitHubSignature("other-secret", body, good) {
		t.Fatal("signature verified with the wrong secret")
	}
	if VerifyGitHubSignature(secret, []byte(`{"ref":"refs/heads/evil"}`), good) {
		t.Fatal("signature verified for tampered body")
	}
	if VerifyGitHubSignature(secret, body, strings.TrimPrefix(good, "sha256=")) {
		t.Fatal("signature without the sha256= prefix was accepted")
	}
	if VerifyGitHubSignature(secret, body, "sha1="+hex.EncodeToString(mac.Sum(nil))) {
		t.Fatal("signature with sha1= prefix was accepted")
	}
	for _, bad := range []string{"", "sha256=", "sha256=zzzz", "sha256=" + strings.Repeat("0", 64)} {
		if VerifyGitHubSignature(secret, body, bad) {
			t.Fatalf("invalid signature header %q was accepted", bad)
		}
	}
}

func TestDatabaseValidation(t *testing.T) {
	cases := map[string]string{
		"Main DB":     "main_db",
		"  My-App 2 ": "my_app_2",
		"123abc":      "db_123abc",
		"---":         "lowkey_db",
		"":            "lowkey_db",
		"UPPER":       "upper",
		"a/b;DROP":    "a_b_drop",
		"___":         "lowkey_db",
		"9":           "db_9",
	}
	for in, want := range cases {
		if got := DatabaseIdentifier(in); got != want {
			t.Errorf("DatabaseIdentifier(%q) = %q, want %q", in, got, want)
		}
	}
	long := DatabaseIdentifier(strings.Repeat("abc", 40))
	if len(long) > 40 {
		t.Errorf("DatabaseIdentifier did not truncate: len=%d", len(long))
	}
	if strings.ContainsAny(DatabaseIdentifier("Robert'); DROP TABLE students;--"), "';-() ") {
		t.Error("DatabaseIdentifier left unsafe characters in the identifier")
	}

	if v, err := ValidateDatabaseSpec("postgres", ""); err != nil || v != "16" {
		t.Errorf("default postgres version = %q, %v; want 16", v, err)
	}
	if _, err := ValidateDatabaseSpec("postgres", "17"); err != nil {
		t.Errorf("postgres 17 should be supported: %v", err)
	}
	if _, err := ValidateDatabaseSpec("postgres", "9.6"); err == nil {
		t.Error("unsupported postgres version accepted")
	}
	if _, err := ValidateDatabaseSpec("oracle", "19c"); err == nil {
		t.Error("unknown database type accepted")
	}
	for _, typ := range []string{"postgres", "mysql", "mariadb", "mongo", "redis"} {
		info, ok := DatabaseTypeInfoFor(typ)
		if !ok || info.DefaultPort == 0 || info.DefaultVersion == "" {
			t.Errorf("catalog entry for %q is incomplete", typ)
		}
		if _, err := ValidateDatabaseSpec(typ, ""); err != nil {
			t.Errorf("ValidateDatabaseSpec(%q, default) failed: %v", typ, err)
		}
	}
}

func TestCleanVolumeRelPath(t *testing.T) {
	good := map[string]string{
		"file.txt":        "file.txt",
		"dir/sub/file":    "dir/sub/file",
		"./dir/./file":    "dir/file",
		"a/../b":          "b",
		"a\\b\\c":         "a/b/c",
		"..":              ".",
		"a/../../b":       "b",
		"":                ".",
		"dir//double//x":  "dir/double/x",
		"spaces in name":  "spaces in name",
		"ünïcode-ñame.md": "ünïcode-ñame.md",
	}
	for in, want := range good {
		got, err := cleanVolumeRelPath(in)
		if err != nil {
			t.Errorf("cleanVolumeRelPath(%q) error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("cleanVolumeRelPath(%q) = %q, want %q", in, got, want)
		}
		if strings.HasPrefix(got, "/") || strings.Contains(got, "..") || strings.Contains(got, ":") || strings.Contains(got, "\\") {
			t.Errorf("cleanVolumeRelPath(%q) returned unsafe path %q", in, got)
		}
	}
	bad := []string{"/etc/passwd", "\\\\server\\share", "C:\\Windows\\System32", "c:/x", "dir/file\x00.txt", "//host/share"}
	for _, in := range bad {
		if got, err := cleanVolumeRelPath(in); err == nil {
			t.Errorf("cleanVolumeRelPath(%q) = %q, nil; want error", in, got)
		}
	}
}

func TestEventMatches(t *testing.T) {
	if !eventMatches(nil, "deployment.succeeded") {
		t.Error("empty subscription list should match every event")
	}
	if !eventMatches([]string{"*"}, "backup.failed") {
		t.Error("* should match every event")
	}
	if !eventMatches([]string{"deployment.succeeded"}, "deployment.succeeded") {
		t.Error("exact event name should match")
	}
	if eventMatches([]string{"deployment.succeeded"}, "deployment.failed") {
		t.Error("different event names must not match")
	}
	if !eventMatches([]string{"deployment.*"}, "deployment.failed") {
		t.Error("deployment.* should match deployment.failed")
	}
	if eventMatches([]string{"deployment.*"}, "backup.failed") {
		t.Error("deployment.* must not match backup.failed")
	}
	if eventMatches([]string{"backup.*"}, "backups.failed") {
		t.Error("prefix wildcard must respect the dot boundary")
	}
}

func TestLabelsAndCapabilitiesMatch(t *testing.T) {
	labels := json.RawMessage(`{"tier":"general","nvme":true,"region":"eu"}`)
	if !labelsMatch(labels, nil) || !labelsMatch(labels, map[string]string{}) {
		t.Error("empty selector should match any labels")
	}
	if !labelsMatch(labels, map[string]string{"tier": "general"}) {
		t.Error("matching label selector rejected")
	}
	if !labelsMatch(labels, map[string]string{"nvme": "true", "region": "eu"}) {
		t.Error("boolean/numeric label coercion failed")
	}
	if labelsMatch(labels, map[string]string{"tier": "gpu"}) {
		t.Error("mismatching label value accepted")
	}
	if labelsMatch(labels, map[string]string{"missing": "x"}) {
		t.Error("selector on missing label accepted")
	}
	if labelsMatch(json.RawMessage(`not-json`), map[string]string{"tier": "general"}) {
		t.Error("invalid labels JSON matched a non-empty selector")
	}

	if !capabilitiesMatch(nil, PlacementRequest{RequireBuild: true, RequireCompose: true}) {
		t.Error("unknown capabilities should not exclude a node")
	}
	if !capabilitiesMatch(json.RawMessage(`{}`), PlacementRequest{RequireBuild: true}) {
		t.Error("empty capabilities object should not exclude a node")
	}
	caps := json.RawMessage(`{"docker":true,"buildx":false,"compose":true}`)
	if capabilitiesMatch(caps, PlacementRequest{RequireBuild: true}) {
		t.Error("node without buildx must not satisfy RequireBuild")
	}
	if capabilitiesMatch(caps, PlacementRequest{RequireCompose: true, RequireBuild: true}) {
		t.Error("node without buildx must not satisfy RequireBuild even with compose")
	}
	if !capabilitiesMatch(caps, PlacementRequest{RequireCompose: true}) {
		t.Error("node with compose should satisfy RequireCompose")
	}
	if capabilitiesMatch(json.RawMessage(`{"docker":false}`), PlacementRequest{}) {
		t.Error("node without docker must be excluded")
	}
	if !capabilitiesMatch(json.RawMessage(`not-json`), PlacementRequest{RequireBuild: true}) {
		t.Error("malformed capabilities should not exclude a node")
	}
}

func TestPlatformArchiveWriteAndVerify(t *testing.T) {
	dir := t.TempDir()
	dumpPath := filepath.Join(dir, "database.dump")
	dumpContent := []byte("PGDMP-fake-custom-format-dump-content")
	if err := os.WriteFile(dumpPath, dumpContent, 0o600); err != nil {
		t.Fatalf("write dump: %v", err)
	}
	cfgDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(filepath.Join(cfgDir, "ca"), 0o700); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "lowkey.env"), []byte("LOWKEY_ENV=production\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "master.key"), []byte("secret-key-material"), 0o600); err != nil {
		t.Fatalf("write master key: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "ca", "ca.crt"), []byte("cert"), 0o600); err != nil {
		t.Fatalf("write ca: %v", err)
	}
	// Transient files must be skipped by the archiver.
	_ = os.WriteFile(filepath.Join(cfgDir, "transient.tmp"), []byte("tmp"), 0o600)

	archive := filepath.Join(dir, "lowkey-platform-test.tar.gz")
	backup := &store.Backup{Name: "Platform backup test"}
	if err := writePlatformArchive(archive, dumpPath, cfgDir, backup, int64(len(dumpContent))); err != nil {
		t.Fatalf("writePlatformArchive: %v", err)
	}
	if err := VerifyPlatformArchive(archive); err != nil {
		t.Fatalf("VerifyPlatformArchive on a valid archive: %v", err)
	}

	// Inspect the tar structure: manifest.json, database.dump and config/ entries.
	entries := readTarEntries(t, archive)
	for _, want := range []string{"manifest.json", "database.dump", "config/lowkey.env", "config/master.key", "config/ca/ca.crt"} {
		if _, ok := entries[want]; !ok {
			t.Errorf("archive is missing entry %q (have %v)", want, keysOf(entries))
		}
	}
	if _, ok := entries["config/transient.tmp"]; ok {
		t.Error("transient .tmp file should not be archived")
	}
	if string(entries["database.dump"]) != string(dumpContent) {
		t.Error("archived database dump content differs from source")
	}
	var manifest map[string]any
	if err := json.Unmarshal(entries["manifest.json"], &manifest); err != nil {
		t.Fatalf("manifest is not valid JSON: %v", err)
	}
	if manifest["format"] != "lowkey-platform-backup/v1" {
		t.Errorf("manifest format = %v", manifest["format"])
	}
	if manifest["backup_name"] != "Platform backup test" {
		t.Errorf("manifest backup_name = %v", manifest["backup_name"])
	}

	// Tampered / truncated archives must fail verification.
	raw, _ := os.ReadFile(archive)
	if err := os.WriteFile(archive+".truncated", raw[:len(raw)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPlatformArchive(archive + ".truncated"); err == nil {
		t.Error("VerifyPlatformArchive accepted a truncated archive")
	}
	if err := os.WriteFile(archive+".garbage", []byte("this is not a gzip archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPlatformArchive(archive + ".garbage"); err == nil {
		t.Error("VerifyPlatformArchive accepted a non-gzip file")
	}
	// Archive missing the database dump.
	noDump := filepath.Join(dir, "no-dump.tar.gz")
	writeRawTarGz(t, noDump, map[string][]byte{
		"manifest.json": []byte(`{"format":"lowkey-platform-backup/v1"}`),
	})
	if err := VerifyPlatformArchive(noDump); err == nil {
		t.Error("VerifyPlatformArchive accepted an archive without database.dump")
	}
	// Archive with the wrong manifest format.
	badFormat := filepath.Join(dir, "bad-format.tar.gz")
	writeRawTarGz(t, badFormat, map[string][]byte{
		"manifest.json": []byte(`{"format":"something-else/v9"}`),
		"database.dump": []byte("data"),
	})
	if err := VerifyPlatformArchive(badFormat); err == nil {
		t.Error("VerifyPlatformArchive accepted an archive with an unknown manifest format")
	}
	// Archive with an empty dump.
	emptyDump := filepath.Join(dir, "empty-dump.tar.gz")
	writeRawTarGz(t, emptyDump, map[string][]byte{
		"manifest.json": []byte(`{"format":"lowkey-platform-backup/v1"}`),
		"database.dump": {},
	})
	if err := VerifyPlatformArchive(emptyDump); err == nil {
		t.Error("VerifyPlatformArchive accepted an archive with an empty dump")
	}
}

func TestGitHubAppJWT(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	cfg := &GitHubConfig{AppID: 4242, Slug: "lowkey-test"}
	tok, err := GitHubAppJWT(cfg, &GitHubSecrets{PrivateKey: pemStr})
	if err != nil {
		t.Fatalf("GitHubAppJWT: %v", err)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT does not have 3 segments: %d", len(parts))
	}
	headerJSON, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var header map[string]any
	_ = json.Unmarshal(headerJSON, &header)
	if header["alg"] != "RS256" {
		t.Errorf("JWT alg = %v, want RS256", header["alg"])
	}
	parsed, err := jwt.Parse(tok, func(*jwt.Token) (any, error) { return &key.PublicKey, nil }, jwt.WithValidMethods([]string{"RS256"}))
	if err != nil || !parsed.Valid {
		t.Fatalf("JWT signature did not verify: %v", err)
	}
	claims := parsed.Claims.(jwt.MapClaims)
	if claims["iss"] != "4242" {
		t.Errorf("iss claim = %v, want 4242", claims["iss"])
	}
	iat, _ := claims.GetIssuedAt()
	exp, _ := claims.GetExpirationTime()
	if iat == nil || exp == nil {
		t.Fatal("JWT is missing iat/exp claims")
	}
	if d := exp.Time.Sub(iat.Time); d != 10*time.Minute {
		t.Errorf("JWT validity window = %s, want 10m", d)
	}
	if _, err := GitHubAppJWT(cfg, &GitHubSecrets{PrivateKey: "not a pem"}); err == nil {
		t.Error("GitHubAppJWT accepted an invalid private key")
	}
}

func readTarEntries(t *testing.T, archive string) map[string][]byte {
	t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	out := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read tar entry %s: %v", hdr.Name, err)
		}
		out[hdr.Name] = data
	}
	return out
}

func writeRawTarGz(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), ModTime: time.Now()}); err != nil {
			t.Fatalf("write header: %v", err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatalf("write body: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func keysOf(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
