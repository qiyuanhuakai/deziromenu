package linux

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestParseDesktopEntryVisibilityAndLocalization(t *testing.T) {
	sample := `[Desktop Entry]
Type=Application
Name=Files
Name[zh]=文件
Name[zh_CN]=文件管理器
GenericName=File Manager
Icon=org.gnome.Nautilus
Exec=/usr/bin/nautilus --new-window %U
Categories=System;FileTools;FileManager;
Keywords=folder;manager;explore;
Keywords[zh_CN]=文件夹;浏览;
OnlyShowIn=GNOME;X-Cinnamon;
Terminal=false
`
	ent, visible := ParseDesktopEntry("org.gnome.Nautilus.desktop", "/usr/share/applications/org.gnome.Nautilus.desktop",
		[]byte(sample), "zh_CN.UTF-8", []string{"GNOME"})
	if !visible {
		t.Fatalf("expected entry visible in GNOME")
	}
	if ent.Name != "文件管理器" {
		t.Fatalf("expected localized zh_CN name, got %q", ent.Name)
	}
	if !reflect.DeepEqual(ent.Categories, []string{"System", "FileTools", "FileManager"}) {
		t.Fatalf("unexpected categories: %v", ent.Categories)
	}
	if !reflect.DeepEqual(ent.Keywords, []string{"文件夹", "浏览"}) {
		t.Fatalf("unexpected localized keywords: %v", ent.Keywords)
	}
	if ent.ExecBinary != "/usr/bin/nautilus" {
		t.Fatalf("expected ExecBinary /usr/bin/nautilus, got %q", ent.ExecBinary)
	}

	// OnlyShowIn excludes KDE.
	_, visibleKDE := ParseDesktopEntry("org.gnome.Nautilus.desktop", "/usr/share/applications/org.gnome.Nautilus.desktop",
		[]byte(sample), "en_US.UTF-8", []string{"KDE"})
	if visibleKDE {
		t.Fatalf("expected OnlyShowIn=GNOME;X-Cinnamon to hide entry under KDE")
	}

	// Hidden=true and NoDisplay=true must hide entries.
	for _, flag := range []string{"Hidden=true", "NoDisplay=true"} {
		hiddenData := "[Desktop Entry]\nType=Application\nName=Secret\nExec=/bin/true\n" + flag + "\n"
		_, vis := ParseDesktopEntry("secret.desktop", "/usr/share/applications/secret.desktop", []byte(hiddenData), "en_US", []string{"GNOME"})
		if vis {
			t.Fatalf("expected %s to hide entry", flag)
		}
	}

	// NotShowIn hides matching desktop.
	notShow := "[Desktop Entry]\nType=Application\nName=Tool\nExec=/bin/tool\nNotShowIn=KDE;XFCE;\n"
	if _, vis := ParseDesktopEntry("tool.desktop", "/usr/share/applications/tool.desktop", []byte(notShow), "en_US", []string{"KDE"}); vis {
		t.Fatalf("expected NotShowIn=KDE to hide entry under KDE")
	}
	if _, vis := ParseDesktopEntry("tool.desktop", "/usr/share/applications/tool.desktop", []byte(notShow), "en_US", []string{"GNOME"}); !vis {
		t.Fatalf("expected NotShowIn=KDE to show entry under GNOME")
	}

	// Subdirectory Desktop ID flattening per XDG spec.
	id := ComputeDesktopID(filepath.FromSlash("/usr/share/applications"), filepath.FromSlash("/usr/share/applications/org/kde/kate.desktop"))
	if id != "org-kde-kate.desktop" {
		t.Fatalf("expected org-kde-kate.desktop, got %q", id)
	}
}

func TestTerminalLauncherStructuredArgvAndMissingError(t *testing.T) {
	tl := &DefaultTerminalLauncher{
		LookPath: func(file string) (string, error) {
			if file == "kitty" {
				return "/usr/bin/kitty", nil
			}
			return "", errors.New("not found")
		},
	}

	if !tl.Available() || tl.PreferredTerminal() != "kitty" {
		t.Fatalf("expected kitty detected, got avail=%v pref=%q", tl.Available(), tl.PreferredTerminal())
	}

	// Special shell metacharacters MUST remain intact as discrete argv items (no shell string concat).
	ref := model.ExecutableRef{
		Path:             "/opt/my tools/run-script",
		Args:             []string{"--msg", `hello; rm -rf /; $HOME`, "-leading"},
		CWD:              "/home/user/my project",
		RequiresTerminal: true,
	}
	bin, argv, err := tl.BuildCommand(ref)
	if err != nil {
		t.Fatalf("BuildCommand failed: %v", err)
	}
	if bin != "/usr/bin/kitty" {
		t.Fatalf("expected /usr/bin/kitty, got %q", bin)
	}
	want := []string{"--directory", "/home/user/my project", "--", "/opt/my tools/run-script", "--msg", `hello; rm -rf /; $HOME`, "-leading"}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("unexpected terminal argv:\ngot:  %#v\nwant: %#v", argv, want)
	}

	// When no terminal emulator is installed, return explicit ErrActionUnsupported.
	noneTL := &DefaultTerminalLauncher{
		LookPath: func(string) (string, error) { return "", errors.New("missing") },
	}
	if noneTL.Available() {
		t.Fatalf("expected Available() == false when no terminal found")
	}
	_, _, err = noneTL.BuildCommand(ref)
	if err == nil {
		t.Fatalf("expected explicit error when no terminal emulator available")
	}
	var appErr *model.AppError
	if !errors.As(err, &appErr) || appErr.Code != model.ErrActionUnsupported {
		t.Fatalf("expected ErrActionUnsupported, got %v", err)
	}
}
