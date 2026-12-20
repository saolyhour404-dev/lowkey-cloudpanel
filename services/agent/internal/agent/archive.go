package agent

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/config"
)

// ---------------------------------------------------------------------------
// tar.gz helpers
// ---------------------------------------------------------------------------

// tarGzDir archives the contents of srcDir (paths relative to srcDir) into a gzip'd tar stream.
func tarGzDir(srcDir string, w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := filepath.Walk(srcDir, func(path string, info os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil || rel == "." {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			// Preserve symlinks as links (never followed).
			link, lerr := os.Readlink(path)
			if lerr != nil {
				return nil
			}
			hdr, _ := tar.FileInfoHeader(info, link)
			hdr.Name = filepath.ToSlash(rel)
			return tw.WriteHeader(hdr)
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return nil // sockets, devices, fifos are skipped
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if info.IsDir() {
			hdr.Name += "/"
			return tw.WriteHeader(hdr)
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, cerr := io.Copy(tw, f)
		_ = f.Close()
		return cerr
	})
	if err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return err
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return err
	}
	return gz.Close()
}

// extractTarGz extracts a tar.gz archive into destDir safely. If clearFirst is
// true existing contents of destDir are removed before extraction.
func extractTarGz(r io.Reader, destDir string, clearFirst bool) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	if clearFirst {
		if err := clearDirContents(destDir); err != nil {
			return err
		}
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return errors.New("archive is not valid gzip")
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	var total int64
	const maxTotal = 50 << 30
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New("archive is corrupted")
		}
		name := strings.TrimPrefix(filepath.Clean(filepath.FromSlash(hdr.Name)), string(os.PathSeparator))
		if name == "." || name == "" {
			continue
		}
		if strings.HasPrefix(name, "..") || filepath.IsAbs(name) || strings.Contains(hdr.Name, "..") {
			return fmt.Errorf("archive entry %q has an unsafe path", hdr.Name)
		}
		target := filepath.Join(absDest, name)
		if target != absDest && !strings.HasPrefix(target, absDest+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry %q escapes the destination", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += hdr.Size
			if total > maxTotal {
				return errors.New("archive expands beyond the allowed size")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.RemoveAll(target)
			mode := os.FileMode(hdr.Mode).Perm()
			if mode == 0 {
				mode = 0o644
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(f, io.LimitReader(tr, hdr.Size))
			_ = f.Close()
			if cerr != nil {
				return cerr
			}
			_ = os.Chtimes(target, hdr.ModTime, hdr.ModTime)
		case tar.TypeSymlink:
			// Recreate symlinks only when the link target stays inside destDir.
			link := hdr.Linkname
			if filepath.IsAbs(link) {
				return fmt.Errorf("archive symlink %q has an absolute target", hdr.Name)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), link))
			if resolved != absDest && !strings.HasPrefix(resolved, absDest+string(os.PathSeparator)) {
				return fmt.Errorf("archive symlink %q points outside the destination", hdr.Name)
			}
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			_ = os.RemoveAll(target)
			if err := os.Symlink(link, target); err != nil {
				return err
			}
		default:
			// Skip hard links, devices, fifos and other special entries.
		}
	}
	return nil
}

// clearDirContents removes everything inside dir but keeps the directory itself.
func clearDirContents(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// validateTarGz checks that path is a readable gzip'd tar archive.
func validateTarGz(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("not a valid gzip archive")
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for {
		_, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("corrupted tar archive")
		}
		_, _ = io.Copy(io.Discard, tr)
	}
}

// openGzip opens a gzip-compressed file and returns a reader that closes both
// the gzip reader and the underlying file.
func openGzip(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		_ = f.Close()
		return nil, errors.New("not a valid gzip file")
	}
	return &gzipReadCloser{gz: gz, f: f}, nil
}

type gzipReadCloser struct {
	gz *gzip.Reader
	f  *os.File
}

func (g *gzipReadCloser) Read(p []byte) (int, error) { return g.gz.Read(p) }
func (g *gzipReadCloser) Close() error {
	err := g.gz.Close()
	if cerr := g.f.Close(); err == nil {
		err = cerr
	}
	return err
}

func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func gzipFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(out)
	if _, err := io.Copy(gz, in); err != nil {
		_ = gz.Close()
		_ = out.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func gunzipFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return errors.New("not a valid gzip file")
	}
	defer func() { _ = gz.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, gz); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// ---------------------------------------------------------------------------
// Backup artifact storage (local disk on the node or S3-compatible)
// ---------------------------------------------------------------------------

