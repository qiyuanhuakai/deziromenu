package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (l *LauncherUI) directoryChip(c *ui.Context, uk uikit.Kit, loc i18n.Localizer, vm *appcore.ViewModel) {
	if vm.Directory == "" {
		return
	}
	p := c.Theme()
	ui.Row().Key("directory-scope").Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center), style.Shrink(0)).Children(func() {
		ui.Icon(svgReveal).Style(style.Width(16), style.Height(16), style.TextColor(p.Accent))
		ui.Text(loc.T("dir.chip")).Style(style.FontSize(12), style.TextColor(p.TextMuted))
		ui.Text(vm.Directory).Tooltip(vm.Directory).Style(style.FontSize(13), style.Grow(1), style.MinWidth(0), style.TextColor(p.Text), style.MaxLines(1), style.Ellipsis("…"))
		if vm.DirectoryState == appcore.LocationOutside {
			renderSecondaryButton(c, uk, loc.T("settings.indexing.add_source"), 28, false).Key("dir-index").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddSource, NativeRoot: vm.Directory})
			})
		}
		uk.IconButton(c, "close", loc.T("dir.clear"), false, false).Key("dir-clear").OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSearchDirectory, Scope: vm.Scope, Query: vm.RawQuery})
		})
	})
}
func (l *LauncherUI) sourceDialog(c *ui.Context, uk uikit.Kit, loc i18n.Localizer, open *ui.Signal[bool], vm appcore.ViewModel) {
	path := vm.SourceCandidate
	palette := c.Theme()
	uk.DialogView(c, open, uikit.DialogViewOptions{Title: loc.T("settings.indexing.add_source"), CloseLabel: loc.T("nav.close"), Layout: uikit.EditorDialog}, func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			ui.Text(loc.T("dir.confirm")).Style(style.TextColor(palette.TextMuted), style.FontSize(13), style.MaxLines(3))
			if path != "" {
				ui.Text(path).Tooltip(path).Style(style.TextColor(palette.Text), style.MaxLines(3), style.Ellipsis("…"))
			}
			renderSecondaryButton(c, uk, loc.T("dir.pick"), 32, false).Key("source-choose").OnClick(func() {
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
			uk.Button(c, uikit.ButtonOptions{Label: loc.T("dir.indexNames"), Primary: true}).Key("source-add-names").OnClick(func() { add(false) })
			renderSecondaryButton(c, uk, loc.T("dir.indexText"), 32, false).Key("source-add-content").OnClick(func() { add(true) })
		})
	}, nil)
}
