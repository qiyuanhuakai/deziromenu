// Adapted from seekfs v1.12.1 (05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef), MIT License,
// Copyright (c) 2026 seekfs contributors.

package extractor

import (
	"sort"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
)

const (
	pdfWordGap               = 120.0
	pdfSpaceSlack            = 0.1
	pdfMaxCMapOps            = 1 << 16
	pdfMaxCMapEntry          = 1 << 16
	pdfMaxContentOps         = 1 << 22
	pdfMaxFormDepth          = 8
	pdfMaxXObjects           = 256
	pdfMaxXObjectInvocations = 1 << 16
)

type pdfExtractStats struct {
	hadFilterError  bool
	hadUnmappedText bool
}

type pdfFont struct {
	simple  [256]rune
	cid     bool
	toUni   map[uint32]string
	widths  [256]int32
	missing int32
	cidW    map[uint32]int32
	cidDW   int32
}

type pdfTextWriter struct {
	out       []byte
	maxText   int
	have      bool
	sep       byte
	truncated bool
}

func newPDFTextWriter(maxText int64) *pdfTextWriter {
	if maxText < 0 {
		maxText = 0
	}
	if maxText > HardMaxTextBytes {
		maxText = HardMaxTextBytes
	}
	return &pdfTextWriter{maxText: int(maxText)}
}

func (w *pdfTextWriter) done() bool { return w.truncated }

func (w *pdfTextWriter) space() {
	if w.have && w.sep == 0 {
		w.sep = ' '
	}
}

func (w *pdfTextWriter) newline() {
	if w.have {
		w.sep = '\n'
	}
}

func (w *pdfTextWriter) writeString(s string) {
	if s == "" || w.truncated {
		return
	}
	if w.have && w.sep != 0 {
		b := []byte{w.sep}
		w.sep = 0
		w.appendBytes(b)
	}
	w.have = true
	w.appendBytes([]byte(s))
}

func (w *pdfTextWriter) appendBytes(b []byte) {
	if w.truncated || len(b) == 0 {
		return
	}
	remain := w.maxText - len(w.out)
	if remain <= 0 {
		w.truncated = true
		return
	}
	if len(b) > remain {
		b = b[:remain]
		w.truncated = true
	}
	w.out = append(w.out, b...)
	if len(w.out) >= w.maxText {
		w.truncated = true
	}
}

func (d *pdfDoc) extractPageText(pg pdfPage, w *pdfTextWriter, stats *pdfExtractStats) error {
	budget := pdfMaxXObjectInvocations
	fonts := d.pageFonts(pg.resources)
	xobjs := d.pageXObjects(pg.resources)
	for _, cv := range pg.contents {
		if w.done() {
			return nil
		}
		if err := d.ctx.Err(); err != nil {
			return err
		}
		s := d.resolve(cv)
		if s.kind != pdfStream {
			continue
		}
		data, _, err := pdfDecodeStream(d.ctx, d, s.dict, s.raw, d.maxRaw)
		if err != nil {
			if stats != nil {
				stats.hadFilterError = true
			}
			continue
		}
		if len(data) == 0 {
			continue
		}
		d.contentStreamText(data, fonts, xobjs, w, 0, &budget, stats)
	}
	return nil
}

func (d *pdfDoc) pageXObjects(resources pdfValue) map[string]pdfValue {
	out := map[string]pdfValue{}
	resources = d.resolve(resources)
	if resources.kind != pdfDict {
		return out
	}
	xv := d.resolve(resources.dict["XObject"])
	if xv.kind != pdfDict {
		return out
	}
	names := make([]string, 0, len(xv.dict))
	for name := range xv.dict {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if len(out) >= pdfMaxXObjects {
			break
		}
		if ov := d.resolve(xv.dict[name]); ov.kind == pdfStream {
			out[name] = ov
		}
	}
	return out
}

