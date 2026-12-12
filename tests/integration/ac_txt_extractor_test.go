package integration_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/tests/benchmarks"
)

func buildExtractorWorkerBin(t *testing.T) string {
	t.Helper()
	root := repoRoot(t)
	bin := filepath.Join(t.TempDir(), "deziromenu-extractor")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", bin, "./cmd/deziromenu-extractor")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build deziromenu-extractor failed: %v\n%s", err, string(out))
	}
	return bin
}

// TestAC_TXT_ExtractorEndToEnd independently verifies AC-TXT-01, 02, 03, 05, 08, 09
// against freshly generated fixtures and a real compiled deziromenu-extractor child process.
func TestAC_TXT_ExtractorEndToEnd(t *testing.T) {
	workerBin := buildExtractorWorkerBin(t)
	corpusDir := t.TempDir()
	_, err := benchmarks.GenerateD3ContentCorpus(corpusDir, 42, 10)
	if err != nil {
		t.Fatalf("GenerateD3ContentCorpus: %v", err)
	}

	pool := extractor.NewPool(extractor.PoolConfig{
		MaxWorkers:   1,
		WorkerBinary: workerBin,
		SoftTimeout:  3 * time.Second,
		HardTimeout:  5 * time.Second,
		IdleTimeout:  2 * time.Second,
	})
	defer func() { _ = pool.Close() }()

	ctx := context.Background()

	// AC-TXT-01: UTF-8, BOM UTF-16LE, verified plain-text line numbers, and unsupported encoding classification.
	t.Run("AC-TXT-01_encodings_and_lines", func(t *testing.T) {
		resUTF8, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "text", "utf8_notes.txt"),
			AllowedRoot: corpusDir,
			Priority:    extractor.PriorityInteractive,
		})
		if err != nil || resUTF8.Status != extractor.StatusOK {
			t.Fatalf("UTF-8 extract failed: status=%v err=%v", resUTF8.Status, err)
		}
		if !strings.Contains(resUTF8.Text, "unique_utf8_token") || !resUTF8.HasVerifiedLines {
			t.Errorf("UTF-8 missing token or HasVerifiedLines=false")
		}
		snips := pool.BuildSnippets(resUTF8, []string{"unique_utf8_token"}, nil, 2)
		if len(snips) == 0 || snips[0].LineNumber == nil || *snips[0].LineNumber != 2 {
			t.Errorf("AC-TXT-01/TXT-004 VIOLATION: expected verified line 2 for UTF-8 match, got %+v", snips)
		}

		resUTF16, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "text", "utf16le_bom.txt"),
			AllowedRoot: corpusDir,
		})
		if err != nil || resUTF16.Status != extractor.StatusOK {
			t.Fatalf("UTF-16LE BOM extract failed: status=%v err=%v", resUTF16.Status, err)
		}
		if !strings.Contains(resUTF16.Text, "unique_utf16_marker") || !strings.Contains(resUTF16.Text, "中文编码测试") {
			t.Errorf("UTF-16LE BOM text mismatch: %q", resUTF16.Text)
		}

		resBadEnc, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "faults", "invalid_encoding.txt"),
			AllowedRoot: corpusDir,
		})
		if err != nil {
			t.Fatalf("invalid encoding returned error instead of typed status: %v", err)
		}
		if resBadEnc.Status != extractor.StatusEncodingUnsupported && resBadEnc.Status != extractor.StatusCorrupted && resBadEnc.Status != extractor.StatusFormatUnsupported {
			t.Errorf("AC-TXT-01 VIOLATION: invalid encoding file got status=%s (want encoding_unsupported/corrupted)", resBadEnc.Status)
		}
	})

	// AC-TXT-02: HTML (no script text), PDF (text layer, NO fake line numbers!), DOCX/XLSX/PPTX.
	t.Run("AC-TXT-02_html_pdf_ooxml", func(t *testing.T) {
		resHTML, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "web", "sample.html"),
			AllowedRoot: corpusDir,
		})
		if err != nil || resHTML.Status != extractor.StatusOK {
			t.Fatalf("HTML extract failed: status=%v err=%v", resHTML.Status, err)
		}
		if !strings.Contains(resHTML.Text, "unique_html_body") {
			t.Errorf("HTML body not extracted: %q", resHTML.Text)
		}
		if strings.Contains(resHTML.Text, "secret_script_token") {
			t.Errorf("AC-TXT-02 VIOLATION: <script> content leaked into HTML extracted text")
		}

		resPDF, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "docs", "text_layer.pdf"),
			AllowedRoot: corpusDir,
		})
		if err != nil || resPDF.Status != extractor.StatusOK {
			t.Fatalf("PDF extract failed: status=%v reason=%q err=%v", resPDF.Status, resPDF.Reason, err)
		}
		if !strings.Contains(resPDF.Text, "unique_pdf_token") {
			t.Errorf("PDF text layer missing token: %q", resPDF.Text)
		}
		if resPDF.HasVerifiedLines {
			t.Errorf("AC-TXT-02 VIOLATION: PDF must NOT set HasVerifiedLines=true")
		}
		pdfSnips := pool.BuildSnippets(resPDF, []string{"unique_pdf_token"}, nil, 2)
		if len(pdfSnips) == 0 {
			t.Errorf("expected snippet for PDF match")
		} else if pdfSnips[0].LineNumber != nil {
			t.Errorf("AC-TXT-02 VIOLATION: PDF snippet faked LineNumber=%d", *pdfSnips[0].LineNumber)
		}

		for _, tc := range []struct {
			rel   string
			token string
		}{
			{filepath.Join("docs", "sample.docx"), "unique_docx_token"},
			{filepath.Join("docs", "sample.xlsx"), "unique_xlsx_token"},
			{filepath.Join("docs", "sample.pptx"), "unique_pptx_token"},
		} {
			res, err := pool.Extract(ctx, extractor.ExtractRequest{
				NativePath:  filepath.Join(corpusDir, tc.rel),
				AllowedRoot: corpusDir,
			})
			if err != nil || res.Status != extractor.StatusOK {
				t.Errorf("%s extract failed: status=%v reason=%q err=%v", tc.rel, res.Status, res.Reason, err)
				continue
			}
			if !strings.Contains(res.Text, tc.token) {
				t.Errorf("%s missing token %q in text %q", tc.rel, tc.token, res.Text)
			}
			snips := pool.BuildSnippets(res, []string{tc.token}, nil, 2)
			if len(snips) > 0 && snips[0].LineNumber != nil {
				t.Errorf("AC-TXT-02 VIOLATION: %s snippet faked LineNumber=%d", tc.rel, *snips[0].LineNumber)
			}
		}
	})

	// AC-TXT-03: Scanned, encrypted, corrupted PDF, and zip bomb DOCX handled safely without crashing pool.
	t.Run("AC-TXT-03_fault_samples_and_zip_bomb", func(t *testing.T) {
		resEnc, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "faults", "encrypted.pdf"),
			AllowedRoot: corpusDir,
		})
		if err != nil || resEnc.Status != extractor.StatusEncrypted {
			t.Errorf("encrypted.pdf: got status=%v err=%v, want encrypted", resEnc.Status, err)
		}

		resScan, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "faults", "scanned_no_text.pdf"),
			AllowedRoot: corpusDir,
		})
		if err != nil || resScan.Status != extractor.StatusScannedNoText {
			t.Errorf("scanned_no_text.pdf: got status=%v err=%v, want scanned_no_text", resScan.Status, err)
		}

		resCorrupt, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "faults", "corrupt.pdf"),
			AllowedRoot: corpusDir,
		})
		if err != nil || (resCorrupt.Status != extractor.StatusCorrupted && resCorrupt.Status != extractor.StatusUndecodable) {
			t.Errorf("corrupt.pdf: got status=%v err=%v, want corrupted/undecodable", resCorrupt.Status, err)
		}

		t0 := time.Now()
		resBomb, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "faults", "zip_bomb.docx"),
			AllowedRoot: corpusDir,
		})
		elapsed := time.Since(t0)
		if err != nil {
			t.Errorf("zip_bomb.docx returned fatal error instead of bounded status: %v", err)
		}
		if resBomb.Status == extractor.StatusOK {
			t.Errorf("AC-TXT-03 VIOLATION: 100MiB zip bomb returned StatusOK instead of truncated/size_exceeded/corrupted")
		}
		if elapsed > 5*time.Second {
			t.Errorf("AC-TXT-03 VIOLATION: zip bomb took too long (%v)", elapsed)
		}

		// Pool MUST still be healthy after all fault fixtures!
		resHealth, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "docs", "sample.docx"),
			AllowedRoot: corpusDir,
		})
		if err != nil || resHealth.Status != extractor.StatusOK {
			t.Errorf("AC-TXT-03 VIOLATION: worker pool unhealthy after fault fixtures: status=%v err=%v", resHealth.Status, err)
		}
	})

	// AC-TXT-05: Oversized plain text -> truncated with Truncated=true; oversized container -> skipped (NOT truncated).
	t.Run("AC-TXT-05_truncation_and_container_skip", func(t *testing.T) {
		bigTxt := filepath.Join(corpusDir, "big_plain.txt")
		data := append([]byte("PREFIX_MARKER\n"), bytes.Repeat([]byte("abcdefghij\n"), 20000)...)
		if err := os.WriteFile(bigTxt, data, 0o644); err != nil {
			t.Fatal(err)
		}
		resTxt, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:   bigTxt,
			AllowedRoot:  corpusDir,
			MaxRawBytes:  64 * 1024,
			MaxTextBytes: 64 * 1024,
		})
		if err != nil || resTxt.Status != extractor.StatusTruncated || !resTxt.Truncated {
			t.Errorf("AC-TXT-05 VIOLATION: oversized plain text got status=%v truncated=%v err=%v", resTxt.Status, resTxt.Truncated, err)
		}

		// Oversized container must be skipped with StatusSizeExceeded (NEVER truncated container bytes).
		resContainer, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  filepath.Join(corpusDir, "docs", "sample.docx"),
			AllowedRoot: corpusDir,
			MaxRawBytes: 100, // smaller than sample.docx
		})
		if err != nil || resContainer.Status != extractor.StatusSizeExceeded {
			t.Errorf("AC-TXT-05 VIOLATION: oversized container got status=%v err=%v, want size_exceeded", resContainer.Status, err)
		}
	})

	// AC-TXT-09: Same-size + preserved-mtime mutation detected via handle-bound fingerprint verification.
	t.Run("AC-TXT-09_same_size_preserved_mtime_tamper", func(t *testing.T) {
		target := filepath.Join(corpusDir, "tamper.txt")
		origTime := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
		if err := os.WriteFile(target, []byte("SECRET_ALPHA_0001"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(target, origTime, origTime)

		res1, err := pool.Extract(ctx, extractor.ExtractRequest{
			NativePath:  target,
			AllowedRoot: corpusDir,
		})
		if err != nil || res1.Status != extractor.StatusOK {
			t.Fatalf("initial extract failed: %v %v", res1.Status, err)
		}

		// Overwrite with EXACT SAME BYTE LENGTH and restore EXACT SAME MTIME!
		if err := os.WriteFile(target, []byte("SECRET_OMEGA_9999"), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(target, origTime, origTime)

		matched, currentVer, status, _ := pool.VerifyVersion(ctx, target, corpusDir, res1.Version)
		if matched {
			t.Errorf("AC-TXT-09 VIOLATION: VerifyVersion returned match=true after same-size+preserved-mtime content edit! old=%s new=%s",
				res1.Version.Fingerprint, currentVer.Fingerprint)
		}
		if status == extractor.StatusOK && currentVer.Fingerprint == res1.Version.Fingerprint {
			t.Errorf("AC-TXT-09 VIOLATION: fingerprint did not change on content mutation")
		}
	})

	// AC-TXT-08: Worker process exits cleanly on pool.Close() with zero leaked child workers.
	t.Run("AC-TXT-08_worker_lifecycle", func(t *testing.T) {
		if err := pool.Close(); err != nil {
			t.Errorf("pool.Close: %v", err)
		}
		if active := pool.ActiveWorkers(); active != 0 {
			t.Errorf("AC-TXT-08 VIOLATION: expected 0 active workers after Close(), got %d", active)
		}
	})
}
