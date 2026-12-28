package orchestrator

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
)

// resolveAppContainer returns the node and the first container of a deployed
// application. Project file edits target the running container (first replica)
// and are therefore live but not persisted across deployments.
func (o *Orchestrator) resolveAppContainer(ctx context.Context, appID string) (nodeID, container string, err error) {
	app, err := o.st.ApplicationByID(ctx, appID)
	if err != nil {
		return "", "", errors.New("application not found")
	}
	if app.NodeID == nil || *app.NodeID == "" {
		return "", "", errors.New("application has not been deployed to a node yet")
	}
	if !o.gw.IsConnected(*app.NodeID) {
		return "", "", errors.New("application node is offline")
	}
	reps, err := o.st.ListReplicas(ctx, app.ID)
	if err != nil {
		return "", "", errors.New("could not load application replicas")
	}
	for _, r := range reps {
		if r.ContainerName != "" {
			container = r.ContainerName
			break
		}
	}
	if container == "" {
		return "", "", errors.New("application has no running containers; deploy it first")
	}
	return *app.NodeID, container, nil
}

// AppFileList lists a project directory inside the application container.
func (o *Orchestrator) AppFileList(ctx context.Context, appID, dir string, requestedBy *string) (*protocol.AppFileListResponse, error) {
	nodeID, container, err := o.resolveAppContainer(ctx, appID)
	if err != nil {
		return nil, err
	}
	raw, err := o.callAgent(ctx, nodeID, protocol.MAppFilesList, protocol.AppFileListRequest{Container: container, Path: dir}, 30*time.Second, requestedBy)
	if err != nil {
		return nil, AgentError(err)
	}
	var res protocol.AppFileListResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, errors.New("invalid appfiles.list result")
	}
	return &res, nil
}

// AppFileRead reads a project file from the application container.
func (o *Orchestrator) AppFileRead(ctx context.Context, appID, filePath string, requestedBy *string) (*protocol.FileReadResponse, error) {
	nodeID, container, err := o.resolveAppContainer(ctx, appID)
	if err != nil {
		return nil, err
	}
	raw, err := o.callAgent(ctx, nodeID, protocol.MAppFilesRead, protocol.AppFileReadRequest{
		Container: container, Path: filePath, MaxBytes: int64(o.cfg.MaxFileTransferMB) << 20,
	}, 60*time.Second, requestedBy)
	if err != nil {
		return nil, AgentError(err)
	}
	var res protocol.FileReadResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, errors.New("invalid appfiles.read result")
	}
	return &res, nil
}

// AppFileWrite writes base64 content to a project file in the application container.
func (o *Orchestrator) AppFileWrite(ctx context.Context, appID, filePath, contentB64 string, requestedBy *string) error {
	nodeID, container, err := o.resolveAppContainer(ctx, appID)
	if err != nil {
		return err
	}
	decoded, err := base64.StdEncoding.DecodeString(contentB64)
	if err != nil {
		return errors.New("content must be base64 encoded")
	}
	if int64(len(decoded)) > int64(o.cfg.MaxFileTransferMB)<<20 {
		return errors.New("file exceeds the maximum transfer size")
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MAppFilesWrite, protocol.AppFileWriteRequest{
		Container: container, Path: filePath, Content: contentB64,
	}, 60*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}

// AppFileMkdir creates a project directory in the application container.
func (o *Orchestrator) AppFileMkdir(ctx context.Context, appID, dir string, requestedBy *string) error {
	nodeID, container, err := o.resolveAppContainer(ctx, appID)
	if err != nil {
		return err
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MAppFilesMkdir, protocol.AppFileMkdirRequest{Container: container, Path: dir}, 30*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}

// AppFileRename renames or moves a project path inside the application container.
func (o *Orchestrator) AppFileRename(ctx context.Context, appID, from, to string, requestedBy *string) error {
	nodeID, container, err := o.resolveAppContainer(ctx, appID)
	if err != nil {
		return err
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MAppFilesRename, protocol.AppFileRenameRequest{Container: container, From: from, To: to}, 30*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}

// AppFileDelete removes a project file or directory from the application container.
func (o *Orchestrator) AppFileDelete(ctx context.Context, appID, target string, recursive bool, requestedBy *string) error {
	nodeID, container, err := o.resolveAppContainer(ctx, appID)
	if err != nil {
		return err
	}
	_, err = o.callAgent(ctx, nodeID, protocol.MAppFilesDelete, protocol.AppFileDeleteRequest{Container: container, Path: target, Recursive: recursive}, 60*time.Second, requestedBy)
	if err != nil {
		return AgentError(err)
	}
	return nil
}
