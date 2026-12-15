package library

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestBookmarksReviewAtomicImport(t *testing.T) {
	root := t.TempDir()
	ctx := t.Context()
	c, _ := Load(root)
	initial := Entry{Kind: Quicklink, Title: "原名", Template: "https://example.org", Enabled: true, Pinned: true, Aliases: []string{"xyz"}}
	c, old, e := c.Apply(ctx, root, Mutation{Entry: initial})
	if e != nil {
		t.Fatal(e)
	}
	src := `<!DOCTYPE NETSCAPE-Bookmark-file-1>
 <DL><p><DT><H3 ADD_DATE="123">资料</H3>
 <DL><p><DT><A HREF='https://EXAMPLE.ORG:443/'>新名</A>
 <dt><a HREF="https://test.invalid/中文?a=secret&amp;b=x">工具 &amp; <b>文档</b></a>
 <dt><a href="https://TEST.invalid/中文?a=secret&amp;b=x">重复</a>
 <dt><a href="http://local.test">本地</a>
 </DL></DL>
 <A HREF='java&#x73;cript:void(0)'>坏</A><a href="data:text/plain,demo">x</a>
 <A href="file:///home">file</A><A href="https://a:b@example.org/">password</A>
 <a href="https://example.org?q={clipboard}">template</a>
 <a href="https://x.test/?a=%0a">control</a>
 <a href="javascript:bad()" href="https://good.test/">dup attr</a>
 <script>document.write('<a href="https://bad.test/">js</a>')</script>`
	plan, e := c.ReviewBookmarks(ctx, src)
	if e != nil || plan.Added != 2 || plan.Existing != 1 || plan.Repeated != 1 || plan.Rejected != 7 || len(plan.Rows) != 3 || plan.Rows[1].Title != "工具 & 文档" || plan.Rows[1].Group != "资料" || !plan.Rows[1].Private {
		t.Fatalf("review %+v err %v", plan, e)
	}
	dump, _ := json.Marshal(plan)
	if strings.Contains(string(dump), "secret") {
		t.Fatal("URL in preview JSON")
	}
	before, _ := os.ReadFile(path(root))
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.ImportBookmarks(cancelCtx, root, plan, true); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path(root))
	if string(after) != string(before) {
		t.Fatal("changed before confirmation")
	}
	n, e := c.ImportBookmarks(ctx, root, plan, false)
	if e != nil || len(n.Entries) != 3 || n.Entries[0].Title != "原名" {
		t.Fatal(n, e)
	}
	if _, e = n.ImportBookmarks(ctx, root, plan, true); e != command.ErrStale {
		t.Fatal(e)
	}
	n, e = Load(root)
	if e != nil {
		t.Fatal(e)
	}
	plan, e = n.ReviewBookmarks(ctx, src)
	if e != nil || plan.Added != 0 || plan.Existing != 3 {
		t.Fatal(plan, e)
	}
	n, e = n.ImportBookmarks(ctx, root, plan, true)
	if e != nil {
		t.Fatal(e)
	}
	r, ok := n.Find(old.ID)
	if !ok || r.Title != "新名" || !r.Pinned || r.Aliases[0] != "xyz" || r.Template != initial.Template || r.Revision == old.Revision {
		t.Fatal("did not preserve metadata", r)
	}
}
func TestBookmarkInputLimits(t *testing.T) {
	c := &Catalog{Schema: 1}
	for _, s := range []string{"<html>none</html>", "\xff", "x\x00", strings.Repeat("<dl>", 65), strings.Repeat("x", MaxBookmarkBytes+1)} {
		if _, e := c.ReviewBookmarks(t.Context(), s); e == nil {
			t.Fatal("bad input accepted")
		}
	}
}
