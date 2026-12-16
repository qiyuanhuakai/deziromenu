package appcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func TestDefaultExamplesAreInteractiveAndRemovable(t *testing.T) {
	root := t.TempDir()
	open := func(hidden bool) *Core {
		c, err := New(CoreOptions{Paths: persistence.Paths{StateDir: root}, Desktop: newMockDesktop(), DisableReconnectLoop: true, SeedExamples: true, StartHidden: hidden})
		if err != nil {
			t.Fatal(err)
		}
		c.Start(context.Background())
		return c
	}
	c := open(true)
	if len(c.Snapshot().Library.Entries) != 0 {
		t.Fatal("background launch wrote data")
	}
	if err := c.DispatchSync(Action{Type: ActionPanelShown}); err != nil {
		t.Fatal(err)
	}
	entries := c.Snapshot().Library.Entries
	if len(entries) != 3 {
		t.Fatalf("got %d entries", len(entries))
	}
	for _, e := range entries {
		if !e.Enabled || e.RecordHistory || len(e.Aliases) != 1 || e.Private() {
			t.Fatal(e)
		}
		if _, ok := c.Descriptor(e.ID); !ok {
			t.Fatal("unregistered", e)
		}
		switch e.Kind {
		case library.Quicklink:
			s, err := e.Resolve("", map[string]any{"query": "hello world"}, time.Now(), nil)
			if err != nil || !strings.Contains(s, "wikipedia.org/w/index.php?search=hello") || e.Aliases[0] != "wiki" {
				t.Fatal(s, err)
			}
		case library.Snippet:
			body, err := library.ReadBody(root, e)
			if err != nil {
				t.Fatal(err)
			}
			s, err := e.Resolve(body, map[string]any{"name": "Demo"}, time.Now(), nil)
			if err != nil || !strings.Contains(s, "Demo") || strings.Contains(s, "{date}") || e.Aliases[0] != "hi" {
				t.Fatal(s, err)
			}
		case library.Favorite:
			if d, ok := c.Descriptor(e.Target); !ok || d.Revision != e.Identity || e.Aliases[0] != "diag" {
				t.Fatal(e)
			}
		default:
			t.Fatal(e.Kind)
		}
	}
	// Exercise the actual input route, including identity resolution for
	// the command favorite and arguments passed to the confirmation form.
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionOpenSearch})
	for _, tc := range []struct{ input, key, value string }{{"wiki 虚拟列表", "query", "虚拟列表"}, {"hi 小明", "name", "小明"}, {"> diag", "", ""}} {
		do(Action{Type: ActionSetQuery, Query: tc.input})
		vm := c.Snapshot()
		if !vm.CommandMode || len(vm.FlatResults) != 1 || vm.CommandAmbiguous {
			t.Fatalf("route %q returned %d commands, ambiguous=%t", tc.input, len(vm.FlatResults), vm.CommandAmbiguous)
		}
		do(Action{Type: ActionExecuteSelected, ItemAction: model.ActionOpen})
		if tc.key == "" {
			waitUntil(t, time.Second, func() bool { return c.Snapshot().ActiveView == ViewDiagnostics })
			continue
		}
		s := c.Snapshot().LibrarySheet
		if s == nil || s.Page != "invoke" || s.Input[tc.key] != tc.value {
			t.Errorf("%q: missing template parameter", tc.input)
		}
		do(Action{Type: ActionCloseModal})
	}
	c.Close()
	catalog, err := library.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		catalog, _, err = catalog.Apply(t.Context(), root, library.Mutation{Entry: e, Delete: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	c = open(false)
	defer c.Close()
	if len(c.Snapshot().Library.Entries) > 0 {
		t.Fatal("recreated deleted examples")
	}
}

func TestExampleUpgradePreservesAliasesAndCorruptCatalog(t *testing.T) {
	root := t.TempDir()
	orig, _ := library.Load(root)
	_, entry, err := orig.Apply(t.Context(), root, library.Mutation{Entry: library.Entry{Kind: library.Favorite, Target: "core.version", Identity: "1", Enabled: true, Title: "Keep", Aliases: []string{"HI"}}})
	if err != nil {
		t.Fatal(err)
	}
	open := func() *Core {
		c, err := New(CoreOptions{Paths: persistence.Paths{StateDir: root}, Desktop: newMockDesktop(), DisableReconnectLoop: true, SeedExamples: true})
		if err != nil {
			t.Fatal(err)
		}
		c.Start(context.Background())
		t.Cleanup(c.Close)
		return c
	}
	c := open()
	entries := c.Snapshot().Library.Entries
	if len(entries) != 4 || entries[0].Revision != entry.Revision || len(entries[2].Aliases) != 0 {
		t.Fatal(entries)
	}
	root = t.TempDir()
	p := filepath.Join(root, "workspace", "entries.json")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	c = open()
	if b, err := os.ReadFile(p); !c.Snapshot().Library.ReadOnly || err != nil || string(b) != "malformed" {
		t.Fatal(err)
	}
}
