package appcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func extensionCall(t *testing.T, c *Core, a ExtensionAction) *ExtensionSheet {
	t.Helper()
	if s := c.Snapshot().ExtensionSheet; s != nil && a.Sheet == "" {
		a.Sheet = s.ID
	}
	if err := c.DispatchSync(Action{Type: ActionExtension, Extension: a}); err != nil {
		t.Fatal(a.Op, err)
	}
	waitUntil(t, 9*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
	n := c.Snapshot().ExtensionSheet
	if n != nil && n.Error != "" {
		t.Fatalf("%s -> %s %s", a.Op, n.Page, n.Error)
	}
	return n
}

func enableBuiltin(t *testing.T, c *Core, key string) *ExtensionSheet {
	t.Helper()
	var s *ExtensionSheet
	for _, a := range []ExtensionAction{{Op: "builtins"}, {Op: "inspect_builtin", ID: key}, {Op: "accept_package"}, {Op: "change", Change: extension.Change{Operation: "enable"}}} {
		s = extensionCall(t, c, a)
	}
	if s == nil || !s.Plugin.Enabled || s.Plugin.BuiltinKey() != key {
		t.Fatalf("enable %s: %v", key, s)
	}
	return s
}

func TestBatchRenamePreviewAndUndo(t *testing.T) {
	root := t.TempDir()
	var items []model.SearchItem
	for _, name := range []string{"a%.txt", "中文 b.txt", "中文 c.txt"} {
		file := filepath.Join(root, name)
		if err := os.WriteFile(file, []byte("data "+name), 0600); err != nil {
			t.Fatal(err)
		}
		items = append(items, transferItem(file, false))
	}
	eng := newMockEngine()
	eng.searchFn = func(_ context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Items: items, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}}, nil
	}
	c := extensionCoreEngine(t, eng)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(a.Type, err)
		}
	}
	call := func(a ExtensionAction) *ExtensionSheet { t.Helper(); return extensionCall(t, c, a) }
	s := enableBuiltin(t, c, "batch-rename")
	id := "plugin.example.batch-rename.rename"
	if _, e := c.extensions.Run(t.Context(), extension.Invocation{Request: command.Request{ID: id, Revision: s.Plugin.Revision, Caller: command.CLI}}, nil); !errors.Is(e, command.ErrDenied) {
		t.Fatalf("CLI must be denied: %v", e)
	}
	if e := c.extensions.Change(t.Context(), extension.Change{ID: s.Plugin.Manifest.ID, Operation: "grant", Revision: s.Plugin.Revision, Caller: command.UI, Duration: extension.Always, Capability: "fs.rename"}); e == nil {
		t.Fatal("permanent write grant")
	}
	do(Action{Type: ActionCloseModal})
	do(Action{Type: ActionOpenSearch})
	do(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	do(Action{Type: ActionSetQuery, Query: "txt"})
	waitUntil(t, 5*time.Second, func() bool { return len(c.Snapshot().FlatResults) == 3 })
	for _, it := range items {
		do(Action{Type: ActionFileSelect, ResultID: it.ResultID})
	}
	vm := c.Snapshot()
	selected := vm.ExtensionTargets(items[0])
	choices := ExtensionSelection(vm.Extensions, selected)
	if len(selected) != 3 || len(choices) != 1 || choices[0].ID != id || c.workers.Stats().LuaPID != 0 {
		t.Fatal(selected, choices)
	}
	a := ExtensionAction{Op: "context", ID: id, Revision: choices[0].Revision, ItemID: items[0].ResultID}
	if e := c.DispatchSync(Action{Type: ActionExtension, Extension: a}); !errors.Is(e, command.ErrStale) {
		t.Fatal("implicitly expanded selection", e)
	}
	for _, it := range selected {
		a.ItemIDs = append(a.ItemIDs, it.ResultID)
	}
	s = call(a)
	if s.Page != "result" || s.Result.Type != "form" || s.TargetCount() != 3 {
		t.Fatalf("form: %+v", s.Result)
	}
	mode := s.Result.Fields[0].Options
	preview := func(args map[string]any) *ExtensionSheet {
		t.Helper()
		page := call(ExtensionAction{Op: "event", Args: args, ActionID: "preview"})
		if page.Page != "rename_preview" || len(page.RenameRows()) != 3 {
			t.Fatal("not a preview", page.Page)
		}
		return page
	}
	s = preview(map[string]any{"mode": mode[0], "old": "%", "new": "(100%)"})
	found := false
	for _, r := range s.RenameRows() {
		if filepath.Base(r.From) == "a%.txt" {
			found = r.Name == "a(100%).txt" && r.Status == "ready"
		}
	}
	if !found {
		t.Fatal("literal replace", s.RenameRows())
	}
	call(ExtensionAction{Op: "back"})
	s = preview(map[string]any{"mode": mode[2], "date": "2026-12-12"})
	if s.RenameRows()[0].Name != "2026-12-12-"+selected[0].DisplayName {
		t.Fatal(s.RenameRows())
	}
	call(ExtensionAction{Op: "back"})
	s = preview(map[string]any{"mode": mode[3], "pattern": "{n}-{name}{ext}"})
	if s.RenameRows()[0].Name != "001-"+selected[0].DisplayName {
		t.Fatal(s.RenameRows())
	}
	call(ExtensionAction{Op: "back"})
	s = preview(map[string]any{"mode": mode[1]})
	if s.rename.Ready() != 3 {
		t.Fatalf("preview: %v", s.RenameRows())
	}
	for _, it := range items {
		if _, e := os.Stat(it.NativePath); e != nil {
			t.Fatal("preview modified source")
		}
	}
	// One source acquired another row's proposed target before confirmation.
	dest := filepath.Join(root, s.RenameRows()[0].Name)
	if err := os.Rename(selected[1].NativePath, dest); err != nil {
		t.Fatal(err)
	}
	previous := s.ID
	s = call(ExtensionAction{Op: "apply_rename"})
	rows := s.RenameRows()
	if s.Page != "rename_report" || rows[0].Status != "conflict" || rows[1].Status != "changed" || rows[2].Status != "done" || !c.Snapshot().CanUndoRename {
		t.Fatalf("report: %v", rows)
	}
	if e := c.DispatchSync(Action{Type: ActionExtension, Extension: ExtensionAction{Op: "apply_rename", Sheet: previous}}); !errors.Is(e, command.ErrStale) {
		t.Fatal("replay", e)
	}
	do(Action{Type: ActionCloseModal})
	call(ExtensionAction{Op: "list"})
	s = call(ExtensionAction{Op: "undo_rename"})
	if !s.RenameUndo() || s.rename.Ready() != 1 {
		t.Fatal("undo included skipped rows")
	}
	s = call(ExtensionAction{Op: "apply_rename"})
	if s.RenameRows()[0].Status != "done" || c.Snapshot().CanUndoRename {
		t.Fatal("undo failed", s.RenameRows())
	}
	if err := os.Rename(dest, selected[1].NativePath); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if b, err := os.ReadFile(it.NativePath); err != nil || string(b) != "data "+it.DisplayName {
			t.Fatalf("lost %s %v", it.DisplayName, err)
		}
	}
}

