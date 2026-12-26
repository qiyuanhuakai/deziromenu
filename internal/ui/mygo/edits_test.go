package mygoui

import (
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func TestShutdownPersistsLastGestureWithoutRevertingPreset(t *testing.T) {
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: &stubDesktop{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(t.Context())
	defer c.Close()
	l := NewLauncherUI(c, HostHooks{})
	for _, v := range []float64{.3, .4, .73} {
		l.debounceSlider("opacity", time.Hour, func() { c.Dispatch(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: v}) })
	}
	l.debounceSlider("idle_seconds", time.Hour, func() { c.Dispatch(appcore.Action{Type: appcore.ActionSetIdleSeconds, IdleSeconds: 37}) })
	c.Dispatch(appcore.Action{Type: appcore.ActionSetPerformanceMode, PerformanceMode: model.PerformanceLow})
	l.Close()
	c.Close()
	cfg, err := persistence.LoadConfig(paths.ConfigFile)
	if err != nil || cfg.Appearance.Opacity != .73 || cfg.PerformanceMode != model.PerformanceLow || cfg.LowMemory.IdleSeconds != 37 {
		t.Fatalf("on disk: %g / %q / %d %v", cfg.Appearance.Opacity, cfg.PerformanceMode, cfg.LowMemory.IdleSeconds, err)
	}
}

func TestVirtualListKeysReuseOnlyImmutableBatch(t *testing.T) {
	var l LauncherUI
	rows := []model.SearchItem{{ResultID: "file:a"}, {ResultID: "file:b"}}
	a, b := l.rowKeys(rows), l.rowKeys(rows)
	if &a[0] != &b[0] {
		t.Fatal("rebuilt keys on selection")
	}
	c := l.rowKeys([]model.SearchItem{rows[1], rows[0]})
	if c[0] != "file:b" || a[0] != "file:a" {
		t.Fatal("stale or overwritten keys")
	}
}
