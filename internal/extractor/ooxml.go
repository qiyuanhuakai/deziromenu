package extractor

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
)

// ExtractOOXMLBytes extracts searchable XML text and verifiable section/sheet/slide metadata
// from DOCX/DOCM, XLSX/XLSM, and PPTX/PPTM containers (Spec TXT-002, TXT-003, AC-TXT-02, AC-TXT-03).
//
// Security & anti-abuse guarantees:
//   - Enforces format registry extension + ZIP magic-number validation (NEVER unpacks arbitrary ZIPs).
//   - NEVER executes macros (vbaProject.bin and binary macro parts are strictly ignored).
//   - Bounds ZIP entry count, per-entry decompressed bytes, total decompressed bytes, XML nesting depth,
//     output text bytes (truncated strictly on UTF-8 rune boundaries), and respects ctx cancellation.
//   - Never fakes source line numbers (HasVerifiedLines is always false).
func ExtractOOXMLBytes(ctx context.Context, ext string, raw []byte, totalBytes int64, maxTextBytes int64, caps ContainerCaps) (res *ExtractResult) {
	defer func() {
		if recover() != nil {
			res = &ExtractResult{
				Status:           StatusCorrupted,
				Reason:           "ooxml extractor panic recovered",
				FormatID:         "ooxml",
				ExtractorID:      ExtractorIDOOXML,
				ExtractorVersion: ExtractorVerOOXML,
				TotalBytes:       totalBytes,
			}
		}
	}()

	if err := ctx.Err(); err != nil {
		return &ExtractResult{
			Status:           StatusCancelled,
			Reason:           err.Error(),
			FormatID:         "ooxml",
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			TotalBytes:       totalBytes,
		}
	}

	ext = strings.ToLower(strings.TrimSpace(ext))
	kind := ooxmlKindForExt(ext)
	if kind == "" {
		return &ExtractResult{
			Status:           StatusFormatUnsupported,
			Reason:           fmt.Sprintf("extension %q is not a registered OOXML format", ext),
			FormatID:         "ooxml",
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			TotalBytes:       totalBytes,
		}
	}

	// Enforce ZIP magic-number validation before passing bytes to archive/zip.
	if !bytes.HasPrefix(raw, []byte("PK\x03\x04")) && !bytes.HasPrefix(raw, []byte("PK\x05\x06")) {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           "invalid OOXML container: missing ZIP magic bytes",
			FormatID:         "ooxml",
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			TotalBytes:       totalBytes,
		}
	}

	caps = caps.normalized()
	maxText := clampCap(maxTextBytes, DefaultMaxContainerTextBytes, HardMaxTextBytes)

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           "corrupted OOXML ZIP archive: " + err.Error(),
			FormatID:         "ooxml",
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			TotalBytes:       totalBytes,
		}
	}

	if len(zr.File) > caps.MaxZIPEntries {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           fmt.Sprintf("OOXML archive entry count %d exceeds limit %d", len(zr.File), caps.MaxZIPEntries),
			FormatID:         "ooxml",
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			TotalBytes:       totalBytes,
		}
	}

	// Index entries by normalized lowercase archive path, rejecting path traversal and binary macros.
	entryMap := make(map[string]*zip.File, len(zr.File))
	hasContentTypes := false
	hasExpectedRoot := false
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		norm := normalizeZipEntryName(f.Name)
		if norm == "" {
			continue
		}
		if norm == "[content_types].xml" {
			hasContentTypes = true
		}
		if strings.HasPrefix(norm, kind+"/") {
			hasExpectedRoot = true
		}
		if _, exists := entryMap[norm]; !exists {
			entryMap[norm] = f
		}
	}

	if !hasContentTypes && !hasExpectedRoot {
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           "ZIP archive does not contain valid OOXML structure",
			FormatID:         "ooxml",
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			TotalBytes:       totalBytes,
		}
	}

	budget := &ooxmlDecompBudget{
		maxEntry: caps.MaxEntryDecompBytes,
		maxTotal: caps.MaxTotalDecompBytes,
		maxDepth: caps.MaxXMLDepth,
		maxText:  maxText,
	}

	var out bytes.Buffer
	var sections []SectionSpan

	switch kind {
	case "word":
		err = extractDOCX(ctx, entryMap, budget, &out, &sections)
	case "xl":
		err = extractXLSX(ctx, entryMap, budget, &out, &sections)
	case "ppt":
		err = extractPPTX(ctx, entryMap, budget, &out, &sections)
	}

	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return &ExtractResult{
				Status:           StatusCancelled,
				Reason:           err.Error(),
				FormatID:         "ooxml",
				ExtractorID:      ExtractorIDOOXML,
				ExtractorVersion: ExtractorVerOOXML,
				TotalBytes:       totalBytes,
			}
		}
		if errors.Is(err, errXMLDepthExceeded) {
			return &ExtractResult{
				Status:           StatusCorrupted,
				Reason:           err.Error(),
				FormatID:         "ooxml",
				ExtractorID:      ExtractorIDOOXML,
				ExtractorVersion: ExtractorVerOOXML,
				TotalBytes:       totalBytes,
			}
		}
		return &ExtractResult{
			Status:           StatusCorrupted,
			Reason:           "failed to parse OOXML content: " + err.Error(),
			FormatID:         "ooxml",
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			TotalBytes:       totalBytes,
		}
	}

	text := out.String()
	truncated := budget.truncated
	reason := budget.reason
	if int64(len(text)) > maxText {
		var cut bool
		text, cut = TruncateUTF8(text, int(maxText))
		if cut {
			truncated = true
			if reason == "" {
				reason = "ooxml extracted text truncated at text byte limit"
			}
		}
	}
	sections = clampSections(sections, len(text))

	finalStatus := StatusOK
	if truncated {
		finalStatus = StatusTruncated
	}
	return &ExtractResult{
		Text:             text,
		Status:           finalStatus,
		Reason:           reason,
		FormatID:         "ooxml",
		ExtractorID:      ExtractorIDOOXML,
		ExtractorVersion: ExtractorVerOOXML,
		EncodingUsed:     "utf-8",
		Truncated:        truncated,
		IndexedBytes:     int64(len(raw)),
		TotalBytes:       totalBytes,
		HasVerifiedLines: false,
		Sections:         sections,
	}
}

