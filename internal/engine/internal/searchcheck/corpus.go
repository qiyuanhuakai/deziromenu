// Package searchcheck exercises the same corpus through real filename engines.
// It is imported only by engine tests.
package searchcheck

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

const longNames = 210
const files = 88
const folders = 17

func Seed(t *testing.T, root string) {
	t.Helper()
	directory := func(name string) {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(name string, n int) {
		directory(filepath.Dir(name))
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, make([]byte, n), 0600); err != nil {
			t.Fatal(err)
		}
		ts := time.Date(2024, 3, 1+n%3, 9, 0, 0, 0, time.Local)
		if err := os.Chtimes(path, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < longNames; i++ {
		put(filepath.Join(fmt.Sprintf("--C--Users--Documents--work--%04d--", i), "--work--年度 报告--.txt"), 0)
	}
	put("Documents/年度 报告.txt", 0)
	for i := 0; i < 96; i++ {
		put(fmt.Sprintf("!!report--archive--%03d.pdf", i), 1)
		put(fmt.Sprintf("report--archive--%03d.pdf", i), 1)
		put(fmt.Sprintf("master-%03d/digest", i), 1)
		put(fmt.Sprintf("--digest--%03d", i), 1)
	}
	put("report.pdf", 1)
	// Prefixes which sort before the exact stem span more than one service
	// window. The result must not depend on how far the user has scrolled.
	for i := range 96 {
		put(fmt.Sprintf("!!salary--archive--%03d.pdf", i), 1)
		put(fmt.Sprintf("salary.%03d.old.pdf", i), 1)
	}
	put("salary.pdf", 1)
	put("instrumental/banjo", 1)
	put("a-instrumental-blue-banjo.log", 1)
	directory("echo")
	directory("echo echo")
	put("echo echo.txt", 1)
	put("echo echo extra.txt", 1)
	put("fudgemode.txt", 1)
	put("résumé-north.md", 1)
	put("resume-north.md", 1)
	put("glyph-Ⱥ.md", 1) // Lowercase expands by a byte.
	put("İST.txt", 1)
	put("ist.txt.md", 1)
	// Use milliseconds, the precision stored in DZN2. Parser tests exercise finer boundaries.
	for i := range 3 {
		name := fmt.Sprintf("boundary-%d.txt", i)
		put(name, 1)
		ts := time.Date(2024, 3, 2, 9, 0, 0, (123+i)*1e6, time.UTC)
		if err := os.Chtimes(filepath.Join(root, name), ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	put("release notes public.md", 1)
	put("public release notes.md", 1)
	put("hello test/testsite/docs-sample.mdwn", 1)
	put("hello test/testsite/docs-poster.svg", 1)
	put("hello test/testsite/İİİ.go", 1)
	directory("go")
	put("goose.txt", 1)
	put("light-logo.svg", 1)
	put("tag^literalname.txt", 1)
	put("^literalname.txt", 1)
	put("literalname.txt", 1)
	put("!literalname.txt", 1)
	put("cost-dollar$.js", 1)
	put("cost-dollar.js", 1)
	put("brackets[code].js", 1)
	put("quote'item.json", 1)
	put("'item.json", 1)
	put("test docs/ignore/anchorcost.txt", 1)
	put("test docs/another/anchorcost.txt", 1)
	put("test docs/anchorcost.md", 1)
	put("test docs/anchorcost.old/rename.test", 1)
	put("site/.env", 1)
	put("Documents.txt", 1)
	put("Documents-backup.txt", 2)
	put("Documents/matrix-file.tar.gz", 2)
	put("Documents/matrix-a.txt", 3)
	put("Documents2/matrix-b.txt", 4)
	put("Documents/matrix-b.md", 5)
	put("Documents/matrix-c.png", 6)
	put("Documents/matrix-d.typ", 7)
	directory("Documents/matrix-dir")
	for i := 0; i < files; i++ {
		// Repeated dates and sizes with tie-break paths in reverse name order.
		put(fmt.Sprintf("sub-%03d/%03d-ordered.txt", files-i, i), i%7)
	}
	for i := 0; i < folders; i++ {
		directory(fmt.Sprintf("!!%03d-ordered", i))
	}
}

func Verify(t *testing.T, root string, search func(context.Context, model.SearchRequest) model.SearchBatch) {
	t.Helper()
	all := func(t *testing.T, raw string, order model.SortOrder) []model.SearchItem {
		t.Helper()
		ast, err := query.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		req := model.SearchRequest{Scope: model.ScopeFiles, Query: ast, RawQuery: raw, Sort: order, Limit: 11, DeadlineMS: 5000}
		var out []model.SearchItem
		seen := map[string]bool{}
		for page := 0; page < 64; page++ {
			b := search(t.Context(), req)
			if b.Error != nil || b.Completion != model.CompletionComplete {
				t.Fatalf("%q page %d: %v %s %+v", raw, page, b.Error, b.Completion, b.Coverage)
			}
			for _, item := range b.Items {
				if seen[item.ResultID] {
					t.Fatalf("%q page %d repeated %s", raw, page, item.NativePath)
				}
				seen[item.ResultID] = true
				out = append(out, item)
			}
			if b.NextCursor == "" {
				return out
			}
			req.Cursor = b.NextCursor
			if page%2 == 0 {
				req.Limit = 24
			} else {
				req.Limit = 13
			}
		}
		t.Fatalf("%q did not finish paging", raw)
		return nil
	}
	for _, tc := range []struct {
		raw, want string
		n         int
		order     model.SortOrder
	}{
		{"documents", "Documents", longNames + 4, model.SortRelevance},
		{"documents OR nomatch_677234", "Documents", longNames + 4, model.SortRelevance},
		{"report", "report.pdf", 193, model.SortRelevance},
		{"salary", "salary.pdf", 193, model.SortRelevance},
		{"ist.txt", "İST.txt", 2, model.SortRelevance},
		{"echo echo", "echo echo", 4, model.SortRelevance},
		{`"echo" echo`, "echo echo", 4, model.SortRelevance},
		{"fudgmode", "", 0, model.SortRelevance},
		{"resume-north", "resume-north.md", 1, model.SortRelevance},
		{"RÉSUMÉ-north", "résumé-north.md", 1, model.SortRelevance},
		{"glyph-ⱥ.md", "glyph-Ⱥ.md", 1, model.SortRelevance},
		{"boundary modified:>2024-03-02T09:00:00.124Z", "boundary-2.txt", 1, model.SortModifiedAsc},
		{"boundary modified:<=2024-03-02T17:00:00.124+08:00", "boundary-1.txt", 2, model.SortModifiedDesc},
		{"boundary modified:2024-03-02T09:00:00.124Z..2024-03-02T09:00:00.124Z", "boundary-1.txt", 1, model.SortRelevance},
		{"digest", "digest", 192, model.SortRelevance},
		{`"release notes" public`, "release notes public.md", 2, model.SortRelevance},
		{"docs- type:document", "docs-sample.mdwn", 1, model.SortRelevance},
		{"docs- type:image", "docs-poster.svg", 1, model.SortRelevance},
		{"docs- type:document,image", "docs-poster.svg", 2, model.SortNameAsc},
		{"docs- type:image,document ext:mdwn", "docs-sample.mdwn", 1, model.SortRelevance},
		{"type:code ext:go", "İİİ.go", 1, model.SortRelevance},
		{"go", "go", 4, model.SortRelevance},
		{"GO kind:file", "goose.txt", 3, model.SortRelevance},
		{"^literalname", "^literalname.txt", 2, model.SortRelevance},
		{"!literalname", "!literalname.txt", 1, model.SortRelevance},
		{"cost-dollar$", "cost-dollar$.js", 1, model.SortRelevance},
		{"brackets[code]", "brackets[code].js", 1, model.SortRelevance},
		{"'item", "'item.json", 2, model.SortRelevance},
		{"anchorcost kind:folder", "anchorcost.old", 1, model.SortRelevance},
		{"anchorcost ext:md,txt", "anchorcost.md", 3, model.SortNameAsc},
		{`anchorcost ext:txt in:"` + filepath.Join(root, "test docs") + `"`, "anchorcost.txt", 2, model.SortNameAsc},
		{"env", ".env", 1, model.SortRelevance},
		{"matrix type:folder", "matrix-dir", 1, model.SortRelevance},
		{"documents kind:folder", "Documents", longNames + 2, model.SortRelevance},
		{"documents ext:txt", "Documents.txt", 2, model.SortRelevance},
		{"documents", "--C--Users--Documents--work--0000--", longNames + 4, model.SortNameAsc},
		{"年度 报告", "年度 报告.txt", longNames + 1, model.SortRelevance},
		{`"年度 报告"`, "年度 报告.txt", longNames + 1, ""},
		{"matrix ext:tar.gz", "matrix-file.tar.gz", 1, ""},
		{"matrix ext:md,txt type:document size:>3", "matrix-b.txt", 2, model.SortSizeAsc},
		{"matrix size:>3 size:<3", "matrix-file.tar.gz", 5, model.SortSizeAsc},
		{"matrix modified:2024-03-02 ext:txt", "matrix-b.txt", 1, ""},
		{"matrix type:document ext:typ", "matrix-d.typ", 1, ""},
		{"matrix size:3..5 kind:file", "matrix-a.txt", 3, model.SortSizeAsc},
		{"matrix kind:folder", "matrix-dir", 1, ""},
		{"matrix size:<100 kind:folder", "", 0, ""},
		{`matrix ext:txt in:"` + filepath.Join(root, "Documents") + `"`, "matrix-a.txt", 1, ""},
	} {
		t.Run(tc.raw+string(tc.order), func(t *testing.T) {
			results := all(t, tc.raw, tc.order)
			if len(results) != tc.n {
				t.Errorf("%q got %d, want %d", tc.raw, len(results), tc.n)
			}
			if len(results) > 0 && results[0].DisplayName != tc.want {
				t.Errorf("%q first %q, want %q", tc.raw, results[0].DisplayName, tc.want)
			}
			if strings.HasSuffix(tc.raw, " echo") && len(results) == 4 && (results[1].DisplayName != "echo echo.txt" || results[2].DisplayName != "echo echo extra.txt") {
				t.Errorf("%q stem and prefix displaced: %s, %s", tc.raw, results[1].DisplayName, results[2].DisplayName)
			}
			if tc.raw == "digest" && len(results) == 192 {
				for i, item := range results[:96] {
					if item.DisplayName != "digest" {
						t.Errorf("exact match displaced at %d by %s", i, item.DisplayName)
						break
					}
				}
			}
			if tc.raw == "report" && len(results) == 193 {
				for i, item := range results[:97] {
					if !strings.HasPrefix(item.DisplayName, "report") {
						t.Errorf("prefix displaced at %d by %s", i, item.DisplayName)
						break
					}
				}
			}
			if tc.raw == "documents" && tc.order == model.SortRelevance && len(results) > 2 && (results[1].DisplayName != "Documents.txt" || !strings.HasPrefix(results[2].DisplayName, "Documents")) {
				t.Errorf("after exact: %s, %s", results[1].DisplayName, results[2].DisplayName)
			}
		})
	}
	t.Run("name clauses before path clauses", func(t *testing.T) {
		req := model.SearchRequest{Scope: model.ScopeFiles, RawQuery: "banjo instrumental", Sort: model.SortRelevance, Limit: 12, DeadlineMS: 5000}
		for _, path := range []bool{false, true} {
			req.IncludePathMatch = path
			b := search(t.Context(), req)
			n := 1
			if path {
				n++
			}
			if b.Error != nil || len(b.Items) != n || b.Items[0].DisplayName != "a-instrumental-blue-banjo.log" || path && b.Items[1].DisplayName != "banjo" {
				names := make([]string, len(b.Items))
				for i := range b.Items {
					names[i] = b.Items[i].DisplayName
				}
				t.Fatalf("match path=%v names=%q err=%v", path, names, b.Error)
			}
		}
	})
	t.Run("fuzzy requested", func(t *testing.T) {
		b := search(t.Context(), model.SearchRequest{Scope: model.ScopeFiles, RawQuery: "fudgmode", EnableFuzzy: true, Sort: model.SortRelevance, Limit: 12, DeadlineMS: 5000})
		if b.Error != nil || len(b.Items) != 1 || b.Items[0].DisplayName != "fudgemode.txt" {
			t.Fatalf("explicit fuzzy hits=%d err=%v", len(b.Items), b.Error)
		}
	})
	for _, order := range []model.SortOrder{model.SortNameAsc, model.SortNameDesc, model.SortSizeAsc, model.SortSizeDesc, model.SortModifiedAsc, model.SortModifiedDesc} {
		t.Run(string(order), func(t *testing.T) {
			results := all(t, "ordered", order)
			if len(results) != files+folders {
				t.Fatalf("count %d want %d", len(results), files+folders)
			}
			for i := 1; i < len(results); i++ {
				a, b := results[i-1], results[i]
				ok := true
				switch order {
				case model.SortNameAsc:
					ok = a.DisplayName <= b.DisplayName
				case model.SortNameDesc:
					ok = a.DisplayName >= b.DisplayName
				case model.SortModifiedAsc:
					ok = b.ModTime == nil || a.ModTime != nil && !a.ModTime.After(*b.ModTime)
				case model.SortModifiedDesc:
					ok = b.ModTime == nil || a.ModTime != nil && !a.ModTime.Before(*b.ModTime)
				case model.SortSizeAsc:
					ok = b.SizeBytes == nil || a.SizeBytes != nil && *a.SizeBytes <= *b.SizeBytes
				case model.SortSizeDesc:
					ok = b.SizeBytes == nil || a.SizeBytes != nil && *a.SizeBytes >= *b.SizeBytes
				}
				if !ok {
					t.Fatalf("%s out of order at %d: %s, %s", order, i, a.DisplayName, b.DisplayName)
				}
			}
		})
	}
}
