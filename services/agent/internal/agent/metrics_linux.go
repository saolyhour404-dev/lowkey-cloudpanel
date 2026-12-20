//go:build linux

package agent

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// MetricsCollector samples Linux host metrics from /proc and statfs.
type MetricsCollector struct {
	mu        sync.Mutex
	prevTotal uint64
	prevIdle  uint64
	prevRx    int64
	prevTx    int64
	dataDir   string
	firstNet  bool
}

func NewMetricsCollector(dataDir string) *MetricsCollector {
	return &MetricsCollector{dataDir: dataDir}
}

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

func (m *MetricsCollector) Collect() SystemMetrics {
	var out SystemMetrics
	m.mu.Lock()
	defer m.mu.Unlock()

	// CPU from /proc/stat (cumulative since boot).
	if f, err := os.Open("/proc/stat"); err == nil {
		sc := bufio.NewScanner(f)
		if sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) >= 5 && fields[0] == "cpu" {
				var total, idle uint64
				for i, v := range fields[1:] {
					n, _ := strconv.ParseUint(v, 10, 64)
					total += n
					if i == 3 || i == 4 { // idle + iowait
						idle += n
					}
				}
				if m.prevTotal > 0 && total > m.prevTotal {
					dTotal := total - m.prevTotal
					dIdle := uint64(0)
					if idle > m.prevIdle {
						dIdle = idle - m.prevIdle
					}
					out.CPUPercent = (1 - float64(dIdle)/float64(dTotal)) * 100
					if out.CPUPercent < 0 {
						out.CPUPercent = 0
					}
				}
				m.prevTotal, m.prevIdle = total, idle
			}
		}
		_ = f.Close()
	}
	// Fallback for the very first sample: load-based estimate.
	if out.CPUPercent == 0 {
		if b, err := os.ReadFile("/proc/loadavg"); err == nil {
			fields := strings.Fields(string(b))
			if len(fields) > 0 {
				if l1, err := strconv.ParseFloat(fields[0], 64); err == nil {
					out.Load1 = l1
					if m.prevTotal == 0 || true {
						pct := l1 / float64(runtime.NumCPU()) * 100
						if pct > 100 {
							pct = 100
						}
						// Only use load as a fallback when no delta is available yet.
						if out.CPUPercent == 0 {
							out.CPUPercent = pct
						}
					}
				}
			}
		}
	}

	// Memory from /proc/meminfo.
	if f, err := os.Open("/proc/meminfo"); err == nil {
		sc := bufio.NewScanner(f)
		var totalKB, availKB int64
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "MemTotal:"):
				totalKB = parseMeminfoKB(line)
			case strings.HasPrefix(line, "MemAvailable:"):
				availKB = parseMeminfoKB(line)
			}
		}
		_ = f.Close()
		out.MemTotalMB = totalKB / 1024
		used := totalKB - availKB
		if used < 0 {
			used = 0
		}
		out.MemUsedMB = used / 1024
	}

	// Disk usage for the data directory (or /).
	target := m.dataDir
	if target == "" {
		target = "/"
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(target, &st); err == nil {
		bsize := uint64(st.Bsize)
		total := st.Blocks * bsize
		free := st.Bfree * bsize
		out.DiskTotalMB = int64(total / (1024 * 1024))
		if total >= free {
			out.DiskUsedMB = int64((total - free) / (1024 * 1024))
		}
	}

	// Network totals from /proc/net/dev.
	if f, err := os.Open("/proc/net/dev"); err == nil {
		sc := bufio.NewScanner(f)
		var rx, tx int64
		for sc.Scan() {
			line := sc.Text()
			i := strings.Index(line, ":")
			if i < 0 {
				continue
			}
			name := strings.TrimSpace(line[:i])
			if name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") {
				continue
			}
			fields := strings.Fields(line[i+1:])
			if len(fields) >= 9 {
				r, _ := strconv.ParseInt(fields[0], 10, 64)
				t, _ := strconv.ParseInt(fields[8], 10, 64)
				rx += r
				tx += t
			}
		}
		_ = f.Close()
		out.NetRxBytes, out.NetTxBytes = rx, tx
	}

	// Load average.
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(b))
		if len(fields) >= 3 {
			out.Load1, _ = strconv.ParseFloat(fields[0], 64)
			out.Load5, _ = strconv.ParseFloat(fields[1], 64)
			out.Load15, _ = strconv.ParseFloat(fields[2], 64)
		}
	}

	// Uptime.
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(b))
		if len(fields) > 0 {
			if up, err := strconv.ParseFloat(fields[0], 64); err == nil {
				out.UptimeSeconds = int64(up)
			}
		}
	}
	return out
}

func parseMeminfoKB(line string) int64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	n, _ := strconv.ParseInt(fields[1], 10, 64)
	return n
}

func osReleasePrettyName() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		}
	}
	return runtime.GOOS
}

func kernelVersion() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
