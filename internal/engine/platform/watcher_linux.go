//go:build linux

package platform

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

type linuxWatcher struct {
	root       string
	rootDev    uint64
	excludes   []string
	ignorePath func(string) bool
	crossMount bool
	inotifyFD  int
	wakeR      int
	wakeW      int
	watchLimit int

	mu         sync.RWMutex
	wdToPath   map[int32]string
	pathToWD   map[string]int32
	watchCount atomic.Int32

	events    chan WatchEvent
	closed    atomic.Bool
	closeOnce sync.Once
	wg        sync.WaitGroup
}

const linuxWatchMask = unix.IN_CREATE |
	unix.IN_DELETE |
	unix.IN_DELETE_SELF |
	unix.IN_MODIFY |
	unix.IN_CLOSE_WRITE |
	unix.IN_ATTRIB |
	unix.IN_MOVED_FROM |
	unix.IN_MOVED_TO |
	unix.IN_MOVE_SELF |
	unix.IN_DONT_FOLLOW

// NewWatcher creates a real recursive Linux inotify watcher handling IN_Q_OVERFLOW, watch limits (without
// mutating sysctl), cookie-paired renames, mount boundaries, and virtual FS exclusion (Spec IDX-004, PORT-003).
func NewWatcher(opts WatcherOptions) (Watcher, error) {
	root := NormalizeRootPath(opts.Root)
	rootID, err := StatFile(root)
	if err != nil {
		return nil, err
	}
	if !rootID.IsDir {
		return nil, fmt.Errorf("watch root %q is not a directory", root)
	}

	ifd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("inotify_init1: %w", err)
	}
	var pipeFDs [2]int
	if err := unix.Pipe2(pipeFDs[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		_ = unix.Close(ifd)
		return nil, fmt.Errorf("pipe2: %w", err)
	}

	bufCap := opts.BufferSize
	if bufCap <= 0 {
		bufCap = 1024
	}
	w := &linuxWatcher{
		root:       root,
		rootDev:    rootID.DeviceID,
		excludes:   append([]string(nil), opts.ExcludePaths...),
		ignorePath: opts.IgnorePath,
		crossMount: opts.CrossMountPoints,
		inotifyFD:  ifd,
		wakeR:      pipeFDs[0],
		wakeW:      pipeFDs[1],
		watchLimit: InotifyMaxUserWatches(),
		wdToPath:   make(map[int32]string),
		pathToWD:   make(map[string]int32),
		events:     make(chan WatchEvent, bufCap),
	}

	// Recursively register watches; if watch limit is hit, emit WatchEventLimitReached and keep running
	// so the engine degrades gracefully instead of crashing (Spec IDX-004, §15.1).
	register := w.addTree
	if opts.RegisterDuringWalk {
		register = w.addWatchDir
	}
	if regErr := register(root); regErr != nil {
		if errors.Is(regErr, ErrWatchLimit) {
			w.emit(WatchEvent{
				Kind:      WatchEventLimitReached,
				Path:      root,
				Err:       regErr,
				Timestamp: time.Now(),
			})
		} else {
			_ = unix.Close(w.wakeR)
			_ = unix.Close(w.wakeW)
			_ = unix.Close(w.inotifyFD)
			return nil, regErr
		}
	}

	w.wg.Add(1)
	go w.loop()
	return w, nil
}

func (w *linuxWatcher) isExcluded(p string) bool {
	if IsVirtualOrExcludedMount(p) || w.ignorePath != nil && w.ignorePath(p) {
		return true
	}
	for _, ex := range w.excludes {
		if PathUnderRoot(p, ex, true) {
			return true
		}
	}
	return false
}

func (w *linuxWatcher) addWatchDir(dir string) error {
	if w.isExcluded(dir) {
		return nil
	}
	st, err := StatFile(dir)
	if err != nil {
		return nil
	}
	if st.IsSymlink || !st.IsDir {
		return nil
	}
	if !w.crossMount && !SameFilesystem(w.rootDev, st.DeviceID) {
		return nil
	}

	return w.WatchDirectory(dir)
}

// WalkDirectory has already checked the mount, symlink and source policies.
// IN_ONLYDIR and IN_DONT_FOLLOW recheck the final component at registration.
func (w *linuxWatcher) WatchDirectory(dir string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed.Load() {
		return nil
	}
	if _, exists := w.pathToWD[dir]; exists {
		return nil
	}
	wd, err := unix.InotifyAddWatch(w.inotifyFD, dir, linuxWatchMask|unix.IN_ONLYDIR)
	if err != nil {
		if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EMFILE) || errors.Is(err, unix.ENOMEM) {
			return fmt.Errorf("%w: %v", ErrWatchLimit, err)
		}
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EACCES) || errors.Is(err, unix.ENOTDIR) {
			return nil
		}
		return err
	}
	if prior, ok := w.wdToPath[int32(wd)]; ok && prior != dir {
		delete(w.pathToWD, prior)
	}
	w.wdToPath[int32(wd)] = dir
	w.pathToWD[dir] = int32(wd)
	w.watchCount.Store(int32(len(w.wdToPath)))
	return nil
}

