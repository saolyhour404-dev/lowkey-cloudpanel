package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/lowkey-cloudpanel/lowkey/pkg/protocol"
	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// PlacementRequest describes the resources a workload needs.
type PlacementRequest struct {
	ApplicationID  string
	ManualNodeID   string
	NodeSelector   json.RawMessage
	Location       string
	RequireCompose bool
	RequireBuild   bool
	NeedImagePull  bool
	CPUs           float64
	MemoryMB       int64
	DiskMB         int64
}

// NodeScore is a scored scheduling candidate.
type NodeScore struct {
	Node       store.Node
	Score      float64
	FreeCPU    float64
	FreeMemMB  float64
	FreeDiskMB float64
	Reason     string
}

// SelectNode picks a node for a workload. Manual selection is honoured when the
// node is usable; otherwise the highest-scoring candidate is returned.
func (o *Orchestrator) SelectNode(ctx context.Context, req PlacementRequest) (*store.Node, error) {
	nodes, err := o.st.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	connected := o.gw.ConnectedNodes()

	// Manual node selection bypasses scoring but still validates usability.
	if req.ManualNodeID != "" {
		for i := range nodes {
			n := &nodes[i]
			if n.ID != req.ManualNodeID {
				continue
			}
			if n.Status == "disabled" {
				return nil, errors.New("selected node is disabled")
			}
			if !connected[n.ID] {
				return nil, fmt.Errorf("selected node %q is offline", n.Name)
			}
			if n.MaintenanceMode {
				return nil, fmt.Errorf("selected node %q is in maintenance mode", n.Name)
			}
			return n, nil
		}
		return nil, errors.New("selected node not found")
	}

	selector := map[string]string{}
	if len(req.NodeSelector) > 0 {
		_ = json.Unmarshal(req.NodeSelector, &selector)
	}

	var candidates []NodeScore
	var reasons []string
	for i := range nodes {
		n := nodes[i]
		if !connected[n.ID] || n.Status == "disabled" || n.Status == "pending" {
			continue
		}
		if n.MaintenanceMode || n.Drain || !n.Schedulable {
			continue
		}
		if req.Location != "" && !strings.EqualFold(n.Location, req.Location) {
			continue
		}
		if !labelsMatch(n.Labels, selector) {
			continue
		}
		if !capabilitiesMatch(n.Capabilities, req) {
			reasons = append(reasons, fmt.Sprintf("%s: missing required runtime capability", n.Name))
			continue
		}
		score, freeCPU, freeMem, freeDisk, err := o.scoreNode(ctx, &n, req)
		if err != nil {
			reasons = append(reasons, fmt.Sprintf("%s: %v", n.Name, err))
			continue
		}
		candidates = append(candidates, NodeScore{Node: n, Score: score, FreeCPU: freeCPU, FreeMemMB: freeMem, FreeDiskMB: freeDisk})
	}
	if len(candidates) == 0 {
		if len(reasons) > 0 {
			return nil, fmt.Errorf("no schedulable node available (%s)", strings.Join(reasons, "; "))
		}
		return nil, errors.New("no schedulable node available: add or enable an online worker node")
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Score > candidates[j].Score })
	return &candidates[0].Node, nil
}

