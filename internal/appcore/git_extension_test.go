package appcore

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func TestGitVersionExplicitGrant(t *testing.T) {
	if worker.ElevatedHost() {
		t.Skip("normal user required")
	}
	git, e := exec.LookPath("git")
	if e != nil {
		t.Skip("Git unavailable on host")
	}
	c := extensionCore(t)
	change := func(a ExtensionAction, expect string) *ExtensionSheet {
		t.Helper()
		if s := c.Snapshot().ExtensionSheet; s != nil {
			a.Sheet = s.ID
		}
		if e := c.DispatchSync(Action{Type: ActionExtension, Extension: a}); e != nil {
			t.Fatal(a.Op, e)
		}
		waitUntil(t, 8*time.Second, func() bool { return !c.Snapshot().ExtensionBusy })
		s := c.Snapshot().ExtensionSheet
		if s == nil || s.Error != expect {
			if s == nil {
				t.Fatal("missing sheet")
			}
			t.Fatalf("op=%s err=%s page=%s want=%s", a.Op, s.Error, s.Page, expect)
		}
		return s
	}
	path, e := filepath.Abs("../../docs/plugin-sdk/examples/git-version")
	if e != nil {
		t.Fatal(e)
	}
	change(ExtensionAction{Op: "list"}, "")
	change(ExtensionAction{Op: "inspect", Path: path}, "")
	change(ExtensionAction{Op: "accept_package"}, "")
	change(ExtensionAction{Op: "change", Change: extension.Change{Operation: "enable"}}, "")
	change(ExtensionAction{Op: "permissions"}, "")
	change(ExtensionAction{Op: "approve", Change: extension.Change{Capability: "process.run"}}, "")
	g := extension.Change{Operation: "grant", Capability: "process.run", Caller: command.UI, Duration: extension.Once, Path: filepath.Join(t.TempDir(), filepath.Base(git))}
	change(ExtensionAction{Op: "change", Change: g}, "TOOL_UNAVAILABLE")
	g.Path = git
	change(ExtensionAction{Op: "change", Change: g}, "")
	s := change(ExtensionAction{Op: "run", ID: "plugin.example.git-version.version"}, "")
	stats := c.workers.Stats()
	if !strings.HasPrefix(s.Result.Text, "git version ") || stats.ToolPID != 0 || stats.LuaPID != 0 {
		t.Fatalf("result=%+v stats=%+v", s.Result, stats)
	}
	t.Log(s.Result.Text)
	installed, ok := c.extensions.Snapshot().Find("example.git-version")
	if !ok || len(installed.Grants) != 0 {
		t.Fatal("one-shot execution grant retained")
	}
}
