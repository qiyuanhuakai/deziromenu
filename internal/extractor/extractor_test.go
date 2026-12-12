package extractor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func fixturePath(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join("..", "..", "testdata", "extractor", name)
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatalf("abs fixture %s: %v", name, err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("fixture %s missing (%v) — run `go run ./testdata/extractor/generate.go`", abs, err)
	}
	return abs
}

func TestFormatRegistryAndCapabilities(t *testing.T) {
	specs := SupportedFormats()
	if len(specs) < 6 {
		t.Fatalf("expected full registry including supported and unsupported groups, got %d", len(specs))
	}
	modelCaps := ModelFormatCapabilities()
	if len(modelCaps) != len(specs) {
		t.Fatalf("model capabilities count %d != registry count %d", len(modelCaps), len(specs))
	}

	// Verify P0 supported formats.
	supportedChecks := map[string]string{
		"notes.txt":   "plain_text",
		"main.go":     "plain_text",
		"index.html":  "html",
		"report.pdf":  "pdf",
		"spec.docx":   "ooxml",
		"budget.xlsx": "ooxml",
		"deck.pptx":   "ooxml",
		"macro.docm":  "ooxml",
		"macro.xlsm":  "ooxml",
		"macro.pptm":  "ooxml",
	}
	for name, wantID := range supportedChecks {
		spec, ok := LookupFormat(name, nil, nil)
		if !ok || spec.FormatID != wantID {
			t.Errorf("LookupFormat(%q) = (%+v, %v), want format_id=%q ok=true", name, spec, ok, wantID)
		}
	}

	// Verify explicitly unsupported formats (Spec TXT-002).
	unsupported := []string{
		"archive.zip", "bundle.tar.gz", "app.7z", "legacy.doc", "legacy.xls", "legacy.ppt",
		"photo.png", "song.mp3", "movie.mp4", "program.exe", "book.epub", "mail.eml",
	}
	for _, name := range unsupported {
		spec, ok := LookupFormat(name, []byte("PK\x03\x04fakezip"), nil)
		if ok || spec.Supported {
			t.Errorf("LookupFormat(%q) unexpectedly supported: %+v", name, spec)
		}
	}

	// Arbitrary ZIP bytes with extensionless filename MUST NOT sniff as OOXML.
	if spec, ok := LookupFormat("noext_archive", []byte("PK\x03\x04arbitrary"), nil); ok {
		t.Errorf("extensionless ZIP sniffed as supported: %+v", spec)
	}

	// Validate magic check rejects renamed non-ZIP .docx and non-PDF .pdf.
	docxSpec, _ := LookupFormat("fake.docx", nil, nil)
	if ValidateMagic(docxSpec, []byte("plain text pretending to be docx")) {
		t.Error("ValidateMagic accepted non-ZIP bytes for .docx")
	}
	pdfSpec, _ := LookupFormat("fake.pdf", nil, nil)
	if ValidateMagic(pdfSpec, []byte("not a pdf header")) {
		t.Error("ValidateMagic accepted non-%PDF- bytes for .pdf")
	}
}