type artifactStore struct {
	cfg  *config.Config
	dest protocol.BackupDestination
}

func (a *Agent) newArtifactStore(dest protocol.BackupDestination) (*artifactStore, error) {
	if dest.Storage != "local" && dest.Storage != "s3" {
		return nil, fmt.Errorf("unsupported storage %q", dest.Storage)
	}
	if strings.ContainsAny(dest.Key, "/\\") || strings.Contains(dest.Key, "..") || dest.Key == "" {
		return nil, errors.New("invalid backup file name")
	}
	if key := strings.TrimSpace(dest.LocalDir); key != "" && !strings.HasPrefix(key, "/") {
		return nil, errors.New("local backup directory must be absolute")
	}
	return &artifactStore{cfg: a.cfg, dest: dest}, nil
}

func (s *artifactStore) localPath() string {
	if s.dest.LocalDir != "" {
		return filepath.Join(s.dest.LocalDir, s.dest.Key)
	}
	return filepath.Join(s.cfg.BackupDir, s.dest.Key)
}

func s3ClientFor(cfg *protocol.S3Config) (*minio.Client, *protocol.S3Config, error) {
	c := *cfg
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if strings.HasPrefix(c.Endpoint, "https://") {
		c.UseSSL = true
	}
	c.Endpoint = strings.TrimPrefix(strings.TrimPrefix(c.Endpoint, "https://"), "http://")
	if c.Endpoint == "" || c.Bucket == "" {
		return nil, nil, errors.New("incomplete S3 configuration")
	}
	cli, err := minio.New(c.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""), Secure: c.UseSSL, Region: c.Region})
	if err != nil {
		return nil, nil, err
	}
	return cli, &c, nil
}

func s3Key(cfg *protocol.S3Config, fileName string) string {
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix == "" {
		return fileName
	}
	return prefix + "/" + fileName
}

// save moves a finished local file into the destination and returns (sha256, size, storageRef).
func (s *artifactStore) save(ctx context.Context, tmpFile string) (string, int64, string, error) {
	sha, size, err := sha256File(tmpFile)
	if err != nil {
		return "", 0, "", err
	}
	if size == 0 {
		return "", 0, "", errors.New("backup artifact is empty")
	}
	if s.dest.Storage == "local" {
		dir := filepath.Dir(s.localPath())
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", 0, "", err
		}
		_ = os.Remove(s.localPath())
		if err := os.Rename(tmpFile, s.localPath()); err != nil {
			// Cross-device fallback: copy.
			if err2 := copyFile(tmpFile, s.localPath()); err2 != nil {
				return "", 0, "", err2
			}
			_ = os.Remove(tmpFile)
		}
		_ = os.Chmod(s.localPath(), 0o600)
		return sha, size, "local:" + s.localPath(), nil
	}
	if s.dest.S3 == nil {
		return "", 0, "", errors.New("S3 configuration is missing")
	}
	cli, cfg, err := s3ClientFor(s.dest.S3)
	if err != nil {
		return "", 0, "", err
	}
	key := s3Key(cfg, s.dest.Key)
	uctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	if _, err := cli.FPutObject(uctx, cfg.Bucket, key, tmpFile, minio.PutObjectOptions{ContentType: "application/octet-stream"}); err != nil {
		return "", 0, "", fmt.Errorf("upload to S3: %w", err)
	}
	return sha, size, "s3://" + cfg.Bucket + "/" + key, nil
}

// fetch downloads the artifact to localPath.
func (s *artifactStore) fetch(ctx context.Context, localPath string) error {
	if s.dest.Storage == "local" {
		return copyFile(s.localPath(), localPath)
	}
	if s.dest.S3 == nil {
		return errors.New("S3 configuration is missing")
	}
	cli, cfg, err := s3ClientFor(s.dest.S3)
	if err != nil {
		return err
	}
	fctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	return cli.FGetObject(fctx, cfg.Bucket, s3Key(cfg, s.dest.Key), localPath, minio.GetObjectOptions{})
}

// deleteArtifact removes the stored artifact.
func (s *artifactStore) deleteArtifact(ctx context.Context) error {
	if s.dest.Storage == "local" {
		if err := os.Remove(s.localPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if s.dest.S3 == nil {
		return errors.New("S3 configuration is missing")
	}
	cli, cfg, err := s3ClientFor(s.dest.S3)
	if err != nil {
		return err
	}
	return cli.RemoveObject(ctx, cfg.Bucket, s3Key(cfg, s.dest.Key), minio.RemoveObjectOptions{})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
