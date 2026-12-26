package capfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func renameFixture(t *testing.T) []Proposal {
	t.Helper()
	dir := t.TempDir()
	var items []Proposal
	for _, name := range []string{"中文 a.txt", "b.txt", "c.txt"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("data "+name), 0600); err != nil {
			t.Fatal(err)
		}
		id, err := safeStat(path)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, Proposal{Path: path, Name: "新 " + name, Expected: id})
	}
	return items
}

func renameStatuses(t *testing.T, p *RenamePlan, want ...string) {
	t.Helper()
	rows := p.Rows()
	if len(rows) != len(want) {
		t.Fatalf("unexpected report: %#v", rows)
	}
	for i, r := range rows {
		if r.Status != want[i] {
			t.Fatalf("row %d want %s, report %#v", i, want[i], rows)
		}
	}
}

func TestRenameConflictAndReceipt(t *testing.T) {
	ctx := t.Context()
	items := renameFixture(t)
	a, b := items[0].Path, items[1].Path
	items[1].Name = filepath.Base(items[2].Path)
	items[2].Name = "../escape"
	p, err := PlanRenames(ctx, items, nil)
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, p, "ready", "conflict", "invalid")
	if p.Ready() != 1 || p.Undo() {
		t.Fatal("unexpected ready count")
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("preview should not move files")
	}
	p.Rows()[0].Name = "../evil"
	report, receipt := p.Apply(ctx)
	renameStatuses(t, report, "done", "conflict", "invalid")
	if !receipt.Undo() || len(receipt.Rows()) != 1 {
		t.Fatal("invalid receipt")
	}
	if err := os.Rename(b, a); err != nil {
		t.Fatal(err)
	}
	review, err := receipt.ReviewUndo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, review, "conflict")
	report, retry := review.Apply(ctx)
	renameStatuses(t, report, "conflict")
	if content, err := os.ReadFile(a); err != nil || string(content) != "data b.txt" {
		t.Fatalf("overwrote conflict: %s %v", content, err)
	}
	if err := os.Rename(a, b); err != nil {
		t.Fatal(err)
	}
	review, err = retry.ReviewUndo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, review, "ready")
	report, receipt = review.Apply(ctx)
	renameStatuses(t, report, "done")
	if receipt != nil {
		t.Fatal("undo must not create redo capability")
	}
	for _, item := range items {
		if raw, err := os.ReadFile(item.Path); err != nil || string(raw) != "data "+filepath.Base(item.Path) {
			t.Fatalf("lost %s, got %s: %v", item.Path, raw, err)
		}
	}
}

func TestRenameStaleAndExclusive(t *testing.T) {
	items := renameFixture(t)
	ctx := t.Context()
	p, err := PlanRenames(ctx, items, nil)
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, p, "ready", "ready", "ready")
	dir := filepath.Dir(items[0].Path)
	file, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	to := filepath.Join(dir, items[1].Name)
	if err := os.Rename(items[2].Path, to); err != nil {
		t.Fatal(err)
	}
	if err := renameExclusive(file, items[1]); !errors.Is(err, os.ErrExist) {
		t.Fatalf("OS must reject replacement: %v", err)
	}
	if err := os.WriteFile(items[0].Path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	report, receipt := p.Apply(ctx)
	renameStatuses(t, report, "changed", "conflict", "changed")
	if receipt != nil {
		t.Fatal("unexpected receipt")
	}
	if b, _ := os.ReadFile(to); string(b) != "data c.txt" {
		t.Fatal("removed or replaced destination")
	}
}

func TestRenameGuards(t *testing.T) {
	ctx := t.Context()
	items := renameFixture(t)
	items[1].Name = items[0].Name
	items[2].Name = filepath.Base(items[2].Path)
	p, err := PlanRenames(ctx, items, nil)
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, p, "conflict", "conflict", "same")
	items = items[:1]
	p, err = PlanRenames(ctx, items, []string{items[0].Path})
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, p, "blocked")
	p, err = PlanRenames(ctx, items, []string{filepath.Dir(items[0].Path)})
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, p, "invalid")
	p, err = PlanRenames(ctx, items, nil)
	if err != nil {
		t.Fatal(err)
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := PlanRenames(stop, items, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	report, receipt := p.Apply(stop)
	renameStatuses(t, report, "cancelled")
	if receipt != nil {
		t.Fatal("unexpected receipt")
	}
	for _, bad := range []string{"", ".", "..", "foo.", "foo ", "..\\bar", "dir/name", "file:stream", "other\nfile", "unsafe\u202eexe.txt", strings.Repeat("a", 256)} {
		if validLeaf(bad) {
			t.Errorf("unsafe name %q", bad)
		}
	}
}
