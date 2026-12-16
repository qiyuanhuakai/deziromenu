package worker

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
)

const (
	FormulaLimit      = 24
	FormulaByteLimit  = 256 << 10
	ArchiveEntryLimit = 100
	PreviewTextLimit  = 256 << 10
	ThumbnailEdge     = 384 // at most 768 KiB in a base64 JSONL frame
)

func SourceRevision(id platform.FileIdentity) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q/%d/%d/%t/%d/%d/%d", id.VolumeID, id.DeviceID, id.ObjectID, id.IsDir, id.SizeBytes, id.ModTimeUnixNano, id.ChangeTimeUnixNano))))
}

// DocumentFormat is only used for native source previews. A renderer can
// never select its format through an arbitrary language string or HTML.
func (p *Preview) DocumentFormat() string {
	if p == nil || p.Kind != "text" || p.Text == "" || p.Error != "" {
		return ""
	}
	switch strings.ToLower(filepath.Ext(p.Name)) {
	case ".md", ".markdown", ".mkd", ".mdown", ".mdwn":
		return "markdown"
	case ".typ", ".typst":
		return "typst"
	case ".svg":
		return "svg"
	case ".json":
		return "json"
	}
	return ""
}

func (p *Preview) validDocument() bool {
	format := p.DocumentFormat()
	if p.Rendered != "" && (format != "typst" && format != "json" || len(p.Rendered) > PreviewTextLimit || !utf8.ValidString(p.Rendered)) {
		return false
	}
	if len(p.Formulas) == 0 {
		return true
	}
	if len(p.Formulas) > FormulaLimit || format != "typst" && format != "markdown" {
		return false
	}
	remaining := FormulaByteLimit
	for _, f := range p.Formulas {
		if f.Width < 1 || f.Width > 1600 || f.Height < 1 || f.Height > 340 || f.Baseline < 0 || f.Baseline > f.Height || f.TeX == "" || !command.ValidText(f.TeX, 384) || len(f.Alpha) != f.Width*f.Height {
			return false
		}
		remaining -= len(f.Alpha)
	}
	return remaining >= 0
}

// Validate is also run by the parent. Never pass compressed data, paths or
// dimensions obtained from a decoder straight to the renderer.
func (p *Preview) Validate(j Job) error {
	if p == nil || j.Revision == "" || p.Revision != j.Revision || p.Name != filepath.Base(j.File) {
		return command.ErrStale
	}
	if p.Size < 0 || len(p.Text) > PreviewTextLimit || !utf8.ValidString(p.Text) || len(p.Encoding) > 48 || len(p.Error) > 80 {
		return command.ErrLimit
	}
	if !p.validDocument() {
		return command.ErrInvalid
	}
	// A static SVG may carry both the original source and one bounded
	// premultiplied bitmap. No other text format accepts image payloads.
	svg := p.Kind == "text" && !j.Folder && strings.EqualFold(filepath.Ext(j.File), ".svg") && p.Text != "" && !p.Truncated && p.Error == ""
	if p.Kind == "image" || svg && len(p.Image) > 0 {
		if !svg && len(p.Text) != 0 || p.Width < 1 || p.Height < 1 || p.Width > ThumbnailEdge || p.Height > ThumbnailEdge || len(p.Image) != p.Width*p.Height*4 || p.OriginalWidth < 1 || p.OriginalHeight < 1 || p.OriginalWidth > 16000000/p.OriginalHeight {
			return command.ErrInvalid
		}
		return nil
	}
	if len(p.Image) != 0 || p.Height != 0 || p.Width != 0 || p.OriginalHeight != 0 || p.OriginalWidth != 0 {
		return command.ErrInvalid
	}
	switch p.Kind {
	case "text", "extracted":
	case "archive":
		if j.Folder || !strings.EqualFold(filepath.Ext(j.File), ".zip") || strings.Count(p.Text, "\n") >= ArchiveEntryLimit {
			return command.ErrInvalid
		}
	case "folder":
		if !j.Folder {
			return command.ErrDenied
		}
	case "metadata":
		if p.Text != "" {
			return command.ErrInvalid
		}
	default:
		return command.ErrInvalid
	}
	return nil
}
