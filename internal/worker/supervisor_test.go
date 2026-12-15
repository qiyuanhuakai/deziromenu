package worker_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func buildWorker(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "deziromenu-worker")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if out, err := exec.Command("go", "build", "-tags", "moeluanojit", "-o", exe, "../../cmd/deziromenu-worker").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	return exe
}
func TestRealLuaWorker(t *testing.T) {
	sup := worker.New(buildWorker(t))
	defer sup.Close()
	run := func(src string, host worker.Broker) (worker.Result, error) {
		return sup.Run(t.Context(), "execute", worker.Job{Handler: "run", Code: []byte(src), Args: map[string]any{"word": "世界"}, Modules: map[string][]byte{"modules/format.lua": []byte(`return function(word) return "Hi "..word end`)}}, host)
	}
	ok, e := run(`local m=require("deziromenu")
local f=require("modules.format")
function run(args)
 assert(not os and not io and not debug and not load and not package and not dofile and not coroutine and not loadfile and not string.dump)
 return m.result.list{title=f(args.word),items={{id="one", title=m.storage.get("key")}}}
end`, func(_ context.Context, c worker.Call) (any, error) {
		if c.Capability != "storage.get" || len(c.Args) != 1 || c.Args[0] != "key" {
			return nil, command.ErrInvalid
		}
		return "ok", nil
	})
	if e != nil || ok.Outcome.Title != "Hi 世界" || len(ok.Outcome.Items) != 1 || ok.Outcome.Items[0].Title != "ok" {
		t.Fatalf("%+v %v", ok, e)
	}
	for _, src := range []string{`while true do end`, `return string.rep("a",25000000)`, `require("../other")`, `os.execute("false")`, `return require("deziromenu").clipboard.read_text()`, `return string.rep("x",66000)`, `local t={};t.x=t;return t`, `return {type="list",items={{id="x",title="one"},{id="x",title="two"}}}`} {
		if _, err := run(src, nil); err == nil {
			t.Errorf("accepted %s", src)
		} else {
			t.Log(err)
		}
		if sup.Stats().LuaPID != 0 {
			t.Fatal("worker leaked")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	_, e = sup.Run(ctx, "execute", worker.Job{Code: []byte(`return require("deziromenu").storage.get("slow")`)}, func(ctx context.Context, c worker.Call) (any, error) { cancel(); <-ctx.Done(); return nil, ctx.Err() })
	if !errors.Is(e, context.Canceled) || sup.Stats().Cancelled != 1 || sup.Stats().LuaPID != 0 {
		t.Fatal(e, sup.Stats())
	}
	ctx, stop := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer stop()
	_, e = sup.Run(ctx, "execute", worker.Job{Code: []byte(`return require("deziromenu").storage.get("slow")`)}, func(ctx context.Context, c worker.Call) (any, error) { <-ctx.Done(); return nil, ctx.Err() })
	if !errors.Is(e, context.DeadlineExceeded) || sup.Stats().Timeouts != 1 {
		t.Fatal(e, sup.Stats())
	}
	if res, err := run(`return "after failure"`, nil); err != nil || !strings.Contains(res.Outcome.Text, "after") {
		t.Fatal(res, err)
	}
}
