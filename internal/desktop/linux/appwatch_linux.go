//go:build linux

package linux

import (
	"bytes"
	"context"
	"encoding/binary"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Share one nonblocking inotify descriptor across the XDG search path. Reading
// via os.File uses the Go poller and does not pin a thread per directory.
func (p *Port) WatchAppChanges(ctx context.Context, changed func()) {
	roots := xdgApplicationDirs()
	w := watchApplications(ctx, roots)
	if w == nil {
		return
	}
	go func() {
		var buf [8192]byte
		for ctx.Err() == nil {
			stop := context.AfterFunc(ctx, w.cancel)
			n, err := w.Read(buf[:])
			stop()
			if err != nil {
				break
			}
			dirty, rearm := w.changes(buf[:n])
			if rearm {
				// Re-register before invalidating the catalog, so a pre-populated
				// directory moved in as a unit is included in the next read.
				_ = w.Close()
				w = watchApplications(ctx, roots)
			}
			if dirty && ctx.Err() == nil {
				changed()
			}
			if w == nil {
				return
			}
		}
		_ = w.Close()
	}()
}

type appWatches struct {
	*os.File
	dirs map[int]bool
	// Only watch the next path component of a missing applications
	// directory. Do not enumerate a parent like $HOME or /usr/share.
	missing map[int]map[string]bool
}

func (w *appWatches) cancel() { _ = w.Close() }

func watchApplications(ctx context.Context, roots []string) *appWatches {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil
	}
	w := &appWatches{os.NewFile(uintptr(fd), "xdg-apps"), make(map[int]bool), make(map[int]map[string]bool)}
	const structural = unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_CREATE | unix.IN_MOVED_TO
	const entries = structural | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_CLOSE_WRITE | unix.IN_ATTRIB
	add := func(path string, mask uint32) int {
		wd, err := unix.InotifyAddWatch(fd, path, mask|unix.IN_ONLYDIR|unix.IN_MASK_ADD)
		if err != nil {
			return -1
		}
		if mask == entries {
			w.dirs[wd] = true
		}
		return wd
	}
	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}
		if add(root, entries) < 0 {
			// Register the nearest parent, then retry downwards. If several
			// levels appeared before the parent was armed we still follow
			// them, without scanning any siblings in $HOME.
			var missing []string
			wd := -1
			for next := root; filepath.Dir(next) != next; next = filepath.Dir(next) {
				missing = append(missing, next)
				if wd = add(filepath.Dir(next), structural); wd >= 0 {
					break
				}
			}
			for i := len(missing) - 1; i >= 0 && wd >= 0; i-- {
				next := missing[i]
				mask := uint32(structural)
				if next == root {
					mask = entries
				}
				newWD := add(next, mask)
				if newWD < 0 {
					if w.missing[wd] == nil {
						w.missing[wd] = make(map[string]bool)
					}
					w.missing[wd][filepath.Base(next)] = true
				}
				wd = newWD
			}
			if wd < 0 {
				continue
			}
		}
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return fs.SkipAll
			}
			if err == nil && d.IsDir() && path != root {
				add(path, entries)
			}
			return nil
		})
	}
	if len(w.dirs) == 0 && len(w.missing) == 0 {
		_ = w.Close()
		return nil
	}
	return w
}

func (w *appWatches) changes(buf []byte) (dirty, rearm bool) {
	for len(buf) >= unix.SizeofInotifyEvent {
		wd := int(binary.NativeEndian.Uint32(buf))
		mask := binary.NativeEndian.Uint32(buf[4:])
		size := unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(buf[12:]))
		if size < unix.SizeofInotifyEvent || size > len(buf) || mask&(unix.IN_Q_OVERFLOW|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_IGNORED) != 0 {
			return true, true
		}
		name := string(bytes.TrimRight(buf[unix.SizeofInotifyEvent:size], "\x00"))
		buf = buf[size:]
		if w.missing[wd][name] || (w.dirs[wd] && mask&unix.IN_ISDIR != 0 && mask&unix.IN_ATTRIB == 0) {
			return true, true
		}
		if w.dirs[wd] && strings.HasSuffix(name, ".desktop") {
			dirty = true
		}
	}
	return dirty, false
}
