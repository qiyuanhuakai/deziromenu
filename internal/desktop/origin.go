package desktop

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ClassifyAppOrigin determines the true OS runtime origin (AppOriginWindows, AppOriginWSL, or AppOriginLinux)
// for any discovered or manually added AppEntry so manual apps live naturally inside Windows or WSL
// instead of a separate "Manual" tab (v0.1.5).
func ClassifyAppOrigin(entry model.AppEntry) model.AppOrigin {
	var parts []string
	add := func(s string) {
		if t := strings.TrimSpace(s); t != "" {
			parts = append(parts, t)
		}
	}

	add(entry.DisplayName)
	add(entry.PlatformID)
	add(entry.EntryPath)
	add(entry.ExecutablePath)
	add(entry.CWD)
	for _, a := range entry.Args {
		add(a)
	}
	if entry.LaunchTarget.Executable != nil {
		add(entry.LaunchTarget.Executable.Path)
		add(entry.LaunchTarget.Executable.CWD)
		for _, a := range entry.LaunchTarget.Executable.Args {
			add(a)
		}
	}
	if entry.LaunchTarget.Shortcut != nil {
		add(entry.LaunchTarget.Shortcut.Path)
		add(entry.LaunchTarget.Shortcut.TargetPath)
		add(entry.LaunchTarget.Shortcut.CWD)
		for _, a := range entry.LaunchTarget.Shortcut.Args {
			add(a)
		}
	}
	if entry.LaunchTarget.SystemApp != nil {
		add(entry.LaunchTarget.SystemApp.PlatformID)
		add(entry.LaunchTarget.SystemApp.DesktopFile)
	}

	combined := strings.ToLower(strings.Join(parts, " "))
	combinedSlash := strings.ToLower(filepath.ToSlash(strings.Join(parts, " ")))

	// 1. WSL / WSLg markers take highest priority across all platforms.
	if strings.Contains(combined, "wslg.exe") ||
		strings.Contains(combined, "wsl.exe") ||
		strings.Contains(combined, `\\wsl$`) ||
		strings.Contains(combined, `\\wsl.localhost`) ||
		strings.Contains(combinedSlash, "//wsl$") ||
		strings.Contains(combinedSlash, "//wsl.localhost") ||
		strings.Contains(combined, "--distro-id") ||
		(strings.Contains(combined, "msrdc.exe") && strings.Contains(combined, "wsl")) {
		return model.AppOriginWSL
	}

	if strings.Contains(combinedSlash, "/start menu/programs/") {
		wslMarkers := []string{
			"/programs/ubuntu",
			"/programs/debian",
			"/programs/arch",
			"/programs/fedora",
			"/programs/opensuse",
			"/programs/kali",
			"/programs/alpine",
			"/programs/wsl",
		}
		for _, marker := range wslMarkers {
			if strings.Contains(combinedSlash, marker) {
				return model.AppOriginWSL
			}
		}
	}

	// Preserve explicit non-manual origin if already classified.
	switch entry.Origin {
	case model.AppOriginWSL:
		return model.AppOriginWSL
	case model.AppOriginWindows:
		return model.AppOriginWindows
	case model.AppOriginLinux:
		return model.AppOriginLinux
	}

	// 2. Detect explicit Windows path / binary markers even when running cross-OS tests on Linux.
	for _, p := range parts {
		lp := strings.ToLower(strings.TrimSpace(p))
		if len(lp) >= 3 && ((lp[0] >= 'a' && lp[0] <= 'z') && lp[1] == ':' && (lp[2] == '\\' || lp[2] == '/')) {
			return model.AppOriginWindows
		}
		if strings.HasSuffix(lp, ".exe") || strings.HasSuffix(lp, ".lnk") ||
			strings.HasSuffix(lp, ".bat") || strings.HasSuffix(lp, ".cmd") ||
			strings.HasPrefix(lp, "shell:appsfolder") {
			return model.AppOriginWindows
		}
	}

	// 3. Fall back to host OS runtime origin.
	if runtime.GOOS == "windows" {
		return model.AppOriginWindows
	}
	return model.AppOriginLinux
}
