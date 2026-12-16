package desktop

import (
	"path"
	"runtime"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// IsWSLTarget tests the actual program or UNC host. A display name, icon
// path, working directory or document argument is not a launch target.
func IsWSLTarget(raw string) bool {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"))
	s = strings.TrimPrefix(s, `"`)
	if strings.HasPrefix(s, "//wsl$/") || strings.HasPrefix(s, "//wsl.localhost/") {
		return true
	}
	if i := strings.Index(s, `"`); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ".exe "); i >= 0 {
		s = s[:i+4]
	}
	switch path.Base(s) {
	case "wsl.exe", "wslg.exe":
		return true
	}
	return false
}

func windowsTarget(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) >= 3 && s[0] >= 'a' && s[0] <= 'z' && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	return strings.HasSuffix(s, ".exe") || strings.HasSuffix(s, ".lnk") || strings.HasSuffix(s, ".bat") || strings.HasSuffix(s, ".cmd") || strings.HasPrefix(s, "shell:appsfolder")
}

// ClassifyAppOrigin re-evaluates manual entries from the current target,
// including after changing the executable on a previously saved WSL app.
// System discovery has richer platform information and takes precedence.
func ClassifyAppOrigin(entry model.AppEntry) model.AppOrigin {
	if entry.SourceKind != model.AppSourceManual {
		switch entry.Origin {
		case model.AppOriginWindows, model.AppOriginWSL, model.AppOriginLinux:
			return entry.Origin
		}
	}
	target, args := entry.ExecutablePath, entry.Args
	if ref := entry.LaunchTarget.Executable; ref != nil {
		target, args = ref.Path, ref.Args
	} else if ref := entry.LaunchTarget.Shortcut; ref != nil {
		target, args = ref.TargetPath, ref.Args
		if target == "" {
			target = ref.Path
		}
	}
	if target == "" {
		target = entry.EntryPath
	}
	if target == "" {
		target = entry.PlatformID
	}
	if IsWSLTarget(target) {
		return model.AppOriginWSL
	}
	switch path.Base(strings.ReplaceAll(strings.ToLower(target), `\`, "/")) {
	case "wt.exe", "windowsterminal.exe", "cmd.exe", "powershell.exe", "pwsh.exe":
		for _, arg := range args {
			if IsWSLTarget(arg) || strings.EqualFold(arg, "wsl") {
				return model.AppOriginWSL
			}
		}
	}
	if runtime.GOOS == "windows" || windowsTarget(target) || windowsTarget(entry.EntryPath) {
		return model.AppOriginWindows
	}
	return model.AppOriginLinux
}
