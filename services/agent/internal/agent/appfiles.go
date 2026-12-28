package agent

import (
	"archive/tar"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/agent/internal/dockerapi"
)

// appFileListScript lists the immediate children of a directory inside a
// running application container. GNU find (Debian/Ubuntu based images, which
// every generated buildpack image is based on) prints type, size, mtime, mode
// and basename separated by tabs. BusyBox find (Alpine images) has no -printf;
// the caller then falls back to reading the directory through Docker's archive
// API, which needs no shell at all.
const appFileListScript = `d=$1
[ -e "$d" ] || { echo '@@NOENT' >&2; exit 3; }
[ -d "$d" ] || { echo '@@NOTDIR' >&2; exit 4; }
if find "$d" -maxdepth 0 -printf '' >/dev/null 2>&1; then
  find "$d" -mindepth 1 -maxdepth 1 -printf '%y\t%s\t%T@\t%m\t%f\n'
else
  echo '@@NO_GNU_FIND'
fi`

const appFileNoGNU = "@@NO_GNU_FIND"

// appFileTarget describes a validated path inside a running application
// container. Paths are relative to the container's working directory (the
// project root, normally /app).
type appFileTarget struct {
	container string
	root      string // working directory inside the container, e.g. /app
	rel       string // cleaned path relative to root, "" for the root itself
	abs       string // absolute path inside the container
	uid       int    // runtime user of the container (for files we create)
	gid       int
}

// rpcAppFiles dispatches project file operations on a running application container.
func (a *Agent) rpcAppFiles(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case protocol.MAppFilesList:
		return a.appFilesList(ctx, raw)
	case protocol.MAppFilesRead:
		return a.appFilesRead(ctx, raw)
	case protocol.MAppFilesWrite:
		return a.appFilesWrite(ctx, raw)
	case protocol.MAppFilesMkdir:
		return a.appFilesMkdir(ctx, raw)
	case protocol.MAppFilesRename:
		return a.appFilesRename(ctx, raw)
	case protocol.MAppFilesDelete:
		return a.appFilesDelete(ctx, raw)
	}
	return nil, errors.New("unsupported application file operation")
}

func parseContainerUser(user string) (int, int) {
	uid, gid := 0, 0
	user = strings.TrimSpace(user)
	if user == "" {
		return 0, 0
	}
	parts := strings.SplitN(user, ":", 2)
	if u, err := strconv.Atoi(parts[0]); err == nil && u >= 0 {
		uid = u
	}
	gid = uid
	if len(parts) == 2 && parts[1] != "" {
		if g, err := strconv.Atoi(parts[1]); err == nil && g >= 0 {
			gid = g
		}
	}
	return uid, gid
}

// cleanAppRelPath normalizes a project-relative path and rejects traversal.
func cleanAppRelPath(rel string) (string, error) {
	rel = strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	if strings.ContainsRune(rel, 0) {
		return "", errors.New("invalid path")
	}
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return "", nil
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", errors.New("path traversal is not allowed")
		}
	}
	clean := path.Clean("/" + rel)
	clean = strings.TrimPrefix(clean, "/")
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("path traversal is not allowed")
	}
	return clean, nil
}

