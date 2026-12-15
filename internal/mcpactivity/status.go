// Package mcpactivity exposes only bounded numeric counters for running
// authorized stdio sessions. No polling, request data, logs or listener.
package mcpactivity

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// Byte zero is reserved for the mandatory Windows lock. CRC protects a
// manual snapshot racing an update. Times only select the last error.
const size = 36
const dirName = "mcp-status"

type Reporter struct {
	mu                                 sync.Mutex
	guard                              platform.FileLock
	file                               *os.File
	active, cancelled, timeout, status uint32
	last                               int64
	closed                             bool
}

func (r *Reporter) start(dir string) bool {
	if r.closed || !filepath.IsAbs(dir) {
		return false
	}
	if r.file != nil {
		return true
	}
	root := filepath.Join(dir, dirName)
	if persistence.EnsurePrivateDir(root) != nil {
		return false
	}
	path := filepath.Join(root, uuid.NewString()+".active")
	guard, err := platform.AcquireFileLock(path, false)
	if err != nil {
		return false
	}
	file, err := os.OpenFile(path, os.O_WRONLY, 0600)
	if err != nil {
		guard.Release()
		_ = os.Remove(path)
		return false
	}
	r.guard, r.file = guard, file
	return true
}

func (r *Reporter) publish() {
	var b [size]byte
	put := binary.LittleEndian.PutUint32
	copy(b[:], "DZA1")
	put(b[4:], uint32(os.Getpid()))
	put(b[8:], r.active)
	put(b[12:], r.cancelled)
	put(b[16:], r.timeout)
	put(b[20:], r.status)
	binary.LittleEndian.PutUint64(b[24:], uint64(r.last))
	put(b[32:], crc32.ChecksumIEEE(b[:32]))
	_, _ = r.file.WriteAt(b[:], 1)
}

// Begin is called after admission and policy checks. Disabled sessions
// and public version/capability queries never create files.
func (r *Reporter) Begin(dir string) func(error) {
	if r == nil {
		return func(error) {}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.start(dir) {
		return func(error) {}
	}
	r.active++
	r.publish()
	return func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed {
			return
		}
		r.active--
		if err != nil {
			r.last = time.Now().UnixNano()
			switch {
			case errors.Is(err, context.Canceled):
				r.cancelled++
				r.status = 1
			case errors.Is(err, context.DeadlineExceeded):
				r.timeout++
				r.status = 2
			default:
				r.status = 3
			}
		}
		r.publish()
	}
}
func (r *Reporter) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	if r.file != nil {
		_ = r.file.Close()
		_ = r.guard.Release()
		_ = os.Remove(r.file.Name())
	}
}

type Snapshot struct {
	PIDs                        []int
	Active, Cancelled, Timeouts int
	LastError                   string
	Partial                     bool
}

// Read only on manual diagnosis. A crashed session loses the OS lock,
// so even an unclean exit cannot leave a permanently active PID.
func Read(dir string) Snapshot {
	var s Snapshot
	if !filepath.IsAbs(dir) {
		return s
	}
	root := filepath.Join(dir, dirName)
	meta, e := os.Lstat(root)
	if e != nil || !meta.IsDir() {
		return s
	}
	d, e := os.Open(root)
	if e != nil {
		return s
	}
	defer d.Close()
	const limit = 64
	entries, _ := d.ReadDir(limit + 1)
	s.Partial = len(entries) > limit
	var last int64
	for _, de := range entries[:min(len(entries), limit)] {
		name := de.Name()
		if len(name) != 43 || !strings.HasSuffix(name, ".active") || !de.Type().IsRegular() {
			continue
		}
		if _, e := uuid.Parse(name[:36]); e != nil {
			continue
		}
		path := filepath.Join(root, name)
		f, e := os.Open(path)
		if e != nil {
			continue
		}
		var b [size]byte
		_, e = f.ReadAt(b[:], 1)
		_ = f.Close()
		if e != nil || string(b[:4]) != "DZA1" {
			continue
		}
		lock, e := platform.AcquireFileLock(path, false)
		if e == nil {
			_ = lock.Release()
			_ = os.Remove(path)
			continue
		}
		if !errors.Is(e, platform.ErrLockHeld) {
			continue
		}
		get := binary.LittleEndian.Uint32
		if get(b[32:]) != crc32.ChecksumIEEE(b[:32]) || get(b[8:]) > 2 || get(b[4:]) == 0 {
			continue
		}
		s.PIDs = append(s.PIDs, int(get(b[4:])))
		s.Active += int(get(b[8:]))
		s.Cancelled += int(get(b[12:]))
		s.Timeouts += int(get(b[16:]))
		stamp := int64(binary.LittleEndian.Uint64(b[24:]))
		if code := get(b[20:]); stamp > last && code >= 1 && code <= 3 {
			last = stamp
			s.LastError = []string{"", "CANCELLED", "TIMEOUT", "MCP_ERROR"}[code]
		}
	}
	slices.Sort(s.PIDs)
	return s
}
