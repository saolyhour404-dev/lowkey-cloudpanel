package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
)

const (
	maxFileReadBytes  = 32 << 20
	maxFileWriteBytes = 32 << 20
	maxListEntries    = 5000
)

var fileUsageCache = struct {
	sync.Mutex
	m map[string]cachedUsage
}{m: map[string]cachedUsage{}}

type cachedUsage struct {
	usage *protocol.DirUsage
	at    time.Time
}

// ensureVolumeRoot creates the host directory for a managed volume on first use
// so new volumes are immediately usable from the file manager (before redeploy).
func (a *Agent) ensureVolumeRoot(volume string) error {
	if volume == "" || strings.ContainsAny(volume, "/\\.") || len(volume) > 64 {
		return errors.New("invalid volume id")
	}
	root := filepath.Join(a.cfg.DataDir, "volumes", volume)
	if _, err := os.Lstat(root); err == nil {
		return nil
	}
	return os.MkdirAll(root, 0o755)
}

// resolveFileTarget validates and resolves a path inside a managed volume.
// It returns the canonical volume root and the final canonical path.
func (a *Agent) resolveFileTarget(subdir, volume, rel string) (root string, full string, err error) {
	if subdir != "volumes" {
		return "", "", errors.New("unsupported storage area")
	}
	if volume == "" || strings.ContainsAny(volume, "/\\.") || len(volume) > 64 {
		return "", "", errors.New("invalid volume id")
	}
	volsRoot := filepath.Join(a.cfg.DataDir, "volumes")
	rootCandidate := filepath.Join(volsRoot, volume)
	rootReal, err := filepath.EvalSymlinks(rootCandidate)
	if err != nil {
		return "", "", errors.New("volume directory does not exist yet on this node (start the application once to create it)")
	}
	if rootReal != rootCandidate {
		return "", "", errors.New("volume directory is a symbolic link")
	}

	if strings.ContainsRune(rel, 0) || strings.Contains(rel, "\\") {
		return "", "", errors.New("invalid path")
	}
	clean := filepath.Clean("/" + strings.TrimSpace(rel))
	clean = strings.TrimPrefix(clean, "/")
	clean = strings.TrimPrefix(clean, string(filepath.Separator))
	if clean == "." || clean == "" {
		return rootReal, rootReal, nil
	}
	for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
		if seg == ".." {
			return "", "", errors.New("path traversal is not allowed")
		}
	}
	candidate := filepath.Join(rootReal, clean)
	if !isInside(rootReal, candidate) {
		return "", "", errors.New("path escapes the volume root")
	}
	// Resolve symlinks for existing paths and the nearest existing ancestor for new paths.
	if real, rerr := filepath.EvalSymlinks(candidate); rerr == nil {
		if !isInside(rootReal, real) {
			return "", "", errors.New("path resolves outside the volume root")
		}
		return rootReal, real, nil
	}
	ancestor := candidate
	var tail []string
	for {
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		tail = append([]string{filepath.Base(ancestor)}, tail...)
		ancestor = parent
		real, rerr := filepath.EvalSymlinks(ancestor)
		if rerr == nil {
			final := filepath.Join(append([]string{real}, tail...)...)
			if !isInside(rootReal, final) {
				return "", "", errors.New("path resolves outside the volume root")
			}
			return rootReal, final, nil
		}
	}
	return "", "", errors.New("path could not be resolved")
}

func isInside(root, target string) bool {
	return target == root || strings.HasPrefix(target, root+string(os.PathSeparator))
}

func relToRoot(root, full string) string {
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == "." {
		return "."
	}
	return filepath.ToSlash(rel)
}

func modeString(m os.FileMode) string {
	return fmt.Sprintf("%04o", uint32(m.Perm()))
}

// rpcFiles dispatches file manager operations.
func (a *Agent) rpcFiles(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	_ = ctx
	switch method {
	case protocol.MFilesList:
		return a.filesList(raw)
	case protocol.MFilesRead:
		return a.filesRead(raw)
	case protocol.MFilesWrite:
		return a.filesWrite(raw)
	case protocol.MFilesMkdir:
		return a.filesMkdir(raw)
	case protocol.MFilesRename:
		return a.filesRename(raw)
	case protocol.MFilesDelete:
		return a.filesDelete(raw)
	case protocol.MFilesChmod:
		return a.filesChmod(raw)
	case protocol.MFilesUsage:
		var req protocol.FileListRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, errors.New("invalid usage request")
		}
		root, full, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
		if err != nil {
			return nil, err
		}
		return map[string]any{"usage": computeDirUsage(root, full)}, nil
	}
	return nil, errors.New("unsupported file operation")
}

