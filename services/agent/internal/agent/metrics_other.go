//go:build !linux

package agent

import "runtime"

// MetricsCollector is a stub on non-Linux platforms (the agent runs on Linux nodes).
type MetricsCollector struct{}

func NewMetricsCollector(string) *MetricsCollector { return &MetricsCollector{} }

type SystemMetrics struct {
	CPUPercent    float64
	MemUsedMB     int64
	MemTotalMB    int64
	DiskUsedMB    int64
	DiskTotalMB   int64
	NetRxBytes    int64
	NetTxBytes    int64
	Load1         float64
	Load5         float64
	Load15        float64
	UptimeSeconds int64
}

func (m *MetricsCollector) Collect() SystemMetrics { return SystemMetrics{} }

func osReleasePrettyName() string { return runtime.GOOS }

func kernelVersion() string { return "" }
