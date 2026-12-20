package orchestrator

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/hibiken/asynq"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/queue"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/version"
)

// BackupRequest describes a backup to create.
type BackupRequest struct {
	Type       string // platform | database | volume
	TargetID   string
	Storage    string // local | s3
	S3         *protocol.S3Config
	ScheduleID *string
	CreatedBy  *string
}

// StartBackup validates the request, creates a backup record and enqueues the job.
func (o *Orchestrator) StartBackup(ctx context.Context, req BackupRequest) (*store.Backup, error) {
	if req.Storage == "" {
		req.Storage = "local"
	}
	if req.Storage != "local" && req.Storage != "s3" {
		return nil, errors.New("storage must be 'local' or 's3'")
	}
	if req.Storage == "s3" {
		if req.S3 == nil || req.S3.Bucket == "" || req.S3.Endpoint == "" || req.S3.AccessKey == "" {
			return nil, errors.New("S3 storage requires endpoint, bucket, access_key and secret_key")
		}
	}
	ts := time.Now().UTC().Format("20060102-150405")
	b := &store.Backup{Storage: req.Storage, ScheduleID: req.ScheduleID, CreatedBy: req.CreatedBy}
	switch req.Type {
	case "platform":
		b.Name = "Platform backup " + ts
		b.FileName = fmt.Sprintf("lowkey-platform-%s.tar.gz", ts)
	case "database":
		db, err := o.st.DatabaseByID(ctx, req.TargetID)
		if err != nil {
			return nil, errors.New("database not found")
		}
		if db.NodeID == nil || db.ContainerName == "" {
			return nil, errors.New("database has not been provisioned")
		}
		b.Name = fmt.Sprintf("%s backup %s", db.Name, ts)
		b.TargetID = &db.ID
		b.NodeID = db.NodeID
		b.FileName = fmt.Sprintf("lowkey-db-%s-%s-%s%s", db.Type, shortID(db.ID), ts, databaseBackupExt(db.Type))
	case "volume":
		vol, err := o.st.VolumeByID(ctx, req.TargetID)
		if err != nil {
			return nil, errors.New("volume not found")
		}
		if vol.NodeID == nil {
			return nil, errors.New("volume is not attached to a node")
		}
		b.Name = fmt.Sprintf("%s backup %s", vol.Name, ts)
		b.TargetID = &vol.ID
		b.NodeID = vol.NodeID
		b.FileName = fmt.Sprintf("lowkey-volume-%s-%s.tar.gz", shortID(vol.ID), ts)
	default:
		return nil, errors.New("unsupported backup type")
	}
	b.Type = req.Type
	created, err := o.st.CreateBackup(ctx, b)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"backup_id": created.ID}
	// Persist transient S3 credentials (encrypted) for the job via the schedule or an ephemeral settings row.
	if req.S3 != nil {
		enc, eerr := o.box.EncryptJSON(req.S3)
		if eerr != nil {
			return nil, eerr
		}
		payload["s3_enc"] = enc
	}
	if err := o.Enqueue(ctx, queue.TaskBackupRun, payload, asynq.Queue("default"), asynq.MaxRetry(0), asynq.Timeout(2*time.Hour)); err != nil {
		msg := "failed to enqueue backup: " + err.Error()
		_ = o.st.FailBackup(ctx, created.ID, msg)
		return nil, errors.New(msg)
	}
	o.hub.Publish(ctx, "backups", "backup.created", map[string]any{"backup_id": created.ID, "status": "pending"})
	return created, nil
}

func databaseBackupExt(typ string) string {
	switch typ {
	case "postgres":
		return ".dump"
	case "mysql", "mariadb":
		return ".sql.gz"
	case "mongo":
		return ".archive.gz"
	case "redis":
		return ".rdb.tar.gz"
	}
	return ".bak"
}

type backupJobPayload struct {
	BackupID string `json:"backup_id"`
	S3Enc    string `json:"s3_enc,omitempty"`
}

