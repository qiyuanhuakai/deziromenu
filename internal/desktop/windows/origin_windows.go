package windows

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

type appNameOrigin struct {
	name   string
	origin model.AppOrigin
}
type menuLink struct {
	base, path, id string
	origin         model.AppOrigin
}
type menuLinks struct {
	all    []menuLink
	byName map[string]model.AppOrigin
	byPath map[string]model.AppOrigin
}

func (m *menuLinks) add(link menuLink) {
	m.all = append(m.all, link)
	m.byPath[strings.ToLower(filepath.Clean(link.path))] = link.origin
	key := strings.ToLower(link.base)
	if old, ok := m.byName[key]; ok && old != link.origin {
		m.byName[key] = "" // never transfer the first link's origin across namesakes
	} else {
		m.byName[key] = link.origin
	}
}

func (m menuLinks) appOrigin(name, id, entryPath string, distros []string) model.AppOrigin {
	if origin := m.byPath[strings.ToLower(filepath.Clean(entryPath))]; origin != "" {
		return origin
	}
	if strings.HasPrefix(strings.ToLower(entryPath), "shell:") && !desktop.IsWSLTarget(id) {
		if origin := m.byName[strings.ToLower(name)]; origin != "" {
			return origin
		}
	}
	return ClassifyWindowsAppOriginWithDistros(name, id, entryPath, "", distros)
}

// Fast negative filter for ordinary shortcuts. The byte sequence may
// occur in an icon or description, so only a raw target can confirm it.
func hasWSLMarker(path string, buffer []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	n, _ := f.Read(buffer)
	b := buffer[:n]
	for i := 0; i+2 < len(b); i++ {
		if b[i]|32 != 'w' {
			continue
		}
		if b[i+1]|32 == 's' && b[i+2]|32 == 'l' || i+5 < len(b) && b[i+1] == 0 && b[i+2]|32 == 's' && b[i+3] == 0 && b[i+4]|32 == 'l' && b[i+5] == 0 {
			return true
		}
	}
	return false
}

// Traverse the menu once. Only request a read-only IShellLink raw target
// for potential WSL links. Never resolve or launch a shortcut.
func startMenuLinks(ctx context.Context, distros []string) menuLinks {
	m := menuLinks{byName: make(map[string]model.AppOrigin), byPath: make(map[string]model.AppOrigin)}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := recentInit.Call(0, 2)
	com := int32(hr) >= 0
	if com {
		defer recentUninit.Call()
	}
	var buffer [32 << 10]byte
	for _, root := range startMenuDirs() {
		if ctx.Err() != nil {
			break
		}
		readTargets := com && localRecentPath(root)
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || d == nil || !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".lnk") {
				return nil
			}
			base := strings.TrimSpace(strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())))
			if base == "" {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil
			}
			id := "winlnk:" + strings.ToLower(filepath.ToSlash(rel))
			origin := ClassifyWindowsAppOriginWithDistros(base, id, path, "", distros)
			if readTargets && (origin == model.AppOriginWSL || hasWSLMarker(path, buffer[:])) {
				origin = ClassifyWindowsAppOriginWithDistros(base, id, path, recentTarget(path), distros)
			}
			m.add(menuLink{base: base, path: path, id: id, origin: origin})
			return nil
		})
	}
	return m
}

func ClassifyWindowsAppOriginWithDistros(displayName, platformID, entryPath, targetHint string, distros []string) model.AppOrigin {
	for _, target := range []string{targetHint, entryPath, platformID} {
		if desktop.IsWSLTarget(target) {
			return model.AppOriginWSL
		}
		if strings.HasSuffix(strings.ToLower(strings.Trim(target, ` "`)), ".exe") {
			return model.AppOriginWindows
		}
	}
	name := strings.ToLower(strings.TrimSpace(displayName))
	_, tail, _ := strings.Cut(strings.ToLower(filepath.ToSlash(entryPath)), "/start menu/programs/")
	folder, _, sub := strings.Cut(tail, "/")
	for _, d := range distros {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && (strings.HasSuffix(name, "("+d+")") || sub && folder == d) {
			return model.AppOriginWSL
		}
	}
	// Only exact legacy distro folders count. "Archiver" and "WSL
	// Settings.lnk" are ordinary Windows entries.
	if sub {
		switch folder {
		case "ubuntu", "debian", "arch", "archlinux", "fedora", "opensuse", "kali", "kali-linux", "alpine":
			return model.AppOriginWSL
		}
	}
	return model.AppOriginWindows
}
