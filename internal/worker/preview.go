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
	ArchiveEntryLimit = 100
	PreviewTextLimit  = 256 << 10
	ThumbnailEdge     = 384 // at most 768 KiB in a base64 JSONL frame
)

func SourceRevision(id platform.FileIdentity) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q/%d/%d/%t/%d/%d/%d", id.VolumeID, id.DeviceID, id.ObjectID, id.IsDir, id.SizeBytes, id.ModTimeUnixNano, id.ChangeTimeUnixNano))))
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
	if p.Kind == "image" {
		if len(p.Text) != 0 || p.Width < 1 || p.Height < 1 || p.Width > ThumbnailEdge || p.Height > ThumbnailEdge || len(p.Image) != p.Width*p.Height*4 || p.OriginalWidth < 1 || p.OriginalHeight < 1 || p.OriginalWidth > 16000000/p.OriginalHeight {
			return command.ErrInvalid
		}
		return nil
	}
	if len(p.Image) != 0 || p.Height != 0 || p.Width != 0 {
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
