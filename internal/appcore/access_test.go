package appcore

import (
	"context"
	"encoding/json"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMenuAccessRevisionsAndPrivacy(t *testing.T) {
	c := extensionCore(t)
	tmp, e := os.MkdirTemp("", "mcp-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(tmp)
	paths := persistence.Paths{ConfigDir: tmp, RuntimeDir: tmp}
	srv, e := menuapi.Listen(t.Context(), paths, c.HandleMenu)
	if e != nil {
		t.Fatal(e)
	}
	defer srv.Close()
	act := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(a.Type, a.Extension.Op, err)
		}
	}
	act(Action{Type: ActionOpenSearch})
	ext := func(a ExtensionAction) *ExtensionSheet {
		t.Helper()
		if s := c.Snapshot().ExtensionSheet; s != nil {
			a.Sheet = s.ID
		}
		act(Action{Type: ActionExtension, Extension: a})
		waitUntil(t, 8*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
		s := c.Snapshot().ExtensionSheet
		if s == nil || s.Error != "" {
			t.Fatalf("%s: %v", a.Op, s)
		}
		return s
	}
	revision := func() string { return c.Snapshot().Access.Revision }
	change := func(a AccessChange) {
		t.Helper()
		before := revision()
		ext(ExtensionAction{Op: "access_change", Access: a})
		if revision() == "" || revision() == before {
			t.Fatal("no new policy")
		}
	}
	allow := func(id string, run bool) string {
		t.Helper()
		for _, v := range c.Snapshot().ExtensionSheet.AccessChoices {
			if v.Item.ID == id {
				change(AccessChange{Op: "item", ID: id, Revision: v.Item.Revision, Execute: run})
				return v.Item.Revision
			}
		}
		t.Fatal("missing choice", id)
		return ""
	}
	call := func(policy, method, id, rev string, args map[string]any, expect bool) menuapi.Response {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		r, e := menuapi.Call(ctx, paths, menuapi.Request{Caller: command.MCP, Method: method, Policy: policy, Command: command.Request{ID: id, Revision: rev, Args: args}})
		if expect != (e == nil) || !expect && menuapi.Code(e) != command.ErrDenied.Error() {
			t.Fatalf("%s %s allowed=%v => %+v %v", method, id, expect, r, e)
		}
		return r
	}
	call("", "commands.list", "", "", nil, false)
	act(Action{Type: ActionLibrary, LibraryOp: "new_snippet"})
	snippet := c.Snapshot().LibrarySheet.Entry
	snippet.Title = "Public name"
	act(Action{Type: ActionLibrary, LibraryOp: "save", Entry: snippet, Body: "do-not-project"})
	waitUntil(t, 2*time.Second, func() bool { return len(c.Snapshot().Library.Entries) == 1 })
	snippet = c.Snapshot().Library.Entries[0]
	act(Action{Type: ActionCloseModal})
	ext(ExtensionAction{Op: "access"})
	allow(snippet.ID, false)
	out := call(revision(), "snippets.list", "", "", nil, true)
	b, _ := json.Marshal(out)
	if len(out.Entries) != 1 || out.Entries[0].Title != snippet.Title || strings.Contains(string(b), "do-not-project") {
		t.Fatalf("snippet projection %s", b)
	}
	r := allow("core.version", false)
	old := revision()
	call(old, "commands.invoke", "core.version", r, nil, false)
	allow("core.version", true)
	call(old, "commands.list", "", "", nil, false)
	call(revision(), "commands.invoke", "core.version", "past", nil, false)
	out = call(revision(), "commands.invoke", "core.version", r, nil, true)
	if out.Execution == nil || out.Execution.Status != "executed" || !strings.HasPrefix(out.Execution.Text, "DeziroMenu v") {
		t.Fatal(out)
	}
	rs := allow("core.settings", true)
	out = call(revision(), "commands.invoke", "core.settings", rs, nil, true)
	if out.Execution == nil || out.Execution.Status != "requires_interaction" {
		t.Fatal(out)
	}
	call(revision(), "plugins.list", "", "", nil, false)
	change(AccessChange{Op: "limit", Limit: 1})
	out = call(revision(), "commands.list", "", "", nil, true)
	if len(out.Entries) != 1 || out.Next != 1 {
		t.Fatal("limit", out)
	}
	path, err := filepath.Abs("../../docs/plugin-sdk/examples/local-text")
	if err != nil {
		t.Fatal(err)
	}
	ext(ExtensionAction{Op: "list"})
	ext(ExtensionAction{Op: "inspect", Path: path})
	ext(ExtensionAction{Op: "accept_package"})
	ext(ExtensionAction{Op: "change", Change: extension.Change{Operation: "enable"}})
	ext(ExtensionAction{Op: "access"})
	const id = "plugin.example.local-text.trim"
	arg := map[string]any{"text": "  消息 "}
	rv := allow(id, true)
	call(revision(), "commands.invoke", id, rv, arg, false)
	ext(ExtensionAction{Op: "manage", ID: "example.local-text"})
	ext(ExtensionAction{Op: "permissions"})
	ext(ExtensionAction{Op: "approve", Change: extension.Change{Capability: "mcp.expose"}})
	ext(ExtensionAction{Op: "change", Change: extension.Change{Operation: "grant", Capability: "mcp.expose", Caller: command.MCP, Duration: extension.Once}})
	call(revision(), "commands.invoke", id, rv, arg, false)
	ext(ExtensionAction{Op: "access"})
	rv = allow(id, true)
	out = call(revision(), "commands.invoke", id, rv, arg, true)
	if out.Execution == nil || out.Execution.Status != "executed" || out.Execution.Text != "消息" {
		t.Fatal("plugin", out.Execution)
	}
	call(revision(), "commands.invoke", id, rv, arg, false)
	old = revision()
	act(Action{Type: ActionSetIncognito, Enabled: true})
	call(old, "snippets.list", "", "", nil, false)
	if p := mcppolicy.Load(c.opts.Paths.StateDir); !p.Paused || p.Active() {
		t.Fatal("privacy pause not durable")
	}
	act(Action{Type: ActionSetIncognito, Enabled: false})
	call(revision(), "commands.list", "", "", nil, false)
	ext(ExtensionAction{Op: "access"})
	change(AccessChange{Op: "pause", Enabled: false})
	call(old, "commands.list", "", "", nil, false)
	call(revision(), "commands.list", "", "", nil, true)
	change(AccessChange{Op: "clear"})
	if c.Snapshot().Access.Active() {
		t.Fatal("clear")
	}
	call(revision(), "commands.list", "", "", nil, false)
}
