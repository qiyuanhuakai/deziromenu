package extension

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func installTool(t *testing.T, m *Manager, key, cmd string) Invocation {
	t.Helper()
	v, e := InspectBuiltin(t.Context(), key, m.workers)
	must(t, e)
	return enableTool(t, m, v, cmd)
}

// Retired tools remain importable from the SDK and old installed copies
// retain their original translated identity without reopening a built-in.
func installSDKTool(t *testing.T, m *Manager, key, cmd string) Invocation {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("../../docs/plugin-sdk/examples", key))
	must(t, err)
	v, err := Inspect(t.Context(), dir, false, m.workers)
	must(t, err)
	if (Installed{Version: v}).BuiltinKey() != key {
		t.Fatalf("old package %s lost its name", key)
	}
	return enableTool(t, m, v, cmd)
}

func enableTool(t *testing.T, m *Manager, v Version, cmd string) Invocation {
	t.Helper()
	must(t, m.Accept(t.Context(), v, ""))
	i, _ := m.Snapshot().Find(v.Manifest.ID)
	must(t, m.Change(t.Context(), Change{ID: i.Manifest.ID, Revision: i.Revision, Operation: "enable"}))
	i, _ = m.Snapshot().Find(v.Manifest.ID)
	return Invocation{Request: command.Request{ID: "plugin." + v.Manifest.ID + "." + cmd, Revision: i.Revision, Caller: command.UI}, Language: "zh-CN"}
}