func (d *pdfDoc) contentStreamText(data []byte, fonts map[string]*pdfFont, xobjs map[string]pdfValue, w *pdfTextWriter, depth int, budget *int, stats *pdfExtractStats) {
	l := &pdfLexer{buf: data, budget: pdfMaxValues}
	var stack []pdfValue
	var font *pdfFont
	var x, y, lastX, lastY float64
	var advance, fontSize float64
	havePos := false
	ops := 0
	for {
		if w.done() {
			return
		}
		ops++
		if ops > pdfMaxContentOps {
			return
		}
		if ops&0x3FF == 0 && d.ctx.Err() != nil {
			return
		}
		op, val, isOp, ok := l.nextContent()
		if !ok {
			return
		}
		if !isOp {
			if len(stack) < 64 {
				stack = append(stack, val)
			} else {
				copy(stack, stack[1:])
				stack[len(stack)-1] = val
			}
			continue
		}
		switch op {
		case "Tf":
			if len(stack) >= 2 {
				if n, ok := pdfNameOf(stack[len(stack)-2]); ok {
					font = fonts[n]
				}
				fontSize = pdfNumOf(stack[len(stack)-1])
			}
		case "BT":
			x, y, havePos = 0, 0, false
			advance = 0
		case "Td", "TD":
			if len(stack) >= 2 {
				tx, ty := pdfNumOf(stack[len(stack)-2]), pdfNumOf(stack[len(stack)-1])
				x += tx
				y += ty
				pdfMove(w, havePos, lastX, lastY, x, y, advance, fontSize)
				lastX, lastY, havePos = x, y, true
				advance = 0
			}
		case "Tm":
			if len(stack) >= 6 {
				x, y = pdfNumOf(stack[len(stack)-2]), pdfNumOf(stack[len(stack)-1])
				pdfMove(w, havePos, lastX, lastY, x, y, advance, fontSize)
				lastX, lastY, havePos = x, y, true
				advance = 0
			}
		case "T*":
			w.newline()
			advance = 0
		case "Tj":
			if len(stack) >= 1 {
				advance += d.pdfShow(stack[len(stack)-1], font, w, fontSize, stats)
			}
		case "'":
			w.newline()
			advance = 0
			if len(stack) >= 1 {
				advance += d.pdfShow(stack[len(stack)-1], font, w, fontSize, stats)
			}
		case `"`:
			w.newline()
			advance = 0
			if len(stack) >= 1 {
				advance += d.pdfShow(stack[len(stack)-1], font, w, fontSize, stats)
			}
		case "TJ":
			if len(stack) >= 1 {
				advance += d.pdfShowArray(stack[len(stack)-1], font, w, fontSize, stats)
			}
		case "Do":
			if depth < pdfMaxFormDepth && len(stack) >= 1 {
				if n, ok := pdfNameOf(stack[len(stack)-1]); ok {
					if ov, ok := xobjs[n]; ok {
						// Only recurse into Form XObjects; Image XObjects are ignored (no OCR).
						sub, _ := pdfNameOf(d.resolve(ov.dict["Subtype"]))
						if sub == "Image" {
							stack = stack[:0]
							continue
						}
						if *budget <= 0 {
							w.truncated = true
						} else if frame, _, derr := pdfDecodeStream(d.ctx, d, ov.dict, ov.raw, d.maxRaw); derr == nil && len(frame) > 0 {
							*budget = *budget - 1
							subFonts := d.pageFonts(ov.dict["Resources"])
							subXobjs := d.pageXObjects(ov.dict["Resources"])
							d.contentStreamText(frame, subFonts, subXobjs, w, depth+1, budget, stats)
						}
					}
				}
			}
		}
		stack = stack[:0]
	}
}

func pdfMove(w *pdfTextWriter, havePos bool, lastX, lastY, x, y, expectedAdvance, fontSize float64) {
	if !havePos {
		return
	}
	if y != lastY {
		w.newline()
		return
	}
	if x-lastX > expectedAdvance+pdfSpaceSlack*fontSize {
		w.space()
	}
}

func (d *pdfDoc) pdfShow(v pdfValue, font *pdfFont, w *pdfTextWriter, fontSize float64, stats *pdfExtractStats) float64 {
	if v.kind != pdfString {
		return 0
	}
	decoded := pdfDecodeString(font, v.str)
	if len(v.str) > 0 && decoded == "" && stats != nil {
		stats.hadUnmappedText = true
	}
	w.writeString(decoded)
	return pdfStringAdvance(font, v.str, fontSize)
}

