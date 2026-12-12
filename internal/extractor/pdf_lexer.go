// Adapted from seekfs v1.12.1 (05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef), MIT License,
// Copyright (c) 2026 seekfs contributors.

package extractor

import "strconv"

type pdfKind uint8

const (
	pdfNull pdfKind = iota
	pdfBool
	pdfInt
	pdfReal
	pdfName
	pdfString
	pdfArray
	pdfDict
	pdfKindRef
	pdfStream
)

const (
	pdfMaxDepth        = 48
	pdfMaxValues       = 1 << 17
	pdfMaxArrayLen     = 1 << 16
	pdfMaxDictLen      = 1 << 12
	pdfMaxStringLen    = 1 << 24
	pdfMaxNameLen      = 1 << 12
	pdfMaxResolveDepth = 12
)

type pdfRef struct {
	num int
	gen int
}

type pdfValue struct {
	kind pdfKind
	i    int64
	f    float64
	b    bool
	name string
	str  []byte
	arr  []pdfValue
	dict map[string]pdfValue
	ref  pdfRef
	raw  []byte
}

func pdfNullValue() pdfValue { return pdfValue{kind: pdfNull} }

func pdfNameValue(n string) pdfValue { return pdfValue{kind: pdfName, name: n} }

func pdfIntOf(v pdfValue) (int64, bool) {
	switch v.kind {
	case pdfInt:
		return v.i, true
	case pdfReal:
		return int64(v.f), true
	}
	return 0, false
}

func pdfNumOf(v pdfValue) float64 {
	switch v.kind {
	case pdfInt:
		return float64(v.i)
	case pdfReal:
		return v.f
	}
	return 0
}

func pdfNameOf(v pdfValue) (string, bool) {
	if v.kind == pdfName {
		return v.name, true
	}
	return "", false
}

func pdfDictInt(d map[string]pdfValue, key string, def int64) int64 {
	if v, ok := d[key]; ok {
		if n, ok := pdfIntOf(v); ok {
			return n
		}
	}
	return def
}

func pdfIsWhite(b byte) bool {
	switch b {
	case 0x00, 0x09, 0x0a, 0x0c, 0x0d, 0x20:
		return true
	}
	return false
}

