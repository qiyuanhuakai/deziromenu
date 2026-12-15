package mygoui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

func TestBookmarkButtonsAndReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "书签.html")
	var data strings.Builder
	for i := range 21 {
		fmt.Fprintf(&data, `<DT><A HREF="https://example.org/%d">演示%d</A>`, i, i)
	}
	if e := os.WriteFile(path, []byte(data.String()), 0600); e != nil {
		t.Fatal(e)
	}
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{PickFile: func(string) (string, bool) { return path, true }})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 960, 725)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}}, {Type: appcore.ActionOpenSearch}, {Type: appcore.ActionLibrary, LibraryOp: "list"}} {
		if e := core.DispatchSync(a); e != nil {
			t.Fatal(e)
		}
	}
	wait := func(page string, total int) {
		t.Helper()
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
			tt.Frame()
			v := l.vm.Peek()
			if s := v.LibrarySheet; s != nil && s.Page == page && !v.LibraryBusy && len(v.Library.Entries) == total {
				tt.Frame()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("expected %s with %d entries, got %+v", page, total, core.Snapshot().LibrarySheet)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(label, err)
		}
		tt.Frame()
	}
	local := func(k string) string { return i18n.T(core.Snapshot().ActiveLocale, k) }
	wait("list", 0)
	click(local("web.import"))
	wait("bookmarks", 0)
	click("›")
	if _, ok := tt.Find("演示20"); !ok {
		t.Fatal("second page missing")
	}
	click(local("modal.cancel"))
	wait("list", 0)
	click(local("web.import"))
	wait("bookmarks", 0)
	click(local("web.confirm"))
	wait("list", 21)
}