func joinAppRel(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// appFileTarget resolves a project path against a running container.
func (a *Agent) appFileTarget(ctx context.Context, container, rel string) (*appFileTarget, error) {
	if container == "" || !containerName.MatchString(container) {
		return nil, errors.New("invalid application container")
	}
	info, err := a.docker.InspectContainer(ctx, container)
	if err != nil {
		return nil, errors.New("application container is not available; deploy the application first")
	}
	if !info.State.Running {
		return nil, errors.New("application container is not running")
	}
	root := strings.TrimSpace(info.Config.WorkingDir)
	if root == "" || !strings.HasPrefix(root, "/") {
		root = "/"
	}
	root = path.Clean(root)
	clean, err := cleanAppRelPath(rel)
	if err != nil {
		return nil, err
	}
	abs := root
	if clean != "" {
		abs = path.Join(root, clean)
	}
	uid, gid := parseContainerUser(info.Config.User)
	return &appFileTarget{container: container, root: root, rel: clean, abs: abs, uid: uid, gid: gid}, nil
}

type containerFileInfo struct {
	IsDir     bool
	IsSymlink bool
	Mode      int64
	Size      int64
	ModTime   time.Time
	Uid       int
	Gid       int
}

// statContainerPath reads the tar header of a path inside the container
// without extracting its content.
func (a *Agent) statContainerPath(ctx context.Context, container, abs string) (*containerFileInfo, error) {
	rc, err := a.docker.GetArchive(ctx, container, abs)
	if err != nil {
		if errors.Is(err, dockerapi.ErrNotFound) {
			return nil, dockerapi.ErrNotFound
		}
		return nil, errors.New("path could not be inspected")
	}
	defer func() { _ = rc.Close() }()
	tr := tar.NewReader(rc)
	hdr, err := tr.Next()
	if err != nil {
		return nil, dockerapi.ErrNotFound
	}
	return &containerFileInfo{
		IsDir:     hdr.Typeflag == tar.TypeDir,
		IsSymlink: hdr.Typeflag == tar.TypeSymlink,
		Mode:      hdr.Mode & 0o7777,
		Size:      hdr.Size,
		ModTime:   hdr.ModTime,
		Uid:       hdr.Uid,
		Gid:       hdr.Gid,
	}, nil
}

func sortFileEntries(entries []protocol.FileEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
}

func parseFindOutput(out, relDir string) ([]protocol.FileEntry, error) {
	out = strings.TrimRight(out, "\n")
	if out == "" {
		return nil, nil
	}
	var entries []protocol.FileEntry
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) != 5 {
			return nil, errors.New("unexpected find output")
		}
		typ, sizeStr, mtimeStr, modeStr, name := parts[0], parts[1], parts[2], parts[3], parts[4]
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			continue
		}
		size, _ := strconv.ParseInt(sizeStr, 10, 64)
		modeNum, _ := strconv.ParseInt(modeStr, 8, 32)
		var mt time.Time
		if f, perr := strconv.ParseFloat(mtimeStr, 64); perr == nil {
			sec := int64(f)
			mt = time.Unix(sec, int64((f-float64(sec))*1e9)).UTC()
		}
		fe := protocol.FileEntry{
			Name: name, Path: joinAppRel(relDir, name), Size: size, Mode: fmt.Sprintf("%04o", modeNum), ModTime: mt,
		}
		switch typ {
		case "d":
			fe.IsDir = true
		case "l":
			fe.IsSymlink = true
		}
		entries = append(entries, fe)
	}
	return entries, nil
}

func (a *Agent) appFilesList(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AppFileListRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid appfiles.list request")
	}
	t, err := a.appFileTarget(ctx, req.Container, req.Path)
	if err != nil {
		return nil, err
	}
	entries, err := a.listAppFiles(ctx, t)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []protocol.FileEntry{}
	}
	return protocol.AppFileListResponse{Root: t.root, Entries: entries}, nil
}

func (a *Agent) listAppFiles(ctx context.Context, t *appFileTarget) ([]protocol.FileEntry, error) {
	out, errOut, code, xerr := a.execCapture(ctx, t.container, []string{"sh", "-c", appFileListScript, "sh", t.abs}, nil, 8<<20)
	if xerr == nil && code == 0 {
		text := strings.TrimSpace(string(out))
		if text != appFileNoGNU {
			if entries, perr := parseFindOutput(text, t.rel); perr == nil {
				sortFileEntries(entries)
				return entries, nil
			}
		}
	} else if xerr == nil && code != 0 {
		msg := string(out) + string(errOut)
		if strings.Contains(msg, "@@NOENT") {
			return nil, errors.New("directory does not exist")
		}
		if strings.Contains(msg, "@@NOTDIR") {
			return nil, errors.New("path is not a directory")
		}
	}
	return a.listAppFilesFromArchive(ctx, t)
}

// listAppFilesFromArchive lists a directory by walking the Docker archive
// stream. It works in images without a shell (distroless, BusyBox).
func (a *Agent) listAppFilesFromArchive(ctx context.Context, t *appFileTarget) ([]protocol.FileEntry, error) {
	rc, err := a.docker.GetArchive(ctx, t.container, t.abs)
	if err != nil {
		if errors.Is(err, dockerapi.ErrNotFound) {
			return nil, errors.New("directory does not exist")
		}
		return nil, errors.New("directory could not be read")
	}
	defer func() { _ = rc.Close() }()
	tr := tar.NewReader(rc)
	first, err := tr.Next()
	if err != nil {
		return nil, errors.New("directory does not exist")
	}
	if first.Typeflag != tar.TypeDir {
		return nil, errors.New("path is not a directory")
	}
	prefix := strings.Trim(path.Clean("/"+first.Name), "/")
	if prefix == "." {
		prefix = ""
	}
	seen := map[string]bool{}
	var entries []protocol.FileEntry
	for {
		hdr, nerr := tr.Next()
		if nerr == io.EOF {
			break
		}
		if nerr != nil {
			return nil, errors.New("directory could not be read")
		}
		name := strings.Trim(path.Clean("/"+hdr.Name), "/")
		if prefix != "" {
			if name == prefix {
				continue
			}
			if !strings.HasPrefix(name, prefix+"/") {
				continue
			}
			name = strings.TrimPrefix(name, prefix+"/")
		}
		if name == "" || name == "." || strings.Contains(name, "/") || seen[name] {
			continue
		}
		seen[name] = true
		fe := protocol.FileEntry{
			Name: name, Path: joinAppRel(t.rel, name), Size: hdr.Size, Mode: fmt.Sprintf("%04o", hdr.Mode&0o7777), ModTime: hdr.ModTime.UTC(),
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			fe.IsDir = true
		case tar.TypeSymlink:
			fe.IsSymlink = true
		}
		entries = append(entries, fe)
	}
	sortFileEntries(entries)
	return entries, nil
}

