package shared

import (
	"strings"
	"testing"
)

func TestLiteralGlobPathBoundaries(t *testing.T) {
	for _, literal := range []string{"a", "a/b", "a/a/b", "node_modules", ".git", "文档", "/name", "name/"} {
		for _, path := range []string{"", "/", "a", "b", "ba", "ba/a/b", "a/a/a/b", "a/a/b/x", "a/ab/b", "a/bx/a/b", "a/node_modules", "node_modules/a", "a/.git/meta", ".github", "文档/示例", "name/", "/name"} {
			want := strings.Contains("/"+path+"/", "/"+literal+"/")
			if got := globMatch("**/"+literal+"/**", path); got != want {
				t.Errorf("literal=%q path=%q got=%t want=%t", literal, path, got, want)
			}
		}
	}
}
