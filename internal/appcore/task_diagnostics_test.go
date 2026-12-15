package appcore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/mcpactivity"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func TestTaskDiagnosticsManualFreshness(t *testing.T) {
	paths, e := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if e != nil {
		t.Fatal(e)
	}
	if e = paths.EnsureAllDirs(); e != nil {
		t.Fatal(e)
	}
	desk := newMockDesktop()
	c, e := New(CoreOptions{Paths: paths, Desktop: desk, DisableReconnectLoop: true})
	if e != nil {
		t.Fatal(e)
	}
	c.Start(context.Background())
	t.Cleanup(c.Close)
	r := new(mcpactivity.Reporter)
	defer r.Close()
	finish := r.Begin(paths.RuntimeDir)
	if e = c.DispatchSync(Action{Type: ActionSetView, View: ViewDiagnostics}); e != nil {
		t.Fatal(e)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s := c.Snapshot()
		return s.Diagnostics != nil && s.Diagnostics.Tasks != nil && s.Diagnostics.Tasks.MCPActive == 1
	})
	finish(context.Canceled)
	if e = c.DispatchSync(Action{Type: ActionCopyDiagnostics}); e != nil {
		t.Fatal(e)
	}
	desk.mu.Lock()
	text := desk.copiedTexts[len(desk.copiedTexts)-1]
	desk.mu.Unlock()
	var d model.DiagnosticsSummary
	if json.Unmarshal([]byte(text), &d) != nil || d.Tasks == nil || d.Tasks.MCPActive != 0 || d.Tasks.MCPCancelled != 1 || d.Tasks.QueueLimit != 8 || !d.Sanitized || strings.Contains(text, paths.RuntimeDir) {
		t.Fatalf("copy stale or unsafe %+v", d.Tasks)
	}
	r.Close()
	dest := filepath.Join(t.TempDir(), "diag.json")
	if e = c.DispatchSync(Action{Type: ActionExportDiagnosticsJSON, ExportPath: dest}); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(dest)
	var exported model.DiagnosticsSummary
	if e != nil || json.Unmarshal(data, &exported) != nil || exported.Tasks == nil || len(exported.Tasks.MCPPIDs) != 0 || exported.Tasks.LuaBudgetBytes != 16<<20 {
		t.Fatal("export stale")
	}
}
