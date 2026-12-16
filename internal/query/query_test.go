package query_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestTypeClassificationAndCompoundExtensions(t *testing.T) {
	cases := []struct {
		name         string
		isDir        bool
		wantGroup    model.TypeGroup
		wantCompound string
		wantLast     string
	}{
		{"backup.tar.gz", false, model.TypeGroupArchive, "tar.gz", "gz"},
		{"ARCHIVE.TAR.BZ2", false, model.TypeGroupArchive, "tar.bz2", "bz2"},
		{"types.d.ts", false, model.TypeGroupCode, "d.ts", "ts"},
		{"README", false, model.TypeGroupOther, "", ""},
		{".gitignore", false, model.TypeGroupOther, "", ""},
		{"report.PDF", false, model.TypeGroupDocument, "pdf", "pdf"},
		{"photo.jpeg", false, model.TypeGroupImage, "jpeg", "jpeg"},
		{"unknown.qzx", false, model.TypeGroupOther, "qzx", "qzx"},
		{"MyFolder.pdf", true, model.TypeGroupFolder, "", ""},
	}

	for _, tc := range cases {
		got := query.ClassifyFile(tc.name, tc.isDir)
		if got.TypeGroup != tc.wantGroup || got.CompoundExt != tc.wantCompound || got.LastExt != tc.wantLast {
			t.Errorf("ClassifyFile(%q, %v) = %+v; want group=%s compound=%q last=%q",
				tc.name, tc.isDir, got, tc.wantGroup, tc.wantCompound, tc.wantLast)
		}
	}

	// Compound ext tar.gz must match BOTH ext:tar.gz and ext:gz (Spec QRY-002).
	if !query.MatchExtension("release.tar.gz", false, "tar.gz") {
		t.Errorf("expected release.tar.gz to match ext:tar.gz")
	}
	if !query.MatchExtension("release.tar.gz", false, "gz") {
		t.Errorf("expected release.tar.gz to match ext:gz")
	}
	if query.MatchExtension("release.tar.gz", false, "tar") {
		t.Errorf("did not expect release.tar.gz to match ext:tar")
	}
}

func TestParseFiltersPhrasesAndOperators(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 12, 15, 30, 0, 0, loc)

	input := `type:document,image ext:pdf,DOCX kind:file in:"C:/My Work" size:1MiB..20MiB modified:7d "annual report" 预算 invoice OR receipt`
	ast, err := query.ParseWithOptions(input, query.ParseOptions{Now: now, Location: loc})
	if err != nil {
		t.Fatalf("ParseWithOptions failed: %v", err)
	}

	if len(ast.Filters.Types) != 2 || ast.Filters.Types[0] != model.TypeGroupDocument || ast.Filters.Types[1] != model.TypeGroupImage {
		t.Errorf("unexpected types: %+v", ast.Filters.Types)
	}
	if len(ast.Filters.Extensions) != 2 || ast.Filters.Extensions[0] != "pdf" || ast.Filters.Extensions[1] != "docx" {
		t.Errorf("unexpected extensions: %+v", ast.Filters.Extensions)
	}
	if len(ast.Filters.Kinds) != 1 || ast.Filters.Kinds[0] != model.EntryKindFile {
		t.Errorf("unexpected kinds: %+v", ast.Filters.Kinds)
	}
	if len(ast.Filters.InPaths) != 1 || ast.Filters.InPaths[0] != "C:/My Work" {
		t.Errorf("unexpected in_paths: %+v", ast.Filters.InPaths)
	}
	if len(ast.Filters.Sizes) != 1 || *ast.Filters.Sizes[0].MinBytes != 1<<20 || *ast.Filters.Sizes[0].MaxBytes != 20<<20 {
		t.Errorf("unexpected sizes: %+v", ast.Filters.Sizes)
	}
	if len(ast.Filters.Modified) != 1 || ast.Filters.Modified[0].After == nil {
		t.Fatalf("expected modified after bound")
	}
	wantAfter := now.AddDate(0, 0, -7)
	if !ast.Filters.Modified[0].After.Equal(wantAfter) {
		t.Errorf("modified after = %v, want %v", ast.Filters.Modified[0].After, wantAfter)
	}
	if len(ast.Phrases) != 1 || ast.Phrases[0] != "annual report" {
		t.Errorf("unexpected phrases: %+v", ast.Phrases)
	}
	if len(ast.Terms) != 1 || ast.Terms[0] != "预算" {
		t.Errorf("unexpected terms: %+v", ast.Terms)
	}
	if len(ast.OrGroups) != 1 || len(ast.OrGroups[0]) != 2 || ast.OrGroups[0][0] != "invoice" || ast.OrGroups[0][1] != "receipt" {
		t.Errorf("unexpected or_groups: %+v", ast.OrGroups)
	}
}