var errXMLDepthExceeded = errors.New("XML nesting depth exceeds safety limit")

type ooxmlDecompBudget struct {
	maxEntry  int64
	maxTotal  int64
	usedTotal int64
	maxDepth  int
	maxText   int64
	truncated bool
	reason    string
}

func (b *ooxmlDecompBudget) remainingForEntry() int64 {
	rem := b.maxTotal - b.usedTotal
	if rem <= 0 {
		return 0
	}
	if rem > b.maxEntry {
		return b.maxEntry
	}
	return rem
}

type countingLimitReader struct {
	r       io.Reader
	limit   int64
	n       int64
	hitCap  bool
}

func (c *countingLimitReader) Read(p []byte) (int, error) {
	if c.n >= c.limit {
		// Probe 1 byte to distinguish exact fit from overflow (zip bomb).
		var probe [1]byte
		pn, _ := c.r.Read(probe[:])
		if pn > 0 {
			c.hitCap = true
		}
		return 0, io.EOF
	}
	rem := c.limit - c.n
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func ooxmlKindForExt(ext string) string {
	switch ext {
	case ".docx", ".docm":
		return "word"
	case ".xlsx", ".xlsm":
		return "xl"
	case ".pptx", ".pptm":
		return "ppt"
	default:
		return ""
	}
}

func normalizeZipEntryName(name string) string {
	n := strings.ReplaceAll(name, "\\", "/")
	n = strings.TrimPrefix(n, "/")
	cleaned := path.Clean(n)
	if cleaned == "." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return ""
	}
	return strings.ToLower(cleaned)
}

func openBoundedZipXML(f *zip.File, budget *ooxmlDecompBudget) (*countingLimitReader, io.Closer, error) {
	limit := budget.remainingForEntry()
	if limit <= 0 {
		budget.truncated = true
		budget.reason = "ooxml total decompressed byte limit reached"
		return nil, nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, nil, err
	}
	return &countingLimitReader{r: rc, limit: limit}, rc, nil
}

// --- DOCX / DOCM ---

type namedZipPart struct {
	name  string
	label string
	order int
	file  *zip.File
}

