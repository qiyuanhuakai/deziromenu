package windows

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLocalRecentShortcut(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "测试 recent.txt")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop';$s=New-Object -ComObject WScript.Shell;$l=$s.CreateShortcut($env:DZM_TEST_LINK);$l.TargetPath=$env:DZM_TEST_TARGET;$l.Save()`)
	cmd.Env = append(os.Environ(), "DZM_TEST_LINK="+filepath.Join(root, "sample.lnk"), "DZM_TEST_TARGET="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write shortcut: %v %s", err, out)
	}
	if list := recentFilesIn(context.Background(), root, 10); len(list) != 1 || !strings.EqualFold(list[0].Path, path) {
		t.Fatalf("unexpected recent list: %+v", list)
	}
	if localRecentPath(`\\server\share\file.txt`) || localRecentPath(`\\?\C:\file.txt`) {
		t.Fatal("remote path accepted")
	}
}