// ExecuteBackup runs a queued backup job.
func (o *Orchestrator) ExecuteBackup(ctx context.Context, backupID, transientS3Enc string) error {
	backup, err := o.st.BackupByID(ctx, backupID)
	if err != nil {
		return err
	}
	if backup.Status != "pending" {
		return nil
	}
	_ = o.st.SetBackupRunning(ctx, backupID)
	o.hub.Publish(ctx, "backups", "backup.updated", map[string]any{"backup_id": backupID, "status": "running"})

	var size int64
	var sha string
	var runErr error
	switch backup.Type {
	case "platform":
		size, sha, runErr = o.runPlatformBackup(ctx, backup, transientS3Enc)
	case "database":
		size, sha, runErr = o.runDatabaseBackup(ctx, backup, transientS3Enc)
	case "volume":
		size, sha, runErr = o.runVolumeBackup(ctx, backup, transientS3Enc)
	default:
		runErr = errors.New("unsupported backup type")
	}
	if runErr != nil {
		_ = o.st.FailBackup(ctx, backupID, truncate(runErr.Error(), 500))
		o.hub.Publish(ctx, "backups", "backup.updated", map[string]any{"backup_id": backupID, "status": "failed", "error": runErr.Error()})
		o.Notify(ctx, "error", "backup", "Backup failed: "+backup.Name, runErr.Error(), "/backups")
		o.FireWebhook(ctx, "backup.failed", map[string]any{"backup_id": backup.ID, "name": backup.Name, "error": runErr.Error()})
		return nil
	}
	if err := o.st.FinishBackup(ctx, backupID, backup.FileName, size, sha, true); err != nil {
		return err
	}
	o.hub.Publish(ctx, "backups", "backup.updated", map[string]any{"backup_id": backupID, "status": "completed"})
	o.Notify(ctx, "success", "backup", "Backup completed: "+backup.Name, fmt.Sprintf("Verified archive %s (%s)", backup.FileName, humanBytes(size)), "/backups")
	o.FireWebhook(ctx, "backup.succeeded", map[string]any{"backup_id": backup.ID, "name": backup.Name, "file": backup.FileName, "size_bytes": size, "sha256": sha})
	_ = o.PruneOldBackups(ctx)
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

func (o *Orchestrator) backupS3Config(ctx context.Context, backup *store.Backup, transientEnc string) (*protocol.S3Config, error) {
	if backup.Storage != "s3" {
		return nil, nil
	}
	enc := transientEnc
	if enc == "" && backup.ScheduleID != nil {
		sc, err := o.st.BackupScheduleByID(ctx, *backup.ScheduleID)
		if err == nil && sc.S3ConfigEncrypted != nil {
			enc = *sc.S3ConfigEncrypted
		}
	}
	if enc == "" {
		return nil, errors.New("S3 configuration is not available for this backup")
	}
	var cfg protocol.S3Config
	if err := o.box.DecryptJSON(enc, &cfg); err != nil {
		return nil, errors.New("failed to decrypt S3 configuration")
	}
	return &cfg, nil
}

// runPlatformBackup dumps PostgreSQL and archives configuration into a verified tar.gz.
func (o *Orchestrator) runPlatformBackup(ctx context.Context, backup *store.Backup, transientEnc string) (int64, string, error) {
	tmpDir, err := os.MkdirTemp("", "lowkey-backup-*")
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	dumpPath := filepath.Join(tmpDir, "database.dump")

	pgDump, err := exec.LookPath("pg_dump")
	if err != nil {
		return 0, "", errors.New("pg_dump was not found on the control plane host (install postgresql-client)")
	}
	dctx, cancel := context.WithTimeout(ctx, 60*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(dctx, pgDump, "--format=custom", "--no-owner", "--no-privileges", "--file="+dumpPath, o.cfg.DatabaseURL)
	if out, err := cmd.CombinedOutput(); err != nil {
		return 0, "", fmt.Errorf("pg_dump failed: %v: %s", err, truncate(string(out), 300))
	}
	dumpInfo, err := os.Stat(dumpPath)
	if err != nil || dumpInfo.Size() == 0 {
		return 0, "", errors.New("pg_dump produced an empty dump")
	}

	// Write archive either locally or to a temp file for S3 upload.
	var archivePath string
	toS3 := backup.Storage == "s3"
	if toS3 {
		archivePath = filepath.Join(tmpDir, backup.FileName)
	} else {
		dir := filepath.Join(o.cfg.BackupDir, "platform")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return 0, "", err
		}
		archivePath = filepath.Join(dir, backup.FileName)
	}
	if err := writePlatformArchive(archivePath, dumpPath, o.cfg.ConfigDir, backup, dumpInfo.Size()); err != nil {
		return 0, "", fmt.Errorf("write archive: %w", err)
	}
	_ = os.Chmod(archivePath, 0o600)

	// Verify by reading the archive back.
	if err := VerifyPlatformArchive(archivePath); err != nil {
		return 0, "", fmt.Errorf("backup verification failed: %w", err)
	}
	size, sha, err := fileSHA256(archivePath)
	if err != nil {
		return 0, "", err
	}
	if toS3 {
		s3cfg, serr := o.backupS3Config(ctx, backup, transientEnc)
		if serr != nil {
			return 0, "", serr
		}
		if err := UploadToS3(ctx, s3cfg, backup.FileName, archivePath); err != nil {
			return 0, "", fmt.Errorf("upload to S3: %w", err)
		}
	}
	return size, sha, nil
}

// writePlatformArchive writes manifest.json, database.dump and config/ into a tar.gz.
func writePlatformArchive(archivePath, dumpPath, configDir string, backup *store.Backup, dumpSize int64) error {
	f, err := os.OpenFile(archivePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	manifest := map[string]any{
		"format":      "lowkey-platform-backup/v1",
		"version":     version.Version,
		"created_at":  time.Now().UTC(),
		"backup_name": backup.Name,
		"database":    map[string]any{"format": "pg_dump_custom", "file": "database.dump", "size": dumpSize},
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0o600, Size: int64(len(mb)), ModTime: time.Now()}); err != nil {
		return err
	}
	if _, err := tw.Write(mb); err != nil {
		return err
	}
	if err := addFileToTar(tw, dumpPath, "database.dump"); err != nil {
		return err
	}
	if configDir != "" {
		if st, err := os.Stat(configDir); err == nil && st.IsDir() {
			_ = filepath.Walk(configDir, func(p string, info os.FileInfo, werr error) error {
				if werr != nil || info == nil || info.IsDir() {
					return nil
				}
				// Skip transient socket/temp files.
				if strings.HasSuffix(p, ".tmp") || strings.HasSuffix(p, ".sock") {
					return nil
				}
				rel, rerr := filepath.Rel(configDir, p)
				if rerr != nil {
					return nil
				}
				_ = addFileToTar(tw, p, path.Join("config", filepath.ToSlash(rel)))
				return nil
			})
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func addFileToTar(tw *tar.Writer, src, name string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: info.Size(), ModTime: info.ModTime()}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = io.Copy(tw, f)
	return err
}

// VerifyPlatformArchive checks archive integrity, manifest and dump presence.
func VerifyPlatformArchive(archivePath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("archive is not valid gzip")
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	haveManifest, haveDump := false, false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New("archive is corrupted")
		}
		switch hdr.Name {
		case "manifest.json":
			var m map[string]any
			if err := json.NewDecoder(io.LimitReader(tr, 1<<20)).Decode(&m); err != nil || m["format"] != "lowkey-platform-backup/v1" {
				return errors.New("manifest is invalid")
			}
			haveManifest = true
		case "database.dump":
			n, _ := io.Copy(io.Discard, tr)
			if n == 0 {
				return errors.New("database dump is empty")
			}
			haveDump = true
		}
	}
	if !haveManifest || !haveDump {
		return errors.New("archive is missing required entries")
	}
	return nil
}

func fileSHA256(p string) (int64, string, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// S3 helpers (MinIO client, S3-compatible).

func normalizeS3(cfg *protocol.S3Config) *protocol.S3Config {
	c := *cfg
	if c.Region == "" {
		c.Region = "us-east-1"
	}
	if strings.HasPrefix(c.Endpoint, "https://") {
		c.UseSSL = true
	}
	c.Endpoint = strings.TrimPrefix(strings.TrimPrefix(c.Endpoint, "https://"), "http://")
	return &c
}

func s3Client(cfg *protocol.S3Config) (*minio.Client, *protocol.S3Config, error) {
	c := normalizeS3(cfg)
	cli, err := minio.New(c.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""),
		Secure: c.UseSSL,
		Region: c.Region,
	})
	if err != nil {
		return nil, c, err
	}
	return cli, c, nil
}