func (a *Agent) appFilesRead(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AppFileReadRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid appfiles.read request")
	}
	t, err := a.appFileTarget(ctx, req.Container, req.Path)
	if err != nil {
		return nil, err
	}
	if t.rel == "" {
		return nil, errors.New("path must reference a file")
	}
	limit := req.MaxBytes
	if limit <= 0 || limit > maxFileReadBytes {
		limit = maxFileReadBytes
	}
	rc, err := a.docker.GetArchive(ctx, t.container, t.abs)
	if err != nil {
		if errors.Is(err, dockerapi.ErrNotFound) {
			return nil, errors.New("file does not exist")
		}
		return nil, errors.New("file could not be read")
	}
	defer func() { _ = rc.Close() }()
	tr := tar.NewReader(rc)
	hdr, err := tr.Next()
	if err != nil {
		return nil, errors.New("file does not exist")
	}
	if hdr.Typeflag == tar.TypeDir {
		return nil, errors.New("path is a directory")
	}
	if hdr.Typeflag == tar.TypeSymlink {
		return nil, errors.New("symbolic links cannot be read")
	}
	if hdr.Size > limit {
		return nil, fmt.Errorf("file is too large to open in the editor (%d bytes, limit %d bytes)", hdr.Size, limit)
	}
	data, err := io.ReadAll(io.LimitReader(tr, limit+1))
	if err != nil {
		return nil, errors.New("file could not be read")
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file is too large to open in the editor (limit %d bytes)", limit)
	}
	res := protocol.FileReadResponse{Path: t.rel, Size: int64(len(data)), Mode: fmt.Sprintf("%04o", hdr.Mode&0o7777)}
	if isTextData(data) {
		res.Content = string(data)
	} else {
		res.IsBinary = true
		res.Content = base64.StdEncoding.EncodeToString(data)
	}
	return res, nil
}

// ensureContainerDir creates a directory (and any missing parents) inside the
// container with the runtime user's ownership.
func (a *Agent) ensureContainerDir(ctx context.Context, container, absDir string, uid, gid int) error {
	absDir = path.Clean(absDir)
	if absDir == "/" || absDir == "." {
		return nil
	}
	if fi, err := a.statContainerPath(ctx, container, absDir); err == nil {
		if fi.IsDir {
			return nil
		}
		return errors.New("a parent path exists but is not a directory")
	}
	parent := path.Dir(absDir)
	if parent != absDir {
		if perr := a.ensureContainerDir(ctx, container, parent, uid, gid); perr != nil {
			return perr
		}
	}
	name := path.Base(absDir)
	werr := a.docker.PutArchive(ctx, container, parent, func(tw *tar.Writer) error {
		hdr := &tar.Header{Name: name + "/", Mode: 0o755, ModTime: time.Now(), Typeflag: tar.TypeDir, Uid: uid, Gid: gid}
		return tw.WriteHeader(hdr)
	})
	if werr != nil {
		if fi, serr := a.statContainerPath(ctx, container, absDir); serr == nil && fi.IsDir {
			return nil
		}
		return errors.New("directory could not be created")
	}
	return nil
}

