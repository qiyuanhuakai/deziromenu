package mygoui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func testExtensionPanel(t *testing.T, prefs AppearancePrefs, lang model.Language, s *appcore.ExtensionSheet) (*LauncherUI, *ui.Tester) {
	t.Helper()
	uk, _, m := BuildDeziroKit(prefs, false)
	vm := appcore.ViewModel{Modal: appcore.ModalExtensions, ExtensionSheet: s, Extensions: &extension.Catalog{}}
	l := &LauncherUI{overlayMaterial: m, vm: ui.NewSignal(&vm)}
	loc := i18n.New(lang, "")
	open := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		c := ui.Current()
		l.uiCtx = c
		m.apply(c)
		l.extensionDialog(c, uk, loc, open, vm)
	}, 550, 395)
	t.Cleanup(tt.Close)
	for range 3 {
		tt.Frame()
	}
	return l, tt
}

func TestExtensionKeyActionsVisible(t *testing.T) {
	for _, mat := range model.ValidThemeMaterials() {
		for _, mode := range []model.ColorScheme{"dark", "light"} {
			for _, lang := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
				pkg := extension.Installed{Version: extension.Version{Manifest: extension.Manifest{ID: "demo.panel", Name: "Demo", Version: "1.0.0", License: "MIT", Permissions: []extension.Permission{{Capability: "clipboard.write", Reason: strings.Repeat("review ", 18)}}}, Digest: strings.Repeat("b", 64)}}
				pkg.Previous = &pkg.Version
				for _, tc := range []struct{ page, primary string }{{"review", "ext.replace"}, {"confirm_action", "ext.copyOnce"}} {
					t.Run(fmt.Sprintf("%s/%s/%s/%s", mat, mode, lang, tc.page), func(t *testing.T) {
						p := AppearancePrefs{Material: mat, ThemeMode: mode, FontSize: 20, OpacitySet: true}
						sheet := &appcore.ExtensionSheet{ID: tc.page, Page: tc.page, Plugin: pkg, Confirm: command.Choice{Kind: "clipboard.write_text", Text: strings.Repeat("sample\n", 32)}}
						_, tt := testExtensionPanel(t, p, lang, sheet)
						for _, key := range []string{tc.primary, "modal.cancel", "nav.close"} {
							r, ok := tt.Find(i18n.T(lang, key))
							if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 550 || r.Y+r.H > 395 || r.H < 25 {
								t.Errorf("%s clipped: %+v", key, r)
							}
						}
					})
				}
			}
		}
	}
}

func TestExtensionGridAndTableFollowKeys(t *testing.T) {
	for _, kind := range []string{"grid", "table"} {
		t.Run(kind, func(t *testing.T) {
			s := &appcore.ExtensionSheet{ID: "list", Page: "result", Result: command.Outcome{Type: kind, Title: "Preview", GridColumns: 3}}
			if kind == "table" {
				s.Result.Columns = []string{"Title", "ID"}
			}
			for n := range 42 {
				id := fmt.Sprint(n)
				r := command.Row{ID: id, Title: "Item " + id, Actions: []command.Choice{{ID: "pick", Title: "Pick " + id}}}
				if kind == "table" {
					r.Cells = []string{r.Title, id}
				}
				s.Result.Items = append(s.Result.Items, r)
			}
			l, tt := testExtensionPanel(t, AppearancePrefs{Material: model.MaterialFlat, FontSize: 16}, model.LangEn, s)
			press := func(k ui.Key) {
				tt.KeyPress(0, k)
				tt.KeyRelease(0, k)
				for range 3 {
					tt.Frame()
				}
			}
			press(ui.KeyPageDown)
			press(ui.KeyPageDown)
			press(ui.KeyDown)
			press(ui.KeyRight)
			for range 12 {
				tt.Frame()
			}
			n := 9
			if kind == "grid" {
				n = 28
			}
			offset := l.extensionDraft.offset.Peek()
			if offset != n || l.extensionDraft.scroll("rows").Y() <= 0 {
				t.Fatalf("offset %d, scroll %v", offset, l.extensionDraft.scroll("rows").Y())
			}
			for _, label := range []string{fmt.Sprintf("Item %d", n), fmt.Sprintf("Pick %d", n)} {
				if r, ok := tt.Find(label); !ok || r.Y < 0 || r.Y+r.H > 395 {
					t.Errorf("missing %s: %+v", label, r)
				}
			}
			press(ui.KeyPageUp)
			if l.extensionDraft.offset.Peek() >= offset {
				t.Fatal("page up did not move")
			}
		})
	}
}