func s3ObjectKey(cfg *protocol.S3Config, fileName string) string {
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix == "" {
		return fileName
	}
	return prefix + "/" + fileName
}

// UploadToS3 uploads a local file to the configured S3-compatible bucket.
func UploadToS3(ctx context.Context, cfg *protocol.S3Config, fileName, localPath string) error {
	cli, c, err := s3Client(cfg)
	if err != nil {
		return err
	}
	_, err = cli.FPutObject(ctx, c.Bucket, s3ObjectKey(c, fileName), localPath, minio.PutObjectOptions{ContentType: "application/octet-stream"})
	if err != nil {
		return err
	}
	return nil
}

func (o *Orchestrator) runDatabaseBackup(ctx context.Context, backup *store.Backup, transientEnc string) (int64, string, error) {
	if backup.TargetID == nil {
		return 0, "", errors.New("backup has no target database")
	}
	db, err := o.st.DatabaseByID(ctx, *backup.TargetID)
	if err != nil {
		return 0, "", errors.New("target database not found")
	}
	if db.NodeID == nil || !o.gw.IsConnected(*db.NodeID) {
		return 0, "", errors.New("database node is offline")
	}
	password, err := o.box.DecryptString(db.PasswordEncrypted)
	if err != nil {
		return 0, "", errors.New("failed to decrypt database password")
	}
	dest, err := o.buildBackupDestination(ctx, backup, transientEnc)
	if err != nil {
		return 0, "", err
	}
	req := protocol.DatabaseBackupRequest{
		BackupID: backup.ID, DatabaseID: db.ID, Type: db.Type, ContainerName: db.ContainerName, DBName: db.DBName,
		Username: db.Username, Password: password, DataSubdir: "databases/" + db.ID, Destination: dest,
	}
	raw, callErr := o.gw.Call(ctx, *db.NodeID, protocol.MDatabaseBackup, req)
	if callErr != nil {
		return 0, "", AgentError(callErr)
	}
	var res protocol.BackupResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return 0, "", errors.New("invalid database.backup result")
	}
	if !res.Verified {
		return 0, "", errors.New("backup written but verification failed")
	}
	return res.SizeBytes, res.SHA256, nil
}

