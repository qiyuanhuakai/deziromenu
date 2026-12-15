package mygoui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (*stubDesktop) CopyFiles(context.Context, []string) error { return nil }
func (*stubDesktop) FileTransferCapabilities() desktop.FileTransferCapabilities {
	return desktop.FileTransferCapabilities{Drag: true}
}

// Exercise the same pointer callbacks on both OSes, independent of a desktop
// compositor. Native cross-process delivery is covered by the X11 workflow.
func TestFileDragLifetime(t *testing.T) {
	core := newTestCore(t)
	vm := core.Snapshot()
	paths := []string{filepath.Join(t.TempDir(), "原件 # 1.txt"), filepath.Join(t.TempDir(), "100% &.txt")}
	vm.FlatResults = nil
	vm.SelectedFiles = nil
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		vm.FlatResults = append(vm.FlatResults, model.SearchItem{ResultID: p, Kind: model.ItemKindFile, NativePath: p})
		vm.SelectedFiles = append(vm.SelectedFiles, p)
	}
	synctest.Test(t, func(t *testing.T) {
		l := &LauncherUI{core: core, vm: ui.NewSignal(&vm)}
		tt := ui.NewTester(func() {
			var mods ui.Modifiers
			row := ui.Box().Style(style.Width(200), style.Height(48))
			l.bindFileGesture(row, vm.FlatResults[0], &mods)
		}, 300, 100)
		defer tt.Close()
		for _, mode := range []string{"cancel", "accept", "stale", "deselect"} {
			l.vm.Set(&vm)
			tt.Press(ui.Point{X: 10, Y: 10}, 0)
			// Wait for the path checks, without relying on machine speed.
			synctest.Wait()
			other := vm
			if mode == "stale" {
				other.QuerySequence++
			}
			if mode == "deselect" {
				other.SelectedFiles = other.SelectedFiles[:1]
			}
			l.vm.Set(&other)
			to := ui.Point{X: 50, Y: 30}
			tt.MoveTo(to)
			d := tt.DataDrag()
			tt.Release(to)
			if mode == "stale" || mode == "deselect" {
				// The headless host records empty offers too. The native
				// host rejects them before creating an OS drag session.
				if l.FileDragActive() || d != nil && len(d.Data.Formats()) != 0 {
					t.Fatalf("stale payload %s", mode)
				}
				tt.FinishDataDrag(transfer.Result{Canceled: true})
				continue
			}
			if d == nil || d.Options.Operations != transfer.Copy || !l.FileDragActive() || !l.HasActiveOverlay() {
				t.Fatalf("missing copy-only drag %s", mode)
			}
			got, err := d.Data.Files()
			if err != nil || !slices.Equal(got, paths) {
				t.Fatalf("files %v %v", got, err)
			}
			result := transfer.Result{Operation: transfer.Copy}
			if mode == "cancel" {
				result = transfer.Result{Canceled: true, Escaped: true}
			}
			tt.FinishDataDrag(result)
			if l.FileDragActive() || !slices.Equal(l.vm.Peek().SelectedFiles, paths) {
				t.Fatal("drag retained or selection mutated", mode)
			}
		}
	})
	for _, p := range paths {
		if b, err := os.ReadFile(p); err != nil || string(b) != "original" {
			t.Fatal("changed source", p, err)
		}
	}
}
