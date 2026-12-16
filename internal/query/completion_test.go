package query

import (
	"strings"
	"testing"
)

func TestSuggestions(t *testing.T) {
	for _, raw := range []string{"", " ", "in", "C:", `D:\ext`, `"ext:"`, `in:"foo ext`, "> ext:", "https://host", "sizeable", "foo ", "ext:md"} {
		if got := Suggestions(raw, false); len(got) != 0 {
			t.Errorf("%q: %+v", raw, got)
		}
	}
	for raw, first := range map[string]string{"账本 ex": "ext:pdf", `"项目 ①" EXT:.p`: "ext:pdf", "ext:md,d": "ext:md,docx", "ty": "type:document", "kind:fo": "kind:folder", "size:": "size:>10MiB", "modified:7": "modified:7d", "in:": "in:"} {
		opts := Suggestions(raw, false)
		if len(opts) == 0 || opts[0].Text != first {
			t.Errorf("%q: %+v", raw, opts)
		}
	}
	for _, raw := range []string{"项目", "项目 ", "ext:", "type:", "kind:", "modified:", "size:", "in:"} {
		options := Suggestions(raw, strings.HasPrefix(raw, "项目"))
		if len(options) == 0 {
			t.Fatal(raw)
		}
		for _, o := range options {
			s := string([]rune(raw)[:o.Start]) + o.Text
			if o.Field == "in" {
				s += `"C:/My Work"`
			}
			if _, err := Parse(s); err != nil {
				t.Errorf("invalid suggestion %s: %v", s, err)
			}
		}
	}
}
