package linux

import (
	"context"
	"encoding/xml"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
)

func (p *Port) RecentFiles(ctx context.Context, limit int) []desktop.RecentFile {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		data = filepath.Join(home, ".local", "share")
	}
	f, err := os.Open(filepath.Join(data, "recently-used.xbel"))
	if err != nil {
		return nil
	}
	defer f.Close()
	return readRecentBookmarks(ctx, f, limit)
}
func readRecentBookmarks(ctx context.Context, r io.Reader, limit int) []desktop.RecentFile {
	if limit <= 0 || ctx.Err() != nil {
		return nil
	}
	dec := xml.NewDecoder(io.LimitReader(r, 4<<20))
	var candidates []desktop.RecentFile
	for ctx.Err() == nil {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "bookmark" {
			continue
		}
		var bm struct {
			Href     string    `xml:"href,attr"`
			Modified string    `xml:"modified,attr"`
			Visited  string    `xml:"visited,attr"`
			Private  *struct{} `xml:"info>metadata>private"`
		}
		if dec.DecodeElement(&bm, &start) != nil {
			break
		}
		u, err := url.Parse(bm.Href)
		if err != nil || bm.Private != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || !filepath.IsAbs(u.Path) {
			continue
		}
		used, err := time.Parse(time.RFC3339Nano, bm.Visited)
		if err != nil {
			used, _ = time.Parse(time.RFC3339Nano, bm.Modified)
		}
		if used.IsZero() {
			continue
		}
		candidates = append(candidates, desktop.RecentFile{Path: filepath.Clean(u.Path), Used: used})
	}
	slices.SortStableFunc(candidates, func(a, b desktop.RecentFile) int { return b.Used.Compare(a.Used) })
	var out []desktop.RecentFile
	seen := make(map[string]bool)
	for _, f := range candidates[:min(len(candidates), max(64, limit*4))] {
		if len(out) >= limit || ctx.Err() != nil {
			break
		}
		if seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		if fi, err := os.Lstat(f.Path); err == nil && fi.Mode().IsRegular() {
			out = append(out, f)
		}
	}
	return out
}
