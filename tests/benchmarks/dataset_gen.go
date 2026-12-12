package benchmarks

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
)

// DatasetManifest records exact reproducibility metadata per Spec §15.3.
type DatasetManifest struct {
	DatasetID      string    `json:"dataset_id"`
	Kind           string    `json:"kind"` // "real_fs" or "synthetic"
	Seed           int64     `json:"seed"`
	EntryCount     int       `json:"entry_count"`
	DirCount       int       `json:"dir_count"`
	ContentCount   int       `json:"content_count,omitempty"`
	TotalBytes     int64     `json:"total_bytes"`
	AvgPathBytes   float64   `json:"avg_path_bytes"`
	CJKRatio       float64   `json:"cjk_ratio"`
	GeneratedAt    time.Time `json:"generated_at"`
	FaultFixtures  []string  `json:"fault_fixtures,omitempty"`
	SpecialSamples []string  `json:"special_samples,omitempty"`
}

// SyntheticAppSpec describes a reproducible D0 app entry.
type SyntheticAppSpec struct {
	ID          string
	DisplayName string
	Alias       string
	ExecPath    string
	Args        []string
	Category    string
	Pinned      bool
}

// GenerateD0Specs creates 500-1000 reproducible app entries including duplicates, CJK names, and structured args.
func GenerateD0Specs(seed int64, count int) []SyntheticAppSpec {
	if count <= 0 {
		count = 800
	}
	rng := rand.New(rand.NewSource(seed))
	enPrefixes := []string{"Code", "Studio", "Terminal", "Notes", "Writer", "Calc", "Viewer", "Sync", "Player", "Design", "Build", "Monitor", "Mail", "Browser", "Archive"}
	enSuffixes := []string{"Pro", "Lite", "Editor", "Manager", "Client", "Tool", "Suite", "Hub", "Desktop", "App"}
	zhNames := []string{"微信文档", "财务报表工具", "代码审查助手", "设计稿预览", "音乐播放器", "终端管理器", "笔记整理", "云盘同步", "压缩工具", "系统监控"}
	cats := []string{"Development", "Productivity", "Media", "Utilities", "Office", ""}

	out := make([]SyntheticAppSpec, 0, count)
	// Fixed deterministic edge cases first:
	out = append(out,
		SyntheticAppSpec{ID: "app-dup-1", DisplayName: "DevTools", ExecPath: `C:\Apps\DevTools\devtools.exe`, Args: []string{"--profile", "work"}, Category: "Development", Pinned: true},
		SyntheticAppSpec{ID: "app-dup-2", DisplayName: "DevTools", ExecPath: `C:\Apps\DevTools\devtools.exe`, Args: []string{"--profile", "personal"}, Category: "Development"},
		SyntheticAppSpec{ID: "app-zh-1", DisplayName: "微信", Alias: "wx", ExecPath: `C:\Apps\WeChat\WeChat.exe`, Category: "Productivity", Pinned: true},
		SyntheticAppSpec{ID: "app-zh-2", DisplayName: "项目管理报告生成器", Alias: "pmreport", ExecPath: `C:\Apps\PM Report\gen.exe`, Args: []string{"--output", "annual report.pdf"}, Category: "Office"},
	)

	for len(out) < count {
		idx := len(out)
		var name string
		if idx%5 == 0 {
			name = fmt.Sprintf("%s %d", zhNames[rng.Intn(len(zhNames))], idx)
		} else {
			name = fmt.Sprintf("%s %s %d", enPrefixes[rng.Intn(len(enPrefixes))], enSuffixes[rng.Intn(len(enSuffixes))], idx)
		}
		var args []string
		if idx%7 == 0 {
			args = []string{"--workspace", fmt.Sprintf("ws-%d", idx), "--mode=fast"}
		}
		out = append(out, SyntheticAppSpec{
			ID:          fmt.Sprintf("d0-app-%04d", idx),
			DisplayName: name,
			ExecPath:    fmt.Sprintf(`C:\Program Files\DeziroBench\App%04d\app.exe`, idx),
			Args:        args,
			Category:    cats[rng.Intn(len(cats))],
			Pinned:      idx < 12,
		})
	}
	return out
}

