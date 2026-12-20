package appcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/tests/workertest"
)

func TestPluginExamplesAndExplicitTargets(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "你好.MD")
	if err := os.WriteFile(file, []byte("hello 世界"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"old", "new", "最新"} {
		if e := os.Mkdir(filepath.Join(root, folder), 0700); e != nil {
			t.Fatal(e)
		}
	}
	item := transferItem(file, false)
	eng := newMockEngine()
	eng.searchFn = func(_ context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Items: []model.SearchItem{item}, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}}, nil
	}
	c := extensionCoreEngine(t, eng)
	act := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(a.Type, a.Extension.Op, err)
		}
	}
	op := func(a ExtensionAction, wait bool) *ExtensionSheet {
		t.Helper()
		if s := c.Snapshot().ExtensionSheet; s != nil {
			a.Sheet = s.ID
		}
		act(Action{Type: ActionExtension, Extension: a})
		if wait {
			waitUntil(t, 8*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
		}
		n := c.Snapshot().ExtensionSheet
		if n != nil && n.Error != "" {
			t.Fatalf("%s -> %s %s", a.Op, n.Page, n.Error)
		}
		return n
	}
	call := func(a ExtensionAction) *ExtensionSheet { t.Helper(); return op(a, true) }
	grant := func() {
		t.Helper()
		call(ExtensionAction{Op: "permissions"})
		call(ExtensionAction{Op: "approve", Change: extension.Change{Capability: "fs.read"}})
		call(ExtensionAction{Op: "change", Change: extension.Change{Operation: "grant", Capability: "fs.read", Caller: command.UI, Duration: extension.Session, Path: root}})
	}
	invoke := func(name string) (menuapi.Response, error) {
		return c.HandleMenu(t.Context(), menuapi.Request{Method: "commands.invoke", Caller: command.CLI, Command: command.Request{ID: "plugin.example." + name, Args: map[string]any{"text": "   甲  "}}})
	}
	for _, name := range []string{"local-text", "greetings", "projects", "text-preview"} {
		path, e := filepath.Abs("../../docs/plugin-sdk/examples/" + name)
		if e != nil {
			t.Fatal(e)
		}
		call(ExtensionAction{Op: "list"})
		s := call(ExtensionAction{Op: "inspect", Path: path})
		if s.Page != "review" || s.Plugin.Manifest.ID != "example."+name {
			t.Fatal(s.Page)
		}
		s = call(ExtensionAction{Op: "accept_package"})
		if s.Page != "manage" || s.Plugin.User || s.Plugin.Enabled || len(s.Plugin.Grants) > 0 {
			t.Fatal(s)
		}
		if name == "local-text" {
			if _, e = invoke("local-text.trim"); menuapi.Code(e) != "PLUGIN_DISABLED" {
				t.Fatal(e)
			}
		}
	}
	if len(c.extensions.Snapshot().Public()) != 0 || c.workers.Stats().LuaPID != 0 {
		t.Fatal("disabled plugins active")
	}
	listing, e := c.HandleMenu(t.Context(), menuapi.Request{Method: "plugins.list", Caller: command.CLI, Limit: 2, Query: "example"})
	if e != nil || len(listing.Plugins) != 2 || listing.Next != 2 {
		t.Fatal(listing, e)
	}
	for _, name := range []string{"local-text", "greetings", "projects", "text-preview"} {
		call(ExtensionAction{Op: "manage", ID: "example." + name})
		s := call(ExtensionAction{Op: "change", Change: extension.Change{Operation: "enable"}})
		if !s.Plugin.Enabled {
			t.Fatal("not enabled")
		}
		switch name {
		case "local-text":
			out, e := invoke("local-text.trim")
			if e != nil || out.Outcome.Text != "甲" {
				t.Fatal(out, e)
			}
		case "greetings":
			s = call(ExtensionAction{Op: "run", ID: "plugin.example.greetings.greet"})
			if len(s.Result.Items) != 2 {
				t.Fatal(s.Result)
			}
			s = call(ExtensionAction{Op: "event", ItemID: "zh", ActionID: "enter"})
			if s.Result.Type != "form" {
				t.Fatal(s.Result)
			}
			s = call(ExtensionAction{Op: "event", ActionID: "zh", Args: map[string]any{"name": "世界"}})
			if s.Result.Text != "你好，世界！" {
				t.Fatal(s.Result)
			}
			s = call(ExtensionAction{Op: "event", ActionID: "copy"})
			if s.Page != "confirm_action" || s.Confirm.Text != "你好，世界！" {
				t.Fatal(s)
			}
			call(ExtensionAction{Op: "back"})
		case "projects":
			grant()
			s = call(ExtensionAction{Op: "run", ID: "plugin.example.projects.find"})
			if s.Page != "query" || len(s.Result.Items) != 3 {
				t.Fatal(s.Result)
			}
			previous := s.Result.Session
			for _, text := range []string{"old", "new", "最新"} {
				op(ExtensionAction{Op: "query", Args: map[string]any{"query": text}}, false)
			}
			waitUntil(t, 6*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
			s = c.Snapshot().ExtensionSheet
			if s.Error != "" || len(s.Result.Items) != 1 || s.Result.Items[0].Title != "最新" || s.Result.Session == previous {
				t.Fatal(s.Error, s.Result)
			}
			if err := c.DispatchSync(Action{Type: ActionExtension, Extension: ExtensionAction{Op: "event", Sheet: s.ID, Session: previous, ActionID: "select"}}); !errors.Is(err, command.ErrStale) {
				t.Fatal(err)
			}
			op(ExtensionAction{Op: "query", Args: map[string]any{"query": "old"}}, false)
			call(ExtensionAction{Op: "back"})
			if c.Snapshot().ExtensionSheet.Page != "manage" {
				t.Fatal("lost parent")
			}
		case "text-preview":
			if len(s.Plugin.Manifest.Permissions) != 0 {
				t.Fatal("native preview must not ask to read a directory")
			}
		}
	}
	act(Action{Type: ActionCloseModal})
	act(Action{Type: ActionOpenSearch})
	act(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	act(Action{Type: ActionSetQuery, Query: "md"})
	waitUntil(t, 5*time.Second, func() bool { return len(c.Snapshot().FlatResults) == 1 })
	choices := ExtensionItems(c.Snapshot().Extensions, item)
	if len(choices) != 2 || choices[0].Preview || !choices[1].Preview || c.workers.Stats().LuaPID != 0 {
		t.Fatal(choices)
	}
	if options := ExtensionItems(c.Snapshot().Extensions, transferItem(filepath.Join(root, "a.bin"), false)); len(options) != 2 || !options[1].Preview {
		t.Fatal(options)
	}
	a := ExtensionAction{Op: "context", ItemID: item.ResultID, Revision: choices[0].Revision, ID: choices[0].ID}
	s := call(a)
	if s.Result.Text != "你好.MD" {
		t.Fatal(s.Result)
	}
	act(Action{Type: ActionCloseModal})
	a.ID = choices[1].ID
	act(Action{Type: ActionPreview, Enabled: true, ResultID: item.ResultID, Extension: a})
	waitUntil(t, 6*time.Second, func() bool { s := c.Snapshot().Preview; return s != nil && (s.Data != nil || s.Error != "") })
	snap := c.Snapshot()
	if snap.Preview.Error != "" || snap.Preview.Data.Text != "hello 世界" || snap.Preview.Plugin != a.ID {
		t.Fatal(snap.Preview)
	}
	act(Action{Type: ActionPanelHidden})
	if c.Snapshot().Preview != nil || c.workers.Stats().LuaPID != 0 {
		t.Fatal("worker still active")
	}

	// Reopen the persisted catalog with an executable that records every
	// launch, so a worker that exits between two snapshots is detectable.
	c.Close()
	t.Run("cold discovery", func(t *testing.T) {
		reopened := extensionCoreWithState(t, nil, workertest.Reply(t), c.opts.Paths.StateDir)
		marker := filepath.Join(filepath.Dir(reopened.workers.Path), "worker-starts")
		if err := reopened.DispatchSync(Action{Type: ActionOpenSearch}); err != nil {
			t.Fatal(err)
		}
		if err := reopened.DispatchSync(Action{Type: ActionSetQuery, Query: "> trim"}); err != nil {
			t.Fatal(err)
		}
		if !reopened.Snapshot().CommandMode {
			t.Fatal("not in command mode")
		}
		plugins, err := reopened.HandleMenu(t.Context(), menuapi.Request{Method: "plugins.list", Caller: command.CLI, Limit: 20})
		if err != nil || len(plugins.Plugins) != 4 {
			t.Fatal("plugins", plugins, err)
		}
		for _, p := range plugins.Plugins {
			if !p.Enabled {
				t.Fatal("lost enabled plugin", p.ID)
			}
		}
		const id = "plugin.example.local-text.trim"
		rows, err := reopened.HandleMenu(t.Context(), menuapi.Request{Method: "commands.list", Caller: command.CLI, Query: id, Limit: 10})
		if err != nil || len(rows.Commands) != 1 || rows.Commands[0].ID != id {
			t.Fatal(rows, err)
		}
		if _, err = os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("discovery started a worker", err)
		}
		reply, err := reopened.HandleMenu(t.Context(), menuapi.Request{Method: "commands.invoke", Caller: command.CLI, Command: command.Request{ID: id, Args: map[string]any{"text": "hello"}}})
		if err != nil || reply.Outcome == nil || reply.Outcome.Text != "ok" {
			t.Fatal(reply, err)
		}
		reopened.Close()
		if data, err := os.ReadFile(marker); err != nil || len(data) != 1 {
			t.Fatal("expected exactly one worker for one action", data, err)
		}
	})
}