func TestPlainTextEncodings_AC_TXT_01(t *testing.T) {
	pool := NewPool(PoolConfig{MaxWorkers: 1, AllowInProcessFallback: true})
	defer pool.Close()
	ctx := context.Background()

	cases := []struct {
		name     string
		fixture  string
		encoding string
		wantSub  string
		wantSt   Status
	}{
		{"utf8", "utf8.txt", "", "本地搜索与索引构建指南", StatusOK},
		{"utf8_bom", "utf8_bom.txt", "", "中文内容检索测试", StatusOK},
		{"utf16le_bom", "utf16le_bom.txt", "", "第二行中文搜索测试", StatusOK},
		{"utf16be_bom", "utf16be_bom.txt", "", "第三行跨平台检索测试", StatusOK},
		{"gb18030_configured", "gb18030.txt", "gb18030", "德齐罗菜单本地检索", StatusOK},
		{"gbk_configured", "gbk.txt", "gbk", "年度财务摘要", StatusOK},
		{"shiftjis_configured", "shiftjis.txt", "shift-jis", "高速検索エンジン", StatusOK},
		{"windows1252_configured", "windows1252.txt", "windows-1252", "Café résumé — €500", StatusOK},
		// Unconfigured non-UTF-8 MUST NOT be silently corrupted!
		{"gb18030_unconfigured", "gb18030.txt", "", "", StatusEncodingUnsupported},
		{"shiftjis_unconfigured", "shiftjis.txt", "", "", StatusEncodingUnsupported},
		{"windows1252_unconfigured", "windows1252.txt", "", "", StatusEncodingUnsupported},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := pool.Extract(ctx, ExtractRequest{
				NativePath: fixturePath(t, tc.fixture),
				Encoding:   tc.encoding,
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.Status != tc.wantSt {
				t.Fatalf("status = %s (reason=%q), want %s", res.Status, res.Reason, tc.wantSt)
			}
			if tc.wantSub != "" {
				if !strings.Contains(res.Text, tc.wantSub) {
					t.Errorf("extracted text %q missing %q", res.Text, tc.wantSub)
				}
				if !res.HasVerifiedLines {
					t.Error("plain text should have HasVerifiedLines=true")
				}
				if res.Version.Fingerprint == "" || !strings.HasPrefix(res.Version.Fingerprint, "sha256:") {
					t.Errorf("expected sha256 fingerprint, got %q", res.Version.Fingerprint)
				}
			} else if res.Text != "" {
				t.Errorf("expected empty text on ENCODING_UNSUPPORTED, got %q", res.Text)
			}
		})
	}
}