func TestWindowsDrivePathDisambiguation(t *testing.T) {
	inputs := []string{
		`C:/Work`,
		`C:\Users\Alice\report.pdf`,
		`D:/`,
		`https://example.com/docs`,
	}
	for _, in := range inputs {
		ast, err := query.Parse(in)
		if err != nil {
			t.Errorf("Parse(%q) returned unexpected error: %v", in, err)
			continue
		}
		if len(ast.Terms) != 1 || ast.Terms[0] != in {
			t.Errorf("Parse(%q) terms = %+v, want [%q]", in, ast.Terms, in)
		}
	}
}

func TestParseErrorOffsets(t *testing.T) {
	cases := []struct {
		input      string
		wantOffset int
	}{
		{`hello unknown:123`, 6},
		{`type:bogus`, 5},
		{`size:20MiB..10MiB`, 5},
		{`modified:notadate`, 9},
		{`hello "unterminated`, 6},
		{`OR report`, 0},
	}
	for _, tc := range cases {
		_, err := query.Parse(tc.input)
		var appErr *model.AppError
		if !errors.As(err, &appErr) {
			t.Fatalf("Parse(%q) expected *model.AppError, got %v", tc.input, err)
		}
		if appErr.Code != model.ErrInvalidQuery {
			t.Errorf("Parse(%q) code = %s, want %s", tc.input, appErr.Code, model.ErrInvalidQuery)
		}
		if appErr.Offset == nil || *appErr.Offset != tc.wantOffset {
			t.Errorf("Parse(%q) offset = %v, want %d (msg=%s)", tc.input, appErr.Offset, tc.wantOffset, appErr.Message)
		}
	}
}

func TestMatchesFiltersFolderNeverZeroByteFile(t *testing.T) {
	ast, err := query.Parse(`size:0..10MiB`)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	zero := int64(0)
	folder := query.FilterCandidate{
		Name:       "EmptyDir",
		NativePath: "/work/EmptyDir",
		IsDir:      true,
		SizeBytes:  &zero,
	}
	if query.MatchesFilters(folder, ast.Filters) {
		t.Fatalf("folder must NEVER match size: filter as a 0-byte file")
	}

	emptyFile := query.FilterCandidate{
		Name:       "empty.txt",
		NativePath: "/work/empty.txt",
		IsDir:      false,
		SizeBytes:  &zero,
	}
	if !query.MatchesFilters(emptyFile, ast.Filters) {
		t.Fatalf("expected 0-byte file to match size:0..10MiB")
	}
}

func TestMatchesFiltersORWithinDimensionANDAcross(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, loc)
	ast, err := query.ParseWithOptions(`ext:pdf,docx in:"/home/user/notes" modified:7d`, query.ParseOptions{Now: now, Location: loc})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	recent := now.AddDate(0, 0, -2)
	old := now.AddDate(0, 0, -20)

	if !query.MatchesFilters(query.FilterCandidate{
		Name: "spec.docx", NativePath: "/home/user/notes/spec.docx", CaseSensitive: true, ModTime: &recent,
	}, ast.Filters) {
		t.Fatalf("expected matching docx in /home/user/notes within 7d")
	}
	if query.MatchesFilters(query.FilterCandidate{
		Name: "spec.docx", NativePath: "/home/user/notes/spec.docx", CaseSensitive: true, ModTime: &old,
	}, ast.Filters) {
		t.Fatalf("expected old file to fail modified:7d")
	}
	if query.MatchesFilters(query.FilterCandidate{
		Name: "spec.txt", NativePath: "/home/user/notes/spec.txt", CaseSensitive: true, ModTime: &recent,
	}, ast.Filters) {
		t.Fatalf("expected .txt to fail ext:pdf,docx")
	}
}