func extractDOCX(ctx context.Context, entries map[string]*zip.File, budget *ooxmlDecompBudget, out *bytes.Buffer, sections *[]SectionSpan) error {
	var parts []namedZipPart
	if f, ok := entries["word/document.xml"]; ok {
		parts = append(parts, namedZipPart{name: "word/document.xml", label: "Document", order: 0, file: f})
	}
	for name, f := range entries {
		switch {
		case strings.HasPrefix(name, "word/header") && strings.HasSuffix(name, ".xml"):
			num := extractTrailingInt(strings.TrimSuffix(strings.TrimPrefix(name, "word/header"), ".xml"))
			label := "Header"
			if num > 0 {
				label = fmt.Sprintf("Header %d", num)
			}
			parts = append(parts, namedZipPart{name: name, label: label, order: 1000 + num, file: f})
		case strings.HasPrefix(name, "word/footer") && strings.HasSuffix(name, ".xml"):
			num := extractTrailingInt(strings.TrimSuffix(strings.TrimPrefix(name, "word/footer"), ".xml"))
			label := "Footer"
			if num > 0 {
				label = fmt.Sprintf("Footer %d", num)
			}
			parts = append(parts, namedZipPart{name: name, label: label, order: 2000 + num, file: f})
		case name == "word/footnotes.xml":
			parts = append(parts, namedZipPart{name: name, label: "Footnotes", order: 3000, file: f})
		case name == "word/endnotes.xml":
			parts = append(parts, namedZipPart{name: name, label: "Endnotes", order: 3001, file: f})
		}
	}
	sort.Slice(parts, func(i, j int) bool {
		if parts[i].order != parts[j].order {
			return parts[i].order < parts[j].order
		}
		return parts[i].name < parts[j].name
	})

	for _, p := range parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if int64(out.Len()) >= budget.maxText {
			budget.truncated = true
			budget.reason = "ooxml extracted text truncated at text byte limit"
			break
		}
		if out.Len() > 0 && out.Bytes()[out.Len()-1] != '\n' {
			out.WriteByte('\n')
		}
		start := out.Len()
		if err := streamWordXML(ctx, p.file, budget, out); err != nil {
			return err
		}
		end := out.Len()
		if end > start {
			*sections = append(*sections, SectionSpan{
				Kind:      "section",
				Label:     p.label,
				StartByte: start,
				EndByte:   end,
			})
		}
	}
	return nil
}

func streamWordXML(ctx context.Context, f *zip.File, budget *ooxmlDecompBudget, out *bytes.Buffer) error {
	cr, closer, err := openBoundedZipXML(f, budget)
	if err != nil || cr == nil {
		return err
	}
	defer func() {
		_ = closer.Close()
		budget.usedTotal += cr.n
		if cr.hitCap {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml decompressed byte limit reached"
			}
		}
	}()

	d := newSafeXMLDecoder(cr)
	depth := 0
	tokens := 0
	inText := false

	for {
		tokens++
		if tokens&0xFF == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if int64(out.Len()) >= budget.maxText {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml extracted text truncated at text byte limit"
			}
			return nil
		}
		tok, err := d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return nil // Partial text already extracted from malformed/truncated tail
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth > budget.maxDepth {
				return fmt.Errorf("%w: depth %d > %d", errXMLDepthExceeded, depth, budget.maxDepth)
			}
			switch t.Name.Local {
			case "t", "delText", "instrText":
				inText = true
			case "tab":
				out.WriteByte('\t')
			case "br", "cr":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			if depth > 0 {
				depth--
			}
			switch t.Name.Local {
			case "t", "delText", "instrText":
				inText = false
			case "p", "tr":
				if out.Len() > 0 && out.Bytes()[out.Len()-1] != '\n' {
					out.WriteByte('\n')
				}
			case "tc":
				if out.Len() > 0 && out.Bytes()[out.Len()-1] != '\t' && out.Bytes()[out.Len()-1] != '\n' {
					out.WriteByte('\t')
				}
			}
		case xml.CharData:
			if inText && len(t) > 0 {
				writeBoundedBytes(out, t, int(budget.maxText))
			}
		}
	}
}

// --- XLSX / XLSM ---

type xlsxSheetInfo struct {
	name   string
	target string
	order  int
}

