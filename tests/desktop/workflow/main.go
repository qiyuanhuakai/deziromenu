// A small end-to-end desktop check with the actual launcher view, AppCore,
// ordinary directory index and native workers. Never run against a user's
// profile or clipboard. The GitHub runner and Docker displays are disposable.
package main

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop/native"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	mygoui "github.com/qiyuanhuakai/deziromenu/internal/ui/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func assert(ok bool, message string) {
	if !ok {
		panic(message)
	}
}
func exe(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

func hostedWindows() bool {
	return runtime.GOOS == "windows" && os.Getenv("RUNNER_ENVIRONMENT") == "github-hosted" && os.Getenv("RUNNER_OS") == "Windows"
}
func main() {
	bin, out := os.Getenv("BIN_DIR"), os.Getenv("ARTIFACTS")
	assert(filepath.IsAbs(bin) && filepath.IsAbs(out), "expected explicit test directories")
	if runtime.GOOS == "windows" {
		assert(hostedWindows() || os.Getenv("DEZIROMENU_SMOKE_NO_CLIPBOARD") == "1", "local Windows checks must disable clipboard actions")
	} else {
		_, err := os.Stat("/.dockerenv")
		assert(err == nil && os.Geteuid() != 0, "requires non-root private Docker desktop")
	}
	temp, e := filepath.EvalSymlinks(os.TempDir())
	check(e)
	base, e := os.MkdirTemp(temp, "workflow-")
	check(e)
	defer os.RemoveAll(base)
	check(os.MkdirAll(out, 0700))
	root := filepath.Join(base, "documents")
	sub := filepath.Join(root, "测试 & 50%")
	check(os.MkdirAll(sub, 0700))
	check(os.WriteFile(filepath.Join(root, "probevar-outside.txt"), []byte("not here"), 0600))
	check(os.WriteFile(filepath.Join(sub, "probevar-中文.txt"), []byte("原生预览\nSecond line"), 0600))
	check(os.WriteFile(filepath.Join(sub, "probevar-image.png"), mygoui.AppIconPNG(), 0600))

	fixtures := map[string]string{
		"md":  "# 预览工作台\n\n**Markdown** · 公式与代码\n\n- 本地预览\n- 列表与表格\n\n| 文件 | 状态 |\n| --- | --- |\n| 文档 | 正常 |\n\n```go\nfunc main() { println(42) }\n```\n\n" + strings.Repeat("下一行 · 本地正文\n\n", 9500),
		"typ": "#let project = \"DeziroMenu\"\n= #project\n\n*排版预览* · 简单公式\n\n$ frac(1, 2) + sqrt(x^2 + y^2) $\n\n#table(columns: 2, [编号], [名称], [1], [中文示例])\n",
		"svg": `<svg viewBox="0 0 200 160" xmlns="http://www.w3.org/2000/svg"><rect width="200" height="160" fill="#153764" rx="20"/><circle cx="100" cy="80" r="52" fill="#58c8dc"/><path fill="#dfecff" d="M 80 44 L 140 80 L 80 116 Z"/></svg>`,
	}
	for ext, body := range fixtures {
		check(os.WriteFile(filepath.Join(sub, "renderprobe."+ext), []byte(body), 0600))
	}

	portable := filepath.Join(base, "data")
	paths, e := persistence.ResolvePaths(persistence.PathOptions{PortableDir: portable})
	check(e)
	check(paths.EnsureAllDirs())
	cfg := persistence.DefaultConfig()
	cfg.SetupComplete, cfg.Indexing.DefaultsSeeded = true, true
	cfg.Startup.TaskbarResident, cfg.AutoUpdate.Enabled = false, false
	check(persistence.SaveConfig(paths.ConfigFile, cfg))
	ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, exe(bin, "deziromenud"), "serve", "--portable", portable)
	cmd.Stderr = os.Stderr
	check(cmd.Start())
	engine := client.New(client.Options{IPCAddress: paths.IPCAddress, ClientName: "desktop-smoke", ClientVersion: model.AppVersion})
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, err := engine.DaemonStop(shutdown, "smoke")
		_ = engine.Close()
		if err != nil {
			stop()
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case e := <-exited:
			check(e)
		case <-shutdown.Done():
			stop()
			<-exited
			panic("daemon did not exit")
		}
		check(err)
	}()
	for until := time.Now().Add(8 * time.Second); ; {
		_, e = engine.Connect(ctx)
		if e == nil {
			break
		}
		if time.Now().After(until) {
			panic(e)
		}
		time.Sleep(80 * time.Millisecond)
	}
	_, e = engine.SourcesAdd(ctx, protocol.SourcesAddParams{NativeRoot: root, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}})
	check(e)

	mygo.App.SetName("DeziroMenu Workflow")
	desk := native.New(desktop.PortOptions{ExecutablePath: exe(bin, "deziromenu"), DispatchMain: mygo.App.WhenReady, UseMyGoRuntime: true})
	c, e := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: desk, Engine: engine, WorkerPath: exe(bin, "deziromenu-worker"), DisableSystemRecents: true, ElevatedHost: worker.ElevatedHost()})
	check(e)
	defer c.Close()
	native.SetControlLanguage(c.Snapshot().ActiveLocale)
	view := mygoui.NewLauncherUI(c, mygoui.HostHooks{})
	defer view.Close()
	result := make(chan any, 1)
	mygo.App.WhenReady(func() {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "DeziroMenu Workflow", Width: 920, Height: 640, TitleBarStyle: mygo.TitleBarHidden, Content: view.Content()})
		c.Start(ctx)
		w.Show()
		w.Focus()
		view.NotifyShown()
		go func() {
			defer func() { result <- recover(); mygo.App.WhenReady(func() { mygo.App.Quit() }) }()
			exercise(ctx, c, view, w, sub, out)
		}()
	})
	check(mygo.App.Run())
	select {
	case err := <-result:
		if err != nil {
			panic(err)
		}
	default:
		panic("window closed before completing the workflow")
	}
}

