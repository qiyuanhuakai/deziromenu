//go:build windows

package platform

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type windowsWatcher struct {
	root        string
	excludes    []string
	dirHandle   windows.Handle
	ioEvent     windows.Handle
	stopEvent   windows.Handle
	ol          windows.Overlapped // Heap-resident; never moved by Go stack growth
	events      chan WatchEvent
	closed      atomic.Bool
	wg          sync.WaitGroup
	closeOnce   sync.Once
	caseSens    bool
	watchActive atomic.Int32
}

// NewWatcher starts a recursive Windows ReadDirectoryChangesW watcher with overlapped I/O and rename pairing (Spec IDX-004).
func NewWatcher(opts WatcherOptions) (Watcher, error) {
	root := NormalizeRootPath(opts.Root)
	p16, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		p16,
		windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("open watch directory %q: %w", root, err)
	}

	ioEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	stopEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(ioEv)
		_ = windows.CloseHandle(h)
		return nil, err
	}

	fsID, _ := ProbeFilesystem(root)
	bufCap := opts.BufferSize
	if bufCap <= 0 {
		bufCap = 1024
	}
	w := &windowsWatcher{
		root:      root,
		excludes:  append([]string(nil), opts.ExcludePaths...),
		dirHandle: h,
		ioEvent:   ioEv,
		stopEvent: stopEv,
		events:    make(chan WatchEvent, bufCap),
		caseSens:  fsID.CaseSensitive,
	}
	w.watchActive.Store(1)
	w.wg.Add(1)
	go w.loop()
	return w, nil
}

func (w *windowsWatcher) loop() {
	defer w.wg.Done()
	defer close(w.events)
	defer w.watchActive.Store(0)

	// 64 KiB kernel notification buffer (largest reliable buffer for SMB/local volumes).
	buf := make([]byte, 64*1024)
	const notifyFilter = windows.FILE_NOTIFY_CHANGE_FILE_NAME |
		windows.FILE_NOTIFY_CHANGE_DIR_NAME |
		windows.FILE_NOTIFY_CHANGE_ATTRIBUTES |
		windows.FILE_NOTIFY_CHANGE_SIZE |
		windows.FILE_NOTIFY_CHANGE_LAST_WRITE |
		windows.FILE_NOTIFY_CHANGE_SECURITY

	handles := []windows.Handle{w.ioEvent, w.stopEvent}

	for {
		if w.closed.Load() {
			return
		}
		_ = windows.ResetEvent(w.ioEvent)
		w.ol = windows.Overlapped{HEvent: w.ioEvent}

		err := windows.ReadDirectoryChanges(
			w.dirHandle,
			&buf[0],
			uint32(len(buf)),
			true, // watchSubTree
			notifyFilter,
			nil,
			&w.ol,
			0,
		)
		if err != nil && err != windows.ERROR_IO_PENDING {
			if w.closed.Load() {
				return
			}
			w.emit(WatchEvent{
				Kind:      WatchEventError,
				Path:      w.root,
				Err:       err,
				Timestamp: time.Now(),
			})
			return
		}

		waitRes, werr := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if werr != nil || waitRes == windows.WAIT_OBJECT_0+1 || w.closed.Load() {
			_ = windows.CancelIoEx(w.dirHandle, &w.ol)
			var dummy uint32
			_ = windows.GetOverlappedResult(w.dirHandle, &w.ol, &dummy, true)
			return
		}

		var bytesReturned uint32
		if gerr := windows.GetOverlappedResult(w.dirHandle, &w.ol, &bytesReturned, true); gerr != nil {
			if w.closed.Load() {
				return
			}
			if gerr == windows.ERROR_NOTIFY_ENUM_DIR {
				w.emit(WatchEvent{
					Kind:      WatchEventOverflow,
					Path:      w.root,
					Err:       gerr,
					Timestamp: time.Now(),
				})
				continue
			}
			w.emit(WatchEvent{
				Kind:      WatchEventError,
				Path:      w.root,
				Err:       gerr,
				Timestamp: time.Now(),
			})
			return
		}

		if bytesReturned == 0 {
			// Per Win32 ReadDirectoryChangesW spec, 0 bytes returned signals buffer overflow.
			w.emit(WatchEvent{
				Kind:      WatchEventOverflow,
				Path:      w.root,
				Timestamp: time.Now(),
			})
			continue
		}

		w.parseNotifications(buf[:bytesReturned])
	}
}

