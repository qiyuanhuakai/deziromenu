package preview

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	"github.com/xo/okage"
	"github.com/xo/okage/texmath"
	"github.com/xo/okage/texmath/stixtwomath"
	"github.com/xo/okage/typesetting/font"
)

// Extra data is optional. Always prioritise the original text and keep
// the existing single-reply size limit, including escaping and base64.
func renderDocument(ctx context.Context, p *worker.Preview, sourceBytes int) {
	budget := worker.MaxFrame - (32 << 10) - sourceBytes
	source := p.Text
	switch p.DocumentFormat() {
	case "svg":
		if !p.Truncated {
			renderSVG(ctx, p, sourceBytes)
		}
		return
	case "typst":
		source = typesetMarkup(source)
	case "json":
		if p.Truncated || len(source) > 96<<10 || !json.Valid([]byte(source)) {
			return
		}
		// Indentation can multiply whitespace quadratically on an input
		// nested thousands of levels. Check depth before allocating.
		depth := 0
		quoted, escape := false, false
		for _, c := range source {
			if escape {
				escape = false
				continue
			}
			if quoted && c == '\\' {
				escape = true
				continue
			}
			if c == '"' {
				quoted = !quoted
				continue
			}
			if quoted {
				continue
			}
			switch c {
			case '[', '{':
				depth++
			case ']', '}':
				depth--
			}
			if depth > 24 {
				return
			}
		}
		var b bytes.Buffer
		if json.Indent(&b, []byte(source), "", "  ") != nil {
			return
		}
		source = b.String()
	case "markdown":
	default:
		return
	}
	if p.DocumentFormat() != "markdown" {
		if len(source) > worker.PreviewTextLimit {
			return
		}
		encoded, _ := json.Marshal(source)
		budget -= len(encoded)
		if budget < 0 {
			return
		}
		p.Rendered = source
	}
	if p.DocumentFormat() == "json" || !strings.ContainsAny(source, "$\\") || ctx.Err() != nil {
		return
	}
	renderMath(ctx, p, source, budget)
}

func renderMath(ctx context.Context, p *worker.Preview, source string, budget int) {
	seen := make(map[string]bool)
	remaining := worker.FormulaByteLimit
	add := func(s string) {
		s = strings.TrimSpace(s)
		if ctx.Err() != nil || len(seen) >= worker.FormulaLimit || len(s) == 0 || len(s) > 384 || seen[s] || remaining <= 0 || budget <= 0 {
			return
		}
		seen[s] = true
		f, ok := formulaMask(s)
		if !ok || len(f.Alpha) > remaining {
			return
		}
		encoded, _ := json.Marshal(f)
		if len(encoded)+1 > budget {
			return
		}
		budget -= len(encoded) + 1
		remaining -= len(f.Alpha)
		p.Formulas = append(p.Formulas, f)
	}
	// Scan only for potential math delimiters. The native viewer decides
	// which are actual math nodes. No UI dependencies in the worker, and
	// no full-document parse to allocate for minified or enormous files.
	var fence string
	for len(source) > 0 && len(seen) < worker.FormulaLimit && ctx.Err() == nil {
		if fence != "" {
			// A matching closing fence may be indented.
			source = strings.TrimLeft(source, " \t")
			if source == "" {
				return
			}
		}
		if source[0] == '`' || strings.HasPrefix(source, "~~~") {
			marker := source[:len(source)-len(strings.TrimLeft(source, source[:1]))]
			if len(marker) >= 3 {
				if fence == "" {
					fence = marker
				} else if strings.HasPrefix(marker, fence) {
					fence = ""
				}
				_, source, _ = strings.Cut(source, "\n")
				continue
			}
			if fence == "" {
				// Bound the lookahead for unmatched inline code markers.
				rest := source[len(marker):]
				n := strings.Index(rest[:min(len(rest), 4096)], marker)
				if n >= 0 && !strings.Contains(rest[:n], "\n") {
					source = rest[n+len(marker):]
					continue
				}
			}
			source = source[len(marker):]
			continue
		}
		if fence != "" {
			_, source, _ = strings.Cut(source, "\n")
			continue
		}
		var open, close string
		switch {
		case strings.HasPrefix(source, "$$"):
			open, close = "$$", "$$"
		case strings.HasPrefix(source, "$"):
			open, close = "$", "$"
		case strings.HasPrefix(source, `\(`):
			open, close = `\(`, `\)`
		case strings.HasPrefix(source, `\[`):
			open, close = `\[`, `\]`
		case strings.HasPrefix(source, "\\"):
			source = source[min(2, len(source)):]
			continue
		default:
			i := strings.IndexAny(source, "`~$\\")
			if i < 0 {
				return
			}
			source = source[max(1, i):]
			continue
		}
		source = source[len(open):]
		n := strings.Index(source[:min(392, len(source))], close)
		if n < 0 {
			continue
		}
		add(source[:n])
		source = source[n+len(close):]
	}
}

// Only return a bounded alpha mask. The UI chooses the text colour from
// its theme, and neither parses formulas nor loads font files for them.
func formulaMask(s string) (formula worker.PreviewFormula, ok bool) {
	defer func() {
		if recover() != nil {
			formula = worker.PreviewFormula{}
			ok = false
		}
	}()
	f, err := stixtwomath.Font()
	if err != nil {
		return
	}
	box, err := texmath.LayoutTeX(s, font.NewFace(f), 32, texmath.Display)
	if err != nil {
		return
	}
	w, h := int(math.Ceil(box.Width))+8, int(math.Ceil(box.Height+box.Depth))+8
	if w < 9 || w > 1600 || h < 9 || h > 340 || w*h > worker.FormulaByteLimit {
		return
	}
	pm, valid := okage.NewPixmap(uint32(w), uint32(h))
	if !valid {
		return
	}
	paint := okage.DefaultPaint()
	paint.AntiAlias = true
	base := 4 + int(math.Ceil(box.Height))
	box.Draw(pm, okage.TransformFromTranslate(4, float32(base)), &paint)
	pix := pm.AsRGBA().Pix
	alpha := make([]byte, w*h)
	for i := range alpha {
		alpha[i] = pix[4*i+3]
	}
	return worker.PreviewFormula{TeX: s, Width: w, Height: h, Baseline: max(0, min(base, h)), Alpha: alpha}, true
}
