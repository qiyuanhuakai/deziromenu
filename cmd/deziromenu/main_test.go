package main

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestWindowSurfaceForRecipes(t *testing.T) {
	for _, m := range model.ValidThemeMaterials() {
		want := m == model.MaterialLiquidGlass || m == model.MaterialCove
		if needsAlphaSurface("windows", m, false) != want {
			t.Fatalf("wrong Windows surface for %s", m)
		}
		if !needsAlphaSurface("linux", m, false) || !needsAlphaSurface("windows", m, true) {
			t.Fatalf("clipped or multi-recipe window lost alpha for %s", m)
		}
	}
}

func TestParseFlags(t *testing.T) {
	f, err := parseFlags([]string{"--show", "--query", "年度报告 ext:pdf", "--portable"})
	if err != nil {
		t.Fatalf("parseFlags failed: %v", err)
	}
	if !f.show || !f.portable || f.toggle || f.search || f.launchpad {
		t.Fatalf("unexpected flags: %+v", f)
	}
	if f.query != "年度报告 ext:pdf" {
		t.Fatalf("query = %q, want 年度报告 ext:pdf", f.query)
	}

	f2, err := parseFlags([]string{"--toggle", "--launchpad"})
	if err != nil {
		t.Fatalf("parseFlags launchpad failed: %v", err)
	}
	if !f2.toggle || !f2.launchpad || f2.search {
		t.Fatalf("expected toggle=true launchpad=true, got %+v", f2)
	}

	f3, err := parseFlags([]string{"--search"})
	if err != nil {
		t.Fatalf("parseFlags search failed: %v", err)
	}
	if !f3.search || f3.launchpad {
		t.Fatalf("expected search=true, got %+v", f3)
	}
}

func TestMaterialToVibrancyAndLocalizedTrayMenu(t *testing.T) {
	if got := materialToVibrancy(model.MaterialFlat); got != mygo.VibrancyNone {
		t.Fatalf("flat vibrancy = %q, want VibrancyNone", got)
	}
	if got := materialToVibrancy(model.MaterialLiquidGlass); runtime.GOOS == "windows" {
		if got != mygo.VibrancyNone {
			t.Fatalf("windows liquid_glass vibrancy = %q, want VibrancyNone (uses WCA SetWindowCompositionAttribute to keep blur active on unfocus)", got)
		}
	} else if got != mygo.VibrancyGlassClear {
		t.Fatalf("non-windows liquid_glass vibrancy = %q, want VibrancyGlassClear", got)
	}
	for _, old := range []model.ThemeMaterial{"system", "mica", "invalid"} {
		if got := materialToVibrancy(old); got != mygo.VibrancyNone {
			t.Fatalf("old or unsupported material %q uses %q", old, got)
		}
	}
	if materialToVibrancy(model.MaterialCove) != materialToVibrancy(model.MaterialLiquidGlass) || materialToVibrancy(model.MaterialFolio) != mygo.VibrancyNone {
		t.Fatal("Cove needs the system compositor and Folio uses paper")
	}
	if materialToVibrancy("acrylic") != materialToVibrancy(model.MaterialLiquidGlass) {
		t.Fatal("legacy acrylic must use the Liquid Glass compositor")
	}

	// Verify tray menu dynamically localizes across zh-CN, en, eo (never stuck on eo!)
	sZh, lpZh, setZh, _, quitZh := trayMenuLabels(model.LangZhCN)
	if sZh != "打开搜索" || lpZh != "打开启动台" || setZh != "设置" || quitZh == "" {
		t.Fatalf("unexpected zh-CN tray labels: %q %q %q %q", sZh, lpZh, setZh, quitZh)
	}
	sEn, lpEn, setEn, _, _ := trayMenuLabels(model.LangEn)
	if sEn != "Open Search" || lpEn != "Open Launchpad" || setEn != "Settings" {
		t.Fatalf("unexpected en tray labels: %q %q %q", sEn, lpEn, setEn)
	}
	sEo, lpEo, _, _, _ := trayMenuLabels(model.LangEo)
	if sEo == sZh || lpEo == lpEn {
		t.Fatalf("expected distinct eo tray labels, got %q %q", sEo, lpEo)
	}
}

func TestComputeTaskbarAnchorAllEdges(t *testing.T) {
	tb := desktop.TaskbarInfo{
		Edge: "bottom", WorkX: 0, WorkY: 0, WorkW: 1920, WorkH: 1032,
		ScreenW: 1920, ScreenH: 1080, Scale: 1.0,
	}
	// Center alignment
	tx, ty, sx, sy := computeTaskbarAnchor(tb, "center", 920, 640)
	if tx != 500 || ty != 1032-640-12 || sx != tx || sy <= ty {
		t.Fatalf("bottom-center taskbar anchor mismatch: target=(%d,%d) start=(%d,%d)", tx, ty, sx, sy)
	}
	// Left alignment (v0.1.5/v0.1.6 Native Taskbar Residency — zero fake floating dock pill!)
	ltx, lty, _, _ := computeTaskbarAnchor(tb, "left", 920, 640)
	if ltx != 12 || lty != ty {
		t.Fatalf("bottom-left taskbar anchor mismatch: target=(%d,%d) want x=12, y=%d", ltx, lty, ty)
	}

	tb.Edge = "top"
	tx, ty, sx, sy = computeTaskbarAnchor(tb, "center", 920, 640)
	if ty != 12 || sy >= ty {
		t.Fatalf("top taskbar anchor mismatch: target=(%d,%d) start=(%d,%d)", tx, ty, sx, sy)
	}
	tb.Edge = "left"
	tx, ty, sx, sy = computeTaskbarAnchor(tb, "center", 920, 640)
	if tx != 12 || sx >= tx {
		t.Fatalf("left taskbar anchor mismatch: target=(%d,%d) start=(%d,%d)", tx, ty, sx, sy)
	}
	tb.Edge = "right"
	tx, ty, sx, sy = computeTaskbarAnchor(tb, "center", 920, 640)
	if tx != 1920-920-12 || sx <= tx {
		t.Fatalf("right taskbar anchor mismatch: target=(%d,%d) start=(%d,%d)", tx, ty, sx, sy)
	}
}

