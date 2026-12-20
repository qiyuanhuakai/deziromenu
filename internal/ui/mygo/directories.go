package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// The picker changes only this search. Adding an index source still needs
// separate confirmation, even when the selected folder is not covered.
func (l *LauncherUI) chooseSearchDirectory(loc i18n.Localizer) {
	l.pickDirectory(loc.T("dir.pick"), func(path string) {
		l.applySearchDirectory(path)
	})
}

func (l *LauncherUI) applySearchDirectory(path string) {
	vm := l.vm.Peek()
	if !l.visible.Load() || vm == nil || vm.ActiveView != appcore.ViewLauncher ||
		vm.Surface != model.SurfaceSearch || vm.Modal != appcore.ModalNone || vm.CommandMode {
		return
	}
	l.core.Dispatch(appcore.Action{Type: appcore.ActionSearchDirectory, Scope: vm.Scope, Query: l.queryText.Peek(), NativeRoot: path})
	l.searchBrowsing = false
	l.focusSearch.Set(true)
	if l.searchInput != nil {
		l.searchInput.Focus()
	}
}

func (l *LauncherUI) directoryChip(c *ui.Context, uk desktopKit, loc i18n.Localizer, vm *appcore.ViewModel) {
	if vm.Directory == "" {
		return
	}
	p := c.Theme()
	ui.Row().Key("directory-scope").Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center), style.Shrink(0)).Children(func() {
		ui.Icon(svgReveal).Style(style.Width(16), style.Height(16), style.TextColor(p.Accent))
		ui.Text(loc.T("dir.chip")).Style(style.FontSize(12), style.TextColor(p.TextMuted))
		ui.Text(vm.Directory).Tooltip(vm.Directory).Style(style.FontSize(13), style.Grow(1), style.MinWidth(0), style.TextColor(p.Text), style.MaxLines(1), style.Ellipsis("…"))
		if vm.DirectoryState == appcore.LocationOutside || vm.DirectoryState == appcore.LocationOffline {
			secondary(c, loc.T("folder.browse"), false).Key("dir-browse").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionFolderTools, FolderOp: "browse", NativeRoot: vm.Directory})
			})
		}
		if vm.DirectoryState == appcore.LocationOutside {
			secondary(c, loc.T("settings.indexing.add_source"), false).Key("dir-index").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddSource, NativeRoot: vm.Directory})
			})
		}
		uk.toolbar().IconButton(c, svgClose, loc.T("dir.clear"), false, false).Key("dir-clear").OnClick(func() {
			l.applySearchDirectory("")
		})
	})
}
func (l *LauncherUI) sourceDialog(c *ui.Context, uk desktopKit, loc i18n.Localizer, open *ui.Signal[bool], vm appcore.ViewModel) {
	path := vm.SourceCandidate
	palette := c.Theme()
	l.editorPanel(c, open, patterns.DialogViewOptions{Title: loc.T("settings.indexing.add_source"), CloseLabel: loc.T("nav.close"), Layout: patterns.EditorDialog}, func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			ui.Text(loc.T("dir.confirm")).Style(style.TextColor(palette.TextMuted), style.FontSize(13), style.MaxLines(3))
			if path != "" {
				ui.Text(path).Tooltip(path).Style(style.TextColor(palette.Text), style.MaxLines(3), style.Ellipsis("…"))
			}
			secondary(c, loc.T("dir.pick"), false).Key("source-choose").OnClick(func() {
				l.pickDirectory(loc.T("dir.pick"), func(picked string) {
					if l.vm.Peek().Modal == appcore.ModalAddSource {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddSource, NativeRoot: picked})
					}
				})
			})
			if !vm.BackendConnected {
				ui.Text(loc.T("dir.offline")).Style(style.TextColor(palette.TextMuted))
				return
			}
			if path == "" {
				return
			}
			add := func(content bool) {
				cp := model.DefaultContentPolicy()
				cp.Enabled = content
				op := appcore.Action{Type: appcore.ActionAddSource, NativeRoot: path, DisplayName: shortBase(path), NamePolicy: &model.NamePolicy{Enabled: true}, ContentPolicy: &cp}
				for _, s := range vm.Sources {
					if s.NativeRoot != path {
						continue
					}
					np := s.NamePolicy
					np.Enabled = true
					op = appcore.Action{Type: appcore.ActionUpdateSource, SourceID: s.SourceID, NamePolicy: &np}
					if content {
						prior := s.ContentPolicy
						prior.Enabled = true
						op.ContentPolicy = &prior
					}
					break
				}
				l.core.Dispatch(op)
				l.core.Dispatch(appcore.Action{Type: appcore.ActionCloseModal})
			}
			primary(c, loc.T("dir.indexNames"), false).Key("source-add-names").OnClick(func() { add(false) })
			secondary(c, loc.T("dir.indexText"), false).Key("source-add-content").OnClick(func() { add(true) })
		})
	}, nil)
}

func (l *LauncherUI) folderDialog(c *ui.Context, uk desktopKit, loc i18n.Localizer, open *ui.Signal[bool], vm appcore.ViewModel) {
	s := vm.FolderSheet
	if s == nil {
		return
	}
	title := loc.T("folder.browse")
	if s.Jump {
		title = loc.T("folder.jump")
	}
	p := c.Theme()
	act := func(op, target string) {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionFolderTools, FolderFrom: s, FolderOp: op, NativeRoot: target})
	}
	l.editorPanel(c, open, patterns.DialogViewOptions{Title: title, CloseLabel: loc.T("nav.close"), Layout: patterns.EditorDialog}, func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			note := func(text string) {
				ui.Text(text).Tooltip(text).Style(style.TextColor(p.TextMuted), style.Width(style.Percent(100)), style.FontSize(13), style.MaxLines(4), style.Ellipsis("…"))
			}
			ui.Text(s.Path).Tooltip(s.Path).Style(style.Width(style.Percent(100)), style.TextColor(p.Text), style.MaxLines(2), style.Ellipsis("…"))
			if s.Failed {
				note(loc.T("folder.failed"))
				return
			}
			if s.Busy {
				note(loc.T("folder.checking"))
				return
			}
			if s.Jump {
				note(loc.T("folder.reason"))
				ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
					primary(c, loc.T("folder.copy"), false).Key("jump-copy").OnClick(func() { act("copy", s.Path) })
					secondary(c, loc.T("folder.open"), false).Key("jump-open").OnClick(func() { act("open", s.Path) })
				})
				return
			}
			note(loc.T("folder.note"))
			if s.Truncated {
				note(loc.T("folder.truncated"))
			}
			if len(s.Entries) == 0 {
				note(loc.T("folder.empty"))
				return
			}
			ui.ScrollView().Key("folder-results").Style(style.Width(style.Percent(100)), style.Height(float32(min(264, 44*len(s.Entries))))).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
					for _, entry := range s.Entries {
						ui.Row().Key(entry.Path).Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8), style.Height(44)).Children(func() {
							label := loc.T("result.file")
							if entry.Directory {
								label = loc.T("result.folder")
							}
							ui.Text(label).Style(style.FontSize(12), style.TextColor(p.TextMuted))
							ui.Text(entry.Name).Tooltip(entry.Name).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.TextColor(p.Text))
							secondary(c, loc.T("action.copy_path"), false).OnClick(func() { act("copy", entry.Path) })
							secondary(c, loc.T("action.open"), false).OnClick(func() { act("open", entry.Path) })
						})
					}
				})
			})
		})
	}, nil)
}
