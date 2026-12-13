package linux

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalizedUserDirs(t *testing.T) {
	home := t.TempDir()
	config := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", config)
	dir := filepath.Join(home, "工作文档")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "user-dirs.dirs"), []byte(`XDG_DOCUMENTS_DIR="$HOME/工作文档"
XDG_DESKTOP_DIR="$HOME/"
XDG_DOWNLOAD_DIR="$HOME/工作文档"
XDG_PICTURES_DIR="/"
`), 0600); err != nil {
		t.Fatal(err)
	}
	got := (&Port{}).DefaultSearchRoots(t.Context())
	if len(got) != 1 || got[0].NativePath != dir || !got[0].Recommended {
		t.Fatalf("user dirs %+v", got)
	}
}

func TestXBELOnlyLocalPublicDocuments(t *testing.T) {
	tmp := t.TempDir()
	bookmark := func(name, attr, metadata string) string {
		url := url.URL{Scheme: "file", Path: filepath.Join(tmp, name)}
		if err := os.WriteFile(url.Path, []byte("text"), 0600); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`<bookmark href="%s" %s><info><metadata>%s</metadata></info></bookmark>`, url.String(), attr, metadata)
	}
	older, newer := `modified="2026-01-01T12:00:00Z"`, `visited="2026-01-02T12:00:00.010Z"`
	xml := `<xbel xmlns:bookmark="http://www.freedesktop.org/standards/desktop-bookmarks">` +
		bookmark("one.txt", older, "") + bookmark("two 文档.md", older, "") + bookmark("two 文档.md", newer, "") +
		bookmark("private.txt", newer, "<bookmark:private/>") +
		`<bookmark href="file://fileserver/private.pdf" visited="2026-01-04T00:00:00Z"/></xbel>`
	got := readRecentBookmarks(t.Context(), strings.NewReader(xml), 2)
	if len(got) != 2 || filepath.Base(got[0].Path) != "two 文档.md" || filepath.Base(got[1].Path) != "one.txt" {
		t.Fatalf("recent files: %+v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if readRecentBookmarks(ctx, strings.NewReader(xml), 2) != nil {
		t.Error("ignored cancellation")
	}
}