func (o *Orchestrator) runVolumeBackup(ctx context.Context, backup *store.Backup, transientEnc string) (int64, string, error) {
	if backup.TargetID == nil {
		return 0, "", errors.New("backup has no target volume")
	}
	vol, err := o.st.VolumeByID(ctx, *backup.TargetID)
	if err != nil {
		return 0, "", errors.New("target volume not found")
	}
	if vol.NodeID == nil || !o.gw.IsConnected(*vol.NodeID) {
		return 0, "", errors.New("volume node is offline")
	}
	dest, err := o.buildBackupDestination(ctx, backup, transientEnc)
	if err != nil {
		return 0, "", err
	}
	req := protocol.VolumeBackupRequest{BackupID: backup.ID, VolumeID: vol.ID, Subdir: "volumes", Destination: dest}
	raw, callErr := o.gw.Call(ctx, *vol.NodeID, protocol.MVolumeBackup, req)
	if callErr != nil {
		return 0, "", AgentError(callErr)
	}
	var res protocol.BackupResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return 0, "", errors.New("invalid volume.backup result")
	}
	if !res.Verified {
		return 0, "", errors.New("backup written but verification failed")
	}
	return res.SizeBytes, res.SHA256, nil
}

func (o *Orchestrator) buildBackupDestination(ctx context.Context, backup *store.Backup, transientEnc string) (protocol.BackupDestination, error) {
	dest := protocol.BackupDestination{Storage: backup.Storage, Key: backup.FileName}
	if backup.Storage == "s3" {
		cfg, err := o.backupS3Config(ctx, backup, transientEnc)
		if err != nil {
			return dest, err
		}
		dest.S3 = cfg
	}
	return dest, nil
}

// StartRestore enqueues a restore job for a verified database or volume backup.
func (o *Orchestrator) StartRestore(ctx context.Context, backup *store.Backup, confirm string, requestedBy *string) error {
	if backup.Status != "completed" || !backup.Verified {
		return errors.New("only verified, completed backups can be restored")
	}
	if strings.TrimSpace(confirm) != backup.Name {
		return errors.New("confirmation text does not match the backup name")
	}
	if backup.Type == "platform" {
		return errors.New("platform backups are restored offline: run 'sudo lowkey restore <archive>' on the control plane host")
	}
	return o.Enqueue(ctx, queue.TaskRestoreRun, map[string]any{"backup_id": backup.ID, "requested_by": deref(requestedBy)},
		asynq.Queue("critical"), asynq.MaxRetry(0), asynq.Timeout(2*time.Hour))
}

