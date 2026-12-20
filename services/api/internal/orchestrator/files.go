package orchestrator

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// resolveVolume loads a managed application volume and its node, verifying connectivity.
func (o *Orchestrator) resolveVolume(ctx context.Context, volumeID string) (*store.StorageVolume, string, error) {
	vol, err := o.st.VolumeByID(ctx, volumeID)
	if err != nil {
		return nil, "", errors.New("volume not found")
	}
	if vol.NodeID == nil {
		return nil, "", errors.New("volume is not attached to a node")
	}
	if !o.gw.IsConnected(*vol.NodeID) {
		return nil, "", errors.New("volume node is offline")
	}
	return vol, *vol.NodeID, nil
}

func cleanVolumeRelPath(p string) (string, error) {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if strings.ContainsRune(p, 0) {
		return "", errors.New("invalid path")
	}
	if strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
		return "", errors.New("path must be relative to the volume root")
	}
	cleaned := path.Clean("/" + p)
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" {
		cleaned = "."
	}
	return cleaned, nil
}

// ListFiles lists a directory inside a volume.
func (o *Orchestrator) ListFiles(ctx context.Context, volumeID, dir string, requestedBy *string) (*protocol.FileListResponse, error) {
	vol, nodeID, err := o.resolveVolume(ctx, volumeID)
	if err != nil {
		return nil, err
	}
	p, err := cleanVolumeRelPath(dir)
	if err != nil {
		return nil, err
	}
	raw, err := o.callAgent(ctx, nodeID, protocol.MFilesList, protocol.FileListRequest{Subdir: "volumes", Volume: vol.ID, Path: p}, 30*time.Second, requestedBy)
	if err != nil {
		return nil, AgentError(err)
	}
	var res protocol.FileListResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, errors.New("invalid files.list result")
	}
	return &res, nil
}

// ReadFile reads a file from a volume (base64 content, capped by the agent).
func (o *Orchestrator) ReadFile(ctx context.Context, volumeID, filePath string, requestedBy *string) (*protocol.FileReadResponse, error) {
	vol, nodeID, err := o.resolveVolume(ctx, volumeID)
	if err != nil {
		return nil, err
	}
	p, err := cleanVolumeRelPath(filePath)
	if err != nil {
		return nil, err
	}
	if p == "." {
		return nil, errors.New("path must reference a file")
	}
	raw, err := o.callAgent(ctx, nodeID, protocol.MFilesRead, protocol.FileReadRequest{Subdir: "volumes", Volume: vol.ID, Path: p, MaxBytes: o.cfg.MaxFileTransferMB << 20}, 60*time.Second, requestedBy)
	if err != nil {
		return nil, AgentError(err)
	}
	var res protocol.FileReadResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, errors.New("invalid files.read result")
	}
	return &res, nil
}

// WriteFile writes base64 content to a file in a volume.
func (o *Orchestrator) WriteFile(ctx context.Context, volumeID, filePath, contentB64 string, appendMode bool, requestedBy *string) error {
	vol, nodeID, err := o.resolveVolume(ctx, volumeID)
	if err != nil {
		return err
	}
	p, err := cleanVolumeRelPath(filePath)
	if err != nil {
		return err
	}
	if p == "." {
		return errors.New("path must reference a file")
	}
	decoded, err := base64.StdEncoding.DecodeString(contentB64)
	if err != nil {
		return errors.New("content must be base64 encoded")
	}
	if int64(len(decoded)) > o.cfg.MaxFileTransferMB<<20 {
		return errors.New("file exceeds the maximum transfer size")
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MFilesWrite, protocol.FileWriteRequest{Subdir: "volumes", Volume: vol.ID, Path: p, Content: contentB64, Append: appendMode}, 60*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}

// Mkdir creates a directory in a volume.
func (o *Orchestrator) Mkdir(ctx context.Context, volumeID, dir string, requestedBy *string) error {
	vol, nodeID, err := o.resolveVolume(ctx, volumeID)
	if err != nil {
		return err
	}
	p, err := cleanVolumeRelPath(dir)
	if err != nil {
		return err
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MFilesMkdir, protocol.FileMkdirRequest{Subdir: "volumes", Volume: vol.ID, Path: p}, 30*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}

// RenameFile renames or moves a path inside a volume.
func (o *Orchestrator) RenameFile(ctx context.Context, volumeID, from, to string, requestedBy *string) error {
	vol, nodeID, err := o.resolveVolume(ctx, volumeID)
	if err != nil {
		return err
	}
	f, err := cleanVolumeRelPath(from)
	if err != nil {
		return err
	}
	t, err := cleanVolumeRelPath(to)
	if err != nil {
		return err
	}
	if f == "." || t == "." {
		return errors.New("cannot rename the volume root")
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MFilesRename, protocol.FileRenameRequest{Subdir: "volumes", Volume: vol.ID, From: f, To: t}, 30*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}

// DeletePath removes a file or directory inside a volume.
func (o *Orchestrator) DeletePath(ctx context.Context, volumeID, target string, recursive bool, requestedBy *string) error {
	vol, nodeID, err := o.resolveVolume(ctx, volumeID)
	if err != nil {
		return err
	}
	p, err := cleanVolumeRelPath(target)
	if err != nil {
		return err
	}
	if p == "." && !recursive {
		return errors.New("refusing to delete the volume root without recursive flag")
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MFilesDelete, protocol.FileDeleteRequest{Subdir: "volumes", Volume: vol.ID, Path: p, Recursive: recursive}, 60*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}

// Chmod changes file permissions inside a volume.
func (o *Orchestrator) Chmod(ctx context.Context, volumeID, target, mode string, requestedBy *string) error {
	vol, nodeID, err := o.resolveVolume(ctx, volumeID)
	if err != nil {
		return err
	}
	p, err := cleanVolumeRelPath(target)
	if err != nil {
		return err
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MFilesChmod, protocol.FileChmodRequest{Subdir: "volumes", Volume: vol.ID, Path: p, Mode: mode}, 30*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}
