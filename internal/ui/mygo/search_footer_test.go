package mygoui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestSearchFooterFitsOnResize(t *testing.T) {
	for _, lang := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, size := range []int{11, 15, 22} {
			t.Run(fmt.Sprintf("%s/%d", lang, size), func(t *testing.T) {
				prefs := AppearancePrefs{Material: model.MaterialLiquidGlass, FontSize: size}
				uk, kit, mat := BuildDeziroKit(prefs, false)
				loc := i18n.New(lang, "")
				vm := &appcore.ViewModel{ActionShortcuts: model.DefaultActionShortcuts(), SearchHotkey: model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Alt+Space"}}
				vm.ActionShortcuts[model.ShortcutRevealItem] = model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Alt+R"}
				ready := loc.Tf("scan.progress.ready", "C:", 5299323, loc.T("scan.progress.mode.ntfs"))
				sc := scanStatusState{SummaryText: ready, Stage: model.IndexStageReady}
				l := &LauncherUI{vm: ui.NewSignal(vm), scanStatusSig: ui.NewSignal(sc), contentStatusSig: ui.NewSignal(contentStatusState{})}
				tt := ui.NewTester(func() {
					c := ui.Current()
					uk.Apply(c)
					pal := *c.Theme()
					ApplyMaterialPalette(&pal, mat)
					c.SetTheme(&pal)
					p := kit.Theme(c)
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(8, 22), style.Background(p.Surface)).Children(func() {
						l.renderSearchFooter(c, p, DeriveSemanticColors(mat.Dark, p), mat, loc)
					})
				}, 900, 64)
				defer tt.Close()
				for _, width := range []float32{900, 720, 480, 1400, 900} {
					tt.Resize(width, 64)
					tt.Frame()
					tt.Frame()
					labels := tt.Texts()
					last := float32(0)
					for _, text := range labels {
						if text == "" {
							continue
						}
						r, ok := tt.Find(text)
						if !ok || r.X < last || r.X+r.W > width-20 || r.Y < 0 || r.Y+r.H > 64 || r.H > max(24, float32(size)*1.5+6) {
							t.Fatalf("width %.0f, label %q outside footer or overlapping: %+v previous end %.1f (%q)", width, text, r, last, labels)
						}
						last = r.X + r.W
					}
					all := strings.Join(labels, " ")
					if !strings.Contains(all, "Alt+Space") || (!tt.HasExactText(ready) && !tt.HasExactText(loc.T("footer.ready"))) {
						t.Fatalf("missing status or hotkey at %.0f: %q", width, labels)
					}
					if width >= 900 && size <= 15 && !tt.HasExactText(ready) {
						t.Fatalf("full status should fit: %q", labels)
					}
					if width == 1400 && (!strings.Contains(all, "Alt+R") || strings.Contains(all, "Ctrl+Enter")) {
						t.Fatalf("wrong key hint: %q", labels)
					}
				}
				// An unusually long path should switch to a complete localized
				// state label without squeezing unrelated shortcuts out of view.
				l.scanStatusSig.Set(scanStatusState{Active: true, Stage: model.IndexStageScanning, SummaryText: strings.Repeat("long path ", 50)})
				tt.Frame()
				if !tt.HasExactText(loc.T("footer.indexing")) {
					t.Fatal(tt.Texts())
				}
			})
		}
	}
}

func TestToastClearsFooterAndPager(t *testing.T) {
	uk, kit, mat := BuildDeziroKit(AppearancePrefs{Material: model.MaterialLiquidGlass, FontSize: 22}, false)
	l := &LauncherUI{}
	msg := "The requested operation requires elevation. Please select the application again to continue. (Test GUI.exe)"
	tt := ui.NewTester(func() {
		c := ui.Current()
		uk.Apply(c)
		pal := *c.Theme()
		ApplyMaterialPalette(&pal, mat)
		c.SetTheme(&pal)
		ui.Box().Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)))
		l.renderToast(c, uk, mat, DeriveSemanticColors(mat.Dark, kit.Theme(c)), toastState{Seq: 1, Severity: "error", Message: msg})
	}, 900, 590)
	defer tt.Close()
	for _, w := range []float32{900, 480, 680} {
		tt.Resize(w, 590)
		tt.Frame()
		r, ok := tt.Find(msg)
		if !ok || r.H < 24 || r.X < 16 || r.X+r.W > w-16 || r.Y+r.H > 590-max(32, searchFooterHeight(mat))-float32(mat.Tokens.Padding) {
			t.Fatalf("toast overlaps footer or is cut off at %f: %v", w, r)
		}
	}
}

func TestFooterStatusKeepsContentStage(t *testing.T) {
	loc := i18n.New(model.LangZhCN, "")
	sc := scanStatusState{Stage: model.IndexStageReady, SummaryText: "files ready"}
	for _, tt := range []struct {
		stage, key string
		active     bool
	}{
		{"dormant", "footer.content_standby", false},
		{model.IndexStageLoadingContent, "footer.content_loading", false},
		{model.IndexStageExtracting, "footer.content", true},
		{model.IndexStageCommitting, "footer.content_saving", true},
		{model.IndexStageReady, "footer.content_ready", false},
	} {
		cs := contentStatusState{Stage: tt.stage, ProgressText: "content details", Active: tt.active}
		full, short, active := footerStatus(loc, model.ScopeContent, sc, cs)
		if full != cs.ProgressText || short != loc.T(tt.key) || active != tt.active {
			t.Errorf("%s: %q %q %t", tt.stage, full, short, active)
		}
		// On the file page an idle content index must not hide the file state.
		full, _, _ = footerStatus(loc, model.ScopeFiles, sc, cs)
		if !tt.active && full != sc.SummaryText {
			t.Errorf("file state lost for %s", tt.stage)
		}
	}
}