func (a *Agent) filesList(raw json.RawMessage) (any, error) {
	var req protocol.FileListRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid files.list request")
	}
	if req.Subdir == "volumes" {
		if err := a.ensureVolumeRoot(req.Volume); err != nil {
			return nil, err
		}
	}
	root, full, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, errors.New("directory does not exist")
		}
		return nil, errors.New("directory could not be read")
	}
	if !st.IsDir() {
		return nil, errors.New("path is not a directory")
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, errors.New("directory could not be read")
	}
	out := make([]protocol.FileEntry, 0, len(entries))
	for i, e := range entries {
		if i >= maxListEntries {
			break
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		fe := protocol.FileEntry{
			Name: e.Name(), Path: relToRoot(root, filepath.Join(full, e.Name())), IsDir: e.IsDir(),
			Size: info.Size(), Mode: modeString(info.Mode()), ModTime: info.ModTime().UTC(),
			IsSymlink: e.Type()&os.ModeSymlink != 0,
		}
		if fe.IsSymlink {
			fe.IsDir = false
		}
		if fe.Path == "." {
			fe.Path = e.Name()
		}
		out = append(out, fe)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	res := protocol.FileListResponse{Entries: out}
	if relToRoot(root, full) == "." {
		res.Usage = computeDirUsage(root, full)
	}
	return res, nil
}

func computeDirUsage(root, dir string) *protocol.DirUsage {
	key := dir
	fileUsageCache.Lock()
	if c, ok := fileUsageCache.m[key]; ok && time.Since(c.at) < 30*time.Second {
		fileUsageCache.Unlock()
		cp := *c.usage
		return &cp
	}
	fileUsageCache.Unlock()
	usage := &protocol.DirUsage{}
	deadline := time.Now().Add(3 * time.Second)
	var count int
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		count++
		if count > 50000 || time.Now().After(deadline) {
			return filepath.SkipAll
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				usage.TotalBytes += info.Size()
				usage.FileCount++
			}
		}
		return nil
	})
	fileUsageCache.Lock()
	if len(fileUsageCache.m) > 200 {
		fileUsageCache.m = map[string]cachedUsage{}
	}
	fileUsageCache.m[key] = cachedUsage{usage: usage, at: time.Now()}
	fileUsageCache.Unlock()
	cp := *usage
	return &cp
}

func (a *Agent) filesRead(raw json.RawMessage) (any, error) {
	var req protocol.FileReadRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid files.read request")
	}
	root, full, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
	if err != nil {
		return nil, err
	}
	if full == root {
		return nil, errors.New("path must reference a file")
	}
	lst, err := os.Lstat(full)
	if err != nil {
		return nil, errors.New("file does not exist")
	}
	if lst.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("symbolic links cannot be read")
	}
	if !lst.Mode().IsRegular() {
		return nil, errors.New("path is not a regular file")
	}
	limit := req.MaxBytes
	if limit <= 0 || limit > maxFileReadBytes {
		limit = maxFileReadBytes
	}
	if lst.Size() > limit {
		return nil, fmt.Errorf("file is too large to open in the editor (%d bytes, limit %d bytes)", lst.Size(), limit)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return nil, errors.New("file could not be read")
	}
	res := protocol.FileReadResponse{Path: relToRoot(root, full), Size: lst.Size(), Mode: modeString(lst.Mode())}
	if isTextData(data) {
		res.Content = string(data)
	} else {
		res.IsBinary = true
		res.Content = base64.StdEncoding.EncodeToString(data)
	}
	return res, nil
}

func isTextData(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	sample := b
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	for _, c := range sample {
		if c == 0 {
			return false
		}
	}
	return utf8.Valid(b)
}

func (a *Agent) filesWrite(raw json.RawMessage) (any, error) {
	var req protocol.FileWriteRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid files.write request")
	}
	if req.Subdir == "volumes" {
		if err := a.ensureVolumeRoot(req.Volume); err != nil {
			return nil, err
		}
	}
	root, full, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
	if err != nil {
		return nil, err
	}
	if full == root {
		return nil, errors.New("path must reference a file")
	}
	data, err := base64.StdEncoding.DecodeString(req.Content)
	if err != nil {
		return nil, errors.New("content must be base64 encoded")
	}
	if len(data) > maxFileWriteBytes {
		return nil, errors.New("file exceeds the maximum size of 32 MB")
	}
	if st, serr := os.Lstat(full); serr == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symbolic links cannot be overwritten")
		}
		if st.IsDir() {
			return nil, errors.New("path is a directory")
		}
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, errors.New("could not create parent directory")
	}
	// Re-verify after creating parents (defends against symlinked parent swaps).
	root2, full2, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
	if err != nil || root2 != root || full2 != full {
		return nil, errors.New("path changed unexpectedly")
	}
	mode := os.FileMode(0o644)
	if st, serr := os.Stat(full); serr == nil {
		mode = st.Mode().Perm()
	}
	if req.Append {
		f, oerr := os.OpenFile(full, os.O_CREATE|os.O_WRONLY|os.O_APPEND, mode)
		if oerr != nil {
			return nil, errors.New("file could not be opened for appending")
		}
		_, werr := f.Write(data)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			return nil, errors.New("file could not be written")
		}
		return map[string]any{"ok": true, "size": len(data)}, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".lowkey-write-*")
	if err != nil {
		return nil, errors.New("could not create temporary file")
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, errors.New("file could not be written")
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return nil, errors.New("file could not be written")
	}
	_ = os.Chmod(tmpName, mode)
	if err := os.Rename(tmpName, full); err != nil {
		_ = os.Remove(tmpName)
		return nil, errors.New("file could not be saved")
	}
	return map[string]any{"ok": true, "size": len(data)}, nil
}