func pdfIsDelim(b byte) bool {
	switch b {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func pdfIsRegular(b byte) bool { return !pdfIsWhite(b) && !pdfIsDelim(b) }
func pdfIsLetter(b byte) bool  { return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') }
func pdfIsDigit(b byte) bool   { return b >= '0' && b <= '9' }

func pdfHexVal(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

type pdfLexer struct {
	buf    []byte
	pos    int
	budget int
}

func (l *pdfLexer) skipSpace() {
	for l.pos < len(l.buf) {
		b := l.buf[l.pos]
		if pdfIsWhite(b) {
			l.pos++
			continue
		}
		if b == '%' {
			for l.pos < len(l.buf) && l.buf[l.pos] != '\n' && l.buf[l.pos] != '\r' {
				l.pos++
			}
			continue
		}
		return
	}
}

func (l *pdfLexer) readWord() string {
	start := l.pos
	for l.pos < len(l.buf) && pdfIsRegular(l.buf[l.pos]) {
		l.pos++
		if l.pos-start > pdfMaxNameLen {
			break
		}
	}
	return string(l.buf[start:l.pos])
}

func (l *pdfLexer) peekWord() string {
	save := l.pos
	w := l.readWord()
	l.pos = save
	return w
}

func (l *pdfLexer) readName() (string, bool) {
	if l.pos >= len(l.buf) || l.buf[l.pos] != '/' {
		return "", false
	}
	l.pos++
	out := make([]byte, 0, 16)
	for l.pos < len(l.buf) {
		b := l.buf[l.pos]
		if !pdfIsRegular(b) {
			break
		}
		if b == '#' && l.pos+2 < len(l.buf) {
			hi, ok1 := pdfHexVal(l.buf[l.pos+1])
			lo, ok2 := pdfHexVal(l.buf[l.pos+2])
			if ok1 && ok2 {
				out = append(out, hi<<4|lo)
				l.pos += 3
				if len(out) > pdfMaxNameLen {
					break
				}
				continue
			}
		}
		out = append(out, b)
		l.pos++
		if len(out) > pdfMaxNameLen {
			break
		}
	}
	return string(out), true
}

func (l *pdfLexer) readLiteralString() ([]byte, bool) {
	if l.pos >= len(l.buf) || l.buf[l.pos] != '(' {
		return nil, false
	}
	l.pos++
	out := make([]byte, 0, 32)
	depth := 1
	for l.pos < len(l.buf) {
		c := l.buf[l.pos]
		switch c {
		case '\\':
			l.pos++
			if l.pos >= len(l.buf) {
				return out, true
			}
			switch e := l.buf[l.pos]; e {
			case 'n':
				out = append(out, '\n')
				l.pos++
			case 'r':
				out = append(out, '\r')
				l.pos++
			case 't':
				out = append(out, '\t')
				l.pos++
			case 'b':
				out = append(out, '\b')
				l.pos++
			case 'f':
				out = append(out, '\f')
				l.pos++
			case '(', ')', '\\':
				out = append(out, e)
				l.pos++
			case '\r':
				l.pos++
				if l.pos < len(l.buf) && l.buf[l.pos] == '\n' {
					l.pos++
				}
			case '\n':
				l.pos++
			default:
				if e >= '0' && e <= '7' {
					v, n := 0, 0
					for n < 3 && l.pos < len(l.buf) && l.buf[l.pos] >= '0' && l.buf[l.pos] <= '7' {
						v = v*8 + int(l.buf[l.pos]-'0')
						l.pos++
						n++
					}
					out = append(out, byte(v))
					continue
				}
				out = append(out, e)
				l.pos++
			}
		case '(':
			depth++
			out = append(out, c)
			l.pos++
		case ')':
			depth--
			l.pos++
			if depth == 0 {
				return out, true
			}
			out = append(out, c)
		default:
			out = append(out, c)
			l.pos++
			if len(out) > pdfMaxStringLen {
				return out, true
			}
		}
	}
	return out, false
}

func (l *pdfLexer) readHexString() ([]byte, bool) {
	if l.pos >= len(l.buf) || l.buf[l.pos] != '<' {
		return nil, false
	}
	l.pos++
	out := make([]byte, 0, 32)
	var hi byte
	haveHi := false
	for l.pos < len(l.buf) {
		c := l.buf[l.pos]
		if c == '>' {
			l.pos++
			if haveHi {
				out = append(out, hi<<4)
			}
			return out, true
		}
		if v, ok := pdfHexVal(c); ok {
			if haveHi {
				out = append(out, hi<<4|v)
				haveHi = false
			} else {
				hi = v
				haveHi = true
			}
		}
		l.pos++
		if len(out) > pdfMaxStringLen {
			break
		}
	}
	return out, false
}

func (l *pdfLexer) parseArray(depth int) (pdfValue, bool) {
	l.pos++
	arr := make([]pdfValue, 0, 8)
	for {
		l.skipSpace()
		if l.pos >= len(l.buf) {
			return pdfNullValue(), false
		}
		if l.buf[l.pos] == ']' {
			l.pos++
			return pdfValue{kind: pdfArray, arr: arr}, true
		}
		v, ok := pdfParseValue(l, depth+1)
		if !ok {
			return pdfNullValue(), false
		}
		if len(arr) < pdfMaxArrayLen {
			arr = append(arr, v)
		}
	}
}

func (l *pdfLexer) parseDict(depth int) (pdfValue, bool) {
	l.pos += 2
	d := make(map[string]pdfValue, 8)
	for {
		l.skipSpace()
		if l.pos >= len(l.buf) {
			return pdfNullValue(), false
		}
		if l.buf[l.pos] == '>' && l.pos+1 < len(l.buf) && l.buf[l.pos+1] == '>' {
			l.pos += 2
			return pdfValue{kind: pdfDict, dict: d}, true
		}
		if l.buf[l.pos] != '/' {
			return pdfNullValue(), false
		}
		key, ok := l.readName()
		if !ok {
			return pdfNullValue(), false
		}
		v, ok := pdfParseValue(l, depth+1)
		if !ok {
			return pdfNullValue(), false
		}
		if len(d) < pdfMaxDictLen {
			d[key] = v
		}
	}
}

func pdfParseValue(l *pdfLexer, depth int) (pdfValue, bool) {
	if depth > pdfMaxDepth {
		return pdfNullValue(), false
	}
	l.budget--
	if l.budget < 0 {
		return pdfNullValue(), false
	}
	l.skipSpace()
	if l.pos >= len(l.buf) {
		return pdfNullValue(), false
	}
	c := l.buf[l.pos]
	switch {
	case c == '/':
		name, ok := l.readName()
		if !ok {
			return pdfNullValue(), false
		}
		return pdfNameValue(name), true
	case c == '(':
		s, ok := l.readLiteralString()
		if !ok {
			return pdfNullValue(), false
		}
		return pdfValue{kind: pdfString, str: s}, true
	case c == '<':
		if l.pos+1 < len(l.buf) && l.buf[l.pos+1] == '<' {
			return l.parseDict(depth)
		}
		s, ok := l.readHexString()
		if !ok {
			return pdfNullValue(), false
		}
		return pdfValue{kind: pdfString, str: s}, true
	case c == '[':
		return l.parseArray(depth)
	case c == ']' || c == '>' || c == '}':
		return pdfNullValue(), false
	case c == '-' || c == '+' || c == '.' || pdfIsDigit(c):
		return l.parseNumberOrRef()
	case pdfIsRegular(c):
		switch l.readWord() {
		case "true":
			return pdfValue{kind: pdfBool, b: true}, true
		case "false":
			return pdfValue{kind: pdfBool}, true
		case "null":
			return pdfNullValue(), true
		}
		return pdfNullValue(), false
	default:
		l.pos++
		return pdfNullValue(), false
	}
}

func (l *pdfLexer) parseNumberOrRef() (pdfValue, bool) {
	start := l.pos
	tok := l.readWord()
	if tok == "" {
		l.pos = start + 1
		return pdfNullValue(), false
	}
	if n, err := strconv.ParseInt(tok, 10, 64); err == nil {
		if n >= 0 {
			save := l.pos
			l.skipSpace()
			if l.pos < len(l.buf) && pdfIsDigit(l.buf[l.pos]) {
				save2 := l.pos
				tok2 := l.readWord()
				if g, err2 := strconv.Atoi(tok2); err2 == nil && g >= 0 {
					l.skipSpace()
					if l.pos < len(l.buf) && l.buf[l.pos] == 'R' &&
						(l.pos+1 >= len(l.buf) || !pdfIsRegular(l.buf[l.pos+1])) {
						l.pos++
						return pdfValue{kind: pdfKindRef, ref: pdfRef{num: int(n), gen: g}}, true
					}
				}
				l.pos = save2
			}
			l.pos = save
		}
		return pdfValue{kind: pdfInt, i: n}, true
	}
	if f, err := strconv.ParseFloat(tok, 64); err == nil {
		return pdfValue{kind: pdfReal, f: f}, true
	}
	l.pos = start + 1
	return pdfNullValue(), false
}

func (l *pdfLexer) nextContent() (op string, val pdfValue, isOp bool, ok bool) {
	for {
		l.skipSpace()
		if l.pos >= len(l.buf) {
			return "", pdfNullValue(), false, false
		}
		c := l.buf[l.pos]
		switch {
		case c == '\'' || c == '"':
			l.pos++
			return string(rune(c)), pdfNullValue(), true, true
		case pdfIsLetter(c):
			return l.readWord(), pdfNullValue(), true, true
		case c == '/' || c == '(' || c == '[' || c == '<' ||
			c == '+' || c == '-' || c == '.' || pdfIsDigit(c):
			start := l.pos
			v, parsed := pdfParseValue(l, 0)
			if !parsed {
				if l.pos <= start {
					l.pos = start + 1
				}
				continue
			}
			return "", v, false, true
		default:
			l.pos++
		}
	}
}
