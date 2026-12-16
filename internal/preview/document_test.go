package preview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func TestStaticTypstAndMath(t *testing.T) {
	p := &worker.Preview{Kind: "text", Name: "demo.typ", Revision: "current", Text: `#set page(margin: 1cm)
#let place = "北京"
= 会议记录
== #place
*重点* 和 #emph[标注]，$alpha + sqrt(2)$。
- 列表
+ 编号
#table(
 columns: 2,
 [姓名], [分数],
 [甲], [99],
)
$ sum_(k=1)^n k = frac(n (n+1), 2) $
#read("denied.txt")
#import "@preview/foo:1.0.0"
`}
	raw, _ := json.Marshal(p.Text)
	renderDocument(t.Context(), p, len(raw))
	for _, v := range []string{"# 会议记录", "## 北京", "**重点** 和 _标注_", "- 列表", "1. 编号", "| 姓名 | 分数 |", "| 甲 | 99 |", `\sqrt{2}`, `\sum`, `\frac{n (n+1)}{2}`, "`#read(\"denied.txt\")`"} {
		if !strings.Contains(p.Rendered, v) {
			t.Errorf("missing %q in %q", v, p.Rendered)
		}
	}
	if len(p.Formulas) != 2 {
		t.Fatalf("formulas=%d, output=%s", len(p.Formulas), p.Rendered)
	}
	for _, m := range p.Formulas {
		if len(m.Alpha) == 0 || bytes.Count(m.Alpha, []byte{0}) == len(m.Alpha) {
			t.Fatal("empty alpha", m.TeX)
		}
	}
	j := worker.Job{File: p.Name, Revision: p.Revision}
	if err := p.Validate(j); err != nil {
		t.Fatal(err)
	}
	p.Formulas[0].Width = 1601
	if p.Validate(j) == nil {
		t.Fatal("unbounded dimensions")
	}
}

func TestDocumentFrames(t *testing.T) {
	s := ""
	for i := range 50 {
		s += fmt.Sprintf("test $x^%d$\n\n", i)
	}
	for _, tt := range []struct {
		ext, text    string
		render, math bool
	}{
		{"md", s, false, true}, {"typst", s, true, true},
		{"json", `{"a":42,"z": "{ [ ]"}`, true, false}, {"json", `not json`, false, false},
		{"json", strings.Repeat("[", 500) + "0" + strings.Repeat("]", 500), false, false},
		{"typ", strings.Repeat("<>&", 36000), false, false},
		{"svg", `<svg width="20" height="20"><circle r="4" cx="10" cy="10"/></svg>` + strings.Repeat(" ", 100000), false, false},
	} {
		p := &worker.Preview{Kind: "text", Name: "sample." + tt.ext, Text: tt.text, Revision: "a"}
		src, _ := json.Marshal(p.Text)
		renderDocument(t.Context(), p, len(src))
		if (p.Rendered != "") != tt.render || (len(p.Formulas) > 0) != tt.math {
			t.Errorf("%s render=%d math=%d", tt.ext, len(p.Rendered), len(p.Formulas))
		}
		if p.Text != tt.text || p.Validate(worker.Job{File: p.Name, Revision: "a"}) != nil {
			t.Errorf("%s invalid result", tt.ext)
		}
		b, _ := json.Marshal(p)
		if len(b) > worker.MaxFrame-8000 {
			t.Errorf("%s frame too large: %d", tt.ext, len(b))
		}
	}
}

func TestMathSkipsIndentedCode(t *testing.T) {
	p := &worker.Preview{}
	renderMath(t.Context(), p, "  ```text\n$hidden$\n  ```\n`$alsohidden$` and $x+y$", 1<<16)
	if len(p.Formulas) != 1 || p.Formulas[0].TeX != "x+y" {
		t.Fatalf("formulas in code or missing inline formula: %d", len(p.Formulas))
	}
}

func FuzzStaticTypeset(f *testing.F) {
	f.Add("#let x = \"\\xff\"\n#x \\好")
	f.Add("#link(\"https://example.test/\\xff\")[x]\n#table(" + strings.Repeat("\n", 7000))
	for _, s := range []string{"= Title\n\n#text(weight: \u0022bold\u0022)[Hello]", "#table(columns:2,[A],[B],[中文],[C])", "#read(`secret`)", "$ frac(3, 4) $", strings.Repeat("#(", 100)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) || len(s) > 8192 {
			t.Skip()
		}
		if out := typesetMarkup(s); !utf8.ValidString(out) {
			t.Fatal("invalid Unicode")
		}
	})
}