func TestSelectionManifestMatching(t *testing.T) {
	m := extension.Manifest{ID: "test.files", ResultActions: []extension.Command{
		{ID: "one", Title: "legacy", Kind: command.Action, Kinds: []string{"file"}},
		{ID: "many", Title: "multiple", Kind: command.Action, Kinds: []string{"file"}, Selection: "multiple", Extensions: []string{".md"}},
		{ID: "all", Title: "any", Kind: command.Action, Kinds: []string{"file", "folder"}, Selection: "any"}}}
	cat := &extension.Catalog{Items: []extension.Installed{{Version: extension.Version{Manifest: m}, Enabled: true}}}
	file := transferItem(filepath.Join(t.TempDir(), "中文.MD"), false)
	other := transferItem(filepath.Join(t.TempDir(), "second.md"), false)
	folder := transferItem(t.TempDir(), true)
	if c := ExtensionItems(cat, file); len(c) != 2 || c[0].Title != "legacy" {
		t.Fatal(c)
	}
	if c := ExtensionSelection(cat, []model.SearchItem{file, other}); len(c) != 2 || c[0].Title != "multiple" {
		t.Fatal(c)
	}
	if c := ExtensionSelection(cat, []model.SearchItem{folder, other}); len(c) != 1 || c[0].Title != "any" {
		t.Fatal(c)
	}
	other.Stale = true
	if len(ExtensionSelection(cat, []model.SearchItem{file, other})) != 0 {
		t.Fatal("accepted stale row")
	}
}

