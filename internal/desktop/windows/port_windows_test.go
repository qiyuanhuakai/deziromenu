//go:build windows

package windows

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
)

func TestWindowsPortCapabilitiesAndValidation(t *testing.T) {
	// Verify Lxss registered distro names catch "(Distro)" WSLg suffix and custom distro Start Menu paths (v0.1.3).
	distros := []string{"Ubuntu-24.04", "MyCustomLinux"}
	if got := ClassifyWindowsAppOriginWithDistros("GIMP (Ubuntu-24.04)", "win:gimp", `shell:AppsFolder\gimp`, "", distros); got != model.AppOriginWSL {
		t.Fatalf("expected WSL for '(Ubuntu-24.04)' suffix, got %q", got)
	}
	if got := ClassifyWindowsAppOriginWithDistros("Terminal", "id", `C:\Users\u\Start Menu\Programs\MyCustomLinux\term.lnk`, "", distros); got != model.AppOriginWSL {
		t.Fatalf("expected WSL for custom Lxss distro folder, got %q", got)
	}
	if got := ClassifyWindowsAppOriginWithDistros("Notepad", "id", `C:\Windows\notepad.exe`, "", distros); got != model.AppOriginWindows {
		t.Fatalf("expected Windows for Notepad, got %q", got)
	}

	p := NewPort(desktop.PortOptions{UseMyGoRuntime: false})

	caps := p.Capabilities(context.Background())
	if caps.SessionType != model.SessionWindows {
		t.Fatalf("expected SessionWindows, got %q", caps.SessionType)
	}
	if caps.WindowMode != model.WindowModePanel {
		t.Fatalf("expected WindowModePanel, got %q", caps.WindowMode)
	}
	if !caps.FileRevealSupported || !caps.TrayAvailable {
		t.Fatalf("expected tray and reveal supported on Windows: %+v", caps)
	}
	if p.CustomShortcutCommand() != desktop.DefaultCustomShortcutCommand {
		t.Fatalf("unexpected custom shortcut cmd: %q", p.CustomShortcutCommand())
	}

	tmp := t.TempDir()
	fakeExe := filepath.Join(tmp, "tool.exe")
	if err := os.WriteFile(fakeExe, []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}

	validEntry := model.AppEntry{
		AppID:       "manual:1",
		DisplayName: "Tool",
		LaunchTarget: model.LaunchTarget{
			Kind:       model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{Path: fakeExe, CWD: tmp},
		},
	}
	if ok, reason := p.ValidateAppTarget(context.Background(), validEntry); !ok {
		t.Fatalf("expected valid target, got reason=%q", reason)
	}

	// Remove exe and verify re-validation catches missing target (AC-ACT-03).
	_ = os.Remove(fakeExe)
	if ok, _ := p.ValidateAppTarget(context.Background(), validEntry); ok {
		t.Fatalf("expected missing target to fail validation")
	}
	if ok, _ := p.ValidateFilePath(context.Background(), fakeExe, nil); ok {
		t.Fatalf("expected missing file path to fail validation")
	}

	// Headless Start Menu discovery runs cleanly without panic.
	if _, err := p.DiscoverApps(context.Background()); err != nil {
		t.Fatalf("DiscoverApps failed: %v", err)
	}
}

func TestConfigureLaunchCmdNoConsoleFlash(t *testing.T) {
	guiCmd := exec.Command("notepad.exe")
	configureLaunchCmd(guiCmd, false)
	if guiCmd.SysProcAttr == nil || guiCmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("expected CREATE_NO_WINDOW on non-terminal Windows launch, got %+v", guiCmd.SysProcAttr)
	}
	if guiCmd.SysProcAttr.CreationFlags&createNewConsole != 0 {
		t.Fatalf("non-terminal launch must not set CREATE_NEW_CONSOLE")
	}

	termCmd := exec.Command("cmd.exe")
	configureLaunchCmd(termCmd, true)
	if termCmd.SysProcAttr == nil || termCmd.SysProcAttr.CreationFlags&createNewConsole == 0 {
		t.Fatalf("expected CREATE_NEW_CONSOLE on requires_terminal launch, got %+v", termCmd.SysProcAttr)
	}
	if termCmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW != 0 {
		t.Fatalf("requires_terminal launch must not set CREATE_NO_WINDOW")
	}
}

func TestClassifyWindowsAppOriginAndTrimWorkingSet(t *testing.T) {
	cases := []struct {
		name, id, entry, hint string
		want                  model.AppOrigin
	}{
		{"Notepad", "Microsoft.WindowsNotepad", `shell:AppsFolder\Microsoft.WindowsNotepad`, "", model.AppOriginWindows},
		{"Firefox (Ubuntu)", "winlnk:ubuntu/firefox.lnk", `C:\Users\u\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Ubuntu\Firefox.lnk`, "", model.AppOriginWSL},
		{"Gedit", "winlnk:gedit.lnk", `C:\Users\u\Start Menu\Programs\gedit.lnk`, `C:\Windows\System32\wslg.exe --distro-id {1234}`, model.AppOriginWSL},
		{"WSL App", "id", `\\wsl.localhost\Debian\usr\bin\app`, "", model.AppOriginWSL},
	}
	for _, tc := range cases {
		got := ClassifyWindowsAppOrigin(tc.name, tc.id, tc.entry, tc.hint)
		if got != tc.want {
			t.Fatalf("ClassifyWindowsAppOrigin(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}

	// Verify Lxss registered distro names catch "(Distro)" WSLg suffix and custom distro Start Menu paths (v0.1.3).
	distros := []string{"Ubuntu-24.04", "MyCustomLinux"}
	if got := ClassifyWindowsAppOriginWithDistros("GIMP (Ubuntu-24.04)", "win:gimp", `shell:AppsFolder\gimp`, "", distros); got != model.AppOriginWSL {
		t.Fatalf("expected WSL for '(Ubuntu-24.04)' suffix, got %q", got)
	}
	if got := ClassifyWindowsAppOriginWithDistros("Terminal", "id", `C:\Users\u\Start Menu\Programs\MyCustomLinux\term.lnk`, "", distros); got != model.AppOriginWSL {
		t.Fatalf("expected WSL for custom Lxss distro folder, got %q", got)
	}
	if got := ClassifyWindowsAppOriginWithDistros("Notepad", "id", `C:\Windows\notepad.exe`, "", distros); got != model.AppOriginWindows {
		t.Fatalf("expected Windows for Notepad, got %q", got)
	}

	p := NewPort(desktop.PortOptions{UseMyGoRuntime: false})
	if _, ok := p.IconCached(desktop.IconRequest{Key: "nonexistent"}); ok {
		t.Fatalf("expected IconCached miss on empty cache")
	}
	if err := p.TrimWorkingSet(); err != nil {
		t.Fatalf("TrimWorkingSet failed: %v", err)
	}
}
