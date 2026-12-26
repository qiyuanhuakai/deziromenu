// Package preview is linked into the disposable worker only. It never calls
// the index, executes document scripts, opens links or enumerates nested folders.
package preview

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

func Run(ctx context.Context, method string, job worker.Job, broker worker.Broker) (worker.Result, error) {
	if method == worker.ImageCopyMethod {
		return convertImage(ctx, job, broker)
	}
	if method != "preview" || !filepath.IsAbs(job.File) || !utf8.ValidString(job.File) {
		return worker.Result{}, command.ErrInvalid
	}
	id, e := platform.StatFile(job.File)
	if e != nil || id.IsOffline || id.IsSymlink || (!id.IsDir && !id.Mode.IsRegular()) {
		return worker.Result{}, command.ErrDenied
	}
	if worker.SourceRevision(id) != job.Revision {
		return worker.Result{}, command.ErrStale
	}
	p := &worker.Preview{Name: filepath.Base(job.File), Kind: "metadata", Revision: job.Revision, Modified: id.ModTimeUnixNano, Size: id.SizeBytes}
	if id.IsDir {
		if job.Folder {
			list(ctx, job.File, p)
		}
	} else {
		extract(ctx, job.File, p)
	}
	if err := ctx.Err(); err != nil {
		return worker.Result{}, err
	}
	after, e := platform.StatFile(job.File)
	if e != nil || after.IsSymlink || after.IsOffline || worker.SourceRevision(after) != job.Revision {
		return worker.Result{}, command.ErrStale
	}
	if err := p.Validate(job); err != nil {
		return worker.Result{}, err
	}
	return worker.Result{Preview: p}, nil
}

func list(ctx context.Context, path string, p *worker.Preview) {
	f, e := os.Open(path)
	if e != nil {
		p.Error = "permission_denied"
		return
	}
	defer f.Close()
	entries, e := f.ReadDir(51)
	if e != nil && e != io.EOF {
		p.Error = "permission_denied"
		return
	}
	p.Kind = "folder"
	var lines []string
	for i, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		if i == 50 {
			p.Truncated = true
			break
		}
		name := displayName(entry.Name(), p)
		if entry.IsDir() {
			name += "/"
		}
		lines = append(lines, name)
	}
	p.Text = strings.Join(lines, "\n")
}

func extract(ctx context.Context, path string, p *worker.Preview) {
	ext := strings.ToLower(filepath.Ext(path))
	capBytes := int64(1 << 20)
	kind := "text"
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp", ".tif", ".tiff":
		kind = "image"
		capBytes = 16 << 20
	case ".zip":
		kind = "archive"
		capBytes = 16 << 20
	case ".html", ".htm", ".pdf", ".docx", ".pptx", ".xlsx":
		kind = "extracted"
		capBytes = 32 << 20
	case ".txt", ".md", ".markdown", ".mdown", ".mkd", ".mdwn", ".typ", ".typst", ".json", ".jsonl", ".yaml", ".yml", ".csv", ".tsv", ".log", ".xml", ".toml", ".ini", ".go", ".py", ".rs", ".sh", ".lua", ".cpp", ".cc", ".c", ".h", ".hpp", ".kt", ".cs", ".java", ".php", ".js", ".jsx", ".ts", ".tsx", ".vue", ".css", ".sql", ".rb", ".ps1", ".bat", ".conf", ".cfg", ".tex", ".diff", ".patch", ".srt", ".vtt", ".gitignore", ".svg", ".swift", ".kts", ".mjs", ".cjs", ".csproj", ".lock", ".mod", ".sum", ".zig", ".dart", ".scss", ".less", ".gradle", ".rst", ".org", ".properties", ".cmake", ".editorconfig", ".gitattributes":
	default:
		switch strings.ToLower(filepath.Base(path)) {
		case "readme", "license", "licence", "copying", "notice", "changelog", "makefile", "dockerfile":
		default:
			p.Error = "format_unsupported"
			return
		}
	}
	r, status, _, err := extractor.OpenAndReadVerified(ctx, path, filepath.Dir(path), capBytes, kind != "text")
	if status != extractor.StatusOK || err != nil || r == nil {
		p.Error = string(status)
		return
	}
	if kind == "archive" {
		archiveList(ctx, r.Data, p)
		return
	}
	if kind == "image" {
		thumbnail(r.Data, p)
		return
	}
	var t *extractor.ExtractResult
	const maxText = worker.PreviewTextLimit
	switch ext {
	case ".htm", ".html":
		t = extractor.ExtractHTMLBytes(ctx, r.Data, r.TotalBytes, false, "", maxText)
	case ".pdf":
		t = extractor.ExtractPDFBytes(ctx, r.Data, r.TotalBytes, maxText)
	case ".docx", ".pptx", ".xlsx":
		caps := extractor.DefaultContainerCaps()
		// Skip declared oversize archives before touching their compressed XML.
		// The extractor independently charges actual decompressed bytes and depth.
		z, ze := zip.NewReader(bytes.NewReader(r.Data), int64(len(r.Data)))
		if ze != nil {
			p.Error = "corrupted"
			return
		}
		if len(z.File) > caps.MaxZIPEntries {
			p.Error = "size_exceeded"
			return
		}
		remaining := uint64(caps.MaxTotalDecompBytes)
		for _, f := range z.File {
			if f.UncompressedSize64 > uint64(caps.MaxEntryDecompBytes) || f.UncompressedSize64 > remaining {
				p.Error = "size_exceeded"
				return
			}
			remaining -= f.UncompressedSize64
		}
		t = extractor.ExtractOOXMLBytes(ctx, ext, r.Data, r.TotalBytes, maxText, caps)
	default:
		t = extractor.ExtractPlainTextBytes(ctx, r.Data, r.TotalBytes, r.RawTruncated, "", maxText)
	}
	if t == nil {
		p.Error = "corrupted"
		return
	}
	if t.Status != extractor.StatusOK && t.Status != extractor.StatusTruncated {
		p.Error = string(t.Status)
		return
	}
	p.Kind, p.Text, p.Encoding, p.Truncated = kind, t.Text, t.EncodingUsed, t.Truncated || r.RawTruncated || t.Status == extractor.StatusTruncated
	if len(p.Text) > maxText {
		p.Text = p.Text[:maxText]
		p.Truncated = true
	}
	// JSON escaping is charged to the transport budget as well.
	for {
		for len(p.Text) > 0 && !utf8.ValidString(p.Text) {
			p.Text = p.Text[:len(p.Text)-1]
		}
		b, _ := json.Marshal(p.Text)
		if len(b) < 800<<10 {
			renderDocument(ctx, p, len(b))
			break
		}
		p.Text = p.Text[:len(p.Text)*3/4]
		p.Truncated = true
	}
}