// SyntheticFileEntry represents a deterministic D2 entry for synthetic index benchmarks.
type SyntheticFileEntry struct {
	Path      string
	Name      string
	IsDir     bool
	Size      int64
	ModTimeNs int64
}

// GenerateD2SyntheticEntries generates `count` (e.g. 1,000,000) realistic paths (~120-160 bytes avg, 20% CJK/mixed).
func GenerateD2SyntheticEntries(seed int64, count int) ([]SyntheticFileEntry, DatasetManifest) {
	rng := rand.New(rand.NewSource(seed))
	roots := []string{
		`C:\Users\deziro\Workspace\Projects`,
		`C:\Users\deziro\Documents\Archives`,
		`C:\Users\deziro\Workspace\Projects\SubOverlap`,
	}
	enDirs := []string{"engineering", "architecture", "quarterly-reports", "design-assets", "backend-services", "client-modules", "benchmarks", "releases", "specifications", "documentation"}
	zhDirs := []string{"年度报告", "产品设计", "研发文档", "财务归档", "测试语料"}
	exts := []string{".go", ".md", ".pdf", ".docx", ".xlsx", ".pptx", ".txt", ".json", ".yaml", ".png", ".jpg", ".mp4", ".zip", ".tar.gz", ".log", ".html"}
	enWords := []string{"report", "spec", "index", "search", "engine", "launcher", "config", "schema", "design", "summary", "invoice", "roadmap", "notes", "audit", "metrics"}
	zhWords := []string{"报告", "规格", "索引", "设计", "财务", "会议纪要", "合同", "方案", "清单", "预算"}

	entries := make([]SyntheticFileEntry, 0, count)
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixNano()
	var totalPathLen int64
	var cjkCount int
	var dirCount int

	for i := 0; i < count; i++ {
		root := roots[i%len(roots)]
		isCJK := (i % 5) == 0 // 20% CJK/mixed
		if isCJK {
			cjkCount++
		}
		var segs []string
		segs = append(segs, root)
		depth := 3 + rng.Intn(4)
		for d := 0; d < depth; d++ {
			if isCJK && d == depth-1 {
				segs = append(segs, fmt.Sprintf("%s_%02d", zhDirs[rng.Intn(len(zhDirs))], rng.Intn(50)))
			} else {
				segs = append(segs, fmt.Sprintf("%s-%02d", enDirs[rng.Intn(len(enDirs))], rng.Intn(100)))
			}
		}
		isDir := (i % 20) == 0
		var name string
		if isDir {
			dirCount++
			if isCJK {
				name = fmt.Sprintf("%s目录_%06d", zhWords[rng.Intn(len(zhWords))], i)
			} else {
				name = fmt.Sprintf("%s-dir-%06d", enWords[rng.Intn(len(enWords))], i)
			}
		} else {
			ext := exts[rng.Intn(len(exts))]
			if isCJK {
				name = fmt.Sprintf("%s_%s_%06d%s", zhWords[rng.Intn(len(zhWords))], enWords[rng.Intn(len(enWords))], i, ext)
			} else {
				name = fmt.Sprintf("%s-%s-2026-%06d%s", enWords[rng.Intn(len(enWords))], enWords[rng.Intn(len(enWords))], i, ext)
			}
		}
		fullPath := strings.Join(append(segs, name), `\`)
		totalPathLen += int64(len(fullPath))
		size := int64(0)
		if !isDir {
			size = int64(128 + rng.Intn(4*1024*1024))
		}
		entries = append(entries, SyntheticFileEntry{
			Path:      fullPath,
			Name:      name,
			IsDir:     isDir,
			Size:      size,
			ModTimeNs: baseTime - int64(rng.Intn(90*24))*int64(time.Hour),
		})
	}

	manifest := DatasetManifest{
		DatasetID:    fmt.Sprintf("D2-synthetic-%d", count),
		Kind:         "synthetic",
		Seed:         seed,
		EntryCount:   len(entries),
		DirCount:     dirCount,
		AvgPathBytes: float64(totalPathLen) / float64(max(1, len(entries))),
		CJKRatio:     float64(cjkCount) / float64(max(1, len(entries))),
		GeneratedAt:  time.Now().UTC(),
	}
	return entries, manifest
}

// GenerateRealFS generates a real directory tree on disk with `fileCount` files (used for D1 real-FS benchmarks).
func GenerateRealFS(root string, seed int64, fileCount int) (DatasetManifest, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return DatasetManifest{}, err
	}
	rng := rand.New(rand.NewSource(seed))
	enDirs := []string{"projects", "engineering", "docs", "assets", "releases", "specs", "archive", "finance"}
	zhDirs := []string{"年度报告", "产品设计", "研发归档", "会议资料"}
	enWords := []string{"report", "spec", "index", "search", "launcher", "config", "summary", "notes", "budget", "plan"}
	zhWords := []string{"报告", "方案", "索引", "设计", "预算", "纪要"}
	exts := []string{".txt", ".md", ".go", ".json", ".pdf", ".docx", ".xlsx", ".png", ".tar.gz", ".log"}

	// Create deterministic subdirectory pool (~fileCount/25 dirs, at least 16, capped at 4000).
	numDirs := fileCount / 25
	if numDirs < 16 {
		numDirs = 16
	}
	if numDirs > 4000 {
		numDirs = 4000
	}
	dirs := make([]string, 0, numDirs)
	for i := 0; i < numDirs; i++ {
		var rel string
		if i%5 == 0 {
			rel = filepath.Join(enDirs[i%len(enDirs)], zhDirs[i%len(zhDirs)], fmt.Sprintf("sub_%04d", i))
		} else {
			rel = filepath.Join(enDirs[i%len(enDirs)], fmt.Sprintf("module-%02d", i%32), fmt.Sprintf("bucket-%04d", i))
		}
		abs := filepath.Join(root, rel)
		if err := os.MkdirAll(abs, 0o755); err != nil {
			return DatasetManifest{}, err
		}
		dirs = append(dirs, abs)
	}

	var totalBytes int64
	var totalPathBytes int64
	var cjkCount int

	// Add known special-case anchor files for verification queries.
	anchors := []struct {
		rel  string
		body string
	}{
		{filepath.Join("projects", "annual report 2026.pdf"), "placeholder"},
		{filepath.Join("docs", "季度报告_终版.docx"), "placeholder"},
		{filepath.Join("archive", "backup-2026.tar.gz"), "placeholder"},
		{filepath.Join("specs", "noext_readme"), "placeholder"},
		{filepath.Join("specs", "-leading-dash;name$1.txt"), "special chars test"},
	}
	var specials []string
	for _, a := range anchors {
		p := filepath.Join(root, a.rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return DatasetManifest{}, err
		}
		if err := os.WriteFile(p, []byte(a.body), 0o644); err != nil {
			return DatasetManifest{}, err
		}
		totalBytes += int64(len(a.body))
		totalPathBytes += int64(len(p))
		specials = append(specials, a.rel)
	}

	remaining := fileCount - len(anchors)
	if remaining < 0 {
		remaining = 0
	}
	paths := make([]string, remaining)
	for i := 0; i < remaining; i++ {
		dir := dirs[i%len(dirs)]
		isCJK := (i % 5) == 0
		if isCJK {
			cjkCount++
		}
		ext := exts[rng.Intn(len(exts))]
		var name string
		if isCJK {
			name = fmt.Sprintf("%s_%s_%06d%s", zhWords[rng.Intn(len(zhWords))], enWords[rng.Intn(len(enWords))], i, ext)
		} else {
			name = fmt.Sprintf("%s-%s-%06d%s", enWords[rng.Intn(len(enWords))], enWords[rng.Intn(len(enWords))], i, ext)
		}
		p := filepath.Join(dir, name)
		paths[i] = p
		totalPathBytes += int64(len(p))
	}

	// Create files concurrently across 16 workers for fast 10k-200k real-NTFS generation while preserving exact determinism.
	const workers = 16
	var firstErr atomic.Value
	var wg sync.WaitGroup
	chunk := (len(paths) + workers - 1) / workers
	for w := 0; w < workers; w++ {
		start := w * chunk
		if start >= len(paths) {
			break
		}
		end := start + chunk
		if end > len(paths) {
			end = len(paths)
		}
		wg.Add(1)
		go func(slice []string) {
			defer wg.Done()
			for _, p := range slice {
				if firstErr.Load() != nil {
					return
				}
				f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
				if err != nil {
					firstErr.CompareAndSwap(nil, err)
					return
				}
				_ = f.Close()
			}
		}(paths[start:end])
	}
	wg.Wait()
	if v := firstErr.Load(); v != nil {
		return DatasetManifest{}, v.(error)
	}

	manifest := DatasetManifest{
		DatasetID:      fmt.Sprintf("D1-real-%d", fileCount),
		Kind:           "real_fs",
		Seed:           seed,
		EntryCount:     fileCount + len(dirs),
		DirCount:       len(dirs),
		TotalBytes:     totalBytes,
		AvgPathBytes:   float64(totalPathBytes) / float64(max(1, fileCount)),
		CJKRatio:       float64(cjkCount) / float64(max(1, remaining)),
		GeneratedAt:    time.Now().UTC(),
		SpecialSamples: specials,
	}
	return manifest, nil
}

// GenerateD3ContentCorpus creates a real multi-format content corpus (TXT UTF-8/UTF-16, HTML, PDF, DOCX, XLSX, PPTX, fault samples).
func GenerateD3ContentCorpus(root string, seed int64, docCount int) (DatasetManifest, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return DatasetManifest{}, err
	}
	rng := rand.New(rand.NewSource(seed))
	var totalBytes int64
	var faults []string

	write := func(rel string, data []byte) error {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		totalBytes += int64(len(data))
		return os.WriteFile(p, data, 0o644)
	}

	// Deterministic format anchor files for AC-TXT-01..05:
	if err := write("text/utf8_notes.txt", []byte("Line 1: DeziroMenu 索引构建指南\nLine 2: alpha beta gamma unique_utf8_token\nLine 3: 索引性能基准测试\n")); err != nil {
		return DatasetManifest{}, err
	}
	if err := write("text/utf16le_bom.txt", encodeUTF16LEBOM("UTF16 Line One: unique_utf16_marker\n第二行：中文编码测试\n")); err != nil {
		return DatasetManifest{}, err
	}
	if err := write("web/sample.html", []byte("<!doctype html><html><head><style>.hide{display:none}</style><script>var secret_script_token=1;</script></head><body><h1>Deziro HTML Title</h1><p>Readable unique_html_body content &amp; entities.</p></body></html>")); err != nil {
		return DatasetManifest{}, err
	}
	if err := write("docs/text_layer.pdf", buildMinimalTextPDF("Deziro PDF unique_pdf_token Page One", "Second Page PDF Content")); err != nil {
		return DatasetManifest{}, err
	}
	if err := write("docs/sample.docx", buildMinimalDOCX("Deziro DOCX unique_docx_token paragraph text.")); err != nil {
		return DatasetManifest{}, err
	}
	if err := write("docs/sample.xlsx", buildMinimalXLSX("Deziro XLSX unique_xlsx_token cell value")); err != nil {
		return DatasetManifest{}, err
	}
	if err := write("docs/sample.pptx", buildMinimalPPTX("Deziro PPTX unique_pptx_token slide heading")); err != nil {
		return DatasetManifest{}, err
	}

	// Fault fixtures (AC-TXT-03, AC-TXT-05):
	if err := write("faults/corrupt.pdf", []byte("%PDF-1.7\n%%CORRUPT_BINARY_GARBAGE\x00\xff\xfe\xfd")); err != nil {
		return DatasetManifest{}, err
	}
	faults = append(faults, "faults/corrupt.pdf")

	if err := write("faults/encrypted.pdf", buildEncryptedStubPDF()); err != nil {
		return DatasetManifest{}, err
	}
	faults = append(faults, "faults/encrypted.pdf")

	if err := write("faults/scanned_no_text.pdf", buildMinimalImageOnlyPDF()); err != nil {
		return DatasetManifest{}, err
	}
	faults = append(faults, "faults/scanned_no_text.pdf")

	if err := write("faults/invalid_encoding.txt", []byte{0xc4, 0xe3, 0xba, 0xc3, 0x80, 0x81, 0xfe, 0xff}); err != nil {
		return DatasetManifest{}, err
	}
	faults = append(faults, "faults/invalid_encoding.txt")

	if err := write("faults/zip_bomb.docx", buildZipBombDOCX()); err != nil {
		return DatasetManifest{}, err
	}
	faults = append(faults, "faults/zip_bomb.docx")

	// Bulk corpus documents to hit `docCount`:
	topics := []string{"architecture", "indexing", "search-engine", "benchmark", "security", "filesystem", "缓存策略", "索引构建", "并发取消", "内存预算"}
	for i := 0; i < docCount; i++ {
		t1 := topics[rng.Intn(len(topics))]
		t2 := topics[rng.Intn(len(topics))]
		sub := fmt.Sprintf("corpus/batch_%02d", i%20)
		switch i % 10 {
		case 0:
			body := fmt.Sprintf("Document %05d about %s and %s.\nDetailed paragraph discussing %s implementation and latency targets.\n", i, t1, t2, t1)
			if err := write(fmt.Sprintf("%s/doc_%05d.docx", sub, i), buildMinimalDOCX(body)); err != nil {
				return DatasetManifest{}, err
			}
		case 1:
			body := fmt.Sprintf("PDF Report %05d %s %s", i, t1, t2)
			if err := write(fmt.Sprintf("%s/doc_%05d.pdf", sub, i), buildMinimalTextPDF(body, "Page 2 summary")); err != nil {
				return DatasetManifest{}, err
			}
		case 2:
			body := fmt.Sprintf("<html><body><h1>Page %05d</h1><p>%s %s report body</p></body></html>", i, t1, t2)
			if err := write(fmt.Sprintf("%s/doc_%05d.html", sub, i), []byte(body)); err != nil {
				return DatasetManifest{}, err
			}
		default:
			var sb strings.Builder
			fmt.Fprintf(&sb, "# Document %05d: %s & %s\n", i, t1, t2)
			for l := 0; l < 12; l++ {
				fmt.Fprintf(&sb, "Line %02d: %s metrics and %s verification record item=%d\n", l+1, t1, t2, i*100+l)
			}
			if err := write(fmt.Sprintf("%s/doc_%05d.md", sub, i), []byte(sb.String())); err != nil {
				return DatasetManifest{}, err
			}
		}
	}

	manifest := DatasetManifest{
		DatasetID:     fmt.Sprintf("D3-corpus-%d", docCount),
		Kind:          "real_fs",
		Seed:          seed,
		EntryCount:    docCount + 7 + len(faults),
		ContentCount:  docCount + 7,
		TotalBytes:    totalBytes,
		GeneratedAt:   time.Now().UTC(),
		FaultFixtures: faults,
	}
	return manifest, nil
}

// ComputePercentiles calculates p50, p95, p99, mean, max from latency samples.
type LatencyStats struct {
	Count int     `json:"count"`
	MinMs float64 `json:"min_ms"`
	P50Ms float64 `json:"p50_ms"`
	P95Ms float64 `json:"p95_ms"`
	P99Ms float64 `json:"p99_ms"`
	MaxMs float64 `json:"max_ms"`
	AvgMs float64 `json:"avg_ms"`
}

func ComputeLatencyStats(samples []time.Duration) LatencyStats {
	if len(samples) == 0 {
		return LatencyStats{}
	}
	sorted := make([]time.Duration, len(samples))
	copy(sorted, samples)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	var sum time.Duration
	for _, d := range sorted {
		sum += d
	}
	pct := func(p float64) float64 {
		idx := int(float64(len(sorted)-1) * p)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		return float64(sorted[idx]) / float64(time.Millisecond)
	}
	return LatencyStats{
		Count: len(sorted),
		MinMs: float64(sorted[0]) / float64(time.Millisecond),
		P50Ms: pct(0.50),
		P95Ms: pct(0.95),
		P99Ms: pct(0.99),
		MaxMs: float64(sorted[len(sorted)-1]) / float64(time.Millisecond),
		AvgMs: (float64(sum) / float64(len(sorted))) / float64(time.Millisecond),
	}
}

func SaveManifestJSON(path string, m DatasetManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func encodeUTF16LEBOM(s string) []byte {
	u16 := utf16.Encode([]rune(s))
	buf := make([]byte, 2+len(u16)*2)
	buf[0] = 0xFF
	buf[1] = 0xFE
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(buf[2+i*2:], v)
	}
	return buf
}

// buildMinimalTextPDF builds a valid uncompressed 2-page PDF 1.4 with a readable text layer.
func buildMinimalTextPDF(page1Text, page2Text string) []byte {
	escape := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `(`, `\(`)
		s = strings.ReplaceAll(s, `)`, `\)`)
		return s
	}
	stream1 := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET\n", escape(page1Text))
	stream2 := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET\n", escape(page2Text))

	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 5 0 R >>\nendobj\n",
		"4 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 6 0 R >>\nendobj\n",
		fmt.Sprintf("5 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(stream1), stream1),
		fmt.Sprintf("6 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(stream2), stream2),
		"7 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
	}

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs)+1)
	for i, o := range objs {
		offsets[i+1] = buf.Len()
		buf.WriteString(o)
	}
	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objs)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefPos)
	return buf.Bytes()
}

func buildMinimalImageOnlyPDF() []byte {
	stream := "q 100 0 0 100 50 50 cm Q\n"
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>\nendobj\n",
		fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(stream), stream),
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs)+1)
	for i, o := range objs {
		offsets[i+1] = buf.Len()
		buf.WriteString(o)
	}
	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objs)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefPos)
	return buf.Bytes()
}

func buildEncryptedStubPDF() []byte {
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n",
		"3 0 obj\n<< /Filter /Standard /V 2 /R 3 /Length 128 /P -4 /O <00> /U <00> >>\nendobj\n",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs)+1)
	for i, o := range objs {
		offsets[i+1] = buf.Len()
		buf.WriteString(o)
	}
	xrefPos := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objs)+1)
	buf.WriteString("0000000000 65535 f \n")
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R /Encrypt 3 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xrefPos)
	return buf.Bytes()
}

func buildMinimalDOCX(text string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, _ := zw.Create("[Content_Types].xml")
	_, _ = w1.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`))
	w2, _ := zw.Create("word/document.xml")
	_, _ = fmt.Fprintf(w2, `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:body></w:document>`, xmlEscape(text))
	_ = zw.Close()
	return buf.Bytes()
}

