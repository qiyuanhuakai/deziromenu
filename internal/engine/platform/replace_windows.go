package platform

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

func installationDir(exe string) string {
	dir := filepath.Dir(exe)
	if full, e := filepath.EvalSymlinks(dir); e == nil {
		dir = full
	}
	return strings.ToLower(dir)
}

func replacementEvent(exe string) *uint16 {
	key := sha256.Sum256([]byte(installationDir(exe)))
	p, _ := windows.UTF16PtrFromString(fmt.Sprintf("Local\\DeziroMenu-Replace-%x", key[:16]))
	return p
}
func watchInstallation(exe string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	sa, e := buildOwnerOnlySecurityAttributes()
	if e != nil {
		return ctx, cancel
	}
	replacement, e := windows.CreateEvent(sa, 1, 0, replacementEvent(exe))
	if replacement == 0 || e != nil && !errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
		return ctx, cancel
	}
	stop, e := windows.CreateEvent(nil, 1, 0, nil)
	if e != nil {
		windows.CloseHandle(replacement)
		return ctx, cancel
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		i, e := windows.WaitForMultipleObjects([]windows.Handle{replacement, stop}, false, windows.INFINITE)
		if e == nil && i == windows.WAIT_OBJECT_0 {
			cancel()
		}
	}()
	return ctx, sync.OnceFunc(func() {
		cancel()
		_ = windows.SetEvent(stop)
		<-done
		_ = windows.CloseHandle(stop)
		_ = windows.CloseHandle(replacement)
	})
}

// An installer invokes the old launcher. Signal only this session and
// directory, including when there is no running primary menu instance.
func NotifyReplacement(target string) {
	exe, e := os.Executable()
	if e != nil || !sameInstallationImage(target, exe) {
		return
	}
	signalReplacement(exe)
}
func sameInstallationImage(target, exe string) bool {
	return filepath.IsAbs(target) && strings.EqualFold(filepath.Base(target), filepath.Base(exe)) &&
		installationDir(target) == installationDir(exe)
}

func signalReplacement(exe string) {
	h, e := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, replacementEvent(exe))
	if e == nil {
		_ = windows.SetEvent(h)
		_ = windows.CloseHandle(h)
	}
}