func TestOfflineToolbox(t *testing.T) {
	m := Open(t.TempDir(), nil, buildWorker(t))
	ctx := t.Context()
	for _, key := range []string{"text-tools", "date-time"} {
		t.Run(key, func(t *testing.T) {
			inv := installTool(t, m, key, "run")
			page, e := m.Run(ctx, inv, nil)
			must(t, e)
			if page.Type != "form" || len(page.Fields) == 0 || len(page.Actions) == 0 {
				t.Fatalf("bad form: %#v", page)
			}
			action := func(n int, args map[string]any) command.Outcome {
				t.Helper()
				a := inv
				a.Page = &page
				a.ActionID = page.Actions[0].ID
				a.Session = page.Session
				a.Args = args
				a.Args["mode"] = page.Fields[0].Options[n]
				o, e := m.Run(ctx, a, nil)
				must(t, e)
				return o
			}
			if key == "text-tools" {
				o := action(0, map[string]any{"text": "{\"颜色\":1}"})
				if o.Text != "{\n  \"颜色\": 1\n}" || len(o.Actions) != 1 {
					t.Fatal(o)
				}
				a := inv
				a.Page = &o
				a.Session = o.Session
				a.ActionID = "copy"
				var clipboard string
				host := func(ctx context.Context, g Grant, c worker.Call) (any, error) {
					if c.Capability != "clipboard.write" || g.Duration != Once || g.Caller != command.UI {
						t.Errorf("bad one-shot grant %#v", g)
					}
					clipboard = c.Args[0].(string)
					return true, nil
				}
				if _, e = m.Run(ctx, a, host); !errors.Is(e, command.ErrDenied) || clipboard != "" {
					t.Fatal(e, clipboard)
				}
				a.CopyOnce = true
				_, e = m.Run(ctx, a, host)
				must(t, e)
				if clipboard != o.Text || len(m.Snapshot().Items[0].Grants) != 0 {
					t.Fatal("copy not isolated")
				}
				a.CopyOnce = false
				if _, e = m.Run(ctx, a, host); !errors.Is(e, command.ErrDenied) {
					t.Fatal("repeat", e)
				}
				if r := action(0, map[string]any{"text": "{\n\"错\": ?}"}); !strings.Contains(r.Text, "第 2 行") {
					t.Fatal(r)
				}
				if r := action(1, map[string]any{"text": "a+b c"}); r.Text != "a%2Bb%20c" {
					t.Fatal(r)
				}
				if r := action(2, map[string]any{"text": "a%2Bb%20c"}); r.Text != "a+b c" {
					t.Fatal(r)
				}
				if r := action(3, map[string]any{"text": strings.Repeat("1 ", 51)}); !r.Truncated || len(r.Actions) > 0 {
					t.Fatal("should not offer to copy partial matches", r)
				}
				if r := action(3, map[string]any{"text": "示例 123 456"}); len(r.Items) != 2 || r.Items[0].Cells[0] != "4" || len(r.Actions) != 1 || r.Actions[0].Text != "123\n456" {
					t.Fatal(r)
				}
				for _, tc := range []struct {
					mode int
					args map[string]any
					want string
				}{
					{5, map[string]any{"text": " x" + strings.Repeat(" ", 3000) + "y \n" + strings.Repeat(" ", 3000)}, "x" + strings.Repeat(" ", 3000) + "y"},
					{5, map[string]any{"text": " b \r\na\nb\n \n"}, "b\na"},
					{5, map[string]any{"text": "b\ra\nb", "order": "升序", "unique": false}, "a\nb\nb"},
					{6, map[string]any{"text": "梨\n桃\n梨", "other": "梨\n橘子"}, "桃"},
					{6, map[string]any{"text": "梨\n桃\n梨", "other": "梨\n橘子", "operation": "仅第二份有"}, "橘子"},
					{6, map[string]any{"text": " 梨 \n桃\n梨", "other": "梨\n橘子", "operation": "两份共有"}, "梨"},
					{7, map[string]any{"text": `{ "n": 1234567890123456789, "n": 0.00100 }`}, `{"n":1234567890123456789,"n":0.00100}`},
					{8, map[string]any{"label": "[a]", "url": "https://example.com/(x y)"}, `[\[a\]](https://example.com/%28x%20y%29)`},
				} {
					if r := action(tc.mode, tc.args); r.Text != tc.want || len(r.Actions) != 1 || r.Actions[0].Text != r.Text {
						t.Fatalf("mode %d got %+v want %q", tc.mode, r, tc.want)
					}
				}
				if r := action(4, map[string]any{"text": "甲\n乙", "other": "甲\n丙"}); len(r.Items) != 1 || r.Items[0].Cells[1] != "2   丙" {
					t.Fatal(r)
				}
			} else {
				if r := action(0, map[string]any{}); !strings.Contains(r.Text, "UTC") {
					t.Fatal(r)
				}
				if r := action(1, map[string]any{"stamp": "0", "target": "Asia/Shanghai"}); !strings.Contains(r.Text, "08:00:00.000") {
					t.Fatal(r)
				}
				if r := action(2, map[string]any{"stamp": "1001"}); !strings.Contains(r.Text, "1001 ms") || !strings.Contains(r.Text, "1 s") {
					t.Fatal(r)
				}
				if r := action(3, map[string]any{"date": "1970-01-01 08:00:00", "source": "Asia/Shanghai", "target": "UTC"}); !strings.Contains(r.Text, "1970-01-01 00:00:00.000") {
					t.Fatal(r)
				}
				if r := action(4, map[string]any{"start": "2024-02-28", "finish": "2024-03-01"}); !strings.Contains(r.Text, "2 天") {
					t.Fatal(r)
				}
			}
		})
	}
}

