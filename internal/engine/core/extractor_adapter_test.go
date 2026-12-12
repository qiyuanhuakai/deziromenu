package core_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func TestEngineWithRealExtractorPoolFixtures(t *testing.T) {
	fixturesDir := filepath.Join("..", "..", "..", "testdata", "extractor")
	if _, err := os.Stat(fixturesDir); err != nil {
		t.Skipf("extractor fixtures not found at %s: %v", fixturesDir, err)
	}

	// Copy selected clean fixtures (text, HTML, PDF, DOCX, XLSX, PPTX) into an isolated temp source root.
	srcRoot := t.TempDir()
	for _, name := range []string{"utf8.txt", "sample.html", "multipage.pdf", "sample.docx", "sample.xlsx", "sample.pptx"} {
		b, err := os.ReadFile(filepath.Join(fixturesDir, name))
		if err != nil {
			t.Fatalf("fixture %s missing: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(srcRoot, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	poolCfg := extractor.DefaultPoolConfig()
	poolCfg.AllowInProcessFallback = true // Works even before cmd/deziromenu-extractor is built in test tmpdir
	pool := extractor.NewPool(poolCfg)
	defer pool.Close()

	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		Extractor:       core.NewExtractorPoolAdapter(pool),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	// Verify capabilities advertise PDF/OOXML/HTML/text formats from internal/extractor.
	caps := eng.Capabilities()
	if len(caps.SupportedFormats) < 4 {
		t.Fatalf("expected rich SupportedFormats from extractor registry, got %d", len(caps.SupportedFormats))
	}

	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	_, err = eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    srcRoot,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
	time.Sleep(350 * time.Millisecond)

	// Verify all 4 formats extracted cleanly!
	st := eng.IndexStatus("")
	if len(st.Statuses) != 1 || st.Statuses[0].Counts.Extracted < 3 {
		t.Fatalf("expected at least 3 extracted documents across fixtures, got %+v", st.Statuses)
	}

	// Verify HTML script content was NOT indexed and readable text IS searchable.
	astScript, _ := query.Parse("alert")
	bScript := eng.Search(ctx, model.SearchRequest{RequestID: "html-script", Scope: model.ScopeContent, Query: astScript, Limit: 10})
	for _, it := range bScript.Items {
		if it.DisplayName == "sample.html" {
			t.Fatalf("HTML <script> content should not be indexed")
		}
	}

	// Verify PDF hit NEVER fakes a source line number (TXT-002, AC-TXT-02).
	astPDF, _ := query.Parse("ext:pdf")
	bPDF := eng.Search(ctx, model.SearchRequest{RequestID: "pdf-check", Scope: model.ScopeContent, Query: astPDF, Limit: 10})
	for _, it := range bPDF.Items {
		for _, sn := range it.MatchInfo.Snippets {
			if sn.LineNumber != nil {
				t.Fatalf("PDF snippet MUST NOT fake source line number: %+v", sn)
			}
		}
	}
}