func TestRenameRefreshOnlyRechecksOriginalFirstPage(t *testing.T) {
	dir := t.TempDir()
	row := func(name string) model.SearchItem {
		return transferItem(filepath.Join(dir, name), false)
	}
	old, fresh, other := row("旧.txt"), row("新.txt"), row("other.txt")
	r := renameRefresh{sequence: 8, moved: movedPaths{normalizePathKey(old.NativePath): {}},
		targets: movedPaths{normalizePathKey(fresh.NativePath): {}}, retry: time.Millisecond}
	params := protocol.SearchParams{QuerySequence: 8, RawQuery: "txt", Limit: 30, DeadlineMS: 2000}
	eng := newMockEngine()
	eng.searchFn = func(_ context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		if p.QuerySequence != params.QuerySequence || p.RawQuery != params.RawQuery || p.Limit != params.Limit || p.DeadlineMS > params.DeadlineMS {
			t.Fatal("changed query or increased budget", p)
		}
		return &model.SearchBatch{Items: []model.SearchItem{fresh, other}}, nil
	}
	stale := &model.SearchBatch{Items: []model.SearchItem{old, other}, Count: model.ResultCount{Shown: 2, Kind: model.CountExact}}
	for _, b := range []*model.SearchBatch{stale, {}, {Items: []model.SearchItem{other}}} {
		before := eng.searchCalls.Load()
		got, err := r.recheck(t.Context(), eng, params, time.Now(), b)
		if err != nil || got == nil || len(got.Items) != 2 || got.Items[0].NativePath != fresh.NativePath || eng.searchCalls.Load() != before+1 {
			t.Fatalf("expected one refreshed page: %+v %v", got, err)
		}
	}
	// Existing renderers can still hold the old immutable batch.
	if len(stale.Items) != 2 || stale.Items[0].NativePath != old.NativePath || stale.Count.Shown != 2 {
		t.Fatal("mutated cached results")
	}
	before := eng.searchCalls.Load()
	good := &model.SearchBatch{Items: []model.SearchItem{fresh}}
	if got, err := r.recheck(t.Context(), eng, params, time.Now(), good); err != nil || got != good {
		t.Fatal("unnecessary refresh", err)
	}
	for _, p := range []protocol.SearchParams{
		{QuerySequence: 9, Limit: 30, DeadlineMS: 2000},
		{QuerySequence: 8, Cursor: "second", Limit: 30, DeadlineMS: 2000},
		{QuerySequence: 8, Limit: 30, DeadlineMS: 1},
	} {
		got, err := r.recheck(t.Context(), eng, p, time.Now(), stale)
		if err != nil || len(got.Items) != 1 || got.Items[0].NativePath != other.NativePath || got.Count.Shown != 1 || got.Count.Kind != model.CountUnknown {
			t.Fatal(got, err)
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	_, _ = r.recheck(ctx, eng, params, time.Now(), stale)
	if eng.searchCalls.Load() != before {
		t.Fatal("retried a user edit, scroll, exhausted deadline or cancellation")
	}
	now := time.Now()
	r.until = now.Add(3 * time.Second)
	c := Core{renameRefresh: r, opts: CoreOptions{Now: func() time.Time { return now }}}
	if !c.recentRenameLocked().moved.contains(old.NativePath) {
		t.Fatal("not filtering a recently removed name")
	}
	now = r.until
	if c.recentRenameLocked().moved.contains(old.NativePath) {
		t.Fatal("still suppressing a reused filename")
	}
}