func (a *Agent) appFilesWrite(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AppFileWriteRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid appfiles.write request")
	}
	data, err := base64.StdEncoding.DecodeString(req.Content)
	if err != nil {
		return nil, errors.New("content must be base64 encoded")
	}
	if len(data) > maxFileWriteBytes {
		return nil, errors.New("file exceeds the maximum size of 32 MB")
	}
	t, err := a.appFileTarget(ctx, req.Container, req.Path)
	if err != nil {
		return nil, err
	}
	if t.rel == "" {
		return nil, errors.New("path must reference a file")
	}
	mode, uid, gid := int64(0o644), t.uid, t.gid
	if fi, serr := a.statContainerPath(ctx, t.container, t.abs); serr == nil {
		if fi.IsDir {
			return nil, errors.New("path is a directory")
		}
		if fi.IsSymlink {
			return nil, errors.New("symbolic links cannot be overwritten")
		}
		if fi.Mode != 0 {
			mode = fi.Mode & 0o777
		}
		uid, gid = fi.Uid, fi.Gid
	}
	parent := path.Dir(t.abs)
	if err := a.ensureContainerDir(ctx, t.container, parent, t.uid, t.gid); err != nil {
		return nil, err
	}
	base := path.Base(t.abs)
	werr := a.docker.PutArchive(ctx, t.container, parent, func(tw *tar.Writer) error {
		hdr := &tar.Header{Name: base, Mode: mode, Size: int64(len(data)), ModTime: time.Now(), Typeflag: tar.TypeReg, Uid: uid, Gid: gid}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, werr := tw.Write(data)
		return werr
	})
	if werr != nil {
		return nil, errors.New("file could not be saved")
	}
	return map[string]any{"ok": true, "size": len(data), "path": t.rel}, nil
}

func (a *Agent) appFilesMkdir(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AppFileMkdirRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid appfiles.mkdir request")
	}
	t, err := a.appFileTarget(ctx, req.Container, req.Path)
	if err != nil {
		return nil, err
	}
	if t.rel == "" {
		return map[string]any{"ok": true, "path": "."}, nil
	}
	if fi, serr := a.statContainerPath(ctx, t.container, t.abs); serr == nil {
		if fi.IsDir {
			return map[string]any{"ok": true, "path": t.rel}, nil
		}
		return nil, errors.New("a file with that name already exists")
	}
	if err := a.ensureContainerDir(ctx, t.container, t.abs, t.uid, t.gid); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "path": t.rel}, nil
}

func (a *Agent) appFilesRename(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AppFileRenameRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid appfiles.rename request")
	}
	fromT, err := a.appFileTarget(ctx, req.Container, req.From)
	if err != nil {
		return nil, err
	}
	toT, err := a.appFileTarget(ctx, req.Container, req.To)
	if err != nil {
		return nil, err
	}
	if fromT.rel == "" || toT.rel == "" {
		return nil, errors.New("the project root cannot be renamed")
	}
	if _, serr := a.statContainerPath(ctx, fromT.container, fromT.abs); serr != nil {
		return nil, errors.New("source path does not exist")
	}
	if _, serr := a.statContainerPath(ctx, toT.container, toT.abs); serr == nil {
		return nil, errors.New("destination already exists")
	}
	if err := a.ensureContainerDir(ctx, toT.container, path.Dir(toT.abs), toT.uid, toT.gid); err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, errOut, code, xerr := a.execCapture(cctx, toT.container, []string{"mv", fromT.abs, toT.abs}, nil, 1<<20)
	if xerr != nil {
		return nil, errors.New("rename is not supported in this container")
	}
	if code != 0 {
		return nil, fmt.Errorf("rename failed: %s", strings.TrimSpace(string(errOut)))
	}
	return map[string]any{"ok": true, "from": fromT.rel, "to": toT.rel}, nil
}

func (a *Agent) appFilesDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	var req protocol.AppFileDeleteRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid appfiles.delete request")
	}
	t, err := a.appFileTarget(ctx, req.Container, req.Path)
	if err != nil {
		return nil, err
	}
	if t.rel == "" {
		return nil, errors.New("the project root cannot be deleted")
	}
	fi, serr := a.statContainerPath(ctx, t.container, t.abs)
	if serr != nil {
		return nil, errors.New("path does not exist")
	}
	var cmd []string
	switch {
	case fi.IsDir && req.Recursive:
		cmd = []string{"rm", "-rf", t.abs}
	case fi.IsDir:
		cmd = []string{"rmdir", t.abs}
	default:
		cmd = []string{"rm", "-f", t.abs}
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	out, errOut, code, xerr := a.execCapture(cctx, t.container, cmd, nil, 1<<20)
	if xerr != nil {
		return nil, errors.New("delete is not supported in this container")
	}
	if code != 0 {
		msg := strings.TrimSpace(string(out) + " " + string(errOut))
		return nil, fmt.Errorf("delete failed: %s", msg)
	}
	return map[string]any{"ok": true, "path": t.rel}, nil
}
