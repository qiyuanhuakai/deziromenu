//go:build ignore

// Command generate deterministically produces reproducible content extractor test fixtures
// under testdata/extractor/ covering Spec §19.3 AC-TXT-01..09.
//
// Usage: go run ./testdata/extractor/generate.go
package main

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func main() {
	outDir := filepath.Join("testdata", "extractor")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		panic(err)
	}

	// AC-TXT-01: Plain text encodings
	mustWrite(outDir, "utf8.txt", []byte("Line one: DeziroMenu launcher overview\nLine two: 本地搜索与索引构建指南\nLine three: quarterly budget needle review\nLine four: final summary line\n"))
	mustWrite(outDir, "utf8_bom.txt", append([]byte{0xEF, 0xBB, 0xBF}, []byte("UTF8 BOM Header\n中文内容检索测试\n")...))
	mustWrite(outDir, "utf16le_bom.txt", encodeUTF16BOM("UTF-16LE Header\n第二行中文搜索测试\n", true))
	mustWrite(outDir, "utf16be_bom.txt", encodeUTF16BOM("UTF-16BE Header\n第三行跨平台检索测试\n", false))
	mustWrite(outDir, "gb18030.txt", mustEncode(simplifiedchinese.GB18030, "第一行：GB18030编码测试文档\n第二行：德齐罗菜单本地检索\n"))
	mustWrite(outDir, "gbk.txt", mustEncode(simplifiedchinese.GBK, "GBK编码报告：年度财务摘要\n"))
	mustWrite(outDir, "shiftjis.txt", mustEncode(japanese.ShiftJIS, "Shift-JISテスト文書：高速検索エンジン\n"))
	mustWrite(outDir, "windows1252.txt", mustEncode(charmap.Windows1252, "Café résumé — €500 budget report\n"))

	// AC-TXT-02: HTML (strip script/style, decode entities, zero network fetches)
	htmlDoc := `<!DOCTYPE html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <title>DeziroMenu Architecture &amp; Spec</title>
  <link rel="stylesheet" href="https://example.invalid/never-fetch.css">
  <style>body { color: red; } .secret-css-token { display: none; }</style>
  <script>var secretScriptToken = "DO_NOT_INDEX_SCRIPT"; fetch("https://example.invalid/ping");</script>
</head>
<body>
  <h1>Local Search &amp; Indexing</h1>
  <p>Welcome to DeziroMenu &#x4E2D;&#x6587; search guide &mdash; zero scripts executed.</p>
  <noscript>DO_NOT_INDEX_NOSCRIPT</noscript>
  <img src="https://example.invalid/pixel.png" alt="ignored">
</body>
</html>`
	mustWrite(outDir, "sample.html", []byte(htmlDoc))

	// AC-TXT-02: Valid multi-page PDF with text layer (Page 1 plain, Page 2 FlateDecode compressed)
	mustWrite(outDir, "multipage.pdf", buildMultiPagePDF())

	// AC-TXT-03: Encrypted, scanned/no-text, corrupted, undecodable PDFs
	mustWrite(outDir, "encrypted.pdf", buildEncryptedPDF())
	mustWrite(outDir, "scanned_notext.pdf", buildScannedPDF())
	mustWrite(outDir, "corrupted.pdf", []byte("%PDF-1.7\n1 0 obj\n<< /Broken\nstartxref\n999999\n%%EOF\n"))
	mustWrite(outDir, "undecodable.pdf", buildUndecodablePDF())

	// AC-TXT-02: OOXML DOCX, XLSX, PPTX, macro-enabled DOCM
	mustWrite(outDir, "sample.docx", buildSampleDOCX(false))
	mustWrite(outDir, "macro.docm", buildSampleDOCX(true))
	mustWrite(outDir, "sample.xlsx", buildSampleXLSX())
	mustWrite(outDir, "sample.pptx", buildSamplePPTX())

	// AC-TXT-03: Unsupported formats & container abuse fixtures
	mustWrite(outDir, "arbitrary.zip", buildZip(map[string][]byte{
		"secret_inside_zip.txt": []byte("MUST_NEVER_BE_EXTRACTED_FROM_ARBITRARY_ZIP"),
	}))
	mustWrite(outDir, "legacy.doc", append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, []byte("legacy binary doc payload")...))
	mustWrite(outDir, "fake.png", append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, []byte("not searchable image data")...))
	mustWrite(outDir, "zipbomb.docx", buildZipBombDOCX())
	mustWrite(outDir, "xmlbomb.docx", buildXMLBombDOCX(120))
	mustWrite(outDir, "manyentries.docx", buildManyEntriesDOCX(2100))

	fmt.Println("Generated reproducible extractor fixtures in", outDir)
}

func mustWrite(dir, name string, data []byte) {
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		panic(err)
	}
}

func mustEncode(enc encoding.Encoding, s string) []byte {
	out, err := enc.NewEncoder().Bytes([]byte(s))
	if err != nil {
		panic(err)
	}
	return out
}

func encodeUTF16BOM(s string, le bool) []byte {
	units := utf16.Encode([]rune(s))
	buf := make([]byte, 2+len(units)*2)
	if le {
		buf[0], buf[1] = 0xFF, 0xFE
		for i, u := range units {
			binary.LittleEndian.PutUint16(buf[2+2*i:], u)
		}
	} else {
		buf[0], buf[1] = 0xFE, 0xFF
		for i, u := range units {
			binary.BigEndian.PutUint16(buf[2+2*i:], u)
		}
	}
	return buf
}

func buildPDF(objects []string, trailerExtra string) []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects)+1)
	for i, obj := range objects {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xrefOff := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objects); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R %s>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, trailerExtra, xrefOff)
	return buf.Bytes()
}