func (d *pdfDoc) pdfShowArray(v pdfValue, font *pdfFont, w *pdfTextWriter, fontSize float64, stats *pdfExtractStats) float64 {
	if v.kind != pdfArray {
		return 0
	}
	var adv float64
	for _, e := range v.arr {
		switch e.kind {
		case pdfString:
			decoded := pdfDecodeString(font, e.str)
			if len(e.str) > 0 && decoded == "" && stats != nil {
				stats.hadUnmappedText = true
			}
			w.writeString(decoded)
			adv += pdfStringAdvance(font, e.str, fontSize)
		case pdfInt, pdfReal:
			n := pdfNumOf(e)
			if n <= -pdfWordGap {
				w.space()
			}
			if shift := -n / 1000 * fontSize; shift > 0 {
				adv += shift
			}
		}
	}
	return adv
}

func pdfDecodeString(f *pdfFont, b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if f == nil {
		var sb strings.Builder
		sb.Grow(len(b))
		for _, c := range b {
			sb.WriteRune(rune(c))
		}
		return sb.String()
	}
	var sb strings.Builder
	sb.Grow(len(b))
	if f.cid {
		for i := 0; i+1 < len(b); i += 2 {
			code := uint32(b[i])<<8 | uint32(b[i+1])
			if s := f.toUni[code]; s != "" {
				sb.WriteString(s)
			}
		}
		return sb.String()
	}
	for _, c := range b {
		if s, ok := f.toUni[uint32(c)]; ok {
			sb.WriteString(s)
			continue
		}
		if r := f.simple[c]; r != 0 {
			pdfAppendRune(&sb, r)
		}
	}
	return sb.String()
}

func pdfExpandRunes(rs []rune) string {
	var sb strings.Builder
	for _, r := range rs {
		pdfAppendRune(&sb, r)
	}
	return sb.String()
}

func pdfAppendRune(sb *strings.Builder, r rune) {
	switch r {
	case 0xFB00:
		sb.WriteString("ff")
	case 0xFB01:
		sb.WriteString("fi")
	case 0xFB02:
		sb.WriteString("fl")
	case 0xFB03:
		sb.WriteString("ffi")
	case 0xFB04:
		sb.WriteString("ffl")
	case 0xFB05, 0xFB06:
		sb.WriteString("st")
	default:
		sb.WriteRune(r)
	}
}

func (d *pdfDoc) pageFonts(resources pdfValue) map[string]*pdfFont {
	out := map[string]*pdfFont{}
	resources = d.resolve(resources)
	if resources.kind != pdfDict {
		return out
	}
	fv := d.resolve(resources.dict["Font"])
	if fv.kind != pdfDict {
		return out
	}
	for name, ref := range fv.dict {
		if len(out) >= pdfMaxFonts {
			break
		}
		if d.ctx.Err() != nil {
			break
		}
		if f := d.buildFont(ref); f != nil {
			out[name] = f
		}
	}
	return out
}

func (d *pdfDoc) buildFont(v pdfValue) *pdfFont {
	v = d.resolve(v)
	if v.kind != pdfDict {
		return nil
	}
	f := &pdfFont{}
	sub, _ := pdfNameOf(d.resolve(v.dict["Subtype"]))
	f.cid = sub == "Type0"
	if tv, ok := v.dict["ToUnicode"]; ok {
		tv = d.resolve(tv)
		if tv.kind == pdfStream {
			if data, _, err := pdfDecodeStream(d.ctx, d, tv.dict, tv.raw, d.maxRaw); err == nil {
				f.toUni = pdfParseCMap(data)
			}
		}
	}
	if f.cid {
		f.cidW, f.cidDW = d.pdfCIDWidths(v.dict)
		return f
	}
	f.simple = pdfSimpleEncodingTable(d, v.dict)
	f.missing = int32(pdfDictInt(v.dict, "MissingWidth", 0))
	if fd := d.resolve(v.dict["FontDescriptor"]); fd.kind == pdfDict {
		f.missing = int32(pdfDictInt(fd.dict, "MissingWidth", int64(f.missing)))
	}
	first := pdfDictInt(v.dict, "FirstChar", 0)
	if wv := d.resolve(v.dict["Widths"]); wv.kind == pdfArray {
		for i, e := range wv.arr {
			c := first + int64(i)
			if c < 0 || c > 255 {
				continue
			}
			f.widths[c] = int32(pdfNumOf(e))
		}
	}
	return f
}