func extractXLSX(ctx context.Context, entries map[string]*zip.File, budget *ooxmlDecompBudget, out *bytes.Buffer, sections *[]SectionSpan) error {
	// 1. Parse sharedStrings.xml (bounded) so sheet cells resolve to readable strings.
	var sharedStrings []string
	if ssFile, ok := entries["xl/sharedstrings.xml"]; ok {
		var err error
		sharedStrings, err = parseXLSXSharedStrings(ctx, ssFile, budget)
		if err != nil {
			return err
		}
	}

	// 2. Discover verifiable sheet names from xl/workbook.xml + xl/_rels/workbook.xml.rels.
	sheets := resolveXLSXSheets(ctx, entries, budget)
	for _, sh := range sheets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if int64(out.Len()) >= budget.maxText {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml extracted text truncated at text byte limit"
			}
			break
		}
		f, ok := entries[sh.target]
		if !ok {
			continue
		}
		if out.Len() > 0 && out.Bytes()[out.Len()-1] != '\n' {
			out.WriteByte('\n')
		}
		start := out.Len()
		if err := streamXLSXSheet(ctx, f, sharedStrings, budget, out); err != nil {
			return err
		}
		end := out.Len()
		if end > start {
			*sections = append(*sections, SectionSpan{
				Kind:      "sheet",
				Label:     "Sheet: " + sh.name,
				StartByte: start,
				EndByte:   end,
			})
		}
	}
	return nil
}

func parseXLSXSharedStrings(ctx context.Context, f *zip.File, budget *ooxmlDecompBudget) ([]string, error) {
	cr, closer, err := openBoundedZipXML(f, budget)
	if err != nil || cr == nil {
		return nil, err
	}
	defer func() {
		_ = closer.Close()
		budget.usedTotal += cr.n
		if cr.hitCap {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml sharedStrings decompressed byte limit reached"
			}
		}
	}()

	d := newSafeXMLDecoder(cr)
	var stringsOut []string
	var cur strings.Builder
	depth := 0
	inSI := false
	inT := false
	tokens := 0
	var totalBytes int64

	for {
		tokens++
		if tokens&0xFF == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		tok, err := d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return stringsOut, nil
			}
			return stringsOut, nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth > budget.maxDepth {
				return nil, fmt.Errorf("%w: depth %d > %d", errXMLDepthExceeded, depth, budget.maxDepth)
			}
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "t":
				if inSI {
					inT = true
				}
			}
		case xml.EndElement:
			if depth > 0 {
				depth--
			}
			switch t.Name.Local {
			case "t":
				inT = false
			case "si":
				if inSI {
					s := cur.String()
					totalBytes += int64(len(s))
					if totalBytes > budget.maxText*2 {
						budget.truncated = true
						return stringsOut, nil
					}
					stringsOut = append(stringsOut, s)
					inSI = false
				}
			}
		case xml.CharData:
			if inSI && inT {
				cur.Write(t)
			}
		}
	}
}

func resolveXLSXSheets(ctx context.Context, entries map[string]*zip.File, budget *ooxmlDecompBudget) []xlsxSheetInfo {
	rels := make(map[string]string)
	if relFile, ok := entries["xl/_rels/workbook.xml.rels"]; ok {
		if cr, closer, err := openBoundedZipXML(relFile, budget); err == nil && cr != nil {
			d := newSafeXMLDecoder(cr)
			for {
				tok, err := d.Token()
				if err != nil {
					break
				}
				if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
					var id, target string
					for _, a := range se.Attr {
						switch a.Name.Local {
						case "Id":
							id = a.Value
						case "Target":
							target = a.Value
						}
					}
					if id != "" && target != "" {
						norm := normalizeZipEntryName(path.Join("xl", strings.TrimPrefix(target, "/")))
						if strings.HasPrefix(strings.ToLower(strings.TrimPrefix(target, "/")), "xl/") {
							norm = normalizeZipEntryName(target)
						}
						rels[id] = norm
					}
				}
			}
			_ = closer.Close()
			budget.usedTotal += cr.n
		}
	}

	var sheets []xlsxSheetInfo
	if wbFile, ok := entries["xl/workbook.xml"]; ok {
		if cr, closer, err := openBoundedZipXML(wbFile, budget); err == nil && cr != nil {
			d := newSafeXMLDecoder(cr)
			order := 0
			for {
				if ctx.Err() != nil {
					break
				}
				tok, err := d.Token()
				if err != nil {
					break
				}
				if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sheet" {
					var name, rid string
					for _, a := range se.Attr {
						switch a.Name.Local {
						case "name":
							name = a.Value
						case "id":
							rid = a.Value
						}
					}
					order++
					target := rels[rid]
					if target == "" {
						target = fmt.Sprintf("xl/worksheets/sheet%d.xml", order)
					}
					if name == "" {
						name = fmt.Sprintf("Sheet%d", order)
					}
					sheets = append(sheets, xlsxSheetInfo{name: name, target: target, order: order})
				}
			}
			_ = closer.Close()
			budget.usedTotal += cr.n
		}
	}

	if len(sheets) > 0 {
		return sheets
	}

	// Fallback: enumerate xl/worksheets/sheet*.xml in numeric order.
	for name := range entries {
		if strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml") {
			base := strings.TrimSuffix(strings.TrimPrefix(name, "xl/worksheets/"), ".xml")
			num := extractTrailingInt(base)
			label := base
			if num > 0 {
				label = fmt.Sprintf("Sheet%d", num)
			}
			sheets = append(sheets, xlsxSheetInfo{name: label, target: name, order: num})
		}
	}
	sort.Slice(sheets, func(i, j int) bool {
		if sheets[i].order != sheets[j].order {
			return sheets[i].order < sheets[j].order
		}
		return sheets[i].target < sheets[j].target
	})
	return sheets
}