func buildMultiPagePDF() []byte {
	p1Stream := "BT /F1 12 Tf 72 720 Td (Page One Quarterly Report Overview) Tj T* (Executive summary for DeziroMenu) Tj ET"
	var p2Comp bytes.Buffer
	zw := zlib.NewWriter(&p2Comp)
	_, _ = zw.Write([]byte("BT /F1 12 Tf 72 720 Td (Page Two Financial Appendix) Tj T* (Compressed FlateDecode needle alpha) Tj ET"))
	_ = zw.Close()

	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R >> >> /Contents 6 0 R >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 5 0 R >> >> /Contents 7 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(p1Stream), p1Stream),
		fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n%s\nendstream", p2Comp.Len(), p2Comp.String()),
	}
	return buildPDF(objects, "")
}

func buildEncryptedPDF() []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R >>",
		"<< /Filter /Standard /V 2 /R 3 /Length 128 >>",
	}
	return buildPDF(objects, "/Encrypt 4 0 R ")
}

func buildScannedPDF() []byte {
	// Page with an Image XObject and no text operators.
	imgContent := "q 612 0 0 792 0 0 cm /Im0 Do Q"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /XObject << /Im0 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(imgContent), imgContent),
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\n\xFF\nendstream",
	}
	return buildPDF(objects, "")
}

func buildUndecodablePDF() []byte {
	// Page whose content stream uses an unsupported filter (JBIG2Decode), yielding undecodable text.
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>",
		"<< /Length 4 /Filter /JBIG2Decode >>\nstream\n1234\nendstream",
	}
	return buildPDF(objects, "")
}

func buildZip(files map[string][]byte) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			panic(err)
		}
		if _, err := w.Write(data); err != nil {
			panic(err)
		}
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func buildSampleDOCX(withMacro bool) []byte {
	files := map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`),
		"word/document.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>DeziroMenu DOCX specification body text.</w:t></w:r></w:p>
    <w:p><w:r><w:t>中文段落：文档内容检索验证。</w:t></w:r></w:p>
  </w:body>
</w:document>`),
		"word/header1.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<w:hdr xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:p><w:r><w:t>Confidential Project Header</w:t></w:r></w:p>
</w:hdr>`),
		"word/footnotes.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<w:footnotes xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:footnote><w:p><w:r><w:t>Footnote reference alpha</w:t></w:r></w:p></w:footnote>
</w:footnotes>`),
	}
	if withMacro {
		files["word/vbaProject.bin"] = []byte("\xD0\xCF\x11\xE0MACRO_PAYLOAD_MUST_NEVER_EXECUTE_OR_INDEX")
	}
	return buildZip(files)
}

func buildSampleXLSX() []byte {
	return buildZip(map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`),
		"xl/workbook.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets>
    <sheet name="Q4 Revenue" sheetId="1" r:id="rId1"/>
    <sheet name="Summary" sheetId="2" r:id="rId2"/>
  </sheets>
</workbook>`),
		"xl/_rels/workbook.xml.rels": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Target="worksheets/sheet1.xml"/>
  <Relationship Id="rId2" Target="worksheets/sheet2.xml"/>
</Relationships>`),
		"xl/sharedStrings.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>Product</t></si>
  <si><t>DeziroMenu Enterprise</t></si>
  <si><t>总计收入</t></si>
</sst>`),
		"xl/worksheets/sheet1.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c t="s"><v>0</v></c><c t="s"><v>1</v></c><c><v>42000</v></c></row>
  </sheetData>
</worksheet>`),
		"xl/worksheets/sheet2.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c t="s"><v>2</v></c><c t="inlineStr"><is><t>InlineNoteGamma</t></is></c></row>
  </sheetData>
</worksheet>`),
	})
}

func buildSamplePPTX() []byte {
	return buildZip(map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`),
		"ppt/slides/slide1.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Slide One Architecture Deck</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld>
</p:sld>`),
		"ppt/slides/slide2.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Slide Two Roadmap Milestones</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld>
</p:sld>`),
		"ppt/notesSlides/notesSlide1.xml": []byte(`<?xml version="1.0" encoding="UTF-8"?>
<p:notes xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">
  <p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Speaker note remember benchmarks</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld>
</p:notes>`),
	})
}

func buildZipBombDOCX() []byte {
	// Highly compressible ~20 MiB XML document (~20 KiB compressed) exceeding default 16 MiB entry cap.
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	chunk := "<w:p><w:r><w:t>" + strings.Repeat("AAAA ", 200) + "</w:t></w:r></w:p>"
	for sb.Len() < 20<<20 {
		sb.WriteString(chunk)
	}
	sb.WriteString(`</w:body></w:document>`)
	return buildZip(map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8"?><Types/>`),
		"word/document.xml":   []byte(sb.String()),
	})
}

func buildXMLBombDOCX(depth int) []byte {
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)
	for i := 0; i < depth; i++ {
		sb.WriteString("<w:p>")
	}
	sb.WriteString("<w:r><w:t>deep</w:t></w:r>")
	for i := 0; i < depth; i++ {
		sb.WriteString("</w:p>")
	}
	sb.WriteString(`</w:document>`)
	return buildZip(map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0" encoding="UTF-8"?><Types/>`),
		"word/document.xml":   []byte(sb.String()),
	})
}

func buildManyEntriesDOCX(count int) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("[Content_Types].xml")
	_, _ = w.Write([]byte(`<Types/>`))
	for i := 0; i < count; i++ {
		ew, err := zw.Create(fmt.Sprintf("word/extra_%04d.xml", i))
		if err != nil {
			panic(err)
		}
		_, _ = ew.Write([]byte("<a/>"))
	}
	_ = zw.Close()
	return buf.Bytes()
}