func (d *pdfDoc) pdfCIDWidths(font map[string]pdfValue) (map[uint32]int32, int32) {
	df := d.resolve(font["DescendantFonts"])
	if df.kind != pdfArray || len(df.arr) == 0 {
		return nil, 1000
	}
	dfont := d.resolve(df.arr[0])
	if dfont.kind != pdfDict {
		return nil, 1000
	}
	dw := int32(pdfDictInt(dfont.dict, "DW", 1000))
	wv := d.resolve(dfont.dict["W"])
	if wv.kind != pdfArray {
		return nil, dw
	}
	out := map[uint32]int32{}
	arr := wv.arr
	for i := 0; i+1 < len(arr) && len(out) < pdfMaxCMapEntry; {
		c, ok := pdfIntOf(arr[i])
		if !ok {
			break
		}
		i++
		if arr[i].kind == pdfArray {
			for k, e := range arr[i].arr {
				if len(out) >= pdfMaxCMapEntry {
					break
				}
				out[uint32(c)+uint32(k)] = int32(pdfNumOf(e))
			}
			i++
			continue
		}
		last, ok := pdfIntOf(arr[i])
		if !ok || i+1 >= len(arr) {
			break
		}
		i++
		w := int32(pdfNumOf(arr[i]))
		i++
		for code := c; code <= last && code-c < pdfMaxCMapEntry; code++ {
			if len(out) >= pdfMaxCMapEntry {
				break
			}
			out[uint32(code)] = w
		}
	}
	return out, dw
}

func (f *pdfFont) glyphWidth(code uint32) float64 {
	if f == nil {
		return 0
	}
	if f.cid {
		if f.cidW == nil {
			return 0
		}
		if w, ok := f.cidW[code]; ok {
			return float64(w)
		}
		return float64(f.cidDW)
	}
	if code < 256 && f.widths[code] != 0 {
		return float64(f.widths[code])
	}
	return float64(f.missing)
}

func pdfStringAdvance(f *pdfFont, b []byte, fontSize float64) float64 {
	if f == nil || fontSize == 0 {
		return 0
	}
	var w float64
	if f.cid {
		for i := 0; i+1 < len(b); i += 2 {
			w += f.glyphWidth(uint32(b[i])<<8 | uint32(b[i+1]))
		}
	} else {
		for _, c := range b {
			w += f.glyphWidth(uint32(c))
		}
	}
	return w / 1000 * fontSize
}

func pdfSimpleEncodingTable(d *pdfDoc, font map[string]pdfValue) [256]rune {
	encName := ""
	var encDict map[string]pdfValue
	if ev, ok := font["Encoding"]; ok {
		ev = d.resolve(ev)
		if n, ok := pdfNameOf(ev); ok {
			encName = n
		} else if ev.kind == pdfDict {
			encDict = ev.dict
			if n, ok := pdfNameOf(d.resolve(ev.dict["BaseEncoding"])); ok {
				encName = n
			}
		}
	}
	table := pdfBaseEncoding(encName)
	if encDict != nil {
		dv := d.resolve(encDict["Differences"])
		if dv.kind == pdfArray {
			code := 0
			for _, e := range dv.arr {
				e = d.resolve(e)
				if n, ok := pdfIntOf(e); ok {
					code = int(n)
					continue
				}
				if n, ok := pdfNameOf(e); ok {
					if r, ok := pdfGlyphRune(n); ok && code >= 0 && code < 256 {
						table[code] = r
					}
					code++
				}
				if code > 256 {
					break
				}
			}
		}
	}
	return table
}

func pdfBaseEncoding(name string) [256]rune {
	var t [256]rune
	for i := 0; i < 256; i++ {
		t[i] = rune(i)
	}
	switch name {
	case "WinAnsiEncoding":
		return pdfCharmapTable(charmap.Windows1252, t)
	case "MacRomanEncoding":
		return pdfCharmapTable(charmap.Macintosh, t)
	}
	return t
}

func pdfCharmapTable(enc encoding.Encoding, fallback [256]rune) [256]rune {
	t := fallback
	dec := enc.NewDecoder()
	for i := 0; i < 256; i++ {
		out, err := dec.Bytes([]byte{byte(i)})
		if err != nil {
			continue
		}
		rs := []rune(string(out))
		if len(rs) == 1 && rs[0] != '\uFFFD' {
			t[i] = rs[0]
		}
	}
	return t
}