// PreviewScores returns scored candidates for the scheduler inspector.
func (o *Orchestrator) PreviewScores(ctx context.Context, req PlacementRequest) ([]NodeScore, error) {
	nodes, err := o.st.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	connected := o.gw.ConnectedNodes()
	var out []NodeScore
	for i := range nodes {
		n := nodes[i]
		ns := NodeScore{Node: n}
		if !connected[n.ID] {
			ns.Reason = "offline"
			out = append(out, ns)
			continue
		}
		if n.Status == "disabled" || n.MaintenanceMode || n.Drain || !n.Schedulable {
			ns.Reason = "not schedulable"
			out = append(out, ns)
			continue
		}
		score, fc, fm, fd, err := o.scoreNode(ctx, &n, req)
		if err != nil {
			ns.Reason = err.Error()
		} else {
			ns.Score, ns.FreeCPU, ns.FreeMemMB, ns.FreeDiskMB = score, fc, fm, fd
		}
		out = append(out, ns)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out, nil
}

func labelsMatch(labelsRaw json.RawMessage, selector map[string]string) bool {
	if len(selector) == 0 {
		return true
	}
	labels := map[string]any{}
	_ = json.Unmarshal(labelsRaw, &labels)
	for k, want := range selector {
		got, ok := labels[k]
		if !ok {
			return false
		}
		if fmt.Sprint(got) != want {
			return false
		}
	}
	return true
}

func capabilitiesMatch(capsRaw json.RawMessage, req PlacementRequest) bool {
	if len(capsRaw) == 0 || string(capsRaw) == "{}" {
		return true // unknown capabilities: do not exclude
	}
	caps := map[string]bool{}
	if err := json.Unmarshal(capsRaw, &caps); err != nil {
		return true
	}
	if len(caps) == 0 {
		return true
	}
	need := func(key, label string) bool {
		if v, ok := caps[key]; ok && !v {
			return false
		}
		_ = label
		return true
	}
	if !need("docker", "docker") {
		return false
	}
	if req.RequireBuild && !need("buildx", "buildx") {
		return false
	}
	if req.RequireCompose && !need("compose", "compose") {
		return false
	}
	return true
}

// scoreNode computes free capacity and a 0-100 score. Reservations come from
// deployed workloads; used disk comes from the latest metrics sample.
func (o *Orchestrator) scoreNode(ctx context.Context, n *store.Node, req PlacementRequest) (score, freeCPU, freeMem, freeDisk float64, err error) {
	totalCPU := 0.0
	if n.CPUCores != nil {
		totalCPU = float64(*n.CPUCores)
	}
	totalMem := 0.0
	if n.TotalMemoryMB != nil {
		totalMem = float64(*n.TotalMemoryMB)
	}
	totalDisk := 0.0
	if n.TotalDiskMB != nil {
		totalDisk = float64(*n.TotalDiskMB)
	}

	var allocCPU, allocMem float64
	var appCount int
	// Applications (replicas * limits) with a deployment or explicit node placement.
	rows, qerr := o.st.Pool.Query(ctx, `
		SELECT COALESCE(a.node_id::text, ''), a.replicas, a.cpu_limit, a.memory_limit_mb
		FROM applications a
		WHERE a.deleted_at IS NULL AND a.node_id IS NOT NULL AND (a.current_image IS NOT NULL OR a.status IN ('running','stopped','deploying'))`)
	if qerr == nil {
		for rows.Next() {
			var nodeID string
			var replicas int
			var cpu float64
			var mem int
			if rows.Scan(&nodeID, &replicas, &cpu, &mem) == nil && nodeID == n.ID {
				allocCPU += float64(replicas) * cpu
				allocMem += float64(replicas) * float64(mem)
				appCount++
			}
		}
		rows.Close()
	}
	// Workers.
	wrows, qerr := o.st.Pool.Query(ctx, `
		SELECT a.node_id::text, w.replicas, w.cpu_limit, w.memory_limit_mb
		FROM workers w JOIN applications a ON a.id = w.application_id
		WHERE w.deleted_at IS NULL AND a.deleted_at IS NULL AND a.node_id = $1 AND w.status IN ('running','stopped','deploying')`, n.ID)
	if qerr == nil {
		for wrows.Next() {
			var nodeID string
			var replicas int
			var cpu float64
			var mem int
			if wrows.Scan(&nodeID, &replicas, &cpu, &mem) == nil {
				allocCPU += float64(replicas) * cpu
				allocMem += float64(replicas) * float64(mem)
			}
		}
		wrows.Close()
	}
	// Databases.
	var dbCPU, dbMem, dbDisk float64
	_ = o.st.Pool.QueryRow(ctx, `
		SELECT COALESCE(sum(cpu_limit),0)::float8, COALESCE(sum(memory_limit_mb),0)::float8, COALESCE(sum(storage_mb),0)::float8
		FROM databases WHERE node_id = $1 AND deleted_at IS NULL AND status <> 'deleted'`, n.ID).Scan(&dbCPU, &dbMem, &dbDisk)
	allocCPU += dbCPU
	allocMem += dbMem

	// Latest used disk from metrics.
	usedDisk := 0.0
	if m, merr := o.st.LatestNodeMetric(ctx, n.ID); merr == nil && m != nil {
		usedDisk = float64(m.DiskUsedMB)
	}
	if totalDisk == 0 {
		totalDisk = usedDisk + dbDisk + 10240
	}
	if totalCPU == 0 || totalMem == 0 {
		// Node has not reported capacity yet; allow with a low score.
		if req.CPUs > 0 || req.MemoryMB > 0 {
			return 1, 0, 0, 0, nil
		}
	}
	freeCPU = totalCPU - allocCPU
	freeMem = totalMem - allocMem
	freeDisk = totalDisk - usedDisk - dbDisk

	if totalCPU > 0 && freeCPU < req.CPUs {
		return 0, freeCPU, freeMem, freeDisk, fmt.Errorf("insufficient CPU (%.2f free, %.2f requested)", freeCPU, req.CPUs)
	}
	if totalMem > 0 && freeMem < float64(req.MemoryMB) {
		return 0, freeCPU, freeMem, freeDisk, fmt.Errorf("insufficient memory (%.0f MB free, %d MB requested)", freeMem, req.MemoryMB)
	}
	if req.DiskMB > 0 && freeDisk < float64(req.DiskMB) {
		return 0, freeCPU, freeMem, freeDisk, fmt.Errorf("insufficient disk (%.0f MB free, %d MB requested)", freeDisk, req.DiskMB)
	}

	cpuRatio, memRatio, diskRatio := 0.5, 0.5, 0.5
	if totalCPU > 0 {
		cpuRatio = clamp01(freeCPU / totalCPU)
	}
	if totalMem > 0 {
		memRatio = clamp01(freeMem / totalMem)
	}
	if totalDisk > 0 {
		diskRatio = clamp01(freeDisk / totalDisk)
	}
	spread := clamp01(1 - float64(appCount)/20)
	score = 40*cpuRatio + 40*memRatio + 10*diskRatio + 10*spread
	return score, freeCPU, freeMem, freeDisk, nil
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// CapabilitiesJSON builds a capability map for tests/tools.
func CapabilitiesJSON(caps map[string]bool) json.RawMessage {
	b, _ := json.Marshal(caps)
	return b
}

var _ = protocol.MPing