func streamXLSXSheet(ctx context.Context, f *zip.File, sharedStrings []string, budget *ooxmlDecompBudget, out *bytes.Buffer) error {
	cr, closer, err := openBoundedZipXML(f, budget)
	if err != nil || cr == nil {
		return err
	}
	defer func() {
		_ = closer.Close()
		budget.usedTotal += cr.n
		if cr.hitCap {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml worksheet decompressed byte limit reached"
			}
		}
	}()

	d := newSafeXMLDecoder(cr)
	depth := 0
	tokens := 0
	cellType := ""
	inV := false
	inInlineT := false
	rowHasData := false
	var valBuf strings.Builder

	for {
		tokens++
		if tokens&0xFF == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if int64(out.Len()) >= budget.maxText {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml extracted text truncated at text byte limit"
			}
			return nil
		}
		tok, err := d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth > budget.maxDepth {
				return fmt.Errorf("%w: depth %d > %d", errXMLDepthExceeded, depth, budget.maxDepth)
			}
			switch t.Name.Local {
			case "row":
				rowHasData = false
			case "c":
				cellType = ""
				for _, a := range t.Attr {
					if a.Name.Local == "t" {
						cellType = a.Value
						break
					}
				}
			case "v":
				inV = true
				valBuf.Reset()
			case "t":
				if cellType == "inlineStr" {
					inInlineT = true
					valBuf.Reset()
				}
			}
		case xml.EndElement:
			if depth > 0 {
				depth--
			}
			switch t.Name.Local {
			case "v":
				if inV {
					rawVal := strings.TrimSpace(valBuf.String())
					var cellText string
					if cellType == "s" {
						if idx, err := strconv.Atoi(rawVal); err == nil && idx >= 0 && idx < len(sharedStrings) {
							cellText = sharedStrings[idx]
						}
					} else {
						cellText = rawVal
					}
					if cellText != "" {
						if rowHasData {
							out.WriteByte('\t')
						}
						writeBoundedBytes(out, []byte(cellText), int(budget.maxText))
						rowHasData = true
					}
					inV = false
				}
			case "t":
				if inInlineT {
					cellText := valBuf.String()
					if cellText != "" {
						if rowHasData {
							out.WriteByte('\t')
						}
						writeBoundedBytes(out, []byte(cellText), int(budget.maxText))
						rowHasData = true
					}
					inInlineT = false
				}
			case "row":
				if rowHasData && out.Len() > 0 && out.Bytes()[out.Len()-1] != '\n' {
					out.WriteByte('\n')
				}
			}
		case xml.CharData:
			if inV || inInlineT {
				valBuf.Write(t)
			}
		}
	}
}

// --- PPTX / PPTM ---