// ExecuteRestore performs a database or volume restore through the node agent.
func (o *Orchestrator) ExecuteRestore(ctx context.Context, backupID string) error {
	backup, err := o.st.BackupByID(ctx, backupID)
	if err != nil {
		return err
	}
	fail := func(msg string) error {
		o.Notify(ctx, "error", "backup", "Restore failed: "+backup.Name, msg, "/backups")
		o.FireWebhook(ctx, "restore.failed", map[string]any{"backup_id": backup.ID, "name": backup.Name, "error": msg})
		return nil
	}
	dest, err := o.buildBackupDestination(ctx, backup, "")
	if err != nil {
		return fail(err.Error())
	}
	switch backup.Type {
	case "database":
		if backup.TargetID == nil {
			return fail("backup has no target database")
		}
		db, err := o.st.DatabaseByID(ctx, *backup.TargetID)
		if err != nil {
			return fail("target database no longer exists")
		}
		if db.NodeID == nil || !o.gw.IsConnected(*db.NodeID) {
			return fail("database node is offline")
		}
		password, err := o.box.DecryptString(db.PasswordEncrypted)
		if err != nil {
			return fail("failed to decrypt database password")
		}
		req := protocol.RestoreRequest{
			BackupID: backup.ID, Type: "database", DatabaseID: db.ID, DatabaseType: db.Type, ContainerName: db.ContainerName,
			DBName: db.DBName, Username: db.Username, Password: password, TargetSubdir: "databases/" + db.ID, Source: dest,
		}
		if _, err := o.gw.Call(ctx, *db.NodeID, protocol.MDatabaseRestore, req); err != nil {
			return fail(AgentError(err).Error())
		}
	case "volume":
		if backup.TargetID == nil {
			return fail("backup has no target volume")
		}
		vol, err := o.st.VolumeByID(ctx, *backup.TargetID)
		if err != nil {
			return fail("target volume no longer exists")
		}
		if vol.NodeID == nil || !o.gw.IsConnected(*vol.NodeID) {
			return fail("volume node is offline")
		}
		req := protocol.RestoreRequest{BackupID: backup.ID, Type: "volume", TargetSubdir: "volumes/" + vol.ID, Source: dest}
		if _, err := o.gw.Call(ctx, *vol.NodeID, protocol.MVolumeRestore, req); err != nil {
			return fail(AgentError(err).Error())
		}
	default:
		return fail("unsupported restore type")
	}
	o.Notify(ctx, "success", "backup", "Restore completed: "+backup.Name, "The backup was restored successfully.", "/backups")
	o.FireWebhook(ctx, "restore.succeeded", map[string]any{"backup_id": backup.ID, "name": backup.Name})
	return nil
}

// VerifyStoredBackup re-verifies a stored backup archive.
func (o *Orchestrator) VerifyStoredBackup(ctx context.Context, backup *store.Backup) (bool, string, error) {
	switch backup.Type {
	case "platform":
		var localPath string
		if backup.Storage == "local" {
			localPath = filepath.Join(o.cfg.BackupDir, "platform", backup.FileName)
		} else {
			cfg, err := o.backupS3Config(ctx, backup, "")
			if err != nil {
				return false, "", err
			}
			cli, c, err := s3Client(cfg)
			if err != nil {
				return false, "", err
			}
			tmp, err := os.CreateTemp("", "lowkey-verify-*.tar.gz")
			if err != nil {
				return false, "", err
			}
			defer func() { _ = os.Remove(tmp.Name()); _ = tmp.Close() }()
			if err := cli.FGetObject(ctx, c.Bucket, s3ObjectKey(c, backup.FileName), tmp.Name(), minio.GetObjectOptions{}); err != nil {
				return false, "", err
			}
			localPath = tmp.Name()
		}
		if err := VerifyPlatformArchive(localPath); err != nil {
			return false, "", err
		}
		_, sha, err := fileSHA256(localPath)
		if err != nil {
			return false, "", err
		}
		ok := backup.ChecksumSHA256 == nil || *backup.ChecksumSHA256 == sha
		return ok, sha, nil
	default:
		if backup.NodeID == nil || !o.gw.IsConnected(*backup.NodeID) {
			return false, "", errors.New("backup node is offline")
		}
		dest, err := o.buildBackupDestination(ctx, backup, "")
		if err != nil {
			return false, "", err
		}
		raw, err := o.callAgent(ctx, *backup.NodeID, protocol.MBackupVerify, protocol.BackupDestinationRequest{BackupID: backup.ID, Destination: dest}, 2*time.Minute)
		if err != nil {
			return false, "", AgentError(err)
		}
		var res protocol.BackupVerifyResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return false, "", errors.New("invalid backup.verify result")
		}
		return res.Verified, res.SHA256, nil
	}
}

