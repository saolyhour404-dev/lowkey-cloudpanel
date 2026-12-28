package agent

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/dockerapi"
)

var (
	dbVersionRe   = regexp.MustCompile(`^[0-9][0-9A-Za-z._-]{0,15}$`)
	containerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

type dbEngine struct {
	image     string
	dataDir   string
	port      int
	env       []string
	cmd       []string
	primary   string
	healthCmd []string
	healthEnv []string
}

func dbImage(typ, version string) (string, error) {
	if !dbVersionRe.MatchString(version) {
		return "", errors.New("invalid database version")
	}
	switch typ {
	case "postgres":
		return "postgres:" + version + "-alpine", nil
	case "mysql":
		return "mysql:" + version, nil
	case "mariadb":
		return "mariadb:" + version, nil
	case "mongo":
		return "mongo:" + version, nil
	case "redis":
		return "redis:" + version + "-alpine", nil
	}
	return "", fmt.Errorf("unsupported database type %q", typ)
}

func dbEngineFor(typ, dbName, user, pass string) (*dbEngine, error) {
	switch typ {
	case "postgres":
		return &dbEngine{
			dataDir: "/var/lib/postgresql/data", port: 5432,
			env:       []string{"POSTGRES_USER=" + user, "POSTGRES_PASSWORD=" + pass, "POSTGRES_DB=" + dbName, "PGDATA=/var/lib/postgresql/data/pgdata"},
			healthCmd: []string{"pg_isready", "-U", user, "-d", dbName},
			healthEnv: []string{"PGPASSWORD=" + pass},
		}, nil
	case "mysql":
		return &dbEngine{
			dataDir: "/var/lib/mysql", port: 3306,
			env:       []string{"MYSQL_ROOT_PASSWORD=" + pass, "MYSQL_DATABASE=" + dbName, "MYSQL_USER=" + user, "MYSQL_PASSWORD=" + pass},
			healthCmd: []string{"mysqladmin", "ping", "-h", "127.0.0.1", "-uroot", "--silent"},
			healthEnv: []string{"MYSQL_PWD=" + pass},
		}, nil
	case "mariadb":
		return &dbEngine{
			dataDir: "/var/lib/mysql", port: 3306,
			env:       []string{"MARIADB_ROOT_PASSWORD=" + pass, "MARIADB_DATABASE=" + dbName, "MARIADB_USER=" + user, "MARIADB_PASSWORD=" + pass},
			healthCmd: []string{"mariadb-admin", "ping", "-h", "127.0.0.1", "-uroot", "--silent"},
			healthEnv: []string{"MYSQL_PWD=" + pass},
		}, nil
	case "mongo":
		return &dbEngine{
			dataDir: "/data/db", port: 27017,
			env:       []string{"MONGO_INITDB_ROOT_USERNAME=" + user, "MONGO_INITDB_ROOT_PASSWORD=" + pass, "MONGO_INITDB_DATABASE=" + dbName},
			healthCmd: []string{"mongosh", "--quiet", "--eval", "db.adminCommand('ping').ok", "-u", user, "-p", pass, "--authenticationDatabase", "admin"},
		}, nil
	case "redis":
		return &dbEngine{
			dataDir: "/data", port: 6379, primary: "redis-server", cmd: []string{"redis-server", "--requirepass", pass, "--appendonly", "yes", "--dir", "/data"},
			healthCmd: []string{"redis-cli", "-a", pass, "--no-auth-warning", "ping"},
		}, nil
	}
	return nil, fmt.Errorf("unsupported database type %q", typ)
}

// execStream runs a non-TTY exec in a container, streaming stdout/stderr chunks.
// It returns the exec exit code.
func (a *Agent) execStream(ctx context.Context, container string, cmd, env []string, onStdout, onStderr func([]byte)) (int, error) {
	execID, err := a.docker.ExecCreate(ctx, container, cmd, env, "", false, false, "")
	if err != nil {
		return -1, err
	}
	sess, err := a.docker.ExecStartHijack(ctx, execID, false)
	if err != nil {
		return -1, err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = sess.Close()
		case <-done:
		}
	}()
	demuxErr := dockerapi.Demux(nil, sess.R, onStderr, onStdout)
	close(done)
	_ = sess.Close()
	// Exec output is done; collect the exit code.
	deadline := time.Now().Add(15 * time.Second)
	for {
		ictx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		running, code, ierr := a.docker.ExecInspect(ictx, execID)
		cancel()
		if ierr == nil && !running {
			if demuxErr != nil && demuxErr != io.EOF {
				return code, nil // output stream broke but the command finished
			}
			return code, nil
		}
		if time.Now().After(deadline) {
			return -1, errors.New("timed out waiting for exec to finish")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (a *Agent) execCapture(ctx context.Context, container string, cmd, env []string, maxStdout int64) (stdout, stderr []byte, code int, err error) {
	var outBuf, errBuf limitedBuffer
	outBuf.limit = maxStdout
	errBuf.limit = 1 << 20
	code, err = a.execStream(ctx, container, cmd, env,
		func(b []byte) { outBuf.Write(b) },
		func(b []byte) { errBuf.Write(b) })
	return outBuf.Bytes(), errBuf.Bytes(), code, err
}

// limitedBuffer keeps up to limit bytes and silently discards anything beyond.
type limitedBuffer struct {
	buf   []byte
	limit int64
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	remaining := l.limit - int64(len(l.buf))
	if remaining > 0 {
		if int64(len(p)) > remaining {
			l.buf = append(l.buf, p[:remaining]...)
		} else {
			l.buf = append(l.buf, p...)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) Bytes() []byte { return l.buf }

// waitDatabaseHealthy waits until the engine answers its health command.
func (a *Agent) waitDatabaseHealthy(ctx context.Context, container string, eng *dbEngine, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	healthUnsupported := false
	runningSince := time.Time{}
	lastErr := "no health check executed yet"
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		info, err := a.docker.InspectContainer(ctx, container)
		if err != nil {
			lastErr = err.Error()
		} else if info.RestartCount > 0 || info.State.Restarting {
			// Fail fast instead of waiting out the whole health timeout: a fresh
			// database container that is already restarting is crash-looping,
			// typically because its memory limit is too small for the engine.
			return fmt.Errorf("database container is crash-looping (exit code %d after %d restart(s)); the memory limit may be too small for this engine (MySQL 8.4 and MongoDB need at least 512 MB) - see the database logs below", info.State.ExitCode, info.RestartCount)
		} else if !info.State.Running {
			return fmt.Errorf("container exited with code %d", info.State.ExitCode)
		} else {
			if runningSince.IsZero() {
				runningSince = time.Now()
			}
			if !healthUnsupported {
				cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				out, errOut, code, cerr := a.execCapture(cctx, container, eng.healthCmd, eng.healthEnv, 1<<20)
				cancel()
				if cerr != nil && (strings.Contains(cerr.Error(), "executable file not found") || strings.Contains(strings.ToLower(string(errOut)), "not found")) {
					healthUnsupported = true
				} else if cerr == nil && code == 0 {
					return nil
				} else {
					if code >= 0 && strings.Contains(strings.ToLower(string(out)+string(errOut)), "not found") && strings.Contains(strings.ToLower(string(out)+string(errOut)), "exec:") {
						healthUnsupported = true
					}
					if cerr != nil {
						lastErr = "health exec error: " + cerr.Error()
					} else {
						lastErr = strings.TrimSpace(string(errOut))
						if lastErr == "" {
							lastErr = fmt.Sprintf("health command exit code %d", code)
						}
					}
					a.log.Warn("database health check not ready yet", "container", container, "error", lastErr)
				}
			}
			if healthUnsupported && time.Since(runningSince) > 8*time.Second {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("database did not become ready: %s", lastErr)
}

func (a *Agent) rpcDatabaseCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.DatabaseCreateRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid database.create request")
	}
	if !containerName.MatchString(req.ContainerName) || req.DatabaseID == "" {
		return nil, errors.New("invalid container name or database id")
	}
	if _, ok := map[string]bool{"postgres": true, "mysql": true, "mariadb": true, "mongo": true, "redis": true}[req.Type]; !ok {
		return nil, errors.New("unsupported database type")
	}
	image, err := dbImage(req.Type, req.Version)
	if err != nil {
		return nil, err
	}
	eng, err := dbEngineFor(req.Type, req.DBName, req.Username, req.Password)
	if err != nil {
		return nil, err
	}
	if err := a.docker.EnsureNetwork(ctx, networkName); err != nil {
		return nil, err
	}
	dataSubdir, err := a.safeDataPath(req.DataSubdir)
	if err != nil {
		return nil, err
	}
	// The directory must be traversable by the database image's own user; the
	// image entrypoint chowns its data directory on first start.
	if err := os.MkdirAll(dataSubdir, 0o755); err != nil {
		return nil, err
	}
	_ = os.Chmod(dataSubdir, 0o755)
	// Remove a stale container with the same name (data directory is preserved).
	if _, err := a.docker.InspectContainer(ctx, req.ContainerName); err == nil {
		_ = a.docker.RemoveContainer(ctx, req.ContainerName, true, false)
	}
	if !a.docker.ImageExists(ctx, image) {
		pctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		err := a.pullImage(pctx, image, nil, nil)
		cancel()
		if err != nil {
			return nil, err
		}
	}
	portKey := fmt.Sprintf("%d/tcp", eng.port)
	name := req.ContainerName
	cfg := dockerapi.ContainerConfig{
		Image:        image,
		Cmd:          eng.cmd,
		Env:          eng.env,
		ExposedPorts: map[string]struct{}{portKey: {}},
		Labels: map[string]string{
			"lowkey.managed": "true", "lowkey.kind": "database", "lowkey.database_id": req.DatabaseID, "lowkey.db_type": req.Type,
		},
		HostConfig: dockerapi.HostConfig{
			Binds:         []string{dataSubdir + ":" + eng.dataDir},
			Memory:        req.Limits.MemoryMB * 1024 * 1024,
			MemorySwap:    req.Limits.MemoryMB * 1024 * 1024,
			NanoCpus:      int64(req.Limits.CPUs * 1e9),
			RestartPolicy: dockerapi.RestartPolicy{Name: "unless-stopped"},
			SecurityOpt:   []string{"no-new-privileges:true"},
		},
		Networking: &dockerapi.NetworkingConfig{EndpointsConfig: map[string]*dockerapi.EndpointSettings{
			networkName: {Aliases: []string{name}},
		}},
	}
	if req.ExternalAccess {
		hostPort := "0"
		if req.ExternalPort > 0 {
			hostPort = strconv.Itoa(req.ExternalPort)
		}
		cfg.HostConfig.PortBindings = map[string][]dockerapi.PortBinding{portKey: {{HostIP: "0.0.0.0", HostPort: hostPort}}}
	}
	id, err := a.docker.CreateContainer(ctx, name, cfg)
	if err != nil {
		return nil, fmt.Errorf("create database container: %w", err)
	}
	if err := a.docker.StartContainer(ctx, id); err != nil {
		_ = a.docker.RemoveContainer(ctx, id, true, false)
		return nil, fmt.Errorf("start database container: %w", err)
	}
	if err := a.waitDatabaseHealthy(ctx, id, eng, 240*time.Second); err != nil {
		tail, _ := a.docker.ContainerLogs(context.Background(), id, 25, false)
		_ = a.docker.RemoveContainer(context.Background(), id, true, false)
		if tail != "" {
			return nil, fmt.Errorf("%v\n--- database logs ---\n%s", err, strings.TrimSpace(tail))
		}
		return nil, err
	}
	res := protocol.DatabaseCreateResult{ContainerID: id, ContainerName: name, InternalPort: eng.port}
	if req.ExternalAccess {
		if info, ierr := a.docker.InspectContainer(ctx, id); ierr == nil {
			for _, b := range info.NetworkSettings.Ports[portKey] {
				if p, perr := strconv.Atoi(b.HostPort); perr == nil && p > 0 {
					res.ExternalPort = p
				}
			}
		}
		if res.ExternalPort > 0 {
			// The published port is useless behind an active UFW default-deny
			// policy unless it is opened for the database as well.
			a.allowInboundPortBestEffort(res.ExternalPort)
		}
	}
	return res, nil
}

func (a *Agent) rpcDatabaseAction(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.DatabaseActionRequest
	if err := json.Unmarshal(raw, &req); err != nil || !containerName.MatchString(req.ContainerName) {
		return nil, errors.New("invalid database action request")
	}
	ref := req.ContainerName
	switch req.Action {
	case "start":
		return map[string]any{"ok": true}, a.docker.StartContainer(ctx, ref)
	case "stop":
		return map[string]any{"ok": true}, a.docker.StopContainer(ctx, ref, 40)
	case "restart":
		return map[string]any{"ok": true}, a.docker.RestartContainer(ctx, ref, 40)
	case "remove":
		if err := a.docker.RemoveContainer(ctx, ref, true, false); err != nil && !strings.Contains(strings.ToLower(err.Error()), "no such container") {
			return nil, err
		}
		if req.DeleteData {
			dir, err := a.safeDataPath("databases", req.DatabaseID)
			if err != nil {
				return nil, err
			}
			if err := os.RemoveAll(dir); err != nil {
				return nil, fmt.Errorf("remove database data: %w", err)
			}
		}
		return map[string]any{"ok": true}, nil
	default:
		return nil, fmt.Errorf("unsupported database action %q", req.Action)
	}
}

// rpcDatabaseBackup dumps a database and stores a verified artifact.
func (a *Agent) rpcDatabaseBackup(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.DatabaseBackupRequest
	if err := json.Unmarshal(raw, &req); err != nil || !containerName.MatchString(req.ContainerName) {
		return nil, errors.New("invalid database.backup request")
	}
	store, err := a.newArtifactStore(req.Destination)
	if err != nil {
		return nil, err
	}
	workDir, err := os.MkdirTemp(a.cfg.BackupDir, ".work-dbbak-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	tmpFile := filepath.Join(workDir, req.Destination.Key)

	exec := func(cmd, env []string, toFile string) error {
		f, ferr := os.OpenFile(toFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if ferr != nil {
			return ferr
		}
		var errBuf limitedBuffer
		errBuf.limit = 1 << 20
		code, eerr := a.execStream(ctx, req.ContainerName, cmd, env, func(b []byte) { _, _ = f.Write(b) }, func(b []byte) { errBuf.Write(b) })
		_ = f.Close()
		if eerr != nil {
			return eerr
		}
		if code != 0 {
			msg := strings.TrimSpace(string(errBuf.Bytes()))
			if len(msg) > 400 {
				msg = msg[len(msg)-400:]
			}
			return fmt.Errorf("backup command failed (exit %d): %s", code, msg)
		}
		return nil
	}

	switch req.Type {
	case "postgres":
		if err := exec([]string{"pg_dump", "-U", req.Username, "-d", req.DBName, "-Fc", "--no-owner", "--no-privileges"}, []string{"PGPASSWORD=" + req.Password}, tmpFile); err != nil {
			return nil, err
		}
	case "mysql":
		rawDump := filepath.Join(workDir, "dump.sql")
		if err := exec([]string{"mysqldump", "-uroot", "--single-transaction", "--quick", "--routines", "--triggers", "--events", "--hex-blob", "--default-character-set=utf8mb4", "--databases", req.DBName}, []string{"MYSQL_PWD=" + req.Password}, rawDump); err != nil {
			return nil, err
		}
		if err := gzipFile(rawDump, tmpFile); err != nil {
			return nil, err
		}
	case "mariadb":
		rawDump := filepath.Join(workDir, "dump.sql")
		// mariadb-dump in MariaDB 11, mysqldump in older images.
		if err := exec([]string{"mariadb-dump", "-uroot", "--single-transaction", "--quick", "--routines", "--triggers", "--events", "--hex-blob", "--databases", req.DBName}, []string{"MYSQL_PWD=" + req.Password}, rawDump); err != nil {
			if strings.Contains(err.Error(), "executable file not found") {
				if err2 := exec([]string{"mysqldump", "-uroot", "--single-transaction", "--quick", "--routines", "--triggers", "--events", "--hex-blob", "--databases", req.DBName}, []string{"MYSQL_PWD=" + req.Password}, rawDump); err2 != nil {
					return nil, err2
				}
			} else {
				return nil, err
			}
		}
		if err := gzipFile(rawDump, tmpFile); err != nil {
			return nil, err
		}
	case "mongo":
		rawDump := filepath.Join(workDir, "dump.archive")
		if err := exec([]string{"mongodump", "--username", req.Username, "--password", req.Password, "--authenticationDatabase", "admin", "--db", req.DBName, "--archive"}, nil, rawDump); err != nil {
			return nil, err
		}
		if err := gzipFile(rawDump, tmpFile); err != nil {
			return nil, err
		}
	case "redis":
		var errBuf limitedBuffer
		errBuf.limit = 1 << 20
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		code, cerr := a.execStream(cctx, req.ContainerName, []string{"redis-cli", "-a", req.Password, "--no-auth-warning", "SAVE"}, nil, nil, func(b []byte) { errBuf.Write(b) })
		cancel()
		if cerr != nil {
			return nil, cerr
		}
		if code != 0 && !strings.Contains(string(errBuf.Bytes()), "OK") {
			return nil, fmt.Errorf("redis SAVE failed: %s", strings.TrimSpace(string(errBuf.Bytes())))
		}
		// Data directory contains dump.rdb + appendonlydir. Archive the whole directory.
		dataDir, derr := a.safeDataPath(req.DataSubdir)
		if derr != nil {
			return nil, derr
		}
		f, ferr := os.OpenFile(tmpFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if ferr != nil {
			return nil, ferr
		}
		terr := tarGzDir(dataDir, f)
		_ = f.Close()
		if terr != nil {
			return nil, terr
		}
	default:
		return nil, errors.New("unsupported database type for backup")
	}

	// Pre-upload verification.
	if err := verifyDatabaseDumpFile(req.Type, tmpFile); err != nil {
		return nil, fmt.Errorf("backup verification failed: %w", err)
	}
	sha, size, ref, err := store.save(ctx, tmpFile)
	if err != nil {
		return nil, err
	}
	// Final verification against the stored artifact (downloads S3 objects back).
	if err := a.verifyStoredArtifact(ctx, store, req.Type, size); err != nil {
		return nil, fmt.Errorf("stored backup verification failed: %w", err)
	}
	return protocol.BackupResult{FileName: req.Destination.Key, SizeBytes: size, SHA256: sha, StorageRef: ref, Verified: true}, nil
}

func verifyDatabaseDumpFile(dbType, path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.Size() == 0 {
		return errors.New("dump file is empty")
	}
	switch dbType {
	case "postgres":
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		magic := make([]byte, 5)
		if _, err := io.ReadFull(f, magic); err != nil || string(magic) != "PGDMP" {
			return errors.New("pg_dump archive has an invalid header")
		}
	case "mysql", "mariadb", "mongo":
		gz, err := openGzip(path)
		if err != nil {
			return err
		}
		defer gz.Close()
		buf := make([]byte, 64)
		n, _ := gz.Read(buf)
		if n == 0 {
			return errors.New("compressed dump is empty")
		}
	case "redis":
		return validateTarGz(path)
	}
	return nil
}

// verifyStoredArtifact checks the artifact at its final location (and for S3, downloads it back).
func (a *Agent) verifyStoredArtifact(ctx context.Context, store *artifactStore, dbType string, expectedSize int64) error {
	tmpDir, err := os.MkdirTemp(a.cfg.BackupDir, ".work-verify-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	local := filepath.Join(tmpDir, "artifact")
	if store.dest.Storage == "local" {
		local = store.localPath()
	} else if err := store.fetch(ctx, local); err != nil {
		return fmt.Errorf("download stored artifact: %w", err)
	}
	_, size, err := sha256File(local)
	if err != nil {
		return err
	}
	if size != expectedSize {
		return errors.New("stored artifact size does not match")
	}
	if dbType != "" {
		return verifyDatabaseDumpFile(dbType, local)
	}
	return nil
}

// rpcDatabaseRestore restores a database from a stored dump.
func (a *Agent) rpcDatabaseRestore(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.RestoreRequest
	if err := json.Unmarshal(raw, &req); err != nil || !containerName.MatchString(req.ContainerName) {
		return nil, errors.New("invalid database.restore request")
	}
	store, err := a.newArtifactStore(req.Source)
	if err != nil {
		return nil, err
	}
	workDir, err := os.MkdirTemp(a.cfg.BackupDir, ".work-restore-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	local := filepath.Join(workDir, "artifact")
	if err := store.fetch(ctx, local); err != nil {
		return nil, fmt.Errorf("fetch backup artifact: %w", err)
	}
	if err := verifyDatabaseDumpFile(req.DatabaseType, local); err != nil {
		return nil, fmt.Errorf("backup artifact is invalid: %w", err)
	}

	tmpName := "lowkey-restore-" + shortID(req.BackupID)
	putFile := func(name, srcPath string) error {
		f, ferr := os.Open(srcPath)
		if ferr != nil {
			return ferr
		}
		defer func() { _ = f.Close() }()
		st, _ := f.Stat()
		return a.docker.PutArchive(ctx, req.ContainerName, "/tmp", func(tw *tar.Writer) error {
			hdr := &tar.Header{Name: name, Mode: 0o600, Size: st.Size(), ModTime: time.Now()}
			if err := tw.WriteHeader(hdr); err != nil {
				return err
			}
			_, err := io.Copy(tw, f)
			return err
		})
	}
	cleanup := func(name string) {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _, _, _ = a.execCapture(cctx, req.ContainerName, []string{"rm", "-f", "/tmp/" + name}, nil, 1024)
		cancel()
	}
	run := func(cmd, env []string, timeout time.Duration) (string, error) {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		out, errOut, code, cerr := a.execCapture(cctx, req.ContainerName, cmd, env, 4<<20)
		if cerr != nil {
			return "", cerr
		}
		combined := strings.TrimSpace(string(out) + "\n" + string(errOut))
		if code != 0 {
			if len(combined) > 800 {
				combined = combined[len(combined)-800:]
			}
			return combined, fmt.Errorf("restore command failed (exit %d): %s", code, combined)
		}
		return combined, nil
	}

	switch req.DatabaseType {
	case "postgres":
		if err := putFile(tmpName+".dump", local); err != nil {
			return nil, err
		}
		defer cleanup(tmpName + ".dump")
		out, err := run([]string{"pg_restore", "-U", req.Username, "-d", req.DBName, "--clean", "--if-exists", "--no-owner", "--no-privileges", "--single-transaction", "/tmp/" + tmpName + ".dump"}, []string{"PGPASSWORD=" + req.Password}, 30*time.Minute)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "output": out}, nil
	case "mysql", "mariadb":
		rawSQL := filepath.Join(workDir, "restore.sql")
		if err := gunzipFile(local, rawSQL); err != nil {
			return nil, err
		}
		if err := putFile(tmpName+".sql", rawSQL); err != nil {
			return nil, err
		}
		defer cleanup(tmpName + ".sql")
		client := "mysql"
		if req.DatabaseType == "mariadb" {
			client = "mariadb"
		}
		out, err := run([]string{client, "-uroot", "-e", "source /tmp/" + tmpName + ".sql"}, []string{"MYSQL_PWD=" + req.Password}, 30*time.Minute)
		if err != nil && strings.Contains(err.Error(), "executable file not found") && client == "mariadb" {
			out, err = run([]string{"mysql", "-uroot", "-e", "source /tmp/" + tmpName + ".sql"}, []string{"MYSQL_PWD=" + req.Password}, 30*time.Minute)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "output": out}, nil
	case "mongo":
		rawArchive := filepath.Join(workDir, "restore.archive")
		if err := gunzipFile(local, rawArchive); err != nil {
			return nil, err
		}
		if err := putFile(tmpName+".archive", rawArchive); err != nil {
			return nil, err
		}
		defer cleanup(tmpName + ".archive")
		out, err := run([]string{"mongorestore", "--username", req.Username, "--password", req.Password, "--authenticationDatabase", "admin", "--archive=/tmp/" + tmpName + ".archive", "--drop"}, nil, 30*time.Minute)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "output": out}, nil
	case "redis":
		// Replace the data directory contents while the container is stopped.
		dataDir, derr := a.safeDataPath("databases", req.DatabaseID)
		if derr != nil {
			// The target subdir is passed by the control plane as databases/<id>.
			dataDir, derr = a.safeDataPath(req.TargetSubdir)
			if derr != nil {
				return nil, errors.New("invalid redis target directory")
			}
		}
		_ = a.docker.StopContainer(ctx, req.ContainerName, 30)
		f, ferr := os.Open(local)
		if ferr != nil {
			_ = a.docker.StartContainer(ctx, req.ContainerName)
			return nil, ferr
		}
		xerr := extractTarGz(f, dataDir, true)
		_ = f.Close()
		if serr := a.docker.StartContainer(ctx, req.ContainerName); serr != nil {
			return nil, fmt.Errorf("restart redis after restore: %w", serr)
		}
		if xerr != nil {
			return nil, xerr
		}
		return map[string]any{"ok": true}, nil
	}
	return nil, errors.New("unsupported database type for restore")
}