func extractPPTX(ctx context.Context, entries map[string]*zip.File, budget *ooxmlDecompBudget, out *bytes.Buffer, sections *[]SectionSpan) error {
	var parts []namedZipPart
	for name, f := range entries {
		switch {
		case strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml"):
			num := extractTrailingInt(strings.TrimSuffix(strings.TrimPrefix(name, "ppt/slides/slide"), ".xml"))
			label := "Slide"
			if num > 0 {
				label = fmt.Sprintf("Slide %d", num)
			}
			parts = append(parts, namedZipPart{name: name, label: label, order: num * 2, file: f})
		case strings.HasPrefix(name, "ppt/notesslides/notesslide") && strings.HasSuffix(name, ".xml"):
			num := extractTrailingInt(strings.TrimSuffix(strings.TrimPrefix(name, "ppt/notesslides/notesslide"), ".xml"))
			label := "Slide Notes"
			if num > 0 {
				label = fmt.Sprintf("Slide %d Notes", num)
			}
			parts = append(parts, namedZipPart{name: name, label: label, order: num*2 + 1, file: f})
		}
	}
	sort.Slice(parts, func(i, j int) bool {
		if parts[i].order != parts[j].order {
			return parts[i].order < parts[j].order
		}
		return parts[i].name < parts[j].name
	})

	for _, p := range parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		if int64(out.Len()) >= budget.maxText {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml extracted text truncated at text byte limit"
			}
			break
		}
		if out.Len() > 0 && out.Bytes()[out.Len()-1] != '\n' {
			out.WriteByte('\n')
		}
		start := out.Len()
		if err := streamDrawingMLXML(ctx, p.file, budget, out); err != nil {
			return err
		}
		end := out.Len()
		if end > start {
			*sections = append(*sections, SectionSpan{
				Kind:      "slide",
				Label:     p.label,
				StartByte: start,
				EndByte:   end,
			})
		}
	}
	return nil
}

func streamDrawingMLXML(ctx context.Context, f *zip.File, budget *ooxmlDecompBudget, out *bytes.Buffer) error {
	cr, closer, err := openBoundedZipXML(f, budget)
	if err != nil || cr == nil {
		return err
	}
	defer func() {
		_ = closer.Close()
		budget.usedTotal += cr.n
		if cr.hitCap {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml slide decompressed byte limit reached"
			}
		}
	}()

	d := newSafeXMLDecoder(cr)
	depth := 0
	tokens := 0
	inText := false

	for {
		tokens++
		if tokens&0xFF == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if int64(out.Len()) >= budget.maxText {
			budget.truncated = true
			if budget.reason == "" {
				budget.reason = "ooxml extracted text truncated at text byte limit"
			}
			return nil
		}
		tok, err := d.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth > budget.maxDepth {
				return fmt.Errorf("%w: depth %d > %d", errXMLDepthExceeded, depth, budget.maxDepth)
			}
			switch t.Name.Local {
			case "t":
				inText = true
			case "br":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			if depth > 0 {
				depth--
			}
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if out.Len() > 0 && out.Bytes()[out.Len()-1] != '\n' {
					out.WriteByte('\n')
				}
			}
		case xml.CharData:
			if inText && len(t) > 0 {
				writeBoundedBytes(out, t, int(budget.maxText))
			}
		}
	}
}

func newSafeXMLDecoder(r io.Reader) *xml.Decoder {
	d := xml.NewDecoder(r)
	d.Strict = false
	d.Entity = xml.HTMLEntity
	// Refuse external/unknown charsets cleanly.
	d.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		if strings.EqualFold(charset, "utf-8") || strings.EqualFold(charset, "utf8") {
			return input, nil
		}
		return nil, fmt.Errorf("ooxml: unsupported xml charset %q", charset)
	}
	return d
}

func writeBoundedBytes(out *bytes.Buffer, b []byte, maxBytes int) {
	rem := maxBytes - out.Len()
	if rem <= 0 {
		return
	}
	if len(b) > rem {
		b = b[:rem]
	}
	out.Write(b)
}

func extractTrailingInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func clampSections(sections []SectionSpan, maxLen int) []SectionSpan {
	if len(sections) == 0 {
		return nil
	}
	out := make([]SectionSpan, 0, len(sections))
	for _, s := range sections {
		if s.StartByte >= maxLen {
			break
		}
		if s.EndByte > maxLen {
			s.EndByte = maxLen
		}
		if s.EndByte > s.StartByte {
			out = append(out, s)
		}
	}
	return out
}