func (w *windowsWatcher) parseNotifications(data []byte) {
	var offset uint32
	var pendingRenameOld string
	now := time.Now()

	for int(offset)+int(unsafe.Sizeof(windows.FileNotifyInformation{})) <= len(data) {
		raw := (*windows.FileNotifyInformation)(unsafe.Pointer(&data[offset]))
		nameStart := offset + uint32(unsafe.Offsetof(raw.FileName))
		nameEnd := nameStart + raw.FileNameLength
		if int(nameEnd) > len(data) {
			break
		}
		u16Len := raw.FileNameLength / 2
		u16 := unsafe.Slice(&raw.FileName, u16Len)
		relName := windows.UTF16ToString(u16)
		fullPath := filepath.Join(w.root, relName)

		if !w.isExcluded(fullPath) {
			switch raw.Action {
			case windows.FILE_ACTION_ADDED:
				w.emit(WatchEvent{Kind: WatchEventCreate, Path: fullPath, Timestamp: now})
			case windows.FILE_ACTION_REMOVED:
				w.emit(WatchEvent{Kind: WatchEventRemove, Path: fullPath, Timestamp: now})
			case windows.FILE_ACTION_MODIFIED:
				w.emit(WatchEvent{Kind: WatchEventModify, Path: fullPath, Timestamp: now})
			case windows.FILE_ACTION_RENAMED_OLD_NAME:
				if pendingRenameOld != "" {
					w.emit(WatchEvent{Kind: WatchEventRemove, Path: pendingRenameOld, Timestamp: now})
				}
				pendingRenameOld = fullPath
			case windows.FILE_ACTION_RENAMED_NEW_NAME:
				if pendingRenameOld != "" {
					w.emit(WatchEvent{Kind: WatchEventRename, OldPath: pendingRenameOld, Path: fullPath, Timestamp: now})
					pendingRenameOld = ""
				} else {
					w.emit(WatchEvent{Kind: WatchEventCreate, Path: fullPath, Timestamp: now})
				}
			}
		}

		if raw.NextEntryOffset == 0 {
			break
		}
		offset += raw.NextEntryOffset
	}

	if pendingRenameOld != "" {
		w.emit(WatchEvent{Kind: WatchEventRemove, Path: pendingRenameOld, Timestamp: now})
	}
}

func (w *windowsWatcher) isExcluded(p string) bool {
	for _, ex := range w.excludes {
		if PathUnderRoot(p, ex, w.caseSens) {
			return true
		}
	}
	return false
}

func (w *windowsWatcher) emit(ev WatchEvent) {
	select {
	case w.events <- ev:
	default:
		// Bounded channel saturated: drop oldest or coalesce into an overflow signal
		// so the engine NEVER silently loses events while staying Ready (Spec IDX-004).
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

func (w *windowsWatcher) Events() <-chan WatchEvent { return w.events }
func (w *windowsWatcher) WatchCount() int           { return int(w.watchActive.Load()) }
func (w *windowsWatcher) WatchLimit() int           { return 0 }
func (w *windowsWatcher) BackendName() string       { return "ReadDirectoryChangesW" }

func (w *windowsWatcher) Close() error {
	var err error
	w.closeOnce.Do(func() {
		w.closed.Store(true)
		_ = windows.SetEvent(w.stopEvent)
		_ = windows.CancelIoEx(w.dirHandle, nil)
		w.wg.Wait()
		if cerr := windows.CloseHandle(w.dirHandle); cerr != nil {
			err = cerr
		}
		_ = windows.CloseHandle(w.ioEvent)
		_ = windows.CloseHandle(w.stopEvent)
	})
	return err
}
