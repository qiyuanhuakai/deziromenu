package library

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestLinkComponents(t *testing.T) {
	e := Entry{Kind: Quicklink}
	if err := e.PrepareTemplate("https://example.org/base/{path}?q={query}&type=repo#top"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"中文 空格 &a=b #fragment", "//other.example/%20?foo=1&x=3", "https://user:pass@elsewhere", "{clipboard}", "'$(echo hi)'"} {
		s, err := e.Resolve("", map[string]any{"path": v, "query": v}, time.Now(), nil)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(s)
		if err != nil || u.Host != "example.org" || u.Scheme != "https" || len(u.Query()) != 2 || u.Query().Get("q") != v || u.Fragment != "top" || strings.Count(u.EscapedPath(), "/") != 2 || u.Path != "/base/"+v {
			t.Fatal(s)
		}
	}
	if _, err := e.Resolve("", nil, time.Now(), nil); !errors.Is(err, command.ErrInteractive) {
		t.Fatal(err)
	}
	for _, bad := range []string{"data:text/plain,hi", "file:///etc/passwd", "javascript:void(1)", "https://{host}/", "{proto}://example.org/", "https://example.org@elsewhere/", "https://localhost:bad/", "https://example.com/../secret", "//missing", "https://a\\@b", "https://example.org/#foo{var}", "https://example.org/{a b}", "https://example.org/\n"} {
		v := Entry{Kind: Quicklink}
		if v.PrepareTemplate(bad) == nil {
			t.Error("accepted", bad)
		}
	}
}
func TestSnippetSingleExpansionAndPrivateStore(t *testing.T) {
	e := Entry{Kind: Snippet, Title: "letter", Sensitive: true, Enabled: true, RecordHistory: true}
	body := "{{date}} {date:YYYYMMDD} {time:HH:mm:ss} {arg:name} {clipboard} {clipboard}"
	if err := e.PrepareTemplate(body); err != nil || !e.UsesClipboard || e.RecordHistory {
		t.Fatal(err)
	}
	when := time.Date(2026, 11, 4, 9, 0, 2, 0, time.UTC)
	reads := 0
	got, err := e.Resolve(body, map[string]any{"name": "{date}"}, when, func() (string, error) { reads++; return "{arg:name}", nil })
	if err != nil || reads != 1 || got != "{date} 20261104 09:00:02 {date} {arg:name} {arg:name}" {
		t.Fatal(err, reads, got)
	}
	if _, err = e.Resolve(body, map[string]any{"name": "A"}, when, nil); !errors.Is(err, ErrClipboard) {
		t.Fatal(err)
	}
	root := t.TempDir()
	c, _ := Load(root)
	n, v, err := c.Apply(t.Context(), root, Mutation{Entry: e, Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := os.ReadFile(path(root))
	if strings.Contains(string(metadata), "{clipboard}") {
		t.Fatal("body in metadata")
	}
	n, err = Load(root)
	if err != nil {
		t.Fatal(err)
	}
	text, err := ReadBody(root, n.Entries[0])
	if err != nil || text != body {
		t.Fatal(err)
	}
	oldPath := bodyPath(root, v.BodyRef)
	newer := "changed {arg:name}"
	n, v, err = n.Apply(t.Context(), root, Mutation{Entry: v, Body: &newer})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(oldPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("previous revision retained")
	}
	if err = os.WriteFile(bodyPath(root, v.BodyRef), []byte("changed to replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ReadBody(root, v); !errors.Is(err, command.ErrStale) {
		t.Fatal("tampered", err)
	}
	_, _, err = n.Apply(t.Context(), root, Mutation{Entry: v, Delete: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(bodyPath(root, v.BodyRef)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("body retained")
	}
}
func TestTemplatesLimitsAndFields(t *testing.T) {
	args, err := ParseArgs("q, lang?=zh, !key")
	if err != nil || len(args) != 3 || !args[2].Sensitive || ArgSpec(args) != "q, lang?=zh, !key" {
		t.Fatal(err, args)
	}
	e := Entry{Kind: Quicklink, Args: args}
	if e.PrepareTemplate("http://example.test/{lang}?q={q}&token={key}") != nil || !e.Private() {
		t.Fatal(e)
	}
	if v, err := e.Resolve("", map[string]any{"q": "a", "key": "b"}, time.Time{}, nil); err != nil || v != "http://example.test/zh?q=a&token=b" {
		t.Fatal(err)
	}
	for _, bad := range []string{"!secret?=leak", "a, a", "name=", "q q"} {
		if _, e := ParseArgs(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	for _, bad := range []string{"{unknown}", "{date:%c}", "{arg:}", "}", strings.Repeat("a", MaxBody+1)} {
		s := Entry{Kind: Snippet}
		if s.PrepareTemplate(bad) == nil {
			t.Fatal("invalid template")
		}
	}
}