func buildMinimalXLSX(text string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, _ := zw.Create("[Content_Types].xml")
	_, _ = w1.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`))
	w2, _ := zw.Create("xl/sharedStrings.xml")
	_, _ = fmt.Fprintf(w2, `<?xml version="1.0" encoding="UTF-8"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>%s</t></si></sst>`, xmlEscape(text))
	w3, _ := zw.Create("xl/worksheets/sheet1.xml")
	_, _ = w3.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c></row></sheetData></worksheet>`))
	_ = zw.Close()
	return buf.Bytes()
}

func buildMinimalPPTX(text string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, _ := zw.Create("[Content_Types].xml")
	_, _ = w1.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/></Types>`))
	w2, _ := zw.Create("ppt/slides/slide1.xml")
	_, _ = fmt.Fprintf(w2, `<?xml version="1.0" encoding="UTF-8"?><p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>%s</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`, xmlEscape(text))
	_ = zw.Close()
	return buf.Bytes()
}

// buildZipBombDOCX creates a tiny compressed DOCX whose XML expands to >100 MiB of zeros/spaces.
func buildZipBombDOCX() []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w1, _ := zw.Create("[Content_Types].xml")
	_, _ = w1.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`))
	w2, _ := zw.Create("word/document.xml")
	_, _ = w2.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>`))
	chunk := bytes.Repeat([]byte("A"), 64*1024)
	// 1600 * 64 KiB = 100 MiB uncompressed, compresses to ~100 KiB.
	for i := 0; i < 1600; i++ {
		_, _ = w2.Write(chunk)
	}
	_, _ = w2.Write([]byte(`</w:t></w:r></w:p></w:body></w:document>`))
	_ = zw.Close()
	return buf.Bytes()
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
