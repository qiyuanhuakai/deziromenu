package extension

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func TestBrokerFences(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	outside := t.TempDir()
	one := filepath.Join(root, "ok.txt")
	two := filepath.Join(outside, "secret.txt")
	must(t, os.WriteFile(one, []byte("你好"), 0600))
	must(t, os.WriteFile(two, []byte("secret"), 0600))
	sup := buildWorker(t)
	m := Open(t.TempDir(), nil, sup)
	man := manifest("script.preview")
	man.Commands[0].Expose = []string{command.UI, command.CLI}
	man.Commands[0].Kind = command.Query
	man.Permissions = append(man.Permissions, Permission{"clipboard.read", "", "Read selection"})
	p := pack(t, man, `local menu=require("deziromenu")
 function run(a)
 if a.text=="copy" then menu.clipboard.write_text("copy");return "wrong" end
 if a.text=="set" then menu.storage.set("key","value");return "wrong" end
 if a.text=="once" then return menu.result.actions{actions={{id="copy",title="Copy",kind="clipboard.write_text",text="Copied"}}} end
 return menu.result.text(menu.fs.read(a.text,128).text)
 end`)
	must(t, m.Install(ctx, p, ""))
	current := func() Installed {
		i, ok := m.Snapshot().Find(man.ID)
		if !ok {
			t.Fatal("missing")
		}
		return i
	}
	change := func(op, cap, duration, path string) error {
		return m.Change(ctx, Change{ID: man.ID, Revision: current().Revision, Caller: command.UI, Operation: op, Capability: cap, Duration: duration, Path: path})
	}
	must(t, change("enable", "", "", ""))
	must(t, change("grant", "fs.read", Session, root))
	must(t, change("grant", "clipboard.write", Session, ""))
	if change("grant", "clipboard.read", Always, "") == nil || change("grant", "open.app", Always, "") == nil {
		t.Error("persistent clipboard read or undeclared capability")
	}
	var effects atomic.Int32
	h := func(ctx context.Context, g Grant, c worker.Call) (any, error) { effects.Add(1); return true, nil }
	invoke := func(who, text string) Invocation {
		return Invocation{Request: command.Request{ID: "plugin.script.preview.run", Caller: who, Args: map[string]any{"text": text}, Revision: current().Revision}}
	}
	for _, text := range []string{two, "copy", "set"} {
		if o, e := m.Run(ctx, invoke(command.UI, text), h); e == nil || o.Text != "" {
			t.Fatal("query side effect or path escape", text, o, e)
		}
	}
	if effects.Load() != 0 {
		t.Fatal("host effect")
	}
	if _, e := m.Run(ctx, invoke(command.CLI, one), h); e == nil {
		t.Fatal("CLI borrowed UI permission")
	}
	if o, e := m.Run(ctx, invoke(command.UI, one), h); e != nil || o.Text != "你好" {
		t.Fatal(o, e)
	}
	must(t, change("revoke", "", "", ""))
	req := invoke(command.UI, "once")
	page, e := m.Run(ctx, req, h)
	must(t, e)
	req.Page = &page
	req.ActionID = "copy"
	req.Session = page.Session
	req.Args = nil
	if _, e = m.Run(ctx, req, h); !errors.Is(e, command.ErrDenied) || effects.Load() != 0 {
		t.Fatal("declarative bypass", e)
	}
	must(t, change("grant", "fs.read", Once, root))
	must(t, change("grant", "clipboard.write", Once, ""))
	i := current()
	if len(i.Grants) != 2 {
		t.Fatal("unspent grant erased")
	}
	granted := m.Snapshot()
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			l, e := m.begin(ctx, man.ID, i.Revision, command.UI)
			if e != nil {
				t.Error(e)
				return
			}
			defer l.close()
			if len(l.grants) > 0 {
				if len(l.grants) != 2 {
					t.Error("split once permissions")
				}
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if spent := m.Snapshot(); granted == spent || !granted.SameRevisions(spent) {
		t.Fatal("spending once must not revoke the active lease")
	}
	if wins.Load() != 1 || len(current().Grants) != 0 {
		t.Fatal("reusable single-use grants")
	}
	l, err := m.begin(ctx, man.ID, i.Revision, command.UI)
	must(t, err)
	defer l.close()
	host := l.broker(h, true, false)
	for _, cap := range []string{"fs.write", "network.http"} {
		if _, err = host(ctx, worker.Call{Capability: cap}); !errors.Is(err, command.ErrUnsupported) {
			t.Fatal(err)
		}
	}
	must(t, change("disable", "", "", ""))
	if granted.SameRevisions(m.Snapshot()) || l.ctx.Err() == nil {
		t.Fatal("disable must invalidate the catalog and the active lease")
	}
	if _, err = host(ctx, worker.Call{Capability: "notify", Args: []any{"no"}}); err == nil || effects.Load() != 0 {
		t.Fatal("stale call")
	}
}