// Directory names are display text. Do not let controls in one entry look
// like extra entries, or allow a single ZIP name to exhaust the text budget.
func displayName(name string, p *worker.Preview) string {
	var line strings.Builder
	for _, r := range name {
		if line.Len() >= 512 {
			line.WriteRune('…')
			p.Truncated = true
			break
		}
		switch {
		case r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029':
			r = '⏎'
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			r = '�'
		}
		line.WriteRune(r)
	}
	return line.String()
}

// Bound the central directory *while* archive/zip parses it, before the
// number of entries is available. Never decompress or open a member.
type directoryReader struct {
	*bytes.Reader
	left int
}

func (r *directoryReader) ReadAt(b []byte, offset int64) (int, error) {
	r.left -= len(b)
	if r.left < 0 {
		return 0, command.ErrLimit
	}
	return r.Reader.ReadAt(b, offset)
}

func archiveList(ctx context.Context, data []byte, p *worker.Preview) {
	r := &directoryReader{bytes.NewReader(data), 1 << 20}
	z, err := zip.NewReader(r, int64(len(data)))
	if r.left < 0 || (z != nil && len(z.File) > extractor.DefaultMaxZIPEntries) {
		p.Error = "size_exceeded"
		return
	}
	if err != nil {
		p.Error = "corrupted"
		return
	}
	p.Kind = "archive"
	var lines []string
	for i, f := range z.File {
		if ctx.Err() != nil {
			return
		}
		if i == worker.ArchiveEntryLimit {
			p.Truncated = true
			break
		}
		lines = append(lines, displayName(f.Name, p))
	}
	p.Text = strings.Join(lines, "\n")
}

func thumbnail(b []byte, p *worker.Preview) {
	cfg, format, e := image.DecodeConfig(bytes.NewReader(b))
	if e != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		p.Error = "corrupted"
		return
	}
	if cfg.Width > 16000000/cfg.Height {
		p.Error = "size_exceeded"
		return
	}
	src, f, e := image.Decode(bytes.NewReader(b))
	if e != nil || f != format || src.Bounds().Dx() > cfg.Width || src.Bounds().Dy() > cfg.Height || src.Bounds().Empty() {
		p.Error = "corrupted"
		return
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	const edge = worker.ThumbnailEdge
	if max(w, h) > edge {
		w, h = max(1, w*edge/max(w, h)), max(1, h*edge/max(w, h))
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	p.Kind, p.Image, p.Width, p.Height = "image", dst.Pix, w, h
	p.OriginalWidth, p.OriginalHeight = cfg.Width, cfg.Height
}
