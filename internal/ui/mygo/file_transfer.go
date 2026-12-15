package mygoui

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func fileResult(k model.SearchItemKind) bool {
	return k == model.ItemKindFile || k == model.ItemKindFolder || k == model.ItemKindContentHit
}
func (l *LauncherUI) FileDragActive() bool { return l.fileDrag.Load() }
func (l *LauncherUI) fileActions(loc i18n.Localizer, id string) []uikit.MenuAction {
	actions := []uikit.MenuAction{}
	for _, a := range []struct {
		key  string
		kind model.ActionKind
	}{{"files.copy", model.ActionCopyFiles}, {"files.path", model.ActionCopyPath}, {"files.open", model.ActionOpen}} {
		actions = append(actions, uikit.MenuAction{Label: loc.T(a.key), Run: func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionFileTransfer, ResultID: id, ItemAction: a.kind})
		}})
	}
	return actions
}
func (l *LauncherUI) selectionToolbar(c *ui.Context, uk uikit.Kit, vm *appcore.ViewModel, loc i18n.Localizer) {
	if !vm.FileSelectMode {
		return
	}
	p := c.Theme()
	ui.Row().Key("file-selection").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6), style.Shrink(0)).Children(func() {
		ui.Text(loc.Tf("files.selected", len(vm.SelectedFiles))).Style(style.TextColor(p.Accent), style.FontWeight(style.Weight(600)), style.FontSize(13))
		ui.Box().Style(style.Grow(1))
		if len(vm.SelectedFiles) > 0 {
			for _, act := range l.fileActions(loc, "") {
				renderSecondaryButton(c, uk, act.Label, 28, false).OnClick(act.Run)
			}
		}
		uk.Button(c, uikit.ButtonOptions{Label: loc.T("files.done"), Primary: true}).OnClick(func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionFileMode}) })
	})
}

// Resolve on the initial press, not on hover. The system drag callback must
// never wait on a network drive, scan a directory, or mutate source files.
func (l *LauncherUI) bindFileGesture(row ui.Element, item model.SearchItem, mods *ui.Modifiers) {
	if !fileResult(item.Kind) {
		return
	}
	port, _ := l.core.Desktop().(desktop.FileTransferPort)
	canDrag := port != nil && port.FileTransferCapabilities().Drag
	var ready chan appcore.FileTransfer
	var stop context.CancelFunc
	var seq uint64
	var selection []string
	var began time.Time
	row.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			*mods = ev.Mods
			if !canDrag {
				return
			}
			if stop != nil {
				stop()
			}
			vm := l.vm.Peek()
			seq = vm.QuerySequence
			selection = slices.Clone(vm.SelectedFiles)
			items := vm.TransferItems(item.ResultID)
			began = time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			stop = cancel
			ch := make(chan appcore.FileTransfer, 1)
			ready = ch
			go func() { defer cancel(); ch <- appcore.PrepareTransfer(ctx, items) }()
		case ui.PointerCancel, ui.PointerRelease:
			if stop != nil {
				stop()
				stop = nil
			}
		}
	})
	if !canDrag {
		return
	}
	row.DragDataFrom(func() transfer.Data {
		vm := l.vm.Peek()
		if vm.QuerySequence != seq || !slices.Equal(selection, vm.SelectedFiles) || time.Since(began) > 2*time.Second {
			return transfer.Data{}
		}
		select {
		case bundle := <-ready:
			ready = nil
			if msg := bundle.Warning(vm.ActiveLocale); msg != "" {
				l.core.TransferNotice("", msg)
			}
			if len(bundle.Paths) == 0 {
				return transfer.Data{}
			}
			d, err := transfer.FileData(bundle.Paths...)
			if err != nil {
				l.core.TransferNotice("files.drag", "")
				return transfer.Data{}
			}
			l.fileDrag.Store(true)
			return d
		default:
			l.core.TransferNotice("files.busy", "")
			return transfer.Data{}
		}
	}, transfer.DragOptions{Operations: transfer.Copy, Done: func(r transfer.Result) {
		l.fileDrag.Store(false)
		ready = nil
		selection = nil
		if r.Err != nil && !r.Canceled {
			l.core.TransferNotice("files.drag", "")
		}
	}})
}
