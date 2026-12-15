package platform

import (
	"context"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Package managers replace directory entries. Watch the executable's
// directory for replacement or removal, never the user's data trees.
func NotifyReplacement(string) {}
func watchInstallation(exe string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	old, e := os.Stat(exe)
	if e != nil {
		return ctx, cancel
	}
	fd, e := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if e != nil {
		return ctx, cancel
	}
	f := os.NewFile(uintptr(fd), "installation")
	if _, e = unix.InotifyAddWatch(fd, filepath.Dir(exe), unix.IN_DELETE|unix.IN_MOVE|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_ONLYDIR); e != nil {
		f.Close()
		return ctx, cancel
	}
	go func() {
		var buf [4096]byte
		for ctx.Err() == nil {
			current, e := os.Stat(exe)
			if e != nil || !os.SameFile(old, current) {
				cancel()
				return
			}
			if _, e := f.Read(buf[:]); e != nil {
				return
			}
		}
	}()
	return ctx, func() { cancel(); _ = f.Close() }
}
