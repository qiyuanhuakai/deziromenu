//go:build windows

package benchmarks

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	modPsapi    = syscall.NewLazyDLL("psapi.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetProcessMemoryInfo  = modPsapi.NewProc("GetProcessMemoryInfo")
	procGetProcessHandleCount = modKernel32.NewProc("GetProcessHandleCount")
)

type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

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

const (
	processQueryLimitedInformation = 0x1000
	processVMRead                  = 0x0010
)

// SampleCurrentProcess returns OS + Go metrics for the current process.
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

// SampleProcess returns Windows Private Bytes, Working Set, Peak Working Set, and Handle Count for pid.
func SampleProcess(pid int) (ProcessMetrics, error) {
	m := ProcessMetrics{
		PID:      pid,
		Platform: "windows/" + runtime.GOARCH,
	}
	var h syscall.Handle
	var closeHandle bool
	if pid == os.Getpid() {
		ch, err := syscall.GetCurrentProcess()
		if err != nil {
			return m, err
		}
		h = ch
	} else {
		oh, err := syscall.OpenProcess(processQueryLimitedInformation|processVMRead, false, uint32(pid))
		if err != nil {
			return m, fmt.Errorf("OpenProcess(%d): %w", pid, err)
		}
		h = oh
		closeHandle = true
	}
	if closeHandle {
		defer syscall.CloseHandle(h)
	}

	var counters processMemoryCountersEx
	counters.CB = uint32(unsafe.Sizeof(counters))
	r1, _, e1 := procGetProcessMemoryInfo.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&counters)),
		uintptr(counters.CB),
	)
	if r1 == 0 {
		return m, fmt.Errorf("GetProcessMemoryInfo(%d): %w", pid, e1)
	}
	m.PrivateBytes = uint64(counters.PrivateUsage)
	m.WorkingSetBytes = uint64(counters.WorkingSetSize)
	m.PeakWorkingSet = uint64(counters.PeakWorkingSetSize)
	m.PrivateMiB = float64(m.PrivateBytes) / (1024 * 1024)
	m.WorkingSetMiB = float64(m.WorkingSetBytes) / (1024 * 1024)

	var handles uint32
	r2, _, _ := procGetProcessHandleCount.Call(uintptr(h), uintptr(unsafe.Pointer(&handles)))
	if r2 != 0 {
		m.HandleCount = handles
	}
	return m, nil
}

// SampleProcessGroup sums OS memory and handle counts across all PIDs in the product process set.
func SampleProcessGroup(pids []int) (ProcessMetrics, []ProcessMetrics) {
	var total ProcessMetrics
	total.Platform = "windows/" + runtime.GOARCH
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
