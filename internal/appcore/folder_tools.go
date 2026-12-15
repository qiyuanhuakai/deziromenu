package appcore

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const (
	ActionFolderTools ActionType = "folder_tools"
	ModalFolderTools  ModalKind  = "folder_tools"
)

type FolderSheet struct {
	Path                          string
	Jump, Busy, Truncated, Failed bool
	Entries                       []capfs.Info
	scope                         capfs.Scope
	original                      model.SearchItem
}

type folderReply struct {
	from, next *FolderSheet
	done       string
}

func (c *Core) folderToolsLocked(a Action) error {
	vm := &c.vm
	op := a.FolderOp
	var next FolderSheet
	switch op {
	case "browse":
		if vm.Modal != ModalNone || vm.Directory == "" || vm.Directory != a.NativeRoot || (vm.DirectoryState != LocationOutside && vm.DirectoryState != LocationOffline) {
			return command.ErrStale
		}
		next.Path = vm.Directory
	case "jump":
		item, ok := c.findItemByResultIDLocked(a.ResultID)
		if vm.Modal != ModalNone || !ok || itemPath(item) == "" || item.Stale || item.Offline || item.Unavailable {
			return command.ErrStale
		}
		next.Jump, next.original, next.Path = true, item, itemPath(item)
		if item.Kind != model.ItemKindFolder {
			next.Path = filepath.Dir(next.Path)
		}
	case "copy", "open":
		if vm.Modal != ModalFolderTools || vm.FolderSheet == nil || vm.FolderSheet != a.FolderFrom || a.FolderFrom.Busy || a.FolderFrom.Failed {
			return command.ErrStale
		}
		next = *a.FolderFrom
		if next.Jump && a.NativeRoot != next.Path || !next.Jump && !slices.ContainsFunc(next.Entries, func(e capfs.Info) bool { return e.Path == a.NativeRoot }) {
			return command.ErrDenied
		}
	default:
		return command.ErrUnsupported
	}
	if c.folderCancel != nil {
		c.folderCancel()
	}
	ctx, cancel := context.WithTimeout(c.loopCtx, 4*time.Second)
	c.folderCancel = cancel
	next.Busy = true
	vm.FolderSheet = &next
	vm.Modal = ModalFolderTools
	go func() {
		defer cancel()
		r := &folderReply{from: &next}
		result := make(chan *folderReply, 1)
		// Even a blocked filesystem call cannot hold the reducer, or start
		// unbounded parallel probes if the user dismisses and retries.
		select {
		case c.probes <- struct{}{}:
			go func() {
				defer func() { <-c.probes }()
				result <- c.probeFolder(ctx, &next, op, a.NativeRoot)
			}()
		case <-ctx.Done():
		}
		select {
		case r = <-result:
		case <-ctx.Done():
			if ctx.Err() == context.Canceled {
				return
			}
		}
		c.emitInternal(internalEvent{kind: evFolder, folder: r})
	}()
	return nil
}

func (c *Core) probeFolder(ctx context.Context, s *FolderSheet, op, target string) *folderReply {
	r := &folderReply{from: s}
	if ctx.Err() != nil {
		return r
	}
	protected := capfs.PrivatePaths(c.opts.Paths)
	if s.Jump {
		if _, _, err := verifyLocal(s.original); err != nil {
			return r
		}
	}
	if op == "browse" || op == "jump" {
		scope, err := capfs.Capture(s.Path, protected)
		if err != nil || !scope.Directory {
			return r
		}
		pending := *s
		pending.scope = scope
		pending.Busy = false
		if !s.Jump {
			rows, more, err := scope.List(ctx, s.Path, 50, protected)
			if err != nil || ctx.Err() != nil {
				return r
			}
			rows = slices.DeleteFunc(rows, func(i capfs.Info) bool {
				return strings.IndexFunc(i.Name, func(ch rune) bool { return unicode.IsControl(ch) || unicode.Is(unicode.Cf, ch) }) >= 0
			})
			slices.SortFunc(rows, func(a, b capfs.Info) int {
				if a.Directory != b.Directory {
					if a.Directory {
						return -1
					}
					return 1
				}
				return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			})
			pending.Entries, pending.Truncated = rows, more
		}
		r.next = &pending
		return r
	}
	meta, err := s.scope.Check(target, protected)
	if err != nil || ctx.Err() != nil {
		return r
	}
	if s.Jump {
		if !meta.Directory || meta.ID != s.scope.Identity || target != s.Path {
			return r
		}
	} else if !slices.ContainsFunc(s.Entries, func(e capfs.Info) bool { return e.ID == meta.ID && e.Path == target && e.Directory == meta.Directory }) {
		return r
	}
	switch op {
	case "copy":
		if c.desktop.CopyText(ctx, target) == nil {
			r.done = "folder.copied"
		}
	case "open":
		if c.desktop.OpenPath(ctx, target, nil) == nil {
			r.done = "folder.opened"
		}
	}
	return r
}

func (c *Core) finishFolderLocked(r *folderReply) bool {
	vm := &c.vm
	if r == nil || vm.Modal != ModalFolderTools || vm.FolderSheet != r.from {
		return false
	}
	c.folderCancel = nil
	switch {
	case r.done != "":
		vm.Modal = ModalNone
		c.setToastLocked("success", i18n.T(vm.ActiveLocale, r.done))
	case r.next != nil:
		vm.FolderSheet = r.next
	default:
		vm.FolderSheet = &FolderSheet{Path: r.from.Path, Jump: r.from.Jump, Failed: true}
	}
	return true
}
