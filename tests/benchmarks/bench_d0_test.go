package benchmarks

import (
	"context"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

type d0BenchDesktop struct {
	apps []model.AppEntry
}

func (d *d0BenchDesktop) Capabilities(context.Context) model.DesktopCapabilities {
	return model.DesktopCapabilities{SessionType: model.SessionWindows, WindowMode: model.WindowModePanel}
}
func (d *d0BenchDesktop) DiscoverApps(context.Context) ([]model.AppEntry, error) { return d.apps, nil }
func (d *d0BenchDesktop) ValidateAppTarget(context.Context, model.AppEntry) (bool, string) {
	return true, ""
}
func (d *d0BenchDesktop) ValidateFilePath(context.Context, string, []byte) (bool, string) {
	return true, ""
}
func (d *d0BenchDesktop) LaunchApp(context.Context, model.AppEntry) error             { return nil }
func (d *d0BenchDesktop) OpenPath(context.Context, string, []byte) error              { return nil }
func (d *d0BenchDesktop) RevealPath(context.Context, string, []byte) (desktop.RevealResult, error) {
	return desktop.RevealResult{}, nil
}
func (d *d0BenchDesktop) CopyText(context.Context, string) error { return nil }
func (d *d0BenchDesktop) GetIcon(context.Context, desktop.IconRequest) (desktop.IconData, error) {
	return desktop.IconData{}, nil
}
func (d *d0BenchDesktop) IconCached(desktop.IconRequest) (desktop.IconData, bool) {
	return desktop.IconData{}, false
}
func (d *d0BenchDesktop) IconCacheStats() desktop.IconCacheStats { return desktop.IconCacheStats{} }
func (d *d0BenchDesktop) ReleaseHiddenCaches()                   {}
func (d *d0BenchDesktop) RegisterHotkey(context.Context, string, func()) (desktop.HotkeyStatus, error) {
	return desktop.HotkeyStatus{State: model.HotkeyActive}, nil
}
func (d *d0BenchDesktop) UnregisterHotkey(context.Context) error       { return nil }
func (d *d0BenchDesktop) HotkeyStatus() desktop.HotkeyStatus           { return desktop.HotkeyStatus{} }
func (d *d0BenchDesktop) RegisterSurfaceHotkey(context.Context, model.SurfaceMode, model.HotkeyBinding, func()) (desktop.HotkeyStatus, error) {
	return desktop.HotkeyStatus{State: model.HotkeyActive}, nil
}
func (d *d0BenchDesktop) UnregisterSurfaceHotkey(context.Context, model.SurfaceMode) error { return nil }
func (d *d0BenchDesktop) SurfaceHotkeyStatus(model.SurfaceMode) desktop.HotkeyStatus {
	return desktop.HotkeyStatus{State: model.HotkeyActive}
}
func (d *d0BenchDesktop) CustomShortcutCommand() string                { return "deziromenu --search" }
func (d *d0BenchDesktop) CustomShortcutCommandFor(s model.SurfaceMode) string {
	if s == model.SurfaceLaunchpad {
		return "deziromenu --launchpad"
	}
	return "deziromenu --search"
}
func (d *d0BenchDesktop) StartHotkeyCapture(model.HotkeyTrigger, int, func(model.HotkeyBinding), func()) error {
	return nil
}
func (d *d0BenchDesktop) StopHotkeyCapture()                        {}
func (d *d0BenchDesktop) PickFile(string, []string) (string, error) { return "", nil }
func (d *d0BenchDesktop) SaveFile(string, string) (string, error)   { return "", nil }
func (d *d0BenchDesktop) LaunchNTFSHelperElevated(string) error     { return nil }
func (d *d0BenchDesktop) TrimWorkingSet() error                     { return nil }
func (d *d0BenchDesktop) Close() error                              { return nil }
func (d *d0BenchDesktop) AutostartEnabled(context.Context) (bool, error) { return false, nil }
func (d *d0BenchDesktop) SetAutostart(context.Context, bool) error     { return nil }
func (d *d0BenchDesktop) DefaultSearchRoots(context.Context) []desktop.SuggestedRoot { return nil }
func (d *d0BenchDesktop) SystemTheme(context.Context) string           { return "light" }
func (d *d0BenchDesktop) ListSystemFonts() []string                    { return nil }
func (d *d0BenchDesktop) TaskbarBounds() desktop.TaskbarInfo           { return desktop.TaskbarInfo{Edge: "bottom"} }
func (d *d0BenchDesktop) BringWindowToFront(uintptr, bool)             {}
func (d *d0BenchDesktop) DispatchMain(fn func())                       { fn() }

// TestBenchmarkD0AppCatalog runs the reproducible D0 (800 apps) matching benchmark against Spec §15.4 target (p95 <= 20ms).
func TestBenchmarkD0AppCatalog(t *testing.T) {
	const seed int64 = 20261212
	specs := GenerateD0Specs(seed, 800)
	apps := make([]model.AppEntry, 0, len(specs))
	for _, s := range specs {
		apps = append(apps, model.AppEntry{
			AppID:       s.ID,
			SourceKind:  model.AppSourceSystem,
			PlatformID:  s.ID,
			DisplayName: s.DisplayName,
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: s.ExecPath, Args: s.Args},
			},
			Available: true,
		})
	}

	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}

	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              &d0BenchDesktop{apps: apps},
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	deadline := time.Now().Add(5 * time.Second)
	for len(core.Snapshot().CatalogApps) < 800 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := len(core.Snapshot().CatalogApps); got != 800 {
		t.Fatalf("expected 800 discovered D0 apps, got %d", got)
	}

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	queries := []string{"DevTools", "Code", "weixin", "wx", "财务", "xmgl", "Studio 10", "Browser", "音乐", "Monitor"}

	// Warmup
	for _, q := range queries {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: q})
	}

	samples := make([]time.Duration, 0, 200)
	for iter := 0; iter < 20; iter++ {
		for _, q := range queries {
			t0 := time.Now()
			if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: q}); err != nil {
				t.Fatalf("DispatchSync query %q: %v", q, err)
			}
			samples = append(samples, time.Since(t0))
		}
	}

	stats := ComputeLatencyStats(samples)
	mem, _ := SampleCurrentProcess()
	t.Logf("BENCH_D0_APP_MATCH: count=%d apps=800 p50=%.3fms p95=%.3fms p99=%.3fms max=%.3fms (target p95<=20ms) | Private=%.2fMiB WS=%.2fMiB GoHeap=%.2fMiB",
		stats.Count, stats.P50Ms, stats.P95Ms, stats.P99Ms, stats.MaxMs,
		mem.PrivateMiB, mem.WorkingSetMiB, float64(mem.GoHeapAlloc)/(1024*1024))

	if stats.P95Ms > 20.0 {
		t.Errorf("SPEC §15.4 TARGET MISSED: D0 app catalog match p95=%.3fms > 20ms", stats.P95Ms)
	}
}
