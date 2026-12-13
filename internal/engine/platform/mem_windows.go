//go:build windows

package platform

import (
	"fmt"

	"golang.org/x/sys/windows"
)

var (
	procSetProcessWorkingSetSize = modKernel32.NewProc("SetProcessWorkingSetSize")
	procEmptyWorkingSet          = modPsapi.NewProc("EmptyWorkingSet")
)

// TrimProcessWorkingSet asks Windows to aggressively trim the current process's working set by
// invoking BOTH kernel32!SetProcessWorkingSetSize(GetCurrentProcess(), -1, -1) AND
// psapi!EmptyWorkingSet so standby/clean pages are actually reclaimed (v0.1.5 Low-Memory Mode).
func TrimProcessWorkingSet() error {
	h := windows.CurrentProcess()
	negOne := ^uintptr(0)
	r1, _, err1 := procSetProcessWorkingSetSize.Call(uintptr(h), negOne, negOne)
	r2, _, err2 := procEmptyWorkingSet.Call(uintptr(h))
	if r1 != 0 || r2 != 0 {
		return nil
	}
	if err1 != nil && err1 != windows.ERROR_SUCCESS {
		return fmt.Errorf("SetProcessWorkingSetSize: %w (EmptyWorkingSet: %v)", err1, err2)
	}
	if err2 != nil && err2 != windows.ERROR_SUCCESS {
		return fmt.Errorf("EmptyWorkingSet: %w", err2)
	}
	return nil
}
