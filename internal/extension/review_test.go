package extension

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestReviewReloadsBytesAndRejectsChangedTrust(t *testing.T) {
	ctx := t.Context()
	workers := buildWorker(t)
	mgr := Open(t.TempDir(), nil, workers)
	dir := t.TempDir()
	fixture, err := filepath.Abs("../../docs/plugin-sdk/examples/greetings")
	must(t, err)
	pkg, err := Load(ctx, fixture, false)
	must(t, err)
	archive, err := pkg.archive()
	must(t, err)
	path := filepath.Join(dir, "ok.dzplugin")
	must(t, os.WriteFile(path, archive, 0600))
	v, err := Inspect(ctx, path, false, workers)
	must(t, err)
	must(t, mgr.Accept(ctx, v, ""))
	id := v.Manifest.ID
	current := func() Installed {
		v, ok := mgr.Snapshot().Find(id)
		if !ok {
			t.Fatal("missing")
		}
		return v
	}
	apply := func(op string) {
		t.Helper()
		must(t, mgr.Change(ctx, Change{Operation: op, ID: id, Revision: current().Revision, Caller: command.UI, Capability: "clipboard.write", Duration: Always}))
	}
	apply("enable")
	apply("grant")
	prev := current()
	dev := t.TempDir()
	for name, b := range pkg.files {
		must(t, os.WriteFile(filepath.Join(dev, name), b, 0600))
	}
	main := filepath.Join(dev, "main.lua")
	must(t, os.WriteFile(main, []byte("function greet() return 'first' end"), 0600))
	next, err := Inspect(ctx, dev, true, workers)
	must(t, err)
	must(t, os.WriteFile(main, []byte("function greet() return 'changed' end"), 0600))
	if err = mgr.Accept(ctx, next, prev.Revision); !errors.Is(err, command.ErrStale) {
		t.Fatalf("old confirmation accepted %v", err)
	}
	if !reflect.DeepEqual(prev, current()) {
		t.Fatal("changed running plugin")
	}
	next, err = Inspect(ctx, dev, true, workers)
	must(t, err)
	must(t, mgr.Accept(ctx, next, prev.Revision))
	n := current()
	if n.Enabled || len(n.Grants) > 0 || n.Previous == nil || n.Previous.Digest != v.Digest || !n.Dev {
		t.Fatal(n)
	}
	apply("enable")
	apply("grant")
	invoke := func() (command.Outcome, error) {
		return mgr.Run(ctx, Invocation{Request: command.Request{ID: "plugin." + id + ".greet", Revision: current().Revision, Caller: command.UI}}, nil)
	}
	out, e := invoke()
	if e != nil || out.Text != "changed" {
		t.Fatal(out, e)
	}
	must(t, os.WriteFile(main, []byte("function greet() return 'modified' end"), 0600))
	if _, e = invoke(); e == nil || current().Enabled || len(current().Grants) > 0 {
		t.Fatal("dev edit retained trust", e)
	}
	apply("rollback")
	if n = current(); n.Digest != v.Digest || n.Enabled || n.Dev || len(n.Grants) != 0 {
		t.Fatalf("rollback %#v", n)
	}
	if e = mgr.Accept(ctx, next, n.Revision); e == nil {
		t.Fatal("replayed outdated approval")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if e = mgr.Accept(stopped, v, n.Revision); e == nil {
		t.Fatal("review cancelled")
	}
	if workers.Stats().LuaPID != 0 {
		t.Fatal("lingering worker")
	}
}

func TestExportedManifestSchemaCoversTOML(t *testing.T) {
	schema := Schema()
	if _, e := json.Marshal(schema); e != nil {
		t.Fatal(e)
	}
	check := func(v any, d any) {
		t.Helper()
		typ := reflect.TypeOf(v)
		props := d.(map[string]any)["properties"].(map[string]any)
		if len(props) != typ.NumField() {
			t.Fatal(typ, props)
		}
		for i := 0; i < typ.NumField(); i++ {
			field := strings.Split(typ.Field(i).Tag.Get("toml"), ",")[0]
			if _, ok := props[field]; !ok {
				t.Fatal("missing from exported schema", field)
			}
		}
	}
	check(Manifest{}, schema)
	defs := schema["$defs"].(map[string]any)
	for _, name := range []string{"commands", "providers", "previewers", "result_actions"} {
		check(Command{}, defs[name])
	}
	check(Filter{}, defs["filter"])
	check(Permission{}, defs["permission"])
	check(command.Arg{}, defs["argument"])
}
