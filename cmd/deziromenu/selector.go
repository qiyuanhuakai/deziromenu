package main

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/selector"
	mygoui "github.com/qiyuanhuakai/deziromenu/internal/ui/mygo"
)

// Called before resolving application paths or requesting the instance lock.
// There is no tray, single-instance forwarding, extension or index owner here.
func selectorMain(dmenu bool) int {
	var in selector.Input
	var rows []string
	var e error
	installation, stop := platform.InstallationContext()
	defer stop()
	// A direct dmenu producer can keep stdin open indefinitely. The entry
	// point exits immediately after selectorMain, including on upgrade.
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		if dmenu {
			in, rows, e = selector.Read(os.Stdin, "", "")
		} else {
			in, rows, e = selector.Receive(os.Stdin)
		}
	}()
	select {
	case <-installation.Done():
		return 3
	case <-inputDone:
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 2
	}
	if len(rows) == 0 {
		return 1
	}
	if runtime.GOOS == "linux" && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		return 3
	}
	lang := i18n.ResolveLocale(model.LangSystem, i18n.DetectSystemLocale())
	name := "DeziroMenu Select"
	mygo.App.SetName(name)
	mygo.App.SetVersion(version)
	selected := -1
	opened := false
	mygo.App.OnWindowAllClosed(func() { mygo.App.Quit() })
	mygo.App.WhenReady(func() {
		view := mygoui.NewSelector(in, rows, lang, mygo.Theme.IsDark(), func(n int) {
			selected = n
			mygo.App.Quit()
		})
		w := mygo.NewWindow(mygo.WindowOptions{Title: name, Width: 640, Height: 490, MinWidth: 380, MinHeight: 260,
			TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true, CornerRadius: 14, Content: ui.View(view.Render)})
		_ = w.SetIcon(mygoui.AppIconPNG())
		w.Show()
		w.Focus()
		opened = true
		if !dmenu {
			go func() {
				// The control pipe stays open for the life of the console parent.
				var b [1]byte
				_, _ = os.Stdin.Read(b[:])
				mygo.App.WhenReady(func() { mygo.App.Quit() })
			}()
		}
	})
	detach := context.AfterFunc(installation, func() { mygo.App.WhenReady(func() { mygo.App.Quit() }) })
	defer detach()
	if e = mygo.App.Run(); e != nil || !opened || installation.Err() != nil {
		return 3
	}
	if dmenu {
		if selected < 0 {
			return 1
		}
		_, e = fmt.Fprintln(os.Stdout, rows[selected])
	} else {
		_, e = fmt.Fprintln(os.Stdout, selected)
	}
	if e != nil {
		return 3
	}
	return 0
}
