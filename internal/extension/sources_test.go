package extension

import (
	"errors"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestEditableCopyKeepsModulesAndCannotReplaceOriginal(t *testing.T) {
	ctx := t.Context()
	worker := buildWorker(t)
	dir := t.TempDir()
	mgr := Open(dir, nil, worker)
	version, err := InspectBuiltin(ctx, "calculator", worker)
	must(t, err)
	source, err := mgr.Sources(ctx, Installed{Version: version}, true)
	must(t, err)
	if len(source.Names()) < 4 || !strings.Contains(source.Text("plugin.toml"), "calc") {
		t.Fatal(source.Names())
	}
	if _, err = source.Build(nil); !errors.Is(err, command.ErrDenied) {
		t.Fatal("editable review", err)
	}
	must(t, mgr.Accept(ctx, version, ""))
	fork, manifest, err := source.Fork("副本")
	must(t, err)
	if !strings.HasPrefix(manifest.ID, "script.") || len(manifest.Providers[0].Aliases) > 0 {
		t.Fatal(manifest)
	}
	if _, err = fork.Build(map[string]string{"../main.lua": ExampleCode}); err == nil {
		t.Fatal("path injection")
	}
	if _, err = fork.Build(map[string]string{"plugin.toml": source.Text("plugin.toml")}); err == nil {
		t.Fatal("overwrote identity")
	}
	p, err := fork.Build(map[string]string{"main.lua": fork.Text("main.lua") + "\n-- independent\n"})
	must(t, err)
	o, run, err := p.Trial(ctx, worker, "run", map[string]any{"query": "2*3"}, "en")
	must(t, err)
	if o.Title != "6" || run.Duration <= 0 || len(run.Declared) != 1 || len(run.Requested) != 0 {
		t.Fatal(o, run)
	}
	must(t, mgr.Install(ctx, p, ""))
	reopened := Open(dir, nil, worker)
	i, ok := reopened.Snapshot().Find(manifest.ID)
	if !ok || !i.User || !i.Project || i.Enabled || len(i.Grants) != 0 {
		t.Fatal(i)
	}
	edited, err := reopened.Sources(ctx, i, false)
	must(t, err)
	if !strings.HasSuffix(edited.Text("main.lua"), "-- independent\n") {
		t.Fatal("missing edit")
	}
	original, ok := reopened.Snapshot().Find(version.Manifest.ID)
	if !ok || original.Digest != version.Digest || original.Enabled {
		t.Fatal(original)
	}
	must(t, reopened.Change(ctx, Change{ID: original.Manifest.ID, Revision: original.Revision, Operation: "remove"}))
	again := Open(dir, nil, worker)
	if len(again.Snapshot().Items) != 1 || again.Snapshot().Items[0].Manifest.ID != manifest.ID {
		t.Fatal("unexpected resurrection")
	}
	if _, err := again.Sources(ctx, original, false); !errors.Is(err, command.ErrStale) {
		t.Fatal(err)
	}
	// Installing the bundled tool again must not modify the local fork.
	must(t, again.Accept(ctx, version, ""))
	if current, _ := again.Snapshot().Find(manifest.ID); current.Revision != i.Revision {
		t.Fatal("replaced local copy")
	}
}

func TestTrialBlocksHostAndReportsLine(t *testing.T) {
	ctx := t.Context()
	worker := buildWorker(t)
	m := NewScript()
	m.Permissions = []Permission{{Capability: "clipboard.read", Reason: "test"}}
	p, err := Script(m, []byte("local m=require('deziromenu')\nfunction run(a)\nreturn m.clipboard.read_text()\nend"))
	must(t, err)
	_, info, e := p.Trial(ctx, worker, "run", nil, "en")
	if e == nil || !strings.Contains(e.Error(), "PERMISSION_REQUIRED") || len(info.Requested) != 1 || info.Requested[0] != "clipboard.read" || info.Duration <= 0 {
		t.Fatal(e, info)
	}
	for _, src := range []string{"function run(a)\nlocal v = 1\nreturn v +\nend", "function run(a)\nlocal v = nil\nreturn v.field\nend"} {
		p, err = Script(m, []byte(src))
		must(t, err)
		_, _, e = p.Trial(ctx, worker, "run", nil, "en")
		if e == nil {
			t.Fatal("missing error")
		}
		t.Log(e.Error())
		if !strings.Contains(e.Error(), "main.lua:") {
			t.Fatal("missing Lua line", e)
		}
	}
}

func TestTrialTemplates(t *testing.T) {
	w := buildWorker(t)
	for template, typ := range map[string]string{"": "detail", "table": "table", "form": "form", "query": "grid"} {
		t.Run(typ, func(t *testing.T) {
			m, src, e := ScriptTemplate(template)
			must(t, e)
			p, e := Script(m, []byte(src))
			must(t, e)
			out, info, e := p.Trial(t.Context(), w, "run", nil, "zh-CN")
			if e != nil || out.Type != typ || len(info.Requested) > 0 {
				t.Fatal(out, info, e)
			}
		})
	}
}
