package orchestrator

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	maxArtifactSize         = 512 << 20 // 512 MiB compressed
	maxArtifactUncompressed = 2 << 30   // 2 GiB uncompressed (zip bomb guard)
	maxArtifactFiles        = 20000
	artifactTokenTTL        = 15 * time.Minute
)

// ArtifactMeta describes an uploaded source archive.
type ArtifactMeta struct {
	SHA256     string    `json:"sha256"`
	Size       int64     `json:"size"`
	Filename   string    `json:"filename"`
	UploadedAt time.Time `json:"uploaded_at"`
}

func (o *Orchestrator) artifactZipPath(appID string) string {
	return filepath.Join(o.cfg.UploadsDir, appID+".zip")
}

func (o *Orchestrator) artifactMetaPath(appID string) string {
	return filepath.Join(o.cfg.UploadsDir, appID+".json")
}

// SaveArtifact stores and validates an uploaded source archive for an application.
func (o *Orchestrator) SaveArtifact(appID, filename string, r io.Reader) (*ArtifactMeta, error) {
	if err := os.MkdirAll(o.cfg.UploadsDir, 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(o.cfg.UploadsDir, appID+"-*.upload")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, maxArtifactSize+1))
	if err != nil {
		return nil, fmt.Errorf("store upload: %w", err)
	}
	if n > maxArtifactSize {
		return nil, fmt.Errorf("archive exceeds the maximum size of %d MB", maxArtifactSize>>20)
	}
	if n == 0 {
		return nil, errors.New("empty upload")
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := validateZipArchive(tmpName); err != nil {
		return nil, err
	}
	meta := &ArtifactMeta{
		SHA256: hex.EncodeToString(h.Sum(nil)), Size: n, Filename: filepath.Base(filename), UploadedAt: time.Now().UTC(),
	}
	if err := os.Rename(tmpName, o.artifactZipPath(appID)); err != nil {
		return nil, err
	}
	mb, _ := json.Marshal(meta)
	if err := cryptoWriteFileAtomic(o.artifactMetaPath(appID), mb, 0o600); err != nil {
		return nil, err
	}
	return meta, nil
}

// validateZipArchive rejects traversal entries, symlinks, oversized archives and empty zips.
func validateZipArchive(path string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return errors.New("uploaded file is not a valid ZIP archive")
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) == 0 {
		return errors.New("ZIP archive is empty")
	}
	if len(zr.File) > maxArtifactFiles {
		return fmt.Errorf("ZIP archive contains too many files (max %d)", maxArtifactFiles)
	}
	var total uint64
	hasFile := false
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(name, "/") || strings.Contains(name, ":") && len(name) > 1 && name[1] == ':' {
			return fmt.Errorf("archive entry %q uses an absolute path", f.Name)
		}
		for _, part := range strings.Split(name, "/") {
			if part == ".." {
				return fmt.Errorf("archive entry %q contains a path traversal", f.Name)
			}
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive entry %q is a symbolic link, which is not allowed", f.Name)
		}
		if !f.FileInfo().IsDir() {
			hasFile = true
		}
		total += f.UncompressedSize64
		if total > maxArtifactUncompressed {
			return errors.New("archive expands beyond the allowed uncompressed size")
		}
	}
	if !hasFile {
		return errors.New("ZIP archive contains no files")
	}
	return nil
}

// ArtifactMeta loads metadata for an application's uploaded source.
func (o *Orchestrator) ArtifactMeta(appID string) (*ArtifactMeta, error) {
	b, err := os.ReadFile(o.artifactMetaPath(appID))
	if err != nil {
		return nil, errors.New("no source archive has been uploaded for this application")
	}
	if _, err := os.Stat(o.artifactZipPath(appID)); err != nil {
		return nil, errors.New("source archive file is missing")
	}
	var m ArtifactMeta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, errors.New("source archive metadata is corrupted")
	}
	return &m, nil
}

// ArtifactDownloadURL returns a short-lived signed URL the agent uses to fetch the archive.
func (o *Orchestrator) ArtifactDownloadURL(appID, sha string) string {
	exp := strconv.FormatInt(time.Now().Add(artifactTokenTTL).Unix(), 10)
	sig := o.hmacHex("artifact", appID, exp, sha)
	q := url.Values{}
	q.Set("exp", exp)
	q.Set("sha", sha)
	q.Set("sig", sig)
	return strings.TrimRight(o.cfg.PublicURL, "/") + "/api/v1/agent/artifacts/" + appID + "?" + q.Encode()
}

// VerifyArtifactToken validates a signed artifact download request.
func (o *Orchestrator) VerifyArtifactToken(appID, exp, sha, sig string) bool {
	expUnix, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || time.Now().Unix() > expUnix {
		return false
	}
	want := o.hmacHex("artifact", appID, exp, sha)
	return hmacEqual(want, sig)
}

func (o *Orchestrator) ArtifactFile(appID string) (string, *ArtifactMeta, error) {
	meta, err := o.ArtifactMeta(appID)
	if err != nil {
		return "", nil, err
	}
	return o.artifactZipPath(appID), meta, nil
}

func cryptoWriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	_ = os.Chmod(tmp, perm)
	return os.Rename(tmp, path)
}
