package preview

import (
	"context"
	"encoding/xml"
	"io"
	"math"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	"github.com/xo/okage/svg"
	"golang.org/x/image/font/gofont/goregular"
)

// Reject active documents and external references before passing a bounded
// static drawing to the rasterizer. The renderer also refuses all image
// lookups even if an SVG parser disagrees with the XML preflight.
func staticSVG(ctx context.Context, source string) bool {
	d := xml.NewDecoder(strings.NewReader(source))
	depth, nodes := 0, 0
	for ctx.Err() == nil {
		tok, err := d.Token()
		if err == io.EOF {
			return depth == 0 && nodes > 0
		}
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.ProcInst:
			if t.Target != "xml" || nodes != 0 {
				return false
			}
		case xml.Directive:
			return false
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if depth == 0 && (name != "svg" || nodes != 0) {
				return false
			}
			depth++
			nodes++
			if depth > 48 || nodes > 5000 || len(t.Attr) > 96 {
				return false
			}
			switch name {
			case "script", "foreignobject", "image", "feimage", "iframe", "object", "embed", "audio", "video", "animate", "animatemotion", "animatetransform", "set":
				return false
			}
			for _, a := range t.Attr {
				key := strings.ToLower(a.Name.Local)
				if strings.HasPrefix(key, "on") || (key == "href" || key == "src") && !strings.HasPrefix(strings.TrimSpace(a.Value), "#") {
					return false
				}
			}
		case xml.EndElement:
			depth--
		}
	}
	return false
}

func renderSVG(ctx context.Context, p *worker.Preview, textBytes int) {
	// Preserve the code view if the drawing is malformed or exceeds budget.
	defer func() { _ = recover() }()
	if !staticSVG(ctx, p.Text) {
		return
	}
	// Base64 costs four bytes for every three. Leave ample room for names,
	// the reply envelope and metadata in the existing one-MiB frame.
	remaining := worker.MaxFrame - (32 << 10) - textBytes
	if remaining <= 0 {
		return
	}
	edge := min(worker.ThumbnailEdge, int(math.Sqrt(float64(remaining*3/16))))
	r := svg.New(svg.WithWidth(edge), svg.WithHeight(edge), svg.WithScaleMode(svg.ScaleBestFit),
		svg.WithMaxDepth(48), svg.WithLoadSystemFonts(false), svg.WithFontFamily("Go"), svg.WithFontFile(goregular.TTF),
		svg.WithImageHrefResolver(svg.ImageHrefResolver{
			ResolveString: func(string) (svg.ImageKind, bool) { return nil, false },
			ResolveData:   func(string, []byte) (svg.ImageKind, bool) { return nil, false },
		}))
	doc, err := r.Parse([]byte(p.Text))
	if err != nil || ctx.Err() != nil {
		return
	}
	sz := doc.Tree().Size()
	w, h := int(math.Ceil(float64(sz.Width()))), int(math.Ceil(float64(sz.Height())))
	if w < 1 || h < 1 || w > 16000000/h {
		return
	}
	cfg, err := doc.Config()
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > edge || cfg.Height > edge {
		return
	}
	img, err := doc.Render()
	if err != nil || ctx.Err() != nil || len(img.Pix) != cfg.Width*cfg.Height*4 {
		return
	}
	p.OriginalWidth, p.OriginalHeight = w, h
	p.Width, p.Height, p.Image = cfg.Width, cfg.Height, img.Pix
}
