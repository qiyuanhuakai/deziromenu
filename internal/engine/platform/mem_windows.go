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

// TrimProcessWorkingSet targets only this process. The two APIs perform
// the same operation. Never fault pages back in just to evict them twice.
func TrimProcessWorkingSet() error {
	h := windows.CurrentProcess()
	negOne := ^uintptr(0)
	if ok, _, err := procSetProcessWorkingSetSize.Call(uintptr(h), negOne, negOne); ok == 0 {
		if fallback, _, second := procEmptyWorkingSet.Call(uintptr(h)); fallback == 0 {
			return fmt.Errorf("SetProcessWorkingSetSize: %v (EmptyWorkingSet: %w)", err, second)
		}
	}
	return nil
}
