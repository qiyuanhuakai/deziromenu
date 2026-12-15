package appcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const MaxSelection = 200
const (
	ActionFileSelect       ActionType = "file_select"
	ActionFileMode         ActionType = "file_mode"
	ActionFileTransfer     ActionType = "file_transfer"
	ActionConfirmOpenFiles ActionType = "confirm_open_files"
	ModalOpenFiles         ModalKind  = "open_files"
)

func (c *Core) clearFileSelectionLocked() {
	c.vm.FileSelectMode = false
	c.vm.SelectedFiles = nil
	c.selectionAnchor = ""
	if c.vm.Modal == ModalOpenFiles {
		c.vm.Modal = ModalNone
	}
	c.pendingOpen = nil
}
func (c *Core) pruneSelectionLocked() {
	if len(c.vm.SelectedFiles) == 0 {
		return
	}
	valid := make(map[string]bool, len(c.vm.FlatResults))
	for _, it := range c.vm.FlatResults {
		if fileKind(it.Kind) {
			valid[it.ResultID] = true
		}
	}
	c.vm.SelectedFiles = slices.DeleteFunc(c.vm.SelectedFiles, func(id string) bool { return !valid[id] })
	if !valid[c.selectionAnchor] {
		c.selectionAnchor = ""
	}
}
func (c *Core) selectFilesLocked(a Action) error {
	vm := &c.vm
	idx := -1
	anchor := -1
	for i, it := range vm.FlatResults {
		if !fileKind(it.Kind) {
			continue
		}
		if it.ResultID == a.ResultID {
			idx = i
		}
		if it.ResultID == c.selectionAnchor || c.selectionAnchor == "" && it.ResultID == vm.SelectedResultID {
			anchor = i
		}
	}
	if idx < 0 {
		return model.NewError(model.ErrTargetMissing, "file disappeared")
	}
	if vm.Modal == ModalOpenFiles {
		return nil
	}
	vm.FileSelectMode = true
	next := vm.SelectedFiles
	limit := false
	if a.Range && anchor >= 0 {
		if !a.Additive {
			next = nil
		}
		if c.selectionAnchor == "" {
			c.selectionAnchor = vm.FlatResults[anchor].ResultID
		}
		for i := min(idx, anchor); i <= max(idx, anchor); i++ {
			it := vm.FlatResults[i]
			if !fileKind(it.Kind) || slices.Contains(next, it.ResultID) {
				continue
			}
			if len(next) >= MaxSelection {
				limit = true
				break
			}
			next = append(next, it.ResultID)
		}
	} else {
		c.selectionAnchor = a.ResultID
		if n := slices.Index(next, a.ResultID); n >= 0 {
			next = slices.Delete(next, n, n+1)
		} else if len(next) >= MaxSelection {
			limit = true
		} else {
			next = append(next, a.ResultID)
		}
	}
	if limit {
		c.setToastLocked("warning", i18n.T(vm.ActiveLocale, "files.limit"))
	}
	vm.SelectedFiles = next
	c.userMovedSelect = true
	vm.SelectedResultID = a.ResultID
	return nil
}

func (vm *ViewModel) TransferItems(clicked string) []model.SearchItem {
	ids := vm.SelectedFiles
	if clicked != "" && !slices.Contains(ids, clicked) {
		ids = []string{clicked}
	}
	if len(ids) == 0 || len(ids) > MaxSelection {
		return nil
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	out := make([]model.SearchItem, 0, len(ids))
	for _, it := range vm.FlatResults {
		if want[it.ResultID] && fileKind(it.Kind) {
			out = append(out, it)
			delete(want, it.ResultID)
		}
	}
	if len(want) > 0 {
		return nil
	}
	return out
}

// Revalidate paths immediately before transfer. Neither text nor a virtual
// application is interpreted as a filesystem reference.
func statLocal(it model.SearchItem) (string, platform.FileIdentity, error) {
	p := itemPath(it)
	bad := errors.New("file unavailable")
	if p == "" || it.Offline || it.Unavailable || it.Stale {
		return "", platform.FileIdentity{}, bad
	}
	id, err := platform.StatFile(p)
	if err != nil || id.IsOffline || id.IsSymlink || id.IsDir != (it.Kind == model.ItemKindFolder) {
		return "", id, bad
	}
	if ref := it.TargetRef.FileRef; ref != nil {
		if ref.IsOffline || ref.IsSymlink {
			return "", id, bad
		}
		if ref.IdentityStable && strings.HasPrefix(ref.OpaqueObjectID, "obj_") && platform.ComputeOpaqueObjectID(ref.IndexDomainID, id, []byte(p), runtime.GOOS != "windows") != ref.OpaqueObjectID {
			return "", id, bad
		}
	}
	if !id.IsDir && !id.Mode.IsRegular() {
		return "", id, bad
	}
	return p, id, nil
}
func verifyLocal(it model.SearchItem) (string, platform.FileIdentity, error) {
	p, id, err := statLocal(it)
	if err != nil {
		return "", id, err
	}
	bad := errors.New("file unavailable")
	// Lstat excludes sockets, devices and FIFOs before any open.
	info, err := os.Lstat(p)
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		return "", id, bad
	}
	f, err := os.Open(p)
	if err != nil {
		return "", id, err
	}
	actual, err := f.Stat()
	_ = f.Close()
	if err != nil || !os.SameFile(actual, info) {
		return "", id, bad
	}
	return p, id, nil
}

