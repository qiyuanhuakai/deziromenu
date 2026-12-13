package linux

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Parse the data file directly. Never source shell code or expand arbitrary
// environment variables. An entry pointing at HOME disables that folder.
func personalDirs(home string) map[string]string {
	keys := map[string]string{
		"XDG_DOCUMENTS_DIR": "Documents", "XDG_DESKTOP_DIR": "Desktop",
		"XDG_DOWNLOAD_DIR": "Downloads", "XDG_PICTURES_DIR": "Pictures",
	}
	dirs := make(map[string]string, len(keys))
	for _, dir := range keys {
		dirs[dir] = filepath.Join(home, dir)
	}
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		config = filepath.Join(home, ".config")
	}
	f, err := os.Open(filepath.Join(config, "user-dirs.dirs"))
	if err != nil {
		return dirs
	}
	defer f.Close()
	scan := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for scan.Scan() {
		k, v, ok := strings.Cut(scan.Text(), "=")
		label := keys[strings.TrimSpace(k)]
		if !ok || label == "" {
			continue
		}
		path, err := strconv.Unquote(strings.TrimSpace(v))
		if err != nil {
			continue
		}
		if path == "$HOME" || strings.HasPrefix(path, "$HOME/") {
			path = filepath.Join(home, strings.TrimPrefix(path, "$HOME"))
		}
		path = filepath.Clean(path)
		if !filepath.IsAbs(path) || path == home || filepath.Dir(path) == path || strings.ContainsRune(path, 0) {
			delete(dirs, label)
		} else {
			dirs[label] = path
		}
	}
	return dirs
}
