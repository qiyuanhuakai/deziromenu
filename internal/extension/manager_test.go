package extension

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func manifest(id string) Manifest {
	return Manifest{ID: id, Name: "演示", Version: "1.0.0", API: 1, Runtime: "moelua", Entry: "main.lua", License: "MIT",
		Commands:    []Command{{ID: "run", Title: "测试", Handler: "run", Kind: command.Action, Keywords: []string{"test"}, Aliases: []string{"dev"}, Args: []command.Arg{{Name: "text", Type: "text", Required: true}}}},
		Permissions: []Permission{{"clipboard.write", "", "Copy output"}, {"fs.read", "selected_directory", "Project list"}, {"storage.private", "", "Private settings"}}}
}
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func pack(t *testing.T, m Manifest, s string) *Package {
	t.Helper()
	p, e := Script(m, []byte(s))
	must(t, e)
	return p
}
func buildWorker(t *testing.T) *worker.Supervisor {
	t.Helper()
	path := filepath.Join(t.TempDir(), "deziromenu-worker")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if out, err := exec.Command("go", "build", "-tags", "moeluanojit", "-o", path, "../../cmd/deziromenu-worker").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	s := worker.New(path)
	t.Cleanup(s.Close)
	return s
}

func TestManifestArchive(t *testing.T) {
	m := manifest("script.one")
	ctx := t.Context()
	p := pack(t, m, "return 'ok'")
	b, e := p.archive()
	must(t, e)
	q, e := unpack(ctx, b)
	must(t, e)
	if q.Digest != p.Digest {
		t.Fatal("digest")
	}
	body, e := m.Bytes()
	must(t, e)
	for _, invalid := range []string{"extra=5\n" + string(body), strings.Replace(string(body), "moelua", "os", 1), strings.Replace(string(body), "1.0.0", "v1", 1), strings.Replace(string(body), "selected_directory", "/", 1)} {
		if _, e := ParseManifest([]byte(invalid)); e == nil {
			t.Error(invalid)
		}
	}
	for _, extra := range []string{"../outside", "/abs", "C:/x", "a/../b", "a//b", "a\\b", "main.lua", "MAIN.lua", "other.dll", "precompiled.luac", "nest.dzplugin", "CON.txt", "LPT1.md", "data:ads", "a .txt/../x", "link.txt", "A.txt", "large.txt", "huge.lua", "bad.lua", "assets/unsafe.txt", "meta.txt/other.txt"} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		put := func(n string, data []byte, mode os.FileMode, method uint16) {
			h := &zip.FileHeader{Name: n, Method: method}
			h.SetMode(mode)
			f, e := w.CreateHeader(h)
			must(t, e)
			_, e = f.Write(data)
			must(t, e)
		}
		for k, v := range p.files {
			put(k, v, 0600, zip.Store)
		}
		for _, k := range []string{"a.txt", "Assets/icon.txt", "meta.txt"} {
			put(k, []byte("test"), 0600, zip.Store)
		}
		switch extra {
		case "link.txt":
			put(extra, []byte("../test"), os.ModeSymlink|0777, zip.Store)
		case "large.txt":
			put(extra, bytes.Repeat([]byte{'a'}, 112<<10), 0600, zip.Deflate)
		case "huge.lua":
			put(extra, bytes.Repeat([]byte{'a'}, MaxSource+1), 0600, zip.Store)
		case "bad.lua":
			put(extra, []byte("\x1bLua"), 0600, zip.Store)
		default:
			put(extra, []byte("test"), 0600, zip.Store)
		}
		must(t, w.Close())
		if _, e = unpack(ctx, buf.Bytes()); e == nil {
			t.Errorf("accepted %q", extra)
		}
	}
}
func TestPluginLifecycle(t *testing.T) {
	sup := buildWorker(t)
	base := t.TempDir()
	mgr := Open(base, nil, sup)
	ctx := t.Context()
	if _, e := os.Stat(mgr.dir); !os.IsNotExist(e) {
		t.Fatal("store must be lazy")
	}
	m := manifest("script.one")
	script := `local menu=require('deziromenu')
 function run(a)
 if a.text=="get" then return menu.storage.get("value") end
 if a.text=="set" then menu.storage.set("value","kept");return "OK" end
 if a.text=="copy" then menu.clipboard.write_text("hello");return "Copied" end
 if a.text=="list" then return menu.fs.list(menu.context().scopes["fs.read"],3).items[1].name end
 if a.text=="view" then return menu.result.list{items={{id="stable", title="Demo",actions={{id="open",title="open"}}}}} end
 return a.text
 end`
	p := pack(t, m, script)
	must(t, mgr.Install(ctx, p, ""))
	if len(mgr.Snapshot().Public()) != 0 || sup.Stats().LuaPID != 0 {
		t.Fatal("disabled plugin active")
	}
	current := func() Installed {
		v, ok := mgr.Snapshot().Find(m.ID)
		if !ok {
			t.Fatal("missing plugin")
		}
		return v
	}
	apply := func(op, cap, duration, path string) {
		t.Helper()
		i := current()
		must(t, mgr.Change(ctx, Change{ID: i.Manifest.ID, Revision: i.Revision, Operation: op, Caller: command.UI, Capability: cap, Duration: duration, Path: path}))
	}
	apply("enable", "", "", "")
	if d := mgr.Snapshot().Public(); len(d) != 1 || d[0].ID != "plugin.script.one.run" || sup.Stats().LuaPID != 0 {
		t.Fatal(d)
	}
	host := func(_ context.Context, g Grant, c worker.Call) (any, error) {
		if c.Capability != "clipboard.write" || g.Caller != command.UI || c.Args[0] != "hello" {
			t.Errorf("invalid call %v %v", g, c)
		}
		return true, nil
	}
	invoke := func(text string) Invocation {
		return Invocation{Request: command.Request{ID: "plugin.script.one.run", Caller: command.UI, Revision: current().Revision, Args: map[string]any{"text": text}}}
	}
	run := func(text, want string) {
		t.Helper()
		o, e := mgr.Run(ctx, invoke(text), host)
		if want == "denied" {
			if e == nil || !strings.Contains(e.Error(), "PERMISSION_REQUIRED") {
				t.Fatalf("%s allowed %v %v", text, o, e)
			}
			return
		}
		if e != nil || o.Text != want {
			t.Fatalf("%s: got %+v err=%v", text, o, e)
		}
	}
	run("你好", "你好")
	run("copy", "denied")
	run("set", "OK")
	apply("grant", "clipboard.write", Once, "")
	run("copy", "Copied")
	run("copy", "denied")
	root := t.TempDir()
	must(t, os.WriteFile(filepath.Join(root, "demo.txt"), []byte("ok"), 0600))
	apply("grant", "fs.read", Always, root)
	apply("grant", "clipboard.write", Session, "")
	run("copy", "Copied")
	mgr = Open(base, nil, sup)
	if len(current().Grants) != 1 {
		t.Fatal("transient grant persisted")
	}
	run("copy", "denied")
	run("list", "demo.txt")
	run("get", "kept")
	o, e := mgr.Run(ctx, invoke("view"), nil)
	must(t, e)
	request := invoke("view")
	request.Page = &o
	request.Session = o.Session
	request.ActionID = "open"
	request.ItemID = "forged"
	request.Args = nil
	if _, e = mgr.Run(ctx, request, nil); !errors.Is(e, command.ErrStale) {
		t.Fatal(e)
	}
	apply("grant", "clipboard.write", Session, "")
	called, done := make(chan struct{}), make(chan error, 1)
	inv := invoke("copy")
	go func() {
		_, e := mgr.Run(ctx, inv, func(ctx context.Context, g Grant, c worker.Call) (any, error) {
			close(called)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		done <- e
	}()
	select {
	case <-called:
	case <-time.After(4 * time.Second):
		t.Fatal("callback unavailable")
	}
	apply("revoke", "", "", "")
	select {
	case e := <-done:
		if e == nil {
			t.Error("accepted stale response")
		}
	case <-time.After(time.Second):
		t.Fatal("in-flight callback survived revoke")
	}
	if sup.Stats().LuaPID != 0 {
		t.Fatal("orphan worker")
	}
	old := current()
	broken := pack(t, m, "@! not Lua")
	if mgr.Install(ctx, broken, old.Revision) == nil || current().Digest != p.Digest || !current().Enabled {
		t.Fatal("bad upgrade")
	}
	m.Version = "2.0.0"
	p2 := pack(t, m, "function run(a) return 'v2' end")
	must(t, mgr.Install(ctx, p2, old.Revision))
	if current().Enabled || current().Previous.Digest != p.Digest || len(current().Grants) != 0 {
		t.Fatal("retained authority")
	}
	if _, e = mgr.Run(ctx, inv, nil); !errors.Is(e, command.ErrStale) {
		t.Fatal(e)
	}
	apply("enable", "", "", "")
	run("test", "v2")
	apply("rollback", "", "", "")
	apply("enable", "", "", "")
	run("get", "kept")
	apply("remove", "", "", "")
	if len(mgr.Snapshot().Items) != 0 {
		t.Fatal("not removed")
	}
	for _, path := range []string{mgr.data(m.ID), mgr.object(p.Digest), mgr.object(p2.Digest)} {
		if _, e := os.Stat(path); !os.IsNotExist(e) {
			t.Error(path, e)
		}
	}
	if _, e := os.Stat(filepath.Join(root, "demo.txt")); e != nil {
		t.Error("touched user data", e)
	}
	must(t, os.WriteFile(mgr.index(), []byte(`{"schema_version":99}`), 0600))
	if !Open(base, nil, nil).Snapshot().ReadOnly {
		t.Fatal("future format overwritten")
	}
}

func TestGitBrokerNarrowExecution(t *testing.T) {
	i := Installed{Version: Version{Manifest: manifest("script.example")}, Enabled: true, Revision: "1"}
	m := new(Manager)
	m.current.Store(&Catalog{Schema: 1, Items: []Installed{i}})
	calls := 0
	host := func(_ context.Context, g Grant, c worker.Call) (any, error) {
		calls++
		if c.Capability != "process.run" || g.Caller != command.UI || len(c.Args) != 0 {
			t.Fatal("host received unchecked arguments")
		}
		return true, nil
	}
	ctx := t.Context()
	lease := func(caller string, write, preview bool, sha string) worker.Broker {
		g := Grant{Capability: "process.run", Caller: caller, ToolDigest: sha}
		l := &Lease{m: m, ctx: ctx, inst: i, caller: caller, grants: map[string]Grant{"process.run": g}}
		return l.broker(host, write, preview)
	}
	sha := strings.Repeat("a", 64)
	call := func(spec any) worker.Call { return worker.Call{Capability: "process.run", Args: []any{spec}} }
	good := call(map[string]any{"tool": "git", "args": []any{"--version"}})
	for _, b := range []worker.Broker{lease(command.CLI, true, false, sha), lease(command.MCP, true, false, sha), lease(command.UI, false, false, sha), lease(command.UI, true, true, sha), lease(command.UI, true, false, "")} {
		if _, e := b(ctx, good); !errors.Is(e, command.ErrDenied) {
			t.Fatalf("missing authority: %v", e)
		}
	}
	b := lease(command.UI, true, false, sha)
	for _, spec := range []any{"git --version", map[string]any{"tool": "git", "args": []any{"--version", "extra"}}, map[string]any{"tool": "git", "args": []any{"status"}}, map[string]any{"tool": "git", "args": []any{"--version"}, "cwd": "other"}, map[string]any{"tool": "unknown", "args": []any{"--version"}}} {
		if _, e := b(ctx, call(spec)); !errors.Is(e, command.ErrUnsupported) {
			t.Fatalf("extra command accepted %v", e)
		}
	}
	if _, e := b(ctx, good); e != nil {
		t.Fatal(e)
	}
	if _, e := b(ctx, good); !errors.Is(e, command.ErrLimit) || calls != 1 {
		t.Fatal("duplicate invocation")
	}
}

func TestNativePreviewerIsDeclarative(t *testing.T) {
	base := Command{ID: "full", Title: "Preview", Kind: command.View, Renderer: "native", Kinds: []string{"app", "file", "folder", "content_hit"}}
	makeManifest := func() Manifest {
		m := manifest("test.preview")
		m.Commands = nil
		m.Permissions = nil
		m.Previewers = []Command{base}
		return m
	}
	m := makeManifest()
	must(t, m.Validate())
	for _, edit := range []func(*Command){
		func(c *Command) { c.Handler = "callback" },
		func(c *Command) { c.Renderer = "custom" },
		func(c *Command) { c.Kind = command.Action },
		func(c *Command) { c.Kinds = nil },
		func(c *Command) { c.Expose = []string{command.MCP} },
		func(c *Command) { c.Args = []command.Arg{{Name: "file", Type: "text"}} },
		func(c *Command) { c.Renderer = ""; c.Handler = "run" }, // Lua needs file types.
	} {
		x := makeManifest()
		edit(&x.Previewers[0])
		if e := x.Validate(); !errors.Is(e, ErrManifest) {
			t.Fatal("invalid preview manifest", x.Previewers, e)
		}
	}
	x := makeManifest()
	x.Previewers = nil
	x.Commands = []Command{base}
	if e := x.Validate(); !errors.Is(e, ErrManifest) {
		t.Fatal("renderer accepted outside previewer", e)
	}
	item := Installed{Version: Version{Manifest: m}, Enabled: true, Revision: "R"}
	mgr := new(Manager)
	mgr.current.Store(&Catalog{Items: []Installed{item}})
	if len(mgr.Snapshot().Public()) != 0 {
		t.Fatal("renderer exposed as generic command")
	}
	for _, caller := range []string{command.UI, command.CLI, command.MCP} {
		inv := Invocation{Request: command.Request{ID: item.Descriptor(base).ID, Revision: item.Revision, Caller: caller}, Selected: map[string]any{"kind": "app"}, Preview: true}
		if _, e := mgr.Run(t.Context(), inv, nil); !errors.Is(e, command.ErrDenied) {
			t.Fatal(caller, e)
		}
	}
}
