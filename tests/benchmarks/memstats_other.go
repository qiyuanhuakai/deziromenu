//go:build !windows

package benchmarks

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// ProcessMetrics holds OS-level and Go-runtime resource telemetry per Spec §15.1.
type ProcessMetrics struct {
	PID             int     `json:"pid"`
	PrivateBytes    uint64  `json:"private_bytes"`
	WorkingSetBytes uint64  `json:"working_set_bytes"`
	PeakWorkingSet  uint64  `json:"peak_working_set_bytes"`
	HandleCount     uint32  `json:"handle_count"`
	GoHeapAlloc     uint64  `json:"go_heap_alloc_bytes,omitempty"`
	GoHeapInuse     uint64  `json:"go_heap_inuse_bytes,omitempty"`
	GoSys           uint64  `json:"go_sys_bytes,omitempty"`
	NumGoroutine    int     `json:"num_goroutine,omitempty"`
	Platform        string  `json:"platform"`
	PrivateMiB      float64 `json:"private_mib"`
	WorkingSetMiB   float64 `json:"working_set_mib"`
}

func SampleCurrentProcess() (ProcessMetrics, error) {
	m, err := SampleProcess(os.Getpid())
	if err != nil {
		return m, err
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	m.GoHeapAlloc = ms.HeapAlloc
	m.GoHeapInuse = ms.HeapInuse
	m.GoSys = ms.Sys
	m.NumGoroutine = runtime.NumGoroutine()
	return m, nil
}

func SampleProcess(pid int) (ProcessMetrics, error) {
	m := ProcessMetrics{
		PID:      pid,
		Platform: runtime.GOOS + "/" + runtime.GOARCH,
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	if err == nil {
		var privDirty, privClean, pss, rss uint64
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			val, _ := strconv.ParseUint(fields[1], 10, 64)
			val *= 1024
			switch fields[0] {
			case "Private_Dirty:":
				privDirty = val
			case "Private_Clean:":
				privClean = val
			case "Pss:":
				pss = val
			case "Rss:":
				rss = val
			}
		}
		m.PrivateBytes = privDirty + privClean
		if pss > 0 {
			m.WorkingSetBytes = pss
		} else {
			m.WorkingSetBytes = rss
		}
		m.PrivateMiB = float64(m.PrivateBytes) / (1024 * 1024)
		m.WorkingSetMiB = float64(m.WorkingSetBytes) / (1024 * 1024)
	}
	if fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid)); err == nil {
		m.HandleCount = uint32(len(fds))
	}
	return m, nil
}

func SampleProcessGroup(pids []int) (ProcessMetrics, []ProcessMetrics) {
	var total ProcessMetrics
	total.Platform = runtime.GOOS + "/" + runtime.GOARCH
	var perProc []ProcessMetrics
	for _, pid := range pids {
		if pid <= 0 {
			continue
		}
		m, err := SampleProcess(pid)
		if err != nil {
			continue
		}
		perProc = append(perProc, m)
		total.PrivateBytes += m.PrivateBytes
		total.WorkingSetBytes += m.WorkingSetBytes
		total.PeakWorkingSet += m.PeakWorkingSet
		total.HandleCount += m.HandleCount
	}
	total.PrivateMiB = float64(total.PrivateBytes) / (1024 * 1024)
	total.WorkingSetMiB = float64(total.WorkingSetBytes) / (1024 * 1024)
	return total, perProc
}