func TestPlainTextTruncationAndUTF8Boundary_AC_TXT_05(t *testing.T) {
	dir := t.TempDir()
	// Create a file of repeating 3-byte CJK runes so a 100-byte raw cap cuts mid-rune (100 % 3 == 1).
	content := strings.Repeat("中", 100) // 300 bytes
	p := filepath.Join(dir, "long_cjk.txt")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	pool := NewPool(PoolConfig{MaxWorkers: 1, AllowInProcessFallback: true})
	defer pool.Close()

	res, err := pool.Extract(context.Background(), ExtractRequest{
		NativePath:  p,
		MaxRawBytes: 100,
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if res.Status != StatusTruncated || !res.Truncated {
		t.Fatalf("expected StatusTruncated/Truncated=true, got status=%s truncated=%v", res.Status, res.Truncated)
	}
	if res.IndexedBytes != 100 || res.TotalBytes != 300 {
		t.Errorf("expected IndexedBytes=100 TotalBytes=300, got %d / %d", res.IndexedBytes, res.TotalBytes)
	}
	if !utf8.ValidString(res.Text) || strings.ContainsRune(res.Text, utf8.RuneError) {
		t.Errorf("truncated CJK text is not clean UTF-8: %q", res.Text)
	}
	if len(res.Text) != 99 { // 33 complete 3-byte runes
		t.Errorf("expected 99 valid UTF-8 bytes, got %d", len(res.Text))
	}
	if res.Reason == "" {
		t.Error("expected non-empty truncation reason")
	}
}

func TestHTMLExtraction_AC_TXT_02(t *testing.T) {
	pool := NewPool(PoolConfig{MaxWorkers: 1, AllowInProcessFallback: true})
	defer pool.Close()

	res, err := pool.Extract(context.Background(), ExtractRequest{
		NativePath: fixturePath(t, "sample.html"),
	})
	if err != nil {
		t.Fatalf("Extract HTML failed: %v", err)
	}
	if res.Status != StatusOK {
		t.Fatalf("status = %s (%s), want ok", res.Status, res.Reason)
	}
	if res.HasVerifiedLines {
		t.Error("HTML must NOT claim HasVerifiedLines=true")
	}
	for _, want := range []string{"DeziroMenu Architecture & Spec", "Local Search & Indexing", "中文", "—", "zero scripts executed"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("HTML text missing %q; got %q", want, res.Text)
		}
	}
	for _, forbidden := range []string{"DO_NOT_INDEX_SCRIPT", "secret-css-token", "DO_NOT_INDEX_NOSCRIPT", "<h1>", "<script>"} {
		if strings.Contains(res.Text, forbidden) {
			t.Errorf("HTML text leaked forbidden token %q; got %q", forbidden, res.Text)
		}
	}
}

func TestPDFExtractionAndClassifications_AC_TXT_02_03(t *testing.T) {
	ctx := context.Background()

	// Valid multi-page PDF
	raw, err := os.ReadFile(fixturePath(t, "multipage.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	res := ExtractPDFBytes(ctx, raw, int64(len(raw)), DefaultMaxContainerTextBytes)
	if res.Status != StatusOK {
		t.Fatalf("multipage.pdf status=%s reason=%q", res.Status, res.Reason)
	}
	if res.HasVerifiedLines {
		t.Error("PDF must NEVER fake source line numbers")
	}
	if !strings.Contains(res.Text, "Quarterly Report Overview") || !strings.Contains(res.Text, "FlateDecode needle alpha") {
		t.Errorf("multipage.pdf missing expected page text: %q", res.Text)
	}
	if len(res.Sections) != 2 || res.Sections[0].Page != 1 || res.Sections[1].Page != 2 {
		t.Errorf("expected 2 verifiable page spans, got %+v", res.Sections)
	}

	// Failure classifications
	failCases := []struct {
		fixture string
		want    Status
	}{
		{"encrypted.pdf", StatusEncrypted},
		{"scanned_notext.pdf", StatusScannedNoText},
		{"corrupted.pdf", StatusCorrupted},
		{"undecodable.pdf", StatusUndecodable},
	}
	for _, tc := range failCases {
		t.Run(tc.fixture, func(t *testing.T) {
			b, err := os.ReadFile(fixturePath(t, tc.fixture))
			if err != nil {
				t.Fatal(err)
			}
			got := ExtractPDFBytes(ctx, b, int64(len(b)), DefaultMaxContainerTextBytes)
			if got.Status != tc.want {
				t.Fatalf("%s status = %s (reason=%q), want %s", tc.fixture, got.Status, got.Reason, tc.want)
			}
		})
	}

	// Container raw size cap MUST skip, never truncate container bytes!
	pool := NewPool(PoolConfig{MaxWorkers: 1, AllowInProcessFallback: true})
	defer pool.Close()
	overRes, err := pool.Extract(ctx, ExtractRequest{
		NativePath:  fixturePath(t, "multipage.pdf"),
		MaxRawBytes: 128, // smaller than multipage.pdf
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if overRes.Status != StatusSizeExceeded {
		t.Fatalf("oversized PDF status=%s, want %s", overRes.Status, StatusSizeExceeded)
	}
	if overRes.Text != "" {
		t.Error("oversized PDF must NOT return truncated container text")
	}
}

func TestOOXMLExtractionAndAntiAbuse_AC_TXT_02_03(t *testing.T) {
	ctx := context.Background()
	caps := DefaultContainerCaps()

	// DOCX
	docxRaw, _ := os.ReadFile(fixturePath(t, "sample.docx"))
	docxRes := ExtractOOXMLBytes(ctx, ".docx", docxRaw, int64(len(docxRaw)), DefaultMaxContainerTextBytes, caps)
	if docxRes.Status != StatusOK {
		t.Fatalf("sample.docx status=%s reason=%q", docxRes.Status, docxRes.Reason)
	}
	if docxRes.HasVerifiedLines {
		t.Error("DOCX must not claim HasVerifiedLines")
	}
	for _, want := range []string{"DeziroMenu DOCX specification", "文档内容检索验证", "Confidential Project Header", "Footnote reference alpha"} {
		if !strings.Contains(docxRes.Text, want) {
			t.Errorf("DOCX missing %q in %q", want, docxRes.Text)
		}
	}
	if len(docxRes.Sections) < 3 {
		t.Errorf("expected Document/Header/Footnotes sections, got %+v", docxRes.Sections)
	}

	// Macro-enabled DOCM: extracts XML text only, NEVER indexes/executes vbaProject.bin
	docmRaw, _ := os.ReadFile(fixturePath(t, "macro.docm"))
	docmRes := ExtractOOXMLBytes(ctx, ".docm", docmRaw, int64(len(docmRaw)), DefaultMaxContainerTextBytes, caps)
	if docmRes.Status != StatusOK {
		t.Fatalf("macro.docm status=%s reason=%q", docmRes.Status, docmRes.Reason)
	}
	if strings.Contains(docmRes.Text, "MACRO_PAYLOAD") {
		t.Error("macro.docm leaked binary vbaProject.bin macro payload!")
	}
	if !strings.Contains(docmRes.Text, "DeziroMenu DOCX specification") {
		t.Error("macro.docm missing document XML text")
	}

	// XLSX: verifiable sheet names + sharedStrings + inlineStr + numbers
	xlsxRaw, _ := os.ReadFile(fixturePath(t, "sample.xlsx"))
	xlsxRes := ExtractOOXMLBytes(ctx, ".xlsx", xlsxRaw, int64(len(xlsxRaw)), DefaultMaxContainerTextBytes, caps)
	if xlsxRes.Status != StatusOK {
		t.Fatalf("sample.xlsx status=%s reason=%q", xlsxRes.Status, xlsxRes.Reason)
	}
	for _, want := range []string{"DeziroMenu Enterprise", "42000", "总计收入", "InlineNoteGamma"} {
		if !strings.Contains(xlsxRes.Text, want) {
			t.Errorf("XLSX missing %q in %q", want, xlsxRes.Text)
		}
	}
	if len(xlsxRes.Sections) != 2 || xlsxRes.Sections[0].Label != "Sheet: Q4 Revenue" || xlsxRes.Sections[1].Label != "Sheet: Summary" {
		t.Errorf("unexpected XLSX sheet sections: %+v", xlsxRes.Sections)
	}

	// PPTX: slides sorted numerically + notes
	pptxRaw, _ := os.ReadFile(fixturePath(t, "sample.pptx"))
	pptxRes := ExtractOOXMLBytes(ctx, ".pptx", pptxRaw, int64(len(pptxRaw)), DefaultMaxContainerTextBytes, caps)
	if pptxRes.Status != StatusOK {
		t.Fatalf("sample.pptx status=%s reason=%q", pptxRes.Status, pptxRes.Reason)
	}
	for _, want := range []string{"Slide One Architecture Deck", "Slide Two Roadmap Milestones", "Speaker note remember benchmarks"} {
		if !strings.Contains(pptxRes.Text, want) {
			t.Errorf("PPTX missing %q in %q", want, pptxRes.Text)
		}
	}
	if len(pptxRes.Sections) != 3 {
		t.Errorf("expected 3 PPTX sections (Slide 1, Slide 1 Notes, Slide 2), got %+v", pptxRes.Sections)
	}

	// Anti-abuse: ZIP bomb bounded cleanly (truncated, never OOMs)
	bombRaw, _ := os.ReadFile(fixturePath(t, "zipbomb.docx"))
	bombRes := ExtractOOXMLBytes(ctx, ".docx", bombRaw, int64(len(bombRaw)), 64<<10, ContainerCaps{
		MaxZIPEntries:       128,
		MaxEntryDecompBytes: 256 << 10,
		MaxTotalDecompBytes: 256 << 10,
		MaxXMLDepth:         64,
	})
	if bombRes.Status != StatusTruncated || !bombRes.Truncated {
		t.Fatalf("zipbomb.docx status=%s truncated=%v, want truncated", bombRes.Status, bombRes.Truncated)
	}
	if len(bombRes.Text) > 64<<10 {
		t.Errorf("zipbomb output exceeded cap: %d", len(bombRes.Text))
	}

	// Anti-abuse: XML nesting depth bomb rejected cleanly
	xmlBombRaw, _ := os.ReadFile(fixturePath(t, "xmlbomb.docx"))
	xmlBombRes := ExtractOOXMLBytes(ctx, ".docx", xmlBombRaw, int64(len(xmlBombRaw)), DefaultMaxContainerTextBytes, caps)
	if xmlBombRes.Status != StatusCorrupted {
		t.Fatalf("xmlbomb.docx status=%s, want corrupted (depth exceeded)", xmlBombRes.Status)
	}

	// Anti-abuse: Too many ZIP entries rejected cleanly
	manyRaw, _ := os.ReadFile(fixturePath(t, "manyentries.docx"))
	manyRes := ExtractOOXMLBytes(ctx, ".docx", manyRaw, int64(len(manyRaw)), DefaultMaxContainerTextBytes, caps)
	if manyRes.Status != StatusCorrupted {
		t.Fatalf("manyentries.docx status=%s, want corrupted (entry cap exceeded)", manyRes.Status)
	}

	// Arbitrary ZIP, legacy DOC, PNG rejected as FORMAT_UNSUPPORTED via Pool
	pool := NewPool(PoolConfig{MaxWorkers: 1, AllowInProcessFallback: true})
	defer pool.Close()
	for _, name := range []string{"arbitrary.zip", "legacy.doc", "fake.png"} {
		res, err := pool.Extract(ctx, ExtractRequest{NativePath: fixturePath(t, name)})
		if err != nil {
			t.Fatalf("%s unexpected err: %v", name, err)
		}
		if res.Status != StatusFormatUnsupported {
			t.Errorf("%s status=%s, want %s", name, res.Status, StatusFormatUnsupported)
		}
		if strings.Contains(res.Text, "MUST_NEVER") {
			t.Errorf("%s leaked archive contents!", name)
		}
	}
}

func TestHandleBoundVerificationAndFingerprinting_AC_TXT_09(t *testing.T) {
	// 1. Cloud placeholder attribute flags detection
	if IsCloudPlaceholderAttributes(0) {
		t.Error("normal file attributes flagged as cloud placeholder")
	}
	for _, flag := range []uint32{WinFileAttrOffline, WinFileAttrRecallOnOpen, WinFileAttrRecallOnDataAccess} {
		if !IsCloudPlaceholderAttributes(flag) {
			t.Errorf("cloud placeholder flag 0x%X not detected", flag)
		}
	}

	// 2. Same-size + preserved-mtime edit MUST be detected via SHA-256 fingerprint!
	dir := t.TempDir()
	p := filepath.Join(dir, "tamper.txt")
	orig := []byte("alpha beta gamma 001")
	if err := os.WriteFile(p, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	fixedTime := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(p, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}

	pool := NewPool(PoolConfig{MaxWorkers: 1, AllowInProcessFallback: true})
	defer pool.Close()
	ctx := context.Background()

	res1, err := pool.Extract(ctx, ExtractRequest{NativePath: p, AllowedRoot: dir})
	if err != nil || res1.Status != StatusOK {
		t.Fatalf("initial extract failed: status=%s err=%v", res1.Status, err)
	}
	match, _, st, _ := pool.VerifyVersion(ctx, p, dir, res1.Version)
	if !match || st != StatusOK {
		t.Fatalf("unmodified file failed VerifyVersion: match=%v status=%s", match, st)
	}

	// Overwrite with IDENTICAL length and RESTORE exact mtime!
	modified := []byte("alpha beta gamma 999")
	if len(modified) != len(orig) {
		t.Fatal("test bug: lengths differ")
	}
	if err := os.WriteFile(p, modified, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, fixedTime, fixedTime); err != nil {
		t.Fatal(err)
	}

	match2, cur2, st2, _ := pool.VerifyVersion(ctx, p, dir, res1.Version)
	if match2 {
		t.Fatal("same-size + preserved-mtime modification was NOT detected!")
	}
	if st2 != StatusMutatedDuringRead {
		t.Errorf("expected StatusMutatedDuringRead, got %s", st2)
	}
	if cur2.Fingerprint == res1.Version.Fingerprint {
		t.Error("expected SHA-256 fingerprint to change after same-size preserved-mtime edit")
	}

	// 3. AllowedRoot boundary check rejects files outside allowed root.
	otherDir := t.TempDir()
	outsideFile := filepath.Join(otherDir, "outside.txt")
	_ = os.WriteFile(outsideFile, []byte("secret outside root"), 0o644)
	outRes, _ := pool.Extract(ctx, ExtractRequest{NativePath: outsideFile, AllowedRoot: dir})
	if outRes.Status != StatusPermissionDenied {
		t.Errorf("expected StatusPermissionDenied for file outside AllowedRoot, got %s", outRes.Status)
	}

	// 4. Concurrent mutation during read triggers retry and recovers cleanly.
	mutFile := filepath.Join(dir, "mutating.txt")
	_ = os.WriteFile(mutFile, []byte("version one"), 0o644)
	attempts := 0
	testBeforeReadHook = func(path string, attempt int) {
		if path != mutFile {
			return
		}
		attempts++
		if attempt == 0 {
			// Mutate size + content mid-read on first attempt only!
			_ = os.WriteFile(mutFile, []byte("version two much longer content"), 0o644)
		}
	}
	defer func() { testBeforeReadHook = nil }()

	mutRes, err := pool.Extract(ctx, ExtractRequest{NativePath: mutFile, AllowedRoot: dir})
	if err != nil || mutRes.Status != StatusOK {
		t.Fatalf("expected clean retry recovery after mid-read mutation, got status=%s reason=%q err=%v", mutRes.Status, mutRes.Reason, err)
	}
	if attempts < 2 {
		t.Errorf("expected at least 2 read attempts after mid-read mutation, got %d", attempts)
	}
	if !strings.Contains(mutRes.Text, "version two much longer content") {
		t.Errorf("expected post-mutation content after retry, got %q", mutRes.Text)
	}
}

func TestSnippetsAndLocations_TXT_004(t *testing.T) {
	// 1. Plain text verified 1-based line numbers + highlight rune offsets + max 2 snippets + 160-240 rune cap.
	longPara := strings.Repeat("filler words for context window padding ", 10)
	textBody := "Header line one\n" +
		longPara + "DeziroMenu Quarterly Target Match here " + longPara + "\n" +
		"Line three unrelated\n" +
		longPara + "Second distinct Target occurrence with 中文高亮测试 " + longPara + "\n" +
		longPara + "Third Target occurrence must be capped at 2 snippets " + longPara
	plainRes := &ExtractResult{
		Text:             textBody,
		Status:           StatusOK,
		HasVerifiedLines: true,
	}

	snippets := BuildSnippets(plainRes, []string{"target", "中文高亮"}, []string{"Quarterly Target"}, 5)
	if len(snippets) != 2 {
		t.Fatalf("expected max 2 snippets enforced, got %d", len(snippets))
	}
	for i, sn := range snippets {
		rc := utf8.RuneCountInString(sn.Text)
		if rc < 120 || rc > DefaultSnippetMaxRunes {
			t.Errorf("snippet[%d] rune count %d out of expected bounded range [120, %d]: %q", i, rc, DefaultSnippetMaxRunes, sn.Text)
		}
		if sn.LineNumber == nil || *sn.LineNumber <= 0 {
			t.Errorf("plain text snippet[%d] missing verified LineNumber", i)
		}
		if sn.PageNumber != nil || sn.Section != "" {
			t.Errorf("plain text snippet[%d] should not set PageNumber/Section", i)
		}
		if len(sn.Highlights) == 0 {
			t.Errorf("snippet[%d] missing highlight ranges", i)
		}
		runes := []rune(sn.Text)
		for _, h := range sn.Highlights {
			if h.Start < 0 || h.End <= h.Start || h.End > len(runes) {
				t.Errorf("snippet[%d] invalid highlight range %+v for runeLen=%d", i, h, len(runes))
				continue
			}
			got := strings.ToLower(string(runes[h.Start:h.End]))
			if !strings.Contains(got, "target") && !strings.Contains(got, "中文高亮") {
				t.Errorf("snippet[%d] highlight %+v extracted unexpected text %q", i, h, got)
			}
		}
	}
	if *snippets[0].LineNumber != 2 {
		t.Errorf("expected first snippet on line 2, got line %d", *snippets[0].LineNumber)
	}

	// 2. PDF snippets MUST carry PageNumber and NEVER fake LineNumber.
	pdfRaw, _ := os.ReadFile(fixturePath(t, "multipage.pdf"))
	pdfRes := ExtractPDFBytes(context.Background(), pdfRaw, int64(len(pdfRaw)), DefaultMaxContainerTextBytes)
	pdfSnips := BuildSnippets(pdfRes, []string{"FlateDecode"}, nil, 2)
	if len(pdfSnips) != 1 {
		t.Fatalf("expected 1 PDF snippet, got %d", len(pdfSnips))
	}
	if pdfSnips[0].LineNumber != nil {
		t.Errorf("PDF snippet faked LineNumber=%d!", *pdfSnips[0].LineNumber)
	}
	if pdfSnips[0].PageNumber == nil || *pdfSnips[0].PageNumber != 2 {
		t.Errorf("expected PDF snippet PageNumber=2, got %v", pdfSnips[0].PageNumber)
	}
	if pdfSnips[0].Section != "Page 2" {
		t.Errorf("expected PDF Section 'Page 2', got %q", pdfSnips[0].Section)
	}

	// 3. XLSX snippets MUST carry Sheet section and NEVER fake LineNumber.
	xlsxRaw, _ := os.ReadFile(fixturePath(t, "sample.xlsx"))
	xlsxRes := ExtractOOXMLBytes(context.Background(), ".xlsx", xlsxRaw, int64(len(xlsxRaw)), DefaultMaxContainerTextBytes, DefaultContainerCaps())
	xlsxSnips := BuildSnippets(xlsxRes, []string{"DeziroMenu"}, nil, 2)
	if len(xlsxSnips) != 1 {
		t.Fatalf("expected 1 XLSX snippet, got %d", len(xlsxSnips))
	}
	if xlsxSnips[0].LineNumber != nil {
		t.Errorf("XLSX snippet faked LineNumber=%d!", *xlsxSnips[0].LineNumber)
	}
	if xlsxSnips[0].Section != "Sheet: Q4 Revenue" {
		t.Errorf("expected XLSX Section 'Sheet: Q4 Revenue', got %q", xlsxSnips[0].Section)
	}

	// 4. HTML snippets MUST NEVER fake LineNumber.
	htmlRaw, _ := os.ReadFile(fixturePath(t, "sample.html"))
	htmlRes := ExtractHTMLBytes(context.Background(), htmlRaw, int64(len(htmlRaw)), false, "", DefaultMaxPlainTextBytes)
	htmlSnips := BuildSnippets(htmlRes, []string{"Indexing"}, nil, 2)
	if len(htmlSnips) != 1 || htmlSnips[0].LineNumber != nil {
		t.Errorf("HTML snippet should exist with LineNumber=nil, got %+v", htmlSnips)
	}

	// Verify UTF-8 validity even on pure-bytes truncation helper.
	if bytes.Contains([]byte(snippets[0].Text), []byte{0}) {
		t.Error("snippet contains NUL byte")
	}
}
