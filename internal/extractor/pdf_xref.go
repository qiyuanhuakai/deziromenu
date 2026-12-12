// Adapted from seekfs v1.12.1 (05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef), MIT License,
// Copyright (c) 2026 seekfs contributors.

package extractor

import (
	"bytes"
	"context"
	"sort"
	"strconv"
)

const (
	pdfMaxXRefSections = 64
	pdfMaxXRefEntries  = 1 << 20
	pdfMaxObjects      = 1 << 18
	pdfMaxObjStm       = 1 << 16
	pdfMaxPages        = 1 << 15
	pdfMaxPageDepth    = 64
	pdfMaxFonts        = 256
)

type pdfCompRef struct {
	stream int
	index  int
}

type pdfDoc struct {
	ctx           context.Context
	buf           []byte
	maxRaw        int64
	maxText       int64
	offsets       map[int]int64
	compressed    map[int]pdfCompRef
	trailer       map[string]pdfValue
	cache         map[int]pdfValue
	objStmCache   map[int]map[int]pdfValue
	objCount      int
	encrypted     bool
	endstreams    []int
	endstreamsSet bool
}

type pdfObject struct {
	num       int
	gen       int
	value     pdfValue
	raw       []byte
	hasStream bool
}

func pdfFindStartXRef(buf []byte) (int64, bool) {
	idx := bytes.LastIndex(buf, []byte("startxref"))
	if idx < 0 {
		return 0, false
	}
	l := &pdfLexer{buf: buf, pos: idx + len("startxref")}
	l.skipSpace()
	n, err := strconv.ParseInt(l.readWord(), 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func pdfLoadDoc(ctx context.Context, buf []byte, maxRaw, maxText int64) (*pdfDoc, bool) {
	d := &pdfDoc{
		ctx:         ctx,
		buf:         buf,
		maxRaw:      maxRaw,
		maxText:     maxText,
		offsets:     map[int]int64{},
		compressed:  map[int]pdfCompRef{},
		trailer:     map[string]pdfValue{},
		cache:       map[int]pdfValue{},
		objStmCache: map[int]map[int]pdfValue{},
	}
	off, ok := pdfFindStartXRef(buf)
	if !ok {
		return nil, false
	}
	visited := map[int64]bool{}
	for sections := 0; sections < pdfMaxXRefSections; sections++ {
		if off < 0 || off >= int64(len(buf)) {
			return nil, false
		}
		if visited[off] {
			return nil, false
		}
		visited[off] = true
		sec, ok := d.parseXRefSection(off)
		if !ok {
			if sections == 0 {
				return nil, false
			}
			break
		}
		for num, e := range sec.entries {
			switch e.kind {
			case pdfXRefOffset:
				if _, exists := d.offsets[num]; !exists {
					d.offsets[num] = e.offset
				}
			case pdfXRefCompressed:
				if _, exists := d.compressed[num]; !exists {
					d.compressed[num] = pdfCompRef{stream: e.stream, index: e.index}
				}
			}
		}
		for k, v := range sec.trailer {
			if _, exists := d.trailer[k]; !exists {
				d.trailer[k] = v
			}
		}
		if !sec.hasPrev {
			break
		}
		off = sec.prev
	}
	if len(d.offsets) == 0 && len(d.compressed) == 0 {
		return nil, false
	}
	if _, ok := d.trailer["Encrypt"]; ok {
		d.encrypted = true
	}
	return d, true
}

type pdfXRefKind uint8

const (
	pdfXRefOffset pdfXRefKind = iota
	pdfXRefCompressed
)

type pdfXRefEntry struct {
	kind   pdfXRefKind
	offset int64
	stream int
	index  int
}

type pdfXRefSection struct {
	entries map[int]pdfXRefEntry
	trailer map[string]pdfValue
	prev    int64
	hasPrev bool
}

func (d *pdfDoc) parseXRefSection(off int64) (*pdfXRefSection, bool) {
	if off < 0 || off >= int64(len(d.buf)) {
		return nil, false
	}
	l := &pdfLexer{buf: d.buf, pos: int(off), budget: pdfMaxValues}
	l.skipSpace()
	if l.peekWord() == "xref" {
		return d.parseClassicXRef(l)
	}
	obj, ok := d.parseIndirectAt(int(off), 0)
	if !ok || (obj.value.kind != pdfDict && obj.value.kind != pdfStream) {
		return nil, false
	}
	return d.parseXRefStream(obj)
}

func (d *pdfDoc) parseClassicXRef(l *pdfLexer) (*pdfXRefSection, bool) {
	l.readWord() // xref
	sec := &pdfXRefSection{
		entries: map[int]pdfXRefEntry{},
		trailer: map[string]pdfValue{},
	}
	total := 0
	for {
		l.skipSpace()
		if l.pos >= len(l.buf) {
			return nil, false
		}
		if l.peekWord() == "trailer" {
			break
		}
		start, err := strconv.Atoi(l.readWord())
		if err != nil || start < 0 {
			return nil, false
		}
		l.skipSpace()
		count, err := strconv.Atoi(l.readWord())
		if err != nil || count < 0 {
			return nil, false
		}
		if count > pdfMaxXRefEntries {
			count = pdfMaxXRefEntries
		}
		for i := 0; i < count; i++ {
			l.skipSpace()
			offTok := l.readWord()
			if offTok == "" {
				return nil, false
			}
			l.skipSpace()
			_ = l.readWord() // generation
			l.skipSpace()
			typ := l.readWord()
			o, err := strconv.ParseInt(offTok, 10, 64)
			if err != nil || o < 0 {
				return nil, false
			}
			if typ == "n" && start+i <= pdfMaxXRefEntries {
				sec.entries[start+i] = pdfXRefEntry{kind: pdfXRefOffset, offset: o}
			}
			total++
			if total > pdfMaxXRefEntries {
				return nil, false
			}
		}
	}
	l.readWord() // trailer
	v, ok := pdfParseValue(l, 0)
	if !ok || v.kind != pdfDict {
		return nil, false
	}
	sec.trailer = v.dict
	d.xrefPrev(sec, v.dict)
	return sec, true
}

func (d *pdfDoc) xrefPrev(sec *pdfXRefSection, dict map[string]pdfValue) {
	if p, ok := dict["Prev"]; ok {
		if n, ok := pdfIntOf(p); ok && n >= 0 {
			sec.prev = n
			sec.hasPrev = true
		}
	}
}

func (d *pdfDoc) parseXRefStream(obj *pdfObject) (*pdfXRefSection, bool) {
	dict := obj.value.dict
	wv := d.resolve(dict["W"])
	if wv.kind != pdfArray || len(wv.arr) < 3 {
		return nil, false
	}
	w := make([]int, len(wv.arr))
	entryLen := 0
	for i, e := range wv.arr {
		n, ok := pdfIntOf(e)
		if !ok || n < 0 || n > 8 {
			return nil, false
		}
		w[i] = int(n)
		entryLen += int(n)
	}
	if entryLen <= 0 || entryLen > 64 {
		return nil, false
	}
	size := int64(0)
	if n, ok := pdfIntOf(d.resolve(dict["Size"])); ok && n > 0 {
		size = n
	}
	if size > pdfMaxXRefEntries {
		size = pdfMaxXRefEntries
	}
	var index []int64
	if iv := d.resolve(dict["Index"]); iv.kind == pdfArray {
		for _, e := range iv.arr {
			if n, ok := pdfIntOf(e); ok && n >= 0 {
				index = append(index, n)
			}
		}
	}
	if len(index) == 0 {
		index = []int64{0, size}
	}
	data, _, err := pdfDecodeStream(d.ctx, d, dict, obj.raw, d.maxRaw)
	if err != nil {
		return nil, false
	}
	sec := &pdfXRefSection{
		entries: map[int]pdfXRefEntry{},
		trailer: dict,
	}
	pos := 0
	vals := make([]int, len(w))
	for k := 0; k+1 < len(index); k += 2 {
		start := index[k]
		count := index[k+1]
		if start < 0 || count <= 0 {
			continue
		}
		if count > pdfMaxXRefEntries {
			count = pdfMaxXRefEntries
		}
		for i := int64(0); i < count; i++ {
			if pos+entryLen > len(data) {
				break
			}
			p := pos
			for fi, fw := range w {
				vals[fi] = pdfReadBE(data[p:], fw)
				p += fw
			}
			pos += entryLen
			typ := 1
			if w[0] != 0 {
				typ = vals[0]
			}
			num := int(start + i)
			switch typ {
			case 1:
				sec.entries[num] = pdfXRefEntry{kind: pdfXRefOffset, offset: int64(vals[1])}
			case 2:
				if len(vals) >= 3 {
					sec.entries[num] = pdfXRefEntry{kind: pdfXRefCompressed, stream: vals[1], index: vals[2]}
				}
			}
		}
	}
	d.xrefPrev(sec, dict)
	return sec, true
}

func pdfReadBE(b []byte, n int) int {
	v := 0
	for i := 0; i < n && i < len(b); i++ {
		v = v<<8 | int(b[i])
	}
	return v
}

func pdfReadIntWord(l *pdfLexer) (int, bool) {
	l.skipSpace()
	n, err := strconv.Atoi(l.readWord())
	if err != nil {
		return 0, false
	}
	return n, true
}

func (d *pdfDoc) parseIndirectAt(off, depth int) (*pdfObject, bool) {
	if off < 0 || off >= len(d.buf) || depth > pdfMaxResolveDepth {
		return nil, false
	}
	l := &pdfLexer{buf: d.buf, pos: off, budget: pdfMaxValues}
	l.skipSpace()
	num, err := strconv.Atoi(l.readWord())
	if err != nil || num < 0 {
		return nil, false
	}
	l.skipSpace()
	gen, err := strconv.Atoi(l.readWord())
	if err != nil || gen < 0 {
		return nil, false
	}
	l.skipSpace()
	if l.peekWord() != "obj" {
		return nil, false
	}
	l.readWord()
	v, ok := pdfParseValue(l, 0)
	if !ok {
		return nil, false
	}
	o := &pdfObject{num: num, gen: gen, value: v}
	l.skipSpace()
	if v.kind == pdfDict && l.peekWord() == "stream" {
		l.readWord()
		raw, ok := d.readStreamBytes(l, v.dict, depth)
		if !ok {
			return nil, false
		}
		o.raw = raw
		o.hasStream = true
		o.value = pdfValue{kind: pdfStream, dict: v.dict, raw: raw}
	}
	return o, true
}

func (d *pdfDoc) readStreamBytes(l *pdfLexer, dict map[string]pdfValue, depth int) ([]byte, bool) {
	if l.pos < len(d.buf) && d.buf[l.pos] == '\r' {
		l.pos++
	}
	if l.pos < len(d.buf) && d.buf[l.pos] == '\n' {
		l.pos++
	}
	start := l.pos
	length := int64(-1)
	if lv, ok := dict["Length"]; ok {
		v := lv
		if lv.kind == pdfKindRef {
			if rv, ok := d.objectDepth(lv.ref.num, depth+1); ok {
				v = rv
			}
		}
		if n, ok := pdfIntOf(v); ok {
			length = n
		}
	}
	if length >= 0 && length <= int64(len(d.buf)-start) {
		end := start + int(length)
		l.pos = end
		return d.buf[start:end], true
	}
	k := d.endstreamAt(start)
	if k < 0 {
		return nil, false
	}
	data := d.buf[start:k]
	for len(data) > 0 && (data[len(data)-1] == '\n' || data[len(data)-1] == '\r') {
		data = data[:len(data)-1]
	}
	l.pos = k
	return data, true
}

func (d *pdfDoc) endstreamAt(start int) int {
	const kw = "endstream"
	if !d.endstreamsSet {
		d.endstreamsSet = true
		for off := 0; ; {
			i := bytes.Index(d.buf[off:], []byte(kw))
			if i < 0 {
				break
			}
			d.endstreams = append(d.endstreams, off+i)
			off += i + len(kw)
		}
	}
	i := sort.SearchInts(d.endstreams, start)
	if i < len(d.endstreams) {
		return d.endstreams[i]
	}
	return -1
}

func (d *pdfDoc) objectDepth(num, depth int) (pdfValue, bool) {
	if depth > pdfMaxResolveDepth {
		return pdfNullValue(), false
	}
	if v, ok := d.cache[num]; ok {
		return v, true
	}
	d.objCount++
	if d.objCount > pdfMaxObjects {
		return pdfNullValue(), false
	}
	if off, ok := d.offsets[num]; ok {
		o, ok := d.parseIndirectAt(int(off), depth)
		if !ok {
			return pdfNullValue(), false
		}
		d.cache[num] = o.value
		return o.value, true
	}
	if c, ok := d.compressed[num]; ok {
		objs, ok := d.objStreamObjects(c.stream, depth+1)
		if !ok {
			return pdfNullValue(), false
		}
		if v, ok := objs[num]; ok {
			d.cache[num] = v
			return v, true
		}
	}
	return pdfNullValue(), false
}

func (d *pdfDoc) resolve(v pdfValue) pdfValue {
	for depth := 0; v.kind == pdfKindRef; depth++ {
		if depth > pdfMaxResolveDepth {
			return pdfNullValue()
		}
		nv, ok := d.objectDepth(v.ref.num, depth)
		if !ok {
			return pdfNullValue()
		}
		v = nv
	}
	return v
}

func (d *pdfDoc) objStreamObjects(streamNum, depth int) (map[int]pdfValue, bool) {
	if depth > pdfMaxResolveDepth {
		return nil, false
	}
	if m, ok := d.objStmCache[streamNum]; ok {
		return m, true
	}
	v, ok := d.objectDepth(streamNum, depth)
	if !ok || v.kind != pdfStream {
		return nil, false
	}
	if t, ok := pdfNameOf(v.dict["Type"]); ok && t != "ObjStm" {
		return nil, false
	}
	n, ok := pdfIntOf(d.resolve(v.dict["N"]))
	if !ok || n <= 0 || n > pdfMaxObjStm {
		return nil, false
	}
	first, ok := pdfIntOf(d.resolve(v.dict["First"]))
	if !ok || first < 0 {
		return nil, false
	}
	data, _, err := pdfDecodeStream(d.ctx, d, v.dict, v.raw, d.maxRaw)
	if err != nil {
		return nil, false
	}
	l := &pdfLexer{buf: data, budget: pdfMaxValues}
	nums := make([]int, n)
	offs := make([]int, n)
	for i := 0; i < int(n); i++ {
		a, ok1 := pdfReadIntWord(l)
		b, ok2 := pdfReadIntWord(l)
		if !ok1 || !ok2 || a < 0 || b < 0 {
			return nil, false
		}
		nums[i] = a
		offs[i] = b
	}
	objs := make(map[int]pdfValue, n)
	for i := 0; i < int(n); i++ {
		p := int(first) + offs[i]
		if p < 0 || p >= len(data) {
			continue
		}
		l2 := &pdfLexer{buf: data, pos: p, budget: pdfMaxValues}
		val, ok := pdfParseValue(l2, 0)
		if !ok {
			continue
		}
		objs[nums[i]] = val
		d.cache[nums[i]] = val
	}
	if ev, ok := v.dict["Extends"]; ok {
		if en, ok := pdfIntOf(d.resolve(ev)); ok && int(en) != streamNum {
			if ext, ok := d.objStreamObjects(int(en), depth+1); ok {
				for k, val := range ext {
					if _, exists := objs[k]; !exists {
						objs[k] = val
					}
				}
			}
		}
	}
	d.objStmCache[streamNum] = objs
	return objs, true
}

type pdfPage struct {
	resources pdfValue
	contents  []pdfValue
}

func (d *pdfDoc) collectPages() []pdfPage {
	rv, ok := d.trailer["Root"]
	if !ok {
		return nil
	}
	root := d.resolve(rv)
	if root.kind != pdfDict {
		return nil
	}
	pv, ok := root.dict["Pages"]
	if !ok {
		return nil
	}
	var out []pdfPage
	visited := map[int]bool{}
	var walk func(node, resources pdfValue, depth int)
	walk = func(node, resources pdfValue, depth int) {
		if depth > pdfMaxPageDepth || len(out) >= pdfMaxPages {
			return
		}
		if d.ctx.Err() != nil {
			return
		}
		node = d.resolve(node)
		if node.kind != pdfDict {
			return
		}
		if res, ok := node.dict["Resources"]; ok {
			resources = d.resolve(res)
		}
		typ, _ := pdfNameOf(node.dict["Type"])
		kids := d.resolve(node.dict["Kids"])
		if typ == "Pages" || (typ == "" && kids.kind == pdfArray) {
			if kids.kind != pdfArray {
				return
			}
			for _, kid := range kids.arr {
				if kid.kind == pdfKindRef {
					if visited[kid.ref.num] {
						continue
					}
					visited[kid.ref.num] = true
				}
				walk(kid, resources, depth+1)
			}
			return
		}
		pg := pdfPage{resources: resources}
		if cv, ok := node.dict["Contents"]; ok {
			pg.contents = d.contentRefs(cv)
		}
		out = append(out, pg)
	}
	walk(pv, pdfNullValue(), 0)
	return out
}

func (d *pdfDoc) contentRefs(v pdfValue) []pdfValue {
	v = d.resolve(v)
	switch v.kind {
	case pdfArray:
		return v.arr
	case pdfStream:
		return []pdfValue{v}
	}
	return nil
}
