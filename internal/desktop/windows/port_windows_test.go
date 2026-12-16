//go:build windows

package windows

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	configureHiddenCmd(guiCmd)
	if guiCmd.SysProcAttr == nil || guiCmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("expected CREATE_NO_WINDOW on non-terminal Windows launch, got %+v", guiCmd.SysProcAttr)
	}
	if guiCmd.SysProcAttr.CreationFlags&windows.CREATE_NEW_CONSOLE != 0 {
		t.Fatalf("non-terminal launch must not set CREATE_NEW_CONSOLE")
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ref := &model.ExecutableRef{Path: self}
	if !wantsConsole(ref) {
		t.Fatal("expected Go test executable to have a console subsystem")
	}
	ref.HideTerminal = true
	if wantsConsole(ref) {
		t.Fatal("explicit hidden setting ignored")
	}
	ref.Path = filepath.Join(t.TempDir(), "fake.exe")
	if err := os.WriteFile(ref.Path, []byte("MZ"), 0600); err != nil {
		t.Fatal(err)
	}
	ref.HideTerminal = false
	if wantsConsole(ref) {
		t.Fatal("truncated file reported as console executable")
	}
	ref.RequiresTerminal = true
	if !wantsConsole(ref) {
		t.Fatal("explicit terminal request ignored")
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

func TestWindowsListSystemFontsAndTaskbarBounds(t *testing.T) {
	// Verify compound TTC & style suffix stripping.
	got := parseWindowsFontFamilyNames("Microsoft YaHei & Microsoft YaHei UI (TrueType)")
	if len(got) != 2 || got[0] != "Microsoft YaHei" || got[1] != "Microsoft YaHei UI" {
		t.Fatalf("unexpected parsed compound font names: %+v", got)
	}
	got2 := parseWindowsFontFamilyNames("Segoe UI Bold Italic (TrueType)")
	if len(got2) != 1 || got2[0] != "Segoe UI" {
		t.Fatalf("expected 'Segoe UI', got %+v", got2)
	}
	if got3 := parseWindowsFontFamilyNames("@SimSun (TrueType)"); len(got3) != 0 {
		t.Fatalf("expected vertical @font skipped, got %+v", got3)
	}

	p := NewPort(desktop.PortOptions{UseMyGoRuntime: false})
	fonts := p.ListSystemFonts()
	if len(fonts) == 0 {
		t.Fatalf("expected non-empty installed Windows fonts list")
	}
	seen := make(map[string]bool, len(fonts))
	for _, f := range fonts {
		if strings.Contains(f, "(TrueType)") || strings.Contains(f, "(OpenType)") || strings.HasPrefix(f, "@") {
			t.Fatalf("uncleaned font entry returned: %q", f)
		}
		low := strings.ToLower(f)
		if seen[low] {
			t.Fatalf("duplicate font family returned: %q", f)
		}
		seen[low] = true
	}

	tb := p.TaskbarBounds()
	switch tb.Edge {
	case "bottom", "top", "left", "right":
	default:
		t.Fatalf("unexpected taskbar edge %q", tb.Edge)
	}
	if tb.ScreenW <= 0 || tb.ScreenH <= 0 || tb.WorkW <= 0 || tb.WorkH <= 0 || tb.Scale <= 0 {
		t.Fatalf("expected positive TaskbarBounds dimensions & scale, got %+v", tb)
	}

	// Verify v0.1.6 BringWindowToFront zero-handle safety and 6 MiB icon cache budget.
	p.BringWindowToFront(0, false)
	ForceForegroundWindow(0, true)
	if desktop.DefaultIconCacheMaxBytes != 6<<20 {
		t.Fatalf("expected DefaultIconCacheMaxBytes == 6 MiB, got %d", desktop.DefaultIconCacheMaxBytes)
	}
}

func TestOriginEvidenceAndNameCollisions(t *testing.T) {
	for _, tc := range []struct {
		name, path, target string
		wsl                bool
	}{
		{"Archiver", `C:\Start Menu\Programs\Archiver\app.lnk`, "", false},
		{"WSL Settings", `C:\Start Menu\Programs\WSL Settings.lnk`, "", false},
		{"NotWSL.exe", "", `C:\Tools\notwsl.exe`, false},
		{"native (Ubuntu)", `C:\Start Menu\Programs\Ubuntu\app.lnk`, `C:\Tools\native.exe`, false},
		{"native", "", "tool.exe -d Ubuntu", false},
		{"native", "", "tool.exe --distro-id {123}", false},
		{"desktop", "", `\\wsl.localhost.example\dir\tool.exe`, false},
		{"Linux", "", `"C:\Program Files\WSL\wslg.exe" -d Debian`, true},
		{"Linux", `C:\Start Menu\Programs\Ubuntu\app.lnk`, "", true},
	} {
		if got := ClassifyWindowsAppOriginWithDistros(tc.name, "id", tc.path, tc.target, []string{"Ubuntu"}); (got == model.AppOriginWSL) != tc.wsl {
			t.Errorf("%+v = %s", tc, got)
		}
	}
	m := menuLinks{byName: map[string]model.AppOrigin{}, byPath: map[string]model.AppOrigin{}}
	m.add(menuLink{base: "Shared", path: `C:\Ubuntu\Shared.lnk`, origin: model.AppOriginWSL})
	m.add(menuLink{base: "shared", path: `C:\Native\Shared.lnk`, origin: model.AppOriginWindows})
	if m.appOrigin("Shared", "id", `shell:AppsFolder\id`, nil) != model.AppOriginWindows ||
		m.appOrigin("Shared", "id", `C:\Ubuntu\Shared.lnk`, nil) != model.AppOriginWSL {
		t.Fatal("shortcut name collision")
	}
}