func TestScopeCompatibilityPreservesQuery(t *testing.T) {
	ast, err := query.Parse(`type:document kind:folder in:/work report`)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	appsIncompat := query.CheckScopeCompatibility(ast, model.ScopeApps)
	if len(appsIncompat) != 3 {
		t.Fatalf("expected 3 incompatible filters in apps scope, got %v", appsIncompat)
	}
	contentIncompat := query.CheckScopeCompatibility(ast, model.ScopeContent)
	if len(contentIncompat) != 1 || contentIncompat[0] != "kind:folder" {
		t.Fatalf("expected kind:folder incompatible in content scope, got %v", contentIncompat)
	}
}

func TestRemoveOnlyIncompatibleTerms(t *testing.T) {
	for _, tc := range []struct {
		q, want string
		scope   model.SearchScope
	}{
		{`"ext:txt" in:"C:\目录 一" Word OR Excel kind:dir`, `"ext:txt" Word OR Excel`, model.ScopeApps},
		{`"报告 甲" type:doc,dir kind:目录,file ext:md`, `"报告 甲" type:doc kind:file ext:md`, model.ScopeContent},
		{`"kind:folder" kind:folder`, `"kind:folder"`, model.ScopeContent},
	} {
		if got := query.WithoutIncompatible(tc.q, tc.scope); got != tc.want {
			t.Errorf("%q: %q want %q", tc.q, got, tc.want)
		}
	}
}

func TestClassificationAfterCaseFolding(t *testing.T) {
	for _, name := range []string{"İİİ.go", "İ.py", "hello.İ", "abc.ß.go"} {
		f := query.ClassifyFile(name, false)
		if f.LastExt != strings.ToLower(name[strings.LastIndexByte(name, '.')+1:]) {
			t.Fatal(name, f)
		}
	}
}

func TestLiteralNameRespectsPhraseOrder(t *testing.T) {
	for raw, want := range map[string]string{`"release notes" type:document public`: "release notes public", `public "release notes"`: "public release notes", `one AND "two three" four`: "one two three four", `test OR file`: ""} {
		a, err := query.Parse(raw)
		if err != nil || query.LiteralName(a) != want {
			t.Fatalf("%q: %q / %v", raw, query.LiteralName(a), err)
		}
	}
}

func TestModifiedBoundaryAndOverflow(t *testing.T) {
	const stamp = "2025-01-15T08:00:00.123456700+08:00"
	at, _ := time.Parse(time.RFC3339Nano, stamp)
	for _, test := range []struct {
		expr string
		want [3]bool
	}{
		{">" + stamp, [3]bool{false, false, true}},
		{">=" + stamp, [3]bool{false, true, true}},
		{"<" + stamp, [3]bool{true, false, false}},
		{"<=" + stamp, [3]bool{true, true, false}},
		{stamp + "..2025-01-15T00:00:00.1234567Z", [3]bool{false, true, false}},
		{"2025-01-15..2025-01-15", [3]bool{true, true, true}},
	} {
		ast, err := query.ParseWithOptions("modified:"+test.expr, query.ParseOptions{Now: at, Location: time.UTC})
		if err != nil {
			t.Errorf("%s: %v", test.expr, err)
			continue
		}
		for i, v := range test.want {
			mt := at.Add(time.Duration(i - 1))
			if query.MatchesFilters(query.FilterCandidate{Name: "x", ModTime: &mt}, ast.Filters) != v {
				t.Errorf("%s %v want %v", test.expr, mt, v)
			}
		}
	}
	for _, v := range []string{"2025-01-16..2025-01-15", "9999-12-31", "<=9999-12-31", "2048y", "999999w", "2147483647d", "9223372036854775807h", "9223372036854775807m", "9223372036854775807mo", ">=2025-01-15T00:00:00+24:00"} {
		if _, err := query.ParseWithOptions("modified:"+v, query.ParseOptions{Now: at, Location: time.UTC}); err == nil {
			t.Errorf("accepted invalid bound %q", v)
		}
	}
}