// DeleteBackup removes the stored artifact and its record.
func (o *Orchestrator) DeleteBackup(ctx context.Context, backup *store.Backup) error {
	switch backup.Type {
	case "platform":
		if backup.Storage == "local" {
			_ = os.Remove(filepath.Join(o.cfg.BackupDir, "platform", filepath.Base(backup.FileName)))
		} else if cfg, err := o.backupS3Config(ctx, backup, ""); err == nil {
			if cli, c, err := s3Client(cfg); err == nil {
				_ = cli.RemoveObject(ctx, c.Bucket, s3ObjectKey(c, backup.FileName), minio.RemoveObjectOptions{})
			}
		}
	default:
		if backup.NodeID != nil && o.gw.IsConnected(*backup.NodeID) {
			if dest, err := o.buildBackupDestination(ctx, backup, ""); err == nil {
				_, _ = o.callAgent(ctx, *backup.NodeID, protocol.MBackupDelete, protocol.BackupDestinationRequest{BackupID: backup.ID, Destination: dest}, 60*time.Second)
			}
		}
	}
	return o.st.DeleteBackup(ctx, backup.ID)
}

// DispatchDueBackupSchedules starts backups for schedules whose time has come.
func (o *Orchestrator) DispatchDueBackupSchedules(ctx context.Context) error {
	schedules, err := o.st.ListBackupSchedules(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for i := range schedules {
		sc := schedules[i]
		if !sc.Enabled {
			continue
		}
		loc, err := time.LoadLocation(sc.Timezone)
		if err != nil {
			loc = time.UTC
		}
		ref := sc.CreatedAt
		if sc.LastRunAt != nil {
			ref = *sc.LastRunAt
		}
		next, err := NextCronRun(sc.Cron, loc, ref)
		if err != nil || next.After(now) {
			continue
		}
		var s3cfg *protocol.S3Config
		if sc.Storage == "s3" && sc.S3ConfigEncrypted != nil && *sc.S3ConfigEncrypted != "" {
			var cfg protocol.S3Config
			if err := o.box.DecryptJSON(*sc.S3ConfigEncrypted, &cfg); err == nil {
				s3cfg = &cfg
			}
		}
		req := BackupRequest{Type: sc.Type, TargetID: deref(sc.TargetID), Storage: sc.Storage, S3: s3cfg, ScheduleID: &sc.ID}
		if _, err := o.StartBackup(ctx, req); err != nil {
			o.log.Warn("scheduled backup failed to start", "schedule", sc.Name, "error", err)
			o.Notify(ctx, "error", "backup", "Scheduled backup failed to start: "+sc.Name, err.Error(), "/backups")
		}
		_ = o.st.SetScheduleLastRun(ctx, sc.ID, now)
	}
	return nil
}

// PruneOldBackups deletes backups older than each schedule's retention window.
func (o *Orchestrator) PruneOldBackups(ctx context.Context) error {
	schedules, err := o.st.ListBackupSchedules(ctx)
	if err != nil {
		return err
	}
	for _, sc := range schedules {
		cutoff := time.Now().AddDate(0, 0, -sc.RetentionDays)
		rows, qerr := o.st.Pool.Query(ctx, `
			SELECT id FROM backups WHERE schedule_id = $1 AND status = 'completed' AND created_at < $2 ORDER BY created_at ASC`, sc.ID, cutoff)
		if qerr != nil {
			continue
		}
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			if b, err := o.st.BackupByID(ctx, id); err == nil {
				_ = o.DeleteBackup(ctx, b)
			}
		}
	}
	return nil
}