func pdfParseCMap(data []byte) map[uint32]string {
	out := make(map[uint32]string)
	l := &pdfLexer{buf: data, budget: pdfMaxValues}
	var operands []pdfValue
	for {
		op, val, isOp, ok := l.nextContent()
		if !ok {
			break
		}
		if !isOp {
			if len(operands) < pdfMaxCMapOps {
				operands = append(operands, val)
			}
			continue
		}
		switch op {
		case "beginbfchar":
			operands = operands[:0]
		case "endbfchar":
			pdfCMapBFChar(out, operands)
			operands = operands[:0]
		case "beginbfrange":
			operands = operands[:0]
		case "endbfrange":
			pdfCMapBFRange(out, operands)
			operands = operands[:0]
		case "endcmap":
			return out
		default:
			operands = operands[:0]
		}
	}
	return out
}

func pdfCMapBFChar(out map[uint32]string, ops []pdfValue) {
	for i := 0; i+1 < len(ops); i += 2 {
		if len(out) >= pdfMaxCMapEntry {
			return
		}
		src, ok := pdfHexCode(ops[i])
		if !ok {
			continue
		}
		if rs, ok := pdfUTF16Runes(ops[i+1]); ok && len(rs) > 0 {
			out[src] = pdfExpandRunes(rs)
		}
	}
}

func pdfCMapBFRange(out map[uint32]string, ops []pdfValue) {
	for i := 0; i+2 < len(ops); i += 3 {
		lo, ok1 := pdfHexCode(ops[i])
		hi, ok2 := pdfHexCode(ops[i+1])
		if !ok1 || !ok2 || hi < lo {
			continue
		}
		dst := ops[i+2]
		if dst.kind == pdfArray {
			for k, e := range dst.arr {
				if len(out) >= pdfMaxCMapEntry {
					return
				}
				code := lo + uint32(k)
				if code > hi {
					break
				}
				if rs, ok := pdfUTF16Runes(e); ok && len(rs) > 0 {
					out[code] = pdfExpandRunes(rs)
				}
			}
			continue
		}
		rs, ok := pdfUTF16Runes(dst)
		if !ok || len(rs) == 0 {
			continue
		}
		if len(rs) != 1 {
			expanded := pdfExpandRunes(rs)
			for code := lo; code <= hi; code++ {
				if len(out) >= pdfMaxCMapEntry {
					return
				}
				out[code] = expanded
				if code == ^uint32(0) {
					break
				}
			}
			continue
		}
		base := rs[0]
		for code := lo; code <= hi; code++ {
			if len(out) >= pdfMaxCMapEntry {
				return
			}
			out[code] = string(base + rune(code-lo))
			if code == ^uint32(0) {
				break
			}
		}
	}
}

func pdfHexCode(v pdfValue) (uint32, bool) {
	if v.kind != pdfString || len(v.str) == 0 || len(v.str) > 4 {
		return 0, false
	}
	var c uint32
	for _, b := range v.str {
		c = c<<8 | uint32(b)
	}
	return c, true
}

func pdfUTF16Runes(v pdfValue) ([]rune, bool) {
	if v.kind != pdfString {
		return nil, false
	}
	b := v.str
	if len(b)%2 != 0 {
		b = b[:len(b)-1]
	}
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
	}
	return utf16.Decode(units), true
}

func pdfGlyphRune(name string) (rune, bool) {
	if r, ok := pdfGlyphNames[name]; ok {
		return r, true
	}
	if len(name) == 1 {
		c := name[0]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			return rune(c), true
		}
	}
	return 0, false
}