// Detect a pair of full-width accent borders on the synthetic selected
// rows. The number of filter rows can vary by font, locale and platform.
// Use content coordinates, since Windows scales the drag point by DPI.
func selectionY(data []byte) int32 {
	img, e := png.Decode(bytes.NewReader(data))
	check(e)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	last := -1
	for y := h / 3; y < h*4/5; y++ {
		hits := 0
		for i := 1; i < 20; i++ {
			r, _, b, _ := img.At(w*i/20, y).RGBA()
			if b > r+64*257 {
				hits++
			}
		}
		if hits < 16 {
			continue
		}
		if last >= 0 {
			dy := (y - last) * 640 / h
			if dy >= 35 && dy <= 96 {
				return int32((last + y) * 320 / h)
			}
		}
		last = y
	}
	panic("no selected rows in workflow capture")
}

func exercise(ctx context.Context, c *appcore.Core, view *mygoui.LauncherUI, w *mygo.Window, sub, out string) {
	do := func(a appcore.Action) { check(c.DispatchSync(a)) }
	wait := func(step string, ready func(appcore.ViewModel) bool) appcore.ViewModel {
		until := time.Now().Add(9 * time.Second)
		for {
			vm := c.Snapshot()
			if ready(vm) {
				return vm
			}
			if time.Now().After(until) || ctx.Err() != nil {
				panic(fmt.Sprintf("%s: backend=%t location=%s rows=%d error=%v", step, vm.BackendConnected, vm.DirectoryState, len(vm.FlatResults), vm.ResultError))
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	capture := func(name string) []byte {
		time.Sleep(300 * time.Millisecond)
		data, e := w.CapturePage()
		check(e)
		assert(len(data) > 1024, "empty capture")
		// Synthetic captures are published as CI artifacts by the runner,
		// which has a different UID than the unprivileged GTK process.
		check(os.WriteFile(filepath.Join(out, name+".png"), data, 0644))
		fmt.Println("PASS", name)
		return data
	}
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	wait("index ready", func(v appcore.ViewModel) bool {
		return v.BackendConnected && len(v.Sources) == 1 && len(v.IndexStatuses) == 1 && v.IndexStatuses[0].Counts.Indexed >= 3
	})
	do(appcore.Action{Type: appcore.ActionSearchDirectory, NativeRoot: sub, Query: "probevar"})
	vm := wait("scoped query", func(v appcore.ViewModel) bool {
		return v.DirectoryState == appcore.LocationReady && len(v.FlatResults) == 2
	})
	ids := map[string]string{}
	for _, it := range vm.FlatResults {
		assert(filepath.Dir(it.NativePath) == sub, "escaped typed directory")
		ids[filepath.Ext(it.NativePath)] = it.ResultID
		do(appcore.Action{Type: appcore.ActionFileSelect, ResultID: it.ResultID})
	}
	vm = c.Snapshot()
	assert(len(vm.SelectedFiles) == 2 && vm.Preview == nil, "unexpected selection")
	backend := os.Getenv("GDK_BACKEND")
	seat := runtime.GOOS == "linux" && (backend == "x11" || backend == "wayland" && os.Getenv("DEZIROMENU_TEST_WAYLAND_SEAT") == "1")
	if os.Getenv("DEZIROMENU_SMOKE_NO_CLIPBOARD") != "1" && (hostedWindows() || seat) {
		xs := vm.TransferItems("")
		do(appcore.Action{Type: appcore.ActionFileTransfer, ItemAction: model.ActionCopyFiles})
		selection := capture("23-files")
		self, e := os.Executable()
		check(e)
		cmd := exec.CommandContext(ctx, exe(filepath.Dir(self), "transfer"), "read", xs[0].NativePath, xs[1].NativePath)
		cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
		check(cmd.Run())
		if os.Getenv("DEZIROMENU_SMOKE_DRAG") == "1" {
			rowY := selectionY(selection)
			for _, op := range []string{"cancel", "accept"} {
				handle := w.NativeHandle()
				done := make(chan error, 1)
				go func() {
					done <- driveDrag(ctx, handle, rowY, op, exe(filepath.Dir(self), "transfer"), xs[0].NativePath, xs[1].NativePath)
				}()
				active := false
			poll:
				for {
					select {
					case err := <-done:
						check(err)
						break poll
					case <-time.After(15 * time.Millisecond):
						active = active || view.FileDragActive()
					}
				}
				assert(active, "no active file drag: "+op)
				wait("drag release", func(v appcore.ViewModel) bool { return !view.FileDragActive() })
				assert(len(c.Snapshot().SelectedFiles) == 2, "lost selection: "+op)
				for _, x := range xs {
					info, err := os.Stat(x.NativePath)
					check(err)
					assert(info.Size() > 0, "lost source: "+op)
				}
				fmt.Println("PASS drag", op)
			}
		}
	} else {
		capture("23-files")
	}
	do(appcore.Action{Type: appcore.ActionFileMode, Enabled: false})
	do(appcore.Action{Type: appcore.ActionPreview, ResultID: ids[".txt"], Enabled: true})
	preview := func(kind, ext string) {
		state := wait("preview "+kind, func(v appcore.ViewModel) bool {
			return v.Preview != nil && v.Preview.Target == ids[ext] && (v.Preview.Data != nil || v.Preview.Error != "")
		})
		data := state.Preview.Data
		assert(data != nil && data.Kind == kind, "preview failed: "+state.Preview.Error)
		if kind == "text" {
			assert(strings.Contains(data.Text, "原生预览"), "wrong text")
		} else {
			assert(len(data.Image) > 0, "no decoded pixels")
		}
	}
	preview("text", ".txt")
	capture("24-preview-text")
	for _, ext := range []string{".png", ".txt", ".png", ".txt", ".png"} {
		do(appcore.Action{Type: appcore.ActionSelectResult, ResultID: ids[ext]})
	}
	preview("image", ".png")
	capture("25-preview-image")
	do(appcore.Action{Type: appcore.ActionPreview})
	assert(c.Snapshot().Preview == nil, "retained preview")
	do(appcore.Action{Type: appcore.ActionFolderTools, FolderOp: "jump", ResultID: ids[".txt"]})
	vm = wait("jump", func(v appcore.ViewModel) bool { return v.FolderSheet != nil && !v.FolderSheet.Busy })
	assert(vm.FolderSheet.Path == sub && !vm.FolderSheet.Failed, "incorrect jump fallback")
	capture("26-jump")
	do(appcore.Action{Type: appcore.ActionCloseModal})
	mygo.App.WhenReady(func() { view.NotifyHidden(); w.Hide() })
	wait("hide", func(v appcore.ViewModel) bool { return !v.PanelVisible })
	mygo.App.WhenReady(func() { w.Show(); view.NotifyShown() })
	wait("reopen", func(v appcore.ViewModel) bool { return v.PanelVisible && v.Preview == nil && v.FolderSheet == nil })
	capture("27-reopen")

	do(appcore.Action{Type: appcore.ActionSearchDirectory, NativeRoot: sub, Query: "renderprobe"})
	vm = wait("render documents", func(v appcore.ViewModel) bool {
		return v.DirectoryState == appcore.LocationReady && v.RawQuery == "renderprobe" && len(v.FlatResults) == 3
	})
	for _, it := range vm.FlatResults {
		ext := filepath.Ext(it.NativePath)
		do(appcore.Action{Type: appcore.ActionPreview, ResultID: it.ResultID, Enabled: true})
		ready := wait(ext, func(v appcore.ViewModel) bool {
			return v.Preview != nil && v.Preview.Target == it.ResultID && (v.Preview.Data != nil || v.Preview.Error != "")
		})
		doc := ready.Preview.Data
		assert(doc != nil && doc.Kind == "text" && doc.Text != "", "no preview source "+ext+" "+ready.Preview.Error)
		switch ext {
		case ".md":
			assert(strings.Contains(doc.Text, "预览工作台"), "markdown content")
		case ".typ":
			assert(strings.Contains(doc.Rendered, "# DeziroMenu") && len(doc.Formulas) == 1, "typst markup and formula")
		case ".svg":
			assert(len(doc.Image) > 0 && doc.Width > doc.Height, "svg drawing")
		default:
			panic("unexpected preview path")
		}
		capture("32-preview-" + ext[1:])
		do(appcore.Action{Type: appcore.ActionPreview})
	}

	// Preview each template without opening a browser or reading the clipboard.
	for i, tc := range []struct{ op, name, body, tpl, key, arg, want string }{
		{"new_link", "28-quicklink", "", "https://example.org/s?q={q}", "q", "你 & #", "https://example.org/s?q=%E4%BD%A0+%26+%23"},
		{"new_snippet", "29-snippet", "你好，{arg:person}", "", "person", "世界", "你好，世界"},
	} {
		do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: tc.op})
		e := c.Snapshot().LibrarySheet.Entry
		e.Title, e.Template = tc.name, tc.tpl
		do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "save", Entry: e, Body: tc.body})
		v := wait(tc.name+" save", func(v appcore.ViewModel) bool { return !v.LibraryBusy && len(v.Library.Entries) == i+1 })
		e = v.Library.Entries[i]
		do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "run", Entry: e})
		do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "expand", Entry: e, Input: map[string]any{tc.key: tc.arg}})
		v = wait(tc.name, func(v appcore.ViewModel) bool {
			return !v.TemplateBusy && v.LibrarySheet != nil && v.LibrarySheet.Page == "resolved"
		})
		assert(v.LibrarySheet.Preview == tc.want, "incorrect template: "+tc.name)
		capture(tc.name)
		do(appcore.Action{Type: appcore.ActionCloseModal})
	}

	path := filepath.Join(filepath.Dir(filepath.Dir(sub)), "书签.html")
	check(os.WriteFile(path, []byte(`<DL><DT><A HREF="https://example.org/">网站</A><DT><A HREF="https://example.org/">Repeat</A><DT><A HREF="javascript:alert()">Ignore</A></DL>`), 0600))
	do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "list"})
	do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "review_bookmarks", LibraryFrom: c.Snapshot().LibrarySheet, ImportPath: path})
	v := wait("bookmarks", func(v appcore.ViewModel) bool {
		return !v.LibraryBusy && v.LibrarySheet != nil && v.LibrarySheet.Bookmarks != nil
	})
	b := v.LibrarySheet.Bookmarks
	assert(len(v.Library.Entries) == 2 && b.Added == 1 && b.Rejected == 1, "invalid bookmark review")
	capture("30-bookmarks")
	check(os.Remove(path))
	do(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "import_bookmarks", LibraryFrom: v.LibrarySheet})
	wait("import snapshot", func(v appcore.ViewModel) bool { return !v.LibraryBusy && len(v.Library.Entries) == 3 })
	do(appcore.Action{Type: appcore.ActionCloseModal})
	if worker.ElevatedHost() {
		assert(c.DispatchSync(appcore.Action{Type: appcore.ActionExtension, Extension: appcore.ExtensionAction{Op: "new"}}) != nil, "elevated script editor")
		fmt.Println("PASS elevated extension guard; script execution skipped")
		return
	}
	run := func(a appcore.ExtensionAction) {
		if s := c.Snapshot().ExtensionSheet; s != nil {
			a.Sheet = s.ID
		}
		do(appcore.Action{Type: appcore.ActionExtension, Extension: a})
	}
	// Import the actual source shown in the editor. Never mutate the
	// manifest slice from the published snapshot.
	const program = `local m = require("deziromenu")
function run(args)
    local item = {id="one", title="测试结果"}
    item.actions = {{id="enter", title="Enter"}}
    return m.result.list{items={item}}
end`
	source := filepath.Join(filepath.Dir(path), "demo.lua")
	check(os.WriteFile(source, []byte(program), 0600))
	run(appcore.ExtensionAction{Op: "list"})
	run(appcore.ExtensionAction{Op: "import", Path: source})
	imported := wait("script import", func(v appcore.ViewModel) bool { return !v.ExtensionBusy && v.ExtensionSheet != nil }).ExtensionSheet
	check(os.Remove(source))
	assert(imported.Page == "edit" && imported.Code == program && imported.Result.Type == "", "unexpected execution on import")
	m := imported.Plugin.Manifest
	run(appcore.ExtensionAction{Op: "test", Manifest: m, Code: `function run(a) while true do end end`})
	run(appcore.ExtensionAction{Op: "cancel"})
	assert(!c.Snapshot().ExtensionBusy, "cancel did not reset busy state")
	run(appcore.ExtensionAction{Op: "test", Manifest: m, Code: imported.Code})
	v = wait("script", func(v appcore.ViewModel) bool { return !v.ExtensionBusy && v.ExtensionSheet != nil })
	s := v.ExtensionSheet
	assert(s.Error == "" && len(s.Result.Items) == 1 && s.Result.Items[0].Title == "测试结果", "script failed: "+s.Error)
	capture("31-script")
	mygo.App.WhenReady(func() { view.NotifyHidden(); w.Hide() })
	wait("close editor", func(v appcore.ViewModel) bool {
		return !v.PanelVisible && v.ExtensionSheet == nil && !v.ExtensionBusy && v.LibrarySheet == nil
	})
}