func (w *linuxWatcher) addTree(startDir string) error {
	return filepath.WalkDir(startDir, func(path string, d fs.DirEntry, err error) error {
		if w.closed.Load() {
			return filepath.SkipAll
		}
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return filepath.SkipDir
		}
		if w.isExcluded(path) {
			return filepath.SkipDir
		}
		st, serr := StatFile(path)
		if serr != nil || st.IsSymlink {
			return filepath.SkipDir
		}
		if !w.crossMount && !SameFilesystem(w.rootDev, st.DeviceID) {
			return filepath.SkipDir
		}
		if werr := w.WatchDirectory(path); werr != nil {
			return werr
		}
		return nil
	})
}

func (w *linuxWatcher) removeWatchWD(wd int32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p, ok := w.wdToPath[wd]; ok {
		delete(w.wdToPath, wd)
		delete(w.pathToWD, p)
		w.watchCount.Store(int32(len(w.wdToPath)))
	}
}

// A moved-out subtree stays watched by the kernel until explicitly
// detached. Don't keep its descriptors or attribute future writes to the
// old path. An IN_IGNORED event for a removed descriptor is harmless.
func (w *linuxWatcher) detachTree(root string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for wd, p := range w.wdToPath {
		if p == root || PathUnderRoot(p, root, true) {
			_, _ = unix.InotifyRmWatch(w.inotifyFD, uint32(wd))
			delete(w.wdToPath, wd)
			delete(w.pathToWD, p)
		}
	}
	w.watchCount.Store(int32(len(w.wdToPath)))
}

func (w *linuxWatcher) updateWatchPrefix(oldPrefix, newPrefix string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for wd, p := range w.wdToPath {
		if p == oldPrefix || PathUnderRoot(p, oldPrefix, true) {
			rel := strings.TrimPrefix(p, oldPrefix)
			updated := newPrefix + rel
			delete(w.pathToWD, p)
			w.wdToPath[wd] = updated
			w.pathToWD[updated] = wd
		}
	}
}

type pendingMove struct {
	path  string
	isDir bool
	at    time.Time
}

func (w *linuxWatcher) loop() {
	defer w.wg.Done()
	defer close(w.events)

	buf := make([]byte, 64*1024)
	pendingMoves := make(map[uint32]pendingMove)
	pollFDs := []unix.PollFd{
		{Fd: int32(w.inotifyFD), Events: unix.POLLIN},
		{Fd: int32(w.wakeR), Events: unix.POLLIN},
	}

	for {
		if w.closed.Load() {
			return
		}
		timeoutMS := -1
		if len(pendingMoves) > 0 {
			timeoutMS = 100
		}
		n, err := unix.Poll(pollFDs, timeoutMS)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			w.emit(WatchEvent{Kind: WatchEventError, Path: w.root, Err: err, Timestamp: time.Now()})
			return
		}
		if w.closed.Load() || (pollFDs[1].Revents&unix.POLLIN) != 0 {
			return
		}
		if n == 0 {
			w.flushExpiredMoves(pendingMoves)
			continue
		}
		if (pollFDs[0].Revents & unix.POLLIN) == 0 {
			continue
		}

		for {
			rn, rerr := unix.Read(w.inotifyFD, buf)
			if rerr != nil {
				if errors.Is(rerr, unix.EAGAIN) || errors.Is(rerr, unix.EWOULDBLOCK) || errors.Is(rerr, unix.EINTR) {
					break
				}
				w.emit(WatchEvent{Kind: WatchEventError, Path: w.root, Err: rerr, Timestamp: time.Now()})
				return
			}
			if rn <= 0 {
				break
			}
			w.processEvents(buf[:rn], pendingMoves)
		}
		w.flushExpiredMoves(pendingMoves)
	}
}

func (w *linuxWatcher) flushExpiredMoves(pending map[uint32]pendingMove) {
	now := time.Now()
	for cookie, pm := range pending {
		if now.Sub(pm.at) > 150*time.Millisecond {
			if pm.isDir {
				w.detachTree(pm.path)
			}
			w.emit(WatchEvent{Kind: WatchEventRemove, Path: pm.path, IsDir: pm.isDir, Timestamp: now})
			delete(pending, cookie)
		}
	}
}

