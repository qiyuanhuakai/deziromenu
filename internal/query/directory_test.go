package query

import (
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestDirectoryIsData(t *testing.T) {
	root := t.TempDir()
	inner := filepath.Join(root, "个人 #1 80% &")
	value, err := ResolveDirectory(filepath.Base(inner), root)
	if err != nil || value != inner {
		t.Fatal(value, err)
	}
	path := filepath.ToSlash(inner)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	if v, e := ResolveDirectory(u.String(), root); e != nil || v != inner {
		t.Fatal(v, e)
	}
	for _, s := range []string{"file:relative", "file://remote/abs", "file:///tmp/%00", "file:///path?a=b", "", string([]byte{0xff})} {
		if _, err := ResolveDirectory(s, root); err == nil {
			t.Error("invalid", s)
		}
	}
	ast := model.QueryAST{Raw: "report ext:pdf", Filters: model.QueryFilters{InPaths: []string{root}}}
	in, err := WithinDirectory(ast, inner)
	if err != nil || !slices.Equal(in.Filters.InPaths, []string{inner}) || in.Raw != ast.Raw || ast.Filters.InPaths[0] != root {
		t.Fatal(in, err)
	}
	ast.Filters.InPaths = []string{inner + "2"}
	if _, err := WithinDirectory(ast, inner); err == nil {
		t.Fatal("prefix sibling accepted")
	}
}
