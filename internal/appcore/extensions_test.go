package appcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	"github.com/qiyuanhuakai/deziromenu/tests/workertest"
)

func extensionCore(t *testing.T) *Core { return extensionCoreEngine(t, nil) }
func extensionCoreEngine(t *testing.T, engine EngineClient) *Core {
	t.Helper()
	return extensionCoreWithState(t, engine, workertest.Build(t), t.TempDir())
}

func extensionCoreWithState(t *testing.T, engine EngineClient, exe, stateDir string) *Core {
	t.Helper()
	c, e := New(CoreOptions{Desktop: newMockDesktop(), Engine: engine, WorkerPath: exe, Paths: persistence.Paths{StateDir: stateDir}, DisableReconnectLoop: true})
	if e != nil {
		t.Fatal(e)
	}
	c.Start(context.Background())
	t.Cleanup(c.Close)
	return c
}
func TestNativeScriptLifecycle(t *testing.T) {
	c := extensionCore(t)
	call := func(a ExtensionAction) *ExtensionSheet {
		t.Helper()
		if s := c.Snapshot().ExtensionSheet; s != nil {
			a.Sheet = s.ID
		}
		if err := c.DispatchSync(Action{Type: ActionExtension, Extension: a}); err != nil {
			t.Fatal(a.Op, err)
		}
		waitUntil(t, 8*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
		return c.Snapshot().ExtensionSheet
	}
	s := call(ExtensionAction{Op: "new"})
	if s == nil || s.Page != "edit" {
		t.Fatal(s)
	}
	m := s.Plugin.Manifest
	m.Name = "Examples"
	m.Commands[0].Title = "表格"
	m.Commands[0].Aliases = []string{"script"}
	m.Commands[0].Kind = command.View
	m.Commands[0].Expose = []string{command.UI, command.CLI}
	src := `local m=require("deziromenu")
 function run(a)
 local ctx=m.context()
 if ctx.action_id=="send" then return m.result.detail{title="已提交",text=a.name} end
 if ctx.item_id=="first" then
 return m.result.form{title="输入",fields={{name="name",type="text",required=true}},actions={{id="send",title="确认",kind="submit"}}}
 end
 return m.result.list{items={{id="first",title=a.text or "Test",actions={{id="enter",title="Enter"}}}}}
 end`
	bad := call(ExtensionAction{Op: "check", Manifest: m, Code: "function("})
	if !strings.HasPrefix(bad.Error, "LUA_SYNTAX") {
		t.Fatalf("syntax: %v", bad.Error)
	}
	test := call(ExtensionAction{Op: "test", Manifest: m, Code: src})
	if test.Error != "" || len(test.Result.Items) != 1 {
		t.Fatalf("test %s %#v", test.Error, test.Result)
	}
	s = call(ExtensionAction{Op: "save", Manifest: m, Code: src})
	if s.Page != "manage" || s.Plugin.Enabled || s.Error != "" {
		t.Fatalf("save %+v", s)
	}
	id := "plugin." + m.ID + ".run"
	if _, ok := c.Descriptor(id); ok {
		t.Fatal("registered before enabling")
	}
	s = call(ExtensionAction{Op: "change", Change: extension.Change{Operation: "enable"}})
	if !s.Plugin.Enabled {
		t.Fatal(s.Error)
	}
	if c.workers.Stats().LuaPID != 0 {
		t.Fatal("idle worker")
	}
	fromCLI, err := c.HandleMenu(t.Context(), menuapi.Request{Method: "commands.invoke", Caller: command.CLI, Command: command.Request{ID: id, Args: map[string]any{"text": "中文"}}})
	if err != nil || fromCLI.Outcome.Items[0].Title != "中文" || fromCLI.Outcome.Session != "" {
		t.Fatal(fromCLI, err)
	}
	s = call(ExtensionAction{Op: "run", ID: id})
	if s.Page != "invoke" {
		t.Fatal(s.Page)
	}
	s = call(ExtensionAction{Op: "submit", Args: map[string]any{"text": "中文"}})
	if s.Error != "" || s.Result.Type != "list" || s.Result.Items[0].Title != "中文" {
		t.Fatal(s.Error, s.Result)
	}
	s = call(ExtensionAction{Op: "event", ItemID: "first", ActionID: "enter"})
	if s.Error != "" || s.Result.Type != "form" {
		t.Fatal(s.Error, s.Result)
	}
	s = call(ExtensionAction{Op: "event", ActionID: "send"})
	if !strings.Contains(s.Error, "REQUIRES_INTERACTION") {
		t.Fatalf("invalid accepted: %v", s.Error)
	}
	s = call(ExtensionAction{Op: "event", ActionID: "send", Args: map[string]any{"name": "测试值"}})
	if s.Error != "" || s.Result.Text != "测试值" {
		t.Fatal(s.Error, s.Result)
	}
	old := s.ID
	if prev := call(ExtensionAction{Op: "back"}); prev.Result.Type != "form" {
		t.Fatal(prev)
	}
	if err := c.DispatchSync(Action{Type: ActionExtension, Extension: ExtensionAction{Op: "event", Sheet: old}}); !errors.Is(err, command.ErrStale) {
		t.Fatal("stale page", err)
	}
	if err := c.DispatchSync(Action{Type: ActionCloseModal}); err != nil {
		t.Fatal(err)
	}
	vm := c.Snapshot()
	if vm.Modal != ModalNone || vm.ExtensionSheet != nil || vm.ExtensionBusy || c.workers.Stats().LuaPID != 0 {
		t.Fatal("orphan page")
	}
	// The CLI cannot forge an invocation of an action from a previous page.
	_, err = c.HandleMenu(t.Context(), menuapi.Request{Method: "commands.invoke", Caller: command.CLI, Command: command.Request{ID: id, Session: old, ActionID: "send"}})
	if !errors.Is(err, command.ErrDenied) {
		t.Fatal(err)
	}
	call(ExtensionAction{Op: "manage", ID: m.ID})
	call(ExtensionAction{Op: "change", Change: extension.Change{Operation: "disable"}})
	if _, ok := c.Descriptor(id); ok {
		t.Fatal("disabled command registered")
	}
	if c.Snapshot().Scope != model.ScopeAll {
		t.Fatal("scope changed by plugin")
	}
}

// Exercise the same Close as an installer-triggered menu shutdown with
// one real process blocked inside a broker call and another invocation queued.
func TestUpgradeClosesActiveAndQueuedWorker(t *testing.T) {
	c := extensionCore(t)
	done := make(chan error, 2)
	active := make(chan int, 1)
	job := worker.Job{Code: []byte(`return require("deziromenu").storage.get("hold")`)}
	run := func() {
		_, err := c.workers.Run(t.Context(), "execute", job, func(ctx context.Context, _ worker.Call) (any, error) {
			active <- c.workers.Stats().LuaPID
			<-ctx.Done()
			return nil, ctx.Err()
		})
		done <- err
	}
	go run()
	var pid int
	select {
	case pid = <-active:
		if pid <= 0 {
			t.Fatal("expected native worker")
		}
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("no worker callback")
	}
	go run()
	waitUntil(t, time.Second, func() bool { return c.workers.Stats().Admitted == 2 })
	c.Close()
	for range 2 {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if st := c.workers.Stats(); st.Admitted != 0 || st.LuaPID != 0 || st.ToolPID != 0 || st.PreviewPID != 0 {
		t.Fatal(st)
	}
	if _, e := c.workers.Run(t.Context(), "execute", job, nil); !errors.Is(e, context.Canceled) {
		t.Fatal("late work accepted", e)
	}
	if err := os.Remove(c.workers.Path); err != nil {
		t.Fatal("worker image still locked", err)
	}
}

// Wait for the request to reach a separate worker, not just the debounce.
// The fixture deliberately sends a normal response *after* cancellation.
func TestSupersededProviderAfterWorkerStart(t *testing.T) {
	c := extensionCoreWithState(t, nil, workertest.Reply(t), t.TempDir())
	op := func(a ExtensionAction, wait bool) *ExtensionSheet {
		t.Helper()
		if s := c.Snapshot().ExtensionSheet; s != nil {
			a.Sheet = s.ID
		}
		if err := c.DispatchSync(Action{Type: ActionExtension, Extension: a}); err != nil {
			t.Fatal(a.Op, err)
		}
		if wait {
			waitUntil(t, 5*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
		}
		return c.Snapshot().ExtensionSheet
	}
	m := op(ExtensionAction{Op: "new"}, true).Plugin.Manifest
	m.Commands[0].Kind = command.Query
	s := op(ExtensionAction{Op: "save", Manifest: m, Code: extension.ExampleCode}, true)
	if s == nil || s.Page != "manage" {
		t.Fatalf("save: %+v", s)
	}
	op(ExtensionAction{Op: "change", Change: extension.Change{Operation: "enable"}}, true)
	s = op(ExtensionAction{Op: "run", ID: "plugin." + m.ID + ".run"}, true)
	if s.Page != "query" || s.Result.Text != "ok" {
		t.Fatalf("open: %+v", s)
	}
	marker := filepath.Join(filepath.Dir(c.workers.Path), "awaiting-cancel")
	slow := func() {
		t.Helper()
		op(ExtensionAction{Op: "query", Args: map[string]any{"text": "wait"}}, false)
		waitUntil(t, 4*time.Second, func() bool { _, e := os.Stat(marker); return e == nil && c.workers.Stats().LuaPID > 0 })
		if e := os.Remove(marker); e != nil {
			t.Fatal(e)
		}
	}
	slow()
	s = op(ExtensionAction{Op: "query", Args: map[string]any{"text": "new"}}, true)
	if s.Result.Text != "ok" || s.Args["text"] != "new" || s.Error != "" || c.workers.Stats().Cancelled != 1 {
		t.Fatal(s, c.workers.Stats())
	}
	slow()
	op(ExtensionAction{Op: "back"}, true)
	waitUntil(t, 2*time.Second, func() bool { return c.workers.Stats().LuaPID == 0 })
	s = c.Snapshot().ExtensionSheet
	if s == nil || s.Page != "manage" || s.Result.Text != "" || c.workers.Stats().Cancelled != 2 {
		t.Fatal(s, c.workers.Stats())
	}

	// Reopen and disable from a second caller while the worker is busy.
	// The cancelled worker intentionally writes a valid late reply.
	s = op(ExtensionAction{Op: "run", ID: "plugin." + m.ID + ".run"}, true)
	if s == nil || s.Page != "query" || s.Result.Text != "ok" {
		t.Fatalf("reopen: %+v", s)
	}
	slow()
	if e := c.extensions.Change(context.Background(), extension.Change{ID: m.ID, Revision: s.Plugin.Revision, Operation: "disable"}); e != nil {
		t.Fatal(e)
	}
	waitUntil(t, 4*time.Second, func() bool {
		return c.workers.Stats().LuaPID == 0 && !c.Snapshot().ExtensionBusy
	})
	s = c.Snapshot().ExtensionSheet
	if s == nil || s.Page != "manage" || s.Plugin.Enabled || s.Result.Text != "" || s.Error != "TARGET_CHANGED" || c.workers.Stats().Cancelled != 3 {
		t.Fatal(s, c.workers.Stats())
	}
}

func TestExtensionShortcutChangesApplyWithoutRestart(t *testing.T) {
	updates := make(chan []extension.Shortcut, 8)
	c, err := New(CoreOptions{Desktop: newMockDesktop(), WorkerPath: workertest.Build(t), Paths: persistence.Paths{StateDir: t.TempDir()}, DisableReconnectLoop: true, OnCommandShortcuts: func(s []extension.Shortcut) { updates <- s }})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(context.Background())
	t.Cleanup(c.Close)
	s := enableBuiltin(t, c, "text-tools")
	d := s.Plugin.Descriptor(s.Plugin.Manifest.Commands[0])
	extensionCall(t, c, ExtensionAction{Op: "shortcut", ID: d.ID})
	want := extension.Shortcut{ID: d.ID, Combo: "Ctrl+Alt+9"}
	extensionCall(t, c, ExtensionAction{Op: "change", Change: extension.Change{Operation: "shortcut", Shortcut: want}})
	select {
	case got := <-updates:
		if len(got) != 1 || got[0] != want {
			t.Fatal(got)
		}
	default:
		t.Fatal("new binding did not reach desktop")
	}
	extensionCall(t, c, ExtensionAction{Op: "change", Change: extension.Change{Operation: "disable"}})
	select {
	case got := <-updates:
		if len(got) != 0 {
			t.Fatal(got)
		}
	default:
		t.Fatal("disabled binding was not released")
	}
}

// Return and revocation can cross paths between a worker's final lease
// verification and the UI event queue, even when no second query is sent.
func TestExtensionRevokedBetweenReplyAndDisplay(t *testing.T) {
	c := extensionCore(t)
	s := enableBuiltin(t, c, "text-tools")
	i := s.Plugin
	d := i.Descriptor(i.Manifest.Commands[0])
	page := &ExtensionSheet{ID: "cmd", Page: "invoke", Descriptor: d, Plugin: i}
	result := &ExtensionSheet{Page: "result", Descriptor: d, Plugin: i, Result: command.Outcome{Type: "text", Text: "late reply"}}
	if e := c.extensions.Change(context.Background(), extension.Change{ID: i.Manifest.ID, Revision: i.Revision, Operation: "disable"}); e != nil {
		t.Fatal(e)
	}
	// The revocation was already published by a separate internal event.
	view := &Core{extensions: c.extensions, extSeq: 2}
	view.vm = ViewModel{Modal: ModalExtensions, ExtensionSheet: page, ExtensionBusy: true, Extensions: c.extensions.Snapshot()}
	view.finishExtensionLocked(&extensionReply{seq: 2, next: result}, nil)
	if view.vm.ExtensionBusy || view.vm.ExtensionSheet == nil || view.vm.ExtensionSheet.Result.Text != "" || view.vm.ExtensionSheet.Error != "TARGET_CHANGED" {
		t.Fatalf("stale result displayed: %+v", view.vm.ExtensionSheet)
	}
}