func TestDaemonSupervisorJobObject(t *testing.T) {
	sup := newDaemonSupervisor()
	if !sup.JobActive() {
		t.Fatalf("expected daemonSupervisor Win32 Job Object / supervisor to be active")
	}
	sup.TerminateAndClose(0)
}

func TestUpgradeHooksSingleStopAndOfflineTolerance(t *testing.T) {
	var quitting atomic.Bool
	stopCalls := 0
	shutdownCalls := 0
	sup := newDaemonSupervisor()

	hooks := buildUpgradeHooks(
		&quitting,
		func(ctx context.Context, reason string) error {
			stopCalls++
			if !quitting.Load() {
				t.Errorf("quitting must be true BEFORE DaemonStop to prevent AutoStart respawn")
			}
			return errors.New("ipc disconnected / already stopped")
		},
		sup,
		func(ctx context.Context) error {
			shutdownCalls++
			return nil
		},
	)

	if hooks.CommitCheckpoint != nil {
		t.Fatalf("CommitCheckpoint must be nil so DaemonStop is never called twice")
	}
	if err := hooks.StopWrites(context.Background()); err != nil {
		t.Fatalf("StopWrites failed: %v", err)
	}
	if !quitting.Load() {
		t.Fatalf("StopWrites must set quitting=true")
	}
	if err := hooks.StopEngine(context.Background()); err != nil {
		t.Fatalf("StopEngine must tolerate offline/already-stopped daemon error, got: %v", err)
	}
	if stopCalls != 1 {
		t.Fatalf("expected exactly 1 DaemonStop call, got %d", stopCalls)
	}
	if err := hooks.StopAllHelpers(context.Background()); err != nil {
		t.Fatalf("StopAllHelpers failed: %v", err)
	}
	if shutdownCalls != 1 {
		t.Fatalf("expected StopAllHelpers to invoke shutdown hook once, got %d", shutdownCalls)
	}
}

func TestLoginLaunchAndPanelPosition(t *testing.T) {
	for _, args := range [][]string{{"--background"}, {"--background", "--show"}, {"--search", "--background"}, {"--background", "--launchpad"}} {
		f, err := parseFlags(args)
		if err != nil || f.background != (len(args) == 1) {
			t.Fatalf("parse login invocation %v: %+v %v", args, f, err)
		}
	}
	tb := desktop.TaskbarInfo{Edge: "bottom", Scale: 1.5, WorkW: 3000, WorkH: 1500}
	for pos, want := range map[string]int{"right": 1188, "left": 12, "center": 600, "at:720": 1040} {
		x, _, _, _ := computeTaskbarAnchor(tb, pos, 800, 600)
		if x != want {
			t.Fatalf("%s anchor=%d want %d", pos, x, want)
		}
	}
}

func TestPrivilegedServiceSurvivesQuitByDefault(t *testing.T) {
	if shouldStopSession(cliFlags{}, false) || !shouldStopSession(cliFlags{}, true) {
		t.Fatal("stop option ignored")
	}
	for _, f := range []cliFlags{{noDaemon: true}, {ipcOverride: "external"}, {smokeCapture: "capture"}} {
		if shouldStopSession(f, true) {
			t.Fatal("unrelated instance would stop private service")
		}
	}
}

func TestSecondaryMonitorPanelAnchor(t *testing.T) {
	d := mygo.Display{Bounds: mygo.Rectangle{X: -1600, Y: -100, Width: 1600, Height: 900}, WorkArea: mygo.Rectangle{X: -1552, Y: -100, Width: 1552, Height: 900}, ScaleFactor: 1.5}
	tb := displayTaskbarBounds(d)
	x, y, _, _ := computeTaskbarAnchor(tb, "center", 900, 580)
	if tb.Edge != "left" || x != -1540 || y != 60 {
		t.Fatalf("secondary display incorrectly scaled: %v @ %d,%d", tb, x, y)
	}
}

func TestFloatingShortcutAndPlacement(t *testing.T) {
	f, err := parseFlags([]string{"--background", "--floating-search", "--toggle"})
	if err != nil || !f.floating || !f.toggle || f.background || f.launchpad {
		t.Fatal(f, err)
	}
	if _, err := parseFlags([]string{"--floating-search", "--query", "abc"}); err == nil {
		t.Fatal("silently discarded query")
	}
	for _, tb := range []desktop.TaskbarInfo{
		{WorkX: -1600, WorkY: 20, WorkW: 1600, WorkH: 1000, Scale: 1},
		{WorkX: -2400, WorkY: 30, WorkW: 2400, WorkH: 1500, Scale: 1.5},
	} {
		x, y := floatingAnchor(tb, 900, 700)
		if x != -1250 || y != 170 {
			t.Fatalf("floating position %d,%d", x, y)
		}
	}
}

func TestInstanceNameSeparatesPortableProfiles(t *testing.T) {
	if instanceName("") != model.AppName || instanceName("a") == instanceName("b") || instanceName("a") == model.AppName || instanceName("./a/") != instanceName("a") {
		t.Fatal("wrong instance routing")
	}
	if (instanceName("A") == instanceName("a")) != (runtime.GOOS == "windows") {
		t.Fatal("case handling")
	}
}