type FileTransfer struct {
	Paths   []string
	Skipped []string
}

func PrepareTransfer(ctx context.Context, items []model.SearchItem) FileTransfer {
	var t FileTransfer
	if len(items) > MaxSelection {
		return t
	}
	seen := map[string]bool{}
	for _, it := range items {
		if ctx.Err() != nil {
			return FileTransfer{}
		}
		p, _, err := verifyLocal(it)
		if err != nil {
			t.Skipped = append(t.Skipped, it.DisplayName)
			continue
		}
		key := filepath.Clean(p)
		if !seen[key] {
			t.Paths = append(t.Paths, p)
			seen[key] = true
		}
	}
	return t
}
func (f FileTransfer) Warning(lang model.Language) string {
	if len(f.Skipped) == 0 {
		return ""
	}
	return i18n.Tf(lang, "files.skipped", len(f.Skipped), strings.Join(f.Skipped[:min(len(f.Skipped), 4)], " · "))
}
func (c *Core) TransferNotice(key, msg string) {
	if key != "" {
		msg = i18n.T(c.latestSnap.Load().ActiveLocale, key)
	}
	if msg != "" {
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: "warning", toastMsg: msg})
	}
}
func (c *Core) transferLocked(a Action) error {
	items := c.vm.TransferItems(a.ResultID)
	if a.Type == ActionConfirmOpenFiles {
		if c.vm.Modal != ModalOpenFiles || len(c.pendingOpen) == 0 {
			return model.NewError(model.ErrActionUnsupported, "no confirmation pending")
		}
		items = c.pendingOpen
		c.pendingOpen = nil
		c.vm.Modal = ModalNone
		a.ItemAction = model.ActionOpen
	}
	if len(items) == 0 {
		c.setToastLocked("error", i18n.T(c.vm.ActiveLocale, "files.changed"))
		return model.NewError(model.ErrTargetMissing, "no file selection")
	}
	if a.ItemAction == model.ActionOpen && a.Type != ActionConfirmOpenFiles {
		c.pendingOpen = items
		c.vm.Modal = ModalOpenFiles
		return nil
	}
	if c.transferCancel != nil {
		c.transferCancel()
	}
	ctx, stop := context.WithTimeout(c.loopCtx, 10*time.Second)
	c.transferCancel = stop
	lang := c.vm.ActiveLocale
	go func() {
		defer stop()
		t := PrepareTransfer(ctx, items)
		if ctx.Err() != nil {
			return
		}
		var err error
		if len(t.Paths) > 0 {
			switch a.ItemAction {
			case model.ActionCopyFiles:
				port, ok := c.desktop.(desktop.FileTransferPort)
				if !ok || !port.FileTransferCapabilities().Clipboard {
					err = errors.New("unsupported file clipboard")
				} else {
					err = port.CopyFiles(ctx, t.Paths)
				}
			case model.ActionCopyPath:
				sep := "\n"
				if runtime.GOOS == "windows" {
					sep = "\r\n"
				}
				err = c.desktop.CopyText(ctx, strings.Join(t.Paths, sep))
			case model.ActionOpen:
				for _, p := range t.Paths {
					if ctx.Err() != nil {
						return
					}
					if c.desktop.OpenPath(ctx, p, nil) != nil {
						t.Skipped = append(t.Skipped, filepath.Base(p))
					}
				}
			default:
				err = errors.New("unknown operation")
			}
		}
		severity := "success"
		msg := i18n.Tf(lang, "files.copied", len(t.Paths))
		switch {
		case err != nil:
			severity = "error"
			msg = i18n.T(lang, "files.failed")
		case len(t.Skipped) > 0:
			severity = "warning"
			msg = t.Warning(lang)
		case a.ItemAction == model.ActionOpen:
			return
		}
		c.emitInternal(internalEvent{kind: evToast, toastSeverity: severity, toastMsg: msg})
	}()
	return nil
}