func TestBundledScripts(t *testing.T) {
	m := Open(t.TempDir(), nil, buildWorker(t))
	ctx := t.Context()
	run := func(req Invocation) command.Outcome {
		t.Helper()
		out, e := m.Run(ctx, req, nil)
		must(t, e)
		return out
	}
	apply := func(req Invocation, page command.Outcome, args map[string]any) command.Outcome {
		t.Helper()
		if page.Type != "form" || len(page.Actions) == 0 {
			t.Fatal("expected form", page)
		}
		req.Page = &page
		req.Session = page.Session
		req.ActionID = page.Actions[0].ID
		req.Args = args
		return run(req)
	}
	wsl := installSDKTool(t, m, "path-convert", "run")
	page := run(wsl)
	if r := apply(wsl, page, map[string]any{"paths": "C:\\中文\\Work 2\n/mnt/d/Name.txt"}); r.Text != "/mnt/c/中文/Work 2\nD:\\Name.txt" {
		t.Fatal(r)
	}
	sort := installSDKTool(t, m, "lines", "run")
	page = run(sort)
	if r := apply(sort, page, map[string]any{"text": "b\r\na\nb\n", "order": page.Fields[4].Options[1]}); r.Text != "a\nb" {
		t.Fatal(r)
	}
	selected := func(req Invocation) Invocation {
		one := map[string]any{"name": "笔记 1.md", "path": "/work/docs/笔记 1.md", "kind": "file"}
		two := map[string]any{"name": "a.md", "path": "/work/a.md", "kind": "file"}
		if runtime.GOOS == "windows" {
			one["path"] = "C:\\work\\docs\\笔记 1.md"
			two["path"] = "C:\\work\\a.md"
		}
		req.Selected = one
		req.Selection = []any{one, two}
		return req
	}
	names := selected(installTool(t, m, "copy-names", "selected"))
	page = run(names)
	if r := apply(names, page, nil); r.Text != "笔记 1.md\na.md" {
		t.Fatal(r)
	}
	want := "docs/笔记 1.md\na.md"
	if runtime.GOOS == "windows" {
		want = "docs\\笔记 1.md\na.md"
	}
	if r := apply(names, page, map[string]any{"mode": page.Fields[0].Options[1]}); r.Text != want {
		t.Fatal(r)
	}
	format := func(index int) command.Outcome {
		return apply(names, page, map[string]any{"mode": page.Fields[0].Options[index]})
	}
	if got := format(3); got.Text != "笔记 1\na" {
		t.Fatal(got)
	}
	if got := format(5); !strings.Contains(got.Text, "/docs/笔记%201.md)") || !strings.Contains(got.Text, "file:///") {
		t.Fatal(got)
	}
	if got := format(6); got.Text != "[笔记 1.md](docs/笔记%201.md)\n[a.md](a.md)" {
		t.Fatal(got)
	}
	if got := format(7); !strings.HasPrefix(got.Text, "\"名称\",\"路径\"\r\n\"笔记 1.md\",") || len(got.Actions) != 1 {
		t.Fatal(got)
	}
	note := map[string]any{"name": "=[100%] #1(x).md", "path": filepath.Join(filepath.Dir(names.Selected["path"].(string)), "=[100%] #1(x).md"), "kind": "file"}
	names.Selected = note
	names.Selection = []any{note, note}
	page = run(names)
	if r := format(4); strings.Contains(r.Text, "\n") {
		t.Fatal("parent not deduplicated", r)
	}
	const escaped = `[=\[100%\] #1(x).md](=[100%25]%20%231%28x%29.md)`
	if r := format(6); r.Text != escaped+"\n"+escaped {
		t.Fatal(r)
	}
	if r := format(7); !strings.Contains(r.Text, `"'=[100%] #1(x).md"`) {
		t.Fatal("CSV formula marker was not escaped", r)
	}
	manual := names
	manual.Selected, manual.Selection = nil, nil
	manual.ID = "plugin.example.copy-names.run"
	form := run(manual)
	if r := apply(manual, form, map[string]any{"paths": "\"C:\\中文\\Work 2\"\n/mnt/d/Name.txt"}); r.Text != "/mnt/c/中文/Work 2\nD:\\Name.txt" {
		t.Fatal(r)
	}
	if r := apply(manual, form, map[string]any{"paths": "C:\\valid\n/tmp/other"}); len(r.Actions) != 0 || !strings.Contains(r.Text, "第 2 项") {
		t.Fatal("partial conversion offered", r)
	}
	paths := func(mode int, raw string) command.Outcome {
		return apply(manual, form, map[string]any{"mode": form.Fields[0].Options[mode], "paths": raw})
	}
	for _, tc := range []struct {
		mode        int
		paths, want string
	}{
		{0, "\"C:\\work\\a.md\"\n/work/docs/hello world.txt", "a.md\nhello world.txt"},
		{1, "C:\\work\\docs\\a.md\nC:\\Work\\b.txt", "docs\\a.md\nb.txt"},
		{3, "/work/.gitignore\n/work/a.v2/\n/work/b.tar.gz", ".gitignore\na.v2\nb.tar"},
		{4, "/work/A/file\n/work/a/file\n/work/A/file2", "/work/A/\n/work/a/"},
		{4, "/work/A/\n/work/B/\n/", "/work/\n/"},
		{4, "D:\\work\\A\\\nD:\\work\\B\\\nD:\\", "D:\\work\\\nD:\\"},
		{4, "\\\\host\\share\\\n\\\\host\\share\\docs\\", "\\\\host\\share\\"},
		{1, "/work/docs/\n/work/docs/a.md", "docs/\ndocs/a.md"},
		{6, "C:\\work\\a.md\nC:\\work\\", "[a.md](work/a.md)\n[work](work/)"},
		{5, "\\\\host\\team\\spec draft.md", "[spec draft.md](file://host/team/spec%20draft.md)"},
		{6, "/work/docs/a.md\n/work/b.txt", "[a.md](docs/a.md)\n[b.txt](b.txt)"},
		{7, "/work/a,b\n/work/=1+1", "\"名称\",\"路径\"\r\n\"a,b\",\"/work/a,b\"\r\n\"'=1+1\",\"/work/=1+1\""},
	} {
		if r := paths(tc.mode, tc.paths); r.Text != tc.want || len(r.Actions) != 1 || r.Actions[0].Text != tc.want {
			t.Fatalf("pasted mode %d got %#v; want %q", tc.mode, r, tc.want)
		}
	}
	for _, tc := range []struct {
		mode  int
		paths string
	}{
		{0, "C:\\valid\nrelative"}, {6, "C:\\abc\\1\nD:\\def\\2"}, {0, strings.Repeat("/x\n", 257)},
	} {
		if r := paths(tc.mode, tc.paths); len(r.Actions) > 0 || r.Text == "" {
			t.Fatal("offered partial paths", r)
		}
	}
	md := installSDKTool(t, m, "markdown-link", "run")
	if r := apply(md, run(md), map[string]any{"text": "[a]", "url": "https://example.com/(x y)"}); r.Text != "[\\[a\\]](https://example.com/%28x%20y%29)" {
		t.Fatal(r)
	}
	md.ID = "plugin.example.markdown-link.selected"
	if r := run(selected(md)); !strings.Contains(r.Text, "/docs/笔记%201.md)") || !strings.Contains(r.Text, "file:///") {
		t.Fatal(r)
	}
}

func TestColorGrid(t *testing.T) {
	m := Open(t.TempDir(), nil, buildWorker(t))
	ctx := t.Context()
	inv := installSDKTool(t, m, "colors", "run")
	page, e := m.Run(ctx, inv, nil)
	must(t, e)
	inv.Page = &page
	inv.Session = page.Session
	inv.ActionID = "compare"
	for _, tc := range []struct{ fg, bg, hex, ratio string }{
		{"#000", "rgb(255,255,255)", "#000000", "21.00:1"},
		{"hsl(120,100%,50%)", "#00ff00", "#00FF00", "1.00:1"},
	} {
		inv.Args = map[string]any{"fg": tc.fg, "bg": tc.bg}
		o, e := m.Run(ctx, inv, nil)
		must(t, e)
		if o.Type != "grid" || !strings.Contains(o.Title, tc.ratio) || len(o.Items) != 2 || o.Items[0].Color != tc.hex {
			t.Fatal(o)
		}
	}
}
