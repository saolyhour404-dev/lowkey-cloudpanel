package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
)

// rpcVolumeBackup archives a managed data directory (application volume) into a verified artifact.
func (a *Agent) rpcVolumeBackup(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.VolumeBackupRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid volume.backup request")
	}
	if req.Subdir != "volumes" && req.Subdir != "databases" {
		return nil, errors.New("invalid subdir")
	}
	if req.VolumeID == "" || strings.ContainsAny(req.VolumeID, "/\\.") {
		return nil, errors.New("invalid volume id")
	}
	if strings.ContainsAny(req.Destination.Key, "/\\") || req.Destination.Key == "" {
		return nil, errors.New("invalid backup file name")
	}
	srcDir, err := a.safeDataPath(req.Subdir, req.VolumeID)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(srcDir); err != nil || !st.IsDir() {
		return nil, errors.New("volume data directory does not exist on this node")
	}
	store, err := a.newArtifactStore(req.Destination)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(a.cfg.BackupDir, 0o700); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(a.cfg.BackupDir, ".work-volbak-*.tar.gz")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	terr := tarGzDir(srcDir, tmp)
	if cerr := tmp.Close(); terr == nil {
		terr = cerr
	}
	if terr != nil {
		return nil, terr
	}
	if err := validateTarGz(tmpPath); err != nil {
		return nil, errors.New("archive validation failed: " + err.Error())
	}
	sha, size, ref, err := store.save(ctx, tmpPath)
	if err != nil {
		return nil, err
	}
	if err := a.verifyStoredArtifact(ctx, store, "volume", size); err != nil {
		return nil, errors.New("stored backup verification failed: " + err.Error())
	}
	return protocol.BackupResult{FileName: req.Destination.Key, SizeBytes: size, SHA256: sha, StorageRef: ref, Verified: true}, nil
}

// rpcVolumeRestore replaces a managed data directory's contents from a stored backup.
func (a *Agent) rpcVolumeRestore(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.RestoreRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid volume.restore request")
	}
	parts := strings.Split(strings.Trim(req.TargetSubdir, "/"), "/")
	if len(parts) != 2 || (parts[0] != "volumes" && parts[0] != "databases") || strings.ContainsAny(parts[1], "\\.") {
		return nil, errors.New("invalid target directory")
	}
	targetDir, err := a.safeDataPath(parts[0], parts[1])
	if err != nil {
		return nil, err
	}
	store, err := a.newArtifactStore(req.Source)
	if err != nil {
		return nil, err
	}
	workDir, err := os.MkdirTemp(a.cfg.BackupDir, ".work-volrestore-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	local := filepath.Join(workDir, "artifact.tar.gz")
	if err := store.fetch(ctx, local); err != nil {
		return nil, errors.New("fetch backup artifact: " + err.Error())
	}
	if err := validateTarGz(local); err != nil {
		return nil, errors.New("backup artifact is not a valid archive")
	}

	// Safety snapshot of the current content so a failed extraction can be rolled back.
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return nil, err
	}
	preBackup := filepath.Join(workDir, "pre-restore.tar.gz")
	if pf, perr := os.OpenFile(preBackup, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); perr == nil {
		_ = tarGzDir(targetDir, pf)
		_ = pf.Close()
	}

	f, err := os.Open(local)
	if err != nil {
		return nil, err
	}
	xerr := extractTarGz(f, targetDir, true)
	_ = f.Close()
	if xerr != nil {
		// Roll back.
		if pf, perr := os.Open(preBackup); perr == nil {
			_ = extractTarGz(pf, targetDir, true)
			_ = pf.Close()
		}
		return nil, errors.New("restore failed (changes rolled back): " + xerr.Error())
	}
	return map[string]any{"ok": true}, nil
}

// rpcBackupDelete removes a stored backup artifact.
func (a *Agent) rpcBackupDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.BackupDestinationRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid backup.delete request")
	}
	store, err := a.newArtifactStore(req.Destination)
	if err != nil {
		return nil, err
	}
	dctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := store.deleteArtifact(dctx); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

// rpcBackupVerify re-reads a stored artifact, checks its checksum and validates its format.
func (a *Agent) rpcBackupVerify(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.BackupDestinationRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid backup.verify request")
	}
	store, err := a.newArtifactStore(req.Destination)
	if err != nil {
		return nil, err
	}
	workDir, err := os.MkdirTemp(a.cfg.BackupDir, ".work-bakverify-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	local := filepath.Join(workDir, "artifact")
	if store.dest.Storage == "local" {
		local = store.localPath()
	} else if err := store.fetch(ctx, local); err != nil {
		return protocol.BackupVerifyResult{Verified: false, Error: err.Error()}, nil
	}
	sha, size, err := sha256File(local)
	if err != nil {
		return protocol.BackupVerifyResult{Verified: false, Error: err.Error()}, nil
	}
	if size == 0 {
		return protocol.BackupVerifyResult{Verified: false, Error: "artifact is empty"}, nil
	}
	verified := true
	reason := ""
	switch {
	case strings.HasSuffix(req.Destination.Key, ".tar.gz"):
		if verr := validateTarGz(local); verr != nil {
			verified, reason = false, verr.Error()
		}
	case strings.HasSuffix(req.Destination.Key, ".dump"):
		f, ferr := os.Open(local)
		if ferr != nil {
			verified, reason = false, ferr.Error()
		} else {
			magic := make([]byte, 5)
			_, rerr := io.ReadFull(f, magic)
			_ = f.Close()
			if rerr != nil || !bytes.Equal(magic, []byte("PGDMP")) {
				verified, reason = false, "invalid pg_dump header"
			}
		}
	case strings.HasSuffix(req.Destination.Key, ".gz"):
		if gz, gerr := openGzip(local); gerr != nil {
			verified, reason = false, gerr.Error()
		} else {
			buf := make([]byte, 64)
			n, _ := gz.Read(buf)
			_ = gz.Close()
			if n == 0 {
				verified, reason = false, "compressed artifact is empty"
			}
		}
	}
	return protocol.BackupVerifyResult{Verified: verified, SHA256: sha, SizeBytes: size, Error: reason}, nil
}
