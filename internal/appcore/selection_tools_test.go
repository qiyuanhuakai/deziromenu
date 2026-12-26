package appcore

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func TestSelectionToolsReview(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "工作 & test")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	photo := filepath.Join(dir, "工作 示例.png")
	f, err := os.Create(photo)
	if err != nil {
		t.Fatal(err)
	}
	if err = png.Encode(f, image.NewNRGBA(image.Rect(0, 0, 6, 4))); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	items := []model.SearchItem{transferItem(photo, false), transferItem(project, true)}
	eng := newMockEngine()
	eng.searchFn = func(_ context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Items: items, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}}, nil
	}
	c := extensionCoreEngine(t, eng)
	desk := c.desktop.(*mockDesktop)
	launches := func() int { desk.mu.Lock(); defer desk.mu.Unlock(); return len(desk.launchedApps) }
	if runtime.GOOS == "linux" {
		// A mock launcher receives the argv. The stub executable is never started.
		if err := os.WriteFile(filepath.Join(dir, "gnome-terminal"), []byte("not a program"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir)
	}
	enableBuiltin(t, c, "image-copy")
	enableBuiltin(t, c, "project-tools")
	action := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	call := func(a ExtensionAction) *ExtensionSheet { t.Helper(); return extensionCall(t, c, a) }
	action(Action{Type: ActionCloseModal})
	action(Action{Type: ActionOpenSearch})
	action(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	action(Action{Type: ActionSetQuery, Query: "工作"})
	waitUntil(t, 4*time.Second, func() bool { return len(c.Snapshot().FlatResults) == 2 })
	invoke := func(n int) *ExtensionSheet {
		t.Helper()
		options := ExtensionItems(c.Snapshot().Extensions, items[n])
		if len(options) != 1 {
			t.Fatal(options)
		}
		return call(ExtensionAction{Op: "context", ID: options[0].ID, Revision: options[0].Revision, ItemID: items[n].ResultID})
	}
	s := invoke(0)
	if s.Result.Type != "form" {
		t.Fatal(s.Result)
	}
	s = call(ExtensionAction{Op: "event", ActionID: "export", Args: map[string]any{"edge": 3, "format": "JPEG"}})
	dest := filepath.Join(dir, "工作 示例-3px.jpg")
	if s.Page != "selection_preview" || s.SelectionReview().Destination != dest {
		t.Fatal(s.Page, s.SelectionReview())
	}
	previous := s.ID
	call(ExtensionAction{Op: "back"})
	if _, err = os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("wrote on back")
	}
	if e := c.DispatchSync(Action{Type: ActionExtension, Extension: ExtensionAction{Op: "apply_selection", Sheet: previous}}); !errors.Is(e, command.ErrStale) {
		t.Fatal("used stale review", e)
	}
	call(ExtensionAction{Op: "event", ActionID: "export", Args: map[string]any{"edge": 3, "format": "JPEG"}})
	s = call(ExtensionAction{Op: "apply_selection"})
	if _, err = os.Stat(dest); err != nil || s.Note != "ext.done" {
		t.Fatal(err, s)
	}
	action(Action{Type: ActionCloseModal})
	s = invoke(1)
	if s.Result.Type != "buttons" {
		t.Fatal(s.Result)
	}
	s = call(ExtensionAction{Op: "event", ActionID: "terminal"})
	if s.Page != "selection_preview" || s.SelectionReview().Source != project || s.selectionOp.exe.CWD != project || launches() != 0 {
		t.Fatal(s.Page, s.SelectionReview())
	}
	if runtime.GOOS == "windows" && (len(s.selectionOp.exe.Args) != 1 || s.selectionOp.exe.Args[0] != "/d") {
		t.Fatal("unexpected terminal arguments")
	}
	if _, err = projectExecutable("custom", project); err == nil {
		t.Fatal("arbitrary executable accepted")
	}
	call(ExtensionAction{Op: "apply_selection"})
	if launches() != 1 {
		t.Fatal("unexpected launch count")
	}
}