var pdfGlyphNames = map[string]rune{
	"space": ' ', "exclam": '!', "quotedbl": '"', "numbersign": '#', "dollar": '$',
	"percent": '%', "ampersand": '&', "quotesingle": '\'', "quoteright": '\u2019',
	"quoteleft": '\u2018', "quotedblleft": '\u201C', "quotedblright": '\u201D',
	"parenleft": '(', "parenright": ')', "asterisk": '*', "plus": '+', "comma": ',',
	"hyphen": '-', "period": '.', "slash": '/', "zero": '0', "one": '1', "two": '2',
	"three": '3', "four": '4', "five": '5', "six": '6', "seven": '7', "eight": '8',
	"nine": '9', "colon": ':', "semicolon": ';', "less": '<', "equal": '=',
	"greater": '>', "question": '?', "at": '@', "bracketleft": '[', "backslash": '\\',
	"bracketright": ']', "asciicircum": '^', "underscore": '_', "grave": '`',
	"braceleft": '{', "bar": '|', "braceright": '}', "asciitilde": '~',
	"exclamdown": '\u00A1', "cent": '\u00A2', "sterling": '\u00A3', "currency": '\u00A4',
	"yen": '\u00A5', "brokenbar": '\u00A6', "section": '\u00A7', "dieresis": '\u00A8',
	"copyright": '\u00A9', "ordfeminine": '\u00AA', "guillemotleft": '\u00AB',
	"logicalnot": '\u00AC', "registered": '\u00AE', "macron": '\u00AF',
	"degree": '\u00B0', "plusminus": '\u00B1', "twosuperior": '\u00B2',
	"threesuperior": '\u00B3', "acute": '\u00B4', "mu": '\u00B5', "paragraph": '\u00B6',
	"periodcentered": '\u00B7', "cedilla": '\u00B8', "onesuperior": '\u00B9',
	"ordmasculine": '\u00BA', "guillemotright": '\u00BB', "onequarter": '\u00BC',
	"onehalf": '\u00BD', "threequarters": '\u00BE', "questiondown": '\u00BF',
	"Agrave": '\u00C0', "Aacute": '\u00C1', "Acircumflex": '\u00C2', "Atilde": '\u00C3',
	"Adieresis": '\u00C4', "Aring": '\u00C5', "AE": '\u00C6', "Ccedilla": '\u00C7',
	"Egrave": '\u00C8', "Eacute": '\u00C9', "Ecircumflex": '\u00CA', "Edieresis": '\u00CB',
	"Igrave": '\u00CC', "Iacute": '\u00CD', "Icircumflex": '\u00CE', "Idieresis": '\u00CF',
	"Eth": '\u00D0', "Ntilde": '\u00D1', "Ograve": '\u00D2', "Oacute": '\u00D3',
	"Ocircumflex": '\u00D4', "Otilde": '\u00D5', "Odieresis": '\u00D6', "multiply": '\u00D7',
	"Oslash": '\u00D8', "Ugrave": '\u00D9', "Uacute": '\u00DA', "Ucircumflex": '\u00DB',
	"Udieresis": '\u00DC', "Yacute": '\u00DD', "Thorn": '\u00DE', "germandbls": '\u00DF',
	"agrave": '\u00E0', "aacute": '\u00E1', "acircumflex": '\u00E2', "atilde": '\u00E3',
	"adieresis": '\u00E4', "aring": '\u00E5', "ae": '\u00E6', "ccedilla": '\u00E7',
	"egrave": '\u00E8', "eacute": '\u00E9', "ecircumflex": '\u00EA', "edieresis": '\u00EB',
	"igrave": '\u00EC', "iacute": '\u00ED', "icircumflex": '\u00EE', "idieresis": '\u00EF',
	"eth": '\u00F0', "ntilde": '\u00F1', "ograve": '\u00F2', "oacute": '\u00F3',
	"ocircumflex": '\u00F4', "otilde": '\u00F5', "odieresis": '\u00F6', "divide": '\u00F7',
	"oslash": '\u00F8', "ugrave": '\u00F9', "uacute": '\u00FA', "ucircumflex": '\u00FB',
	"udieresis": '\u00FC', "yacute": '\u00FD', "thorn": '\u00FE', "ydieresis": '\u00FF',
	"Euro": '\u20AC', "endash": '\u2013', "emdash": '\u2014', "bullet": '\u2022',
	"ellipsis": '\u2026', "trademark": '\u2122', "dagger": '\u2020', "daggerdbl": '\u2021',
	"perthousand": '\u2030', "guilsinglleft": '\u2039', "guilsinglright": '\u203A',
	"fi": '\uFB01', "fl": '\uFB02', "minus": '\u2212', "fraction": '\u2044',
	"ff": '\uFB00', "ffi": '\uFB03', "ffl": '\uFB04',
}
