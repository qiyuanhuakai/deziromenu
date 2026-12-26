package capfs

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameBusyPreservesOriginal(t *testing.T) {
	items := renameFixture(t)
	p, err := PlanRenames(t.Context(), items[:1], nil)
	if err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, p, "ready")
	original := items[0].Path
	target := filepath.Join(filepath.Dir(original), items[0].Name)
	name, err := windows.UTF16PtrFromString(original)
	if err != nil {
		t.Fatal(err)
	}
	// Another program opened this file without FILE_SHARE_DELETE.
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	report, receipt := p.Apply(t.Context())
	if err := windows.CloseHandle(h); err != nil {
		t.Fatal(err)
	}
	renameStatuses(t, report, "busy")
	if receipt != nil {
		t.Fatal("unexpected undo entry")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("unexpected output", err)
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != "data "+filepath.Base(original) {
		t.Fatal("changed original", err)
	}
	retry, err := PlanRenames(t.Context(), items[:1], nil)
	if err != nil {
		t.Fatal(err)
	}
	report, _ = retry.Apply(t.Context())
	renameStatuses(t, report, "done")
}