func (a *Agent) filesMkdir(raw json.RawMessage) (any, error) {
	var req protocol.FileMkdirRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid files.mkdir request")
	}
	if req.Subdir == "volumes" {
		if err := a.ensureVolumeRoot(req.Volume); err != nil {
			return nil, err
		}
	}
	root, full, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
	if err != nil {
		return nil, err
	}
	if full == root {
		return map[string]any{"ok": true}, nil
	}
	if err := os.MkdirAll(full, 0o755); err != nil {
		return nil, errors.New("directory could not be created")
	}
	return map[string]any{"ok": true, "path": relToRoot(root, full)}, nil
}

func (a *Agent) filesRename(raw json.RawMessage) (any, error) {
	var req protocol.FileRenameRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid files.rename request")
	}
	root, from, err := a.resolveFileTarget(req.Subdir, req.Volume, req.From)
	if err != nil {
		return nil, err
	}
	_, to, err := a.resolveFileTarget(req.Subdir, req.Volume, req.To)
	if err != nil {
		return nil, err
	}
	if from == root || to == root {
		return nil, errors.New("the volume root cannot be renamed")
	}
	if st, serr := os.Lstat(from); serr != nil {
		return nil, errors.New("source path does not exist")
	} else if st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("symbolic links cannot be renamed")
	}
	if _, serr := os.Lstat(to); serr == nil {
		return nil, errors.New("destination already exists")
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return nil, errors.New("destination directory could not be created")
	}
	if err := os.Rename(from, to); err != nil {
		return nil, errors.New("rename failed")
	}
	return map[string]any{"ok": true, "path": relToRoot(root, to)}, nil
}

func (a *Agent) filesDelete(raw json.RawMessage) (any, error) {
	var req protocol.FileDeleteRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid files.delete request")
	}
	root, full, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
	if err != nil {
		return nil, err
	}
	if full == root {
		if !req.Recursive {
			return nil, errors.New("refusing to delete the volume root without recursive flag")
		}
		if err := clearDirContents(root); err != nil {
			return nil, errors.New("volume contents could not be cleared")
		}
		return map[string]any{"ok": true}, nil
	}
	st, lerr := os.Lstat(full)
	if lerr != nil {
		return nil, errors.New("path does not exist")
	}
	if st.IsDir() {
		if req.Recursive {
			if err := os.RemoveAll(full); err != nil {
				return nil, errors.New("directory could not be deleted")
			}
		} else {
			if err := os.Remove(full); err != nil {
				return nil, errors.New("directory is not empty (set recursive to delete it)")
			}
		}
		return map[string]any{"ok": true}, nil
	}
	if err := os.Remove(full); err != nil {
		return nil, errors.New("file could not be deleted")
	}
	return map[string]any{"ok": true}, nil
}

func (a *Agent) filesChmod(raw json.RawMessage) (any, error) {
	var req protocol.FileChmodRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.New("invalid files.chmod request")
	}
	root, full, err := a.resolveFileTarget(req.Subdir, req.Volume, req.Path)
	if err != nil {
		return nil, err
	}
	if full == root {
		return nil, errors.New("permissions of the volume root cannot be changed")
	}
	parsed, perr := strconv.ParseUint(req.Mode, 8, 32)
	if perr != nil || parsed > 0o777 {
		return nil, errors.New("mode must be an octal permission between 0000 and 0777")
	}
	st, lerr := os.Lstat(full)
	if lerr != nil {
		return nil, errors.New("path does not exist")
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("symbolic links cannot be chmod'ed")
	}
	if err := os.Chmod(full, os.FileMode(parsed)); err != nil {
		return nil, errors.New("permissions could not be changed")
	}
	return map[string]any{"ok": true, "mode": modeString(os.FileMode(parsed))}, nil
}