func (w *linuxWatcher) processEvents(buf []byte, pendingMoves map[uint32]pendingMove) {
	const hdrSize = unix.SizeofInotifyEvent
	now := time.Now()
	offset := 0

	for offset+hdrSize <= len(buf) {
		raw := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
		nameBytes := buf[offset+hdrSize : min(len(buf), offset+hdrSize+int(raw.Len))]
		offset += hdrSize + int(raw.Len)

		if idx := bytes.IndexByte(nameBytes, 0); idx >= 0 {
			nameBytes = nameBytes[:idx]
		}
		name := string(nameBytes)

		if raw.Mask&unix.IN_Q_OVERFLOW != 0 {
			w.emit(WatchEvent{Kind: WatchEventOverflow, Path: w.root, Timestamp: now})
			continue
		}
		if raw.Mask&unix.IN_IGNORED != 0 {
			w.removeWatchWD(raw.Wd)
			continue
		}

		w.mu.RLock()
		dirPath, ok := w.wdToPath[raw.Wd]
		w.mu.RUnlock()
		if !ok {
			continue
		}

		fullPath := dirPath
		if name != "" {
			fullPath = filepath.Join(dirPath, name)
		}
		isDir := raw.Mask&unix.IN_ISDIR != 0

		if raw.Mask&(unix.IN_DELETE_SELF|unix.IN_UNMOUNT) != 0 || dirPath == w.root && raw.Mask&unix.IN_MOVE_SELF != 0 {
			w.removeWatchWD(raw.Wd)
			if dirPath == w.root {
				w.emit(WatchEvent{Kind: WatchEventRootRemoved, Path: w.root, IsDir: true, Timestamp: now})
			}
			continue
		}

		// If a different directory replaces the just-moved one at the old
		// path, detach the old descriptors before registering the replacement.
		if isDir && raw.Mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0 {
			for cookie, pm := range pendingMoves {
				if cookie != raw.Cookie && pm.path == fullPath {
					w.detachTree(pm.path)
					delete(pendingMoves, cookie)
					w.emit(WatchEvent{Kind: WatchEventRemove, Path: pm.path, IsDir: true, Timestamp: now})
				}
			}
		}
		if w.isExcluded(fullPath) {
			continue
		}

		switch {
		case raw.Mask&unix.IN_MOVED_FROM != 0:
			pendingMoves[raw.Cookie] = pendingMove{path: fullPath, isDir: isDir, at: now}

		case raw.Mask&unix.IN_MOVED_TO != 0:
			if pm, found := pendingMoves[raw.Cookie]; found {
				delete(pendingMoves, raw.Cookie)
				if isDir {
					w.updateWatchPrefix(pm.path, fullPath)
				}
				w.emit(WatchEvent{
					Kind:      WatchEventRename,
					OldPath:   pm.path,
					Path:      fullPath,
					IsDir:     isDir,
					Timestamp: now,
				})
			} else {
				if isDir {
					if err := w.addTree(fullPath); errors.Is(err, ErrWatchLimit) {
						w.emit(WatchEvent{Kind: WatchEventLimitReached, Path: fullPath, Err: err, Timestamp: now})
					}
				}
				w.emit(WatchEvent{Kind: WatchEventCreate, Path: fullPath, IsDir: isDir, Timestamp: now})
			}

		case raw.Mask&unix.IN_CREATE != 0:
			if isDir {
				if err := w.addTree(fullPath); errors.Is(err, ErrWatchLimit) {
					w.emit(WatchEvent{Kind: WatchEventLimitReached, Path: fullPath, Err: err, Timestamp: now})
				}
			}
			w.emit(WatchEvent{Kind: WatchEventCreate, Path: fullPath, IsDir: isDir, Timestamp: now})

		case raw.Mask&unix.IN_DELETE != 0:
			w.emit(WatchEvent{Kind: WatchEventRemove, Path: fullPath, IsDir: isDir, Timestamp: now})

		case raw.Mask&(unix.IN_MODIFY|unix.IN_CLOSE_WRITE|unix.IN_ATTRIB) != 0:
			w.emit(WatchEvent{Kind: WatchEventModify, Path: fullPath, IsDir: isDir, Timestamp: now})
		}
	}
}

func (w *linuxWatcher) emit(ev WatchEvent) {
	select {
	case w.events <- ev:
	default:
		select {
		case <-w.events:
		default:
		}
		select {
		case w.events <- WatchEvent{Kind: WatchEventOverflow, Path: w.root, Timestamp: time.Now()}:
		default:
		}
	}
}

func (w *linuxWatcher) Events() <-chan WatchEvent { return w.events }
func (w *linuxWatcher) WatchCount() int           { return int(w.watchCount.Load()) }
func (w *linuxWatcher) WatchLimit() int           { return w.watchLimit }
func (w *linuxWatcher) BackendName() string       { return "inotify" }

func (w *linuxWatcher) Close() error {
	var err error
	w.closeOnce.Do(func() {
		w.closed.Store(true)
		_, _ = unix.Write(w.wakeW, []byte{1})
		w.wg.Wait()
		_ = unix.Close(w.wakeR)
		_ = unix.Close(w.wakeW)
		w.mu.Lock()
		err = unix.Close(w.inotifyFD)
		w.mu.Unlock()
	})
	return err
}
