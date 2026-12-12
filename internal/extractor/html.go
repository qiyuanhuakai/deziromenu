package extractor

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"strings"

	"golang.org/x/net/html"
)

const (
	htmlMetaPeekBytes   = 2048
	htmlMinTokenBufCap  = 1 << 20 // 1 MiB
	htmlMaxTokenBufCap  = DefaultMaxPlainTextBytes
)

var htmlExcludedContainers = map[string]bool{
	"script":   true,
	"style":    true,
	"noscript": true,
	"template": true,
	"svg":      true,
}

var htmlBlockElements = map[string]bool{
	"address": true, "article": true, "aside": true, "blockquote": true,
	"br": true, "caption": true, "dd": true, "div": true, "dl": true,
	"dt": true, "fieldset": true, "figcaption": true, "figure": true,
	"footer": true, "form": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "header": true, "hr": true,
	"li": true, "main": true, "nav": true, "ol": true, "p": true,
	"pre": true, "section": true, "table": true, "tbody": true,
	"td": true, "tfoot": true, "th": true, "thead": true, "tr": true,
	"ul": true, "title": true,
}

// ExtractHTMLBytes extracts readable text from HTML/HTM/XHTML using the streaming
// golang.org/x/net/html tokenizer (O(1) stack depth, zero script execution, zero network fetches).
// Strips <script>, <style>, <noscript>, <template>, <svg>, and markup tags, and decodes entities.
// Never fakes source line numbers (HasVerifiedLines is always false).
func ExtractHTMLBytes(ctx context.Context, raw []byte, totalBytes int64, rawTruncated bool, explicitEncoding string, maxTextBytes int64) (res *ExtractResult) {
	defer func() {
		if recover() != nil {
			res = &ExtractResult{
				Status:           StatusError,
				Reason:           "html extractor panic recovered",
				FormatID:         "html",
				ExtractorID:      ExtractorIDHTML,
				ExtractorVersion: ExtractorVerHTML,
				TotalBytes:       totalBytes,
			}
		}
	}()

	if err := ctx.Err(); err != nil {
		return &ExtractResult{
			Status:           StatusCancelled,
			Reason:           err.Error(),
			FormatID:         "html",
			ExtractorID:      ExtractorIDHTML,
			ExtractorVersion: ExtractorVerHTML,
			TotalBytes:       totalBytes,
		}
	}

	maxText := clampCap(maxTextBytes, DefaultMaxPlainTextBytes, HardMaxTextBytes)

	// Honor <meta charset=...> only when neither BOM nor explicit directory encoding is present.
	effEncoding := strings.TrimSpace(explicitEncoding)
	if effEncoding == "" {
		if _, bomLen := sniffBOM(raw); bomLen == 0 {
			if metaLabel, ok := sniffHTMLMetaCharset(raw); ok {
				if canonical, _, supported := lookupExplicitEncoding(metaLabel); supported && canonical != "" {
					effEncoding = canonical
				}
			}
		}
	}

	decoded, encUsed, st, reason := DecodeTextStrict(raw, effEncoding, rawTruncated)
	if st != StatusOK {
		return &ExtractResult{
			Status:           st,
			Reason:           reason,
			FormatID:         "html",
			ExtractorID:      ExtractorIDHTML,
			ExtractorVersion: ExtractorVerHTML,
			EncodingUsed:     encUsed,
			TotalBytes:       totalBytes,
		}
	}

	text, tokTruncated, err := extractReadableHTMLText(ctx, decoded, maxText)
	if err != nil {
		return &ExtractResult{
			Status:           StatusCancelled,
			Reason:           err.Error(),
			FormatID:         "html",
			ExtractorID:      ExtractorIDHTML,
			ExtractorVersion: ExtractorVerHTML,
			EncodingUsed:     encUsed,
			TotalBytes:       totalBytes,
		}
	}

	truncated := rawTruncated || tokTruncated
	if rawTruncated {
		reason = "html truncated at raw byte limit"
	} else if tokTruncated {
		reason = "html extracted text truncated at text byte limit"
	}

	finalStatus := StatusOK
	if truncated {
		finalStatus = StatusTruncated
	}
	return &ExtractResult{
		Text:             text,
		Status:           finalStatus,
		Reason:           reason,
		FormatID:         "html",
		ExtractorID:      ExtractorIDHTML,
		ExtractorVersion: ExtractorVerHTML,
		EncodingUsed:     encUsed,
		Truncated:        truncated,
		IndexedBytes:     int64(len(raw)),
		TotalBytes:       totalBytes,
		HasVerifiedLines: false,
	}
}

func sniffHTMLMetaCharset(raw []byte) (string, bool) {
	head := raw
	if len(head) > htmlMetaPeekBytes {
		head = head[:htmlMetaPeekBytes]
	}
	z := html.NewTokenizer(bytes.NewReader(head))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return "", false
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, hasAttr := z.TagName()
			if !bytes.EqualFold(tag, []byte("meta")) {
				continue
			}
			var cs, content string
			hasPragma := false
			for hasAttr {
				var key, val []byte
				key, val, hasAttr = z.TagAttr()
				switch {
				case bytes.EqualFold(key, []byte("charset")):
					if cs == "" {
						cs = strings.TrimSpace(string(val))
					}
				case bytes.EqualFold(key, []byte("http-equiv")):
					if strings.EqualFold(strings.TrimSpace(string(val)), "content-type") {
						hasPragma = true
					}
				case bytes.EqualFold(key, []byte("content")):
					if content == "" {
						content = string(val)
					}
				}
			}
			if cs != "" {
				return cs, true
			}
			if hasPragma && content != "" {
				if _, params, err := mime.ParseMediaType(content); err == nil {
					if label := strings.TrimSpace(params["charset"]); label != "" {
						return label, true
					}
				}
			}
		}
	}
}

func extractReadableHTMLText(ctx context.Context, decoded string, maxText int64) (string, bool, error) {
	z := html.NewTokenizer(strings.NewReader(decoded))
	tokCap := int(maxText)
	if tokCap < htmlMinTokenBufCap {
		tokCap = htmlMinTokenBufCap
	}
	if tokCap > int(htmlMaxTokenBufCap) {
		tokCap = int(htmlMaxTokenBufCap)
	}
	z.SetMaxBuf(tokCap)

	var out bytes.Buffer
	truncated := false
	excludedTag := ""
	excludedDepth := 0
	tokens := 0

	for {
		tokens++
		if tokens&0xFF == 0 {
			if err := ctx.Err(); err != nil {
				return "", false, err
			}
		}
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			if !errors.Is(z.Err(), io.EOF) {
				truncated = true
			}
			goto done
		case html.TextToken:
			if excludedDepth == 0 {
				appendCleanedHTMLText(&out, z.Text(), int(maxText))
			}
		case html.StartTagToken:
			nameBytes, _ := z.TagName()
			tag := strings.ToLower(string(nameBytes))
			if excludedDepth > 0 {
				if tag == excludedTag {
					excludedDepth++
				}
			} else if htmlExcludedContainers[tag] {
				excludedTag = tag
				excludedDepth = 1
			} else if htmlBlockElements[tag] {
				appendHTMLSeparator(&out, tag == "br" || tag == "p" || tag == "div" || tag == "li" || tag == "tr" || strings.HasPrefix(tag, "h"))
			}
		case html.EndTagToken:
			nameBytes, _ := z.TagName()
			tag := strings.ToLower(string(nameBytes))
			if excludedDepth > 0 {
				if tag == excludedTag {
					excludedDepth--
					if excludedDepth == 0 {
						excludedTag = ""
					}
				}
			} else if htmlBlockElements[tag] {
				appendHTMLSeparator(&out, tag == "p" || tag == "div" || tag == "li" || tag == "tr" || strings.HasPrefix(tag, "h"))
			}
		case html.SelfClosingTagToken:
			if excludedDepth == 0 {
				nameBytes, _ := z.TagName()
				tag := strings.ToLower(string(nameBytes))
				if htmlBlockElements[tag] {
					appendHTMLSeparator(&out, tag == "br" || tag == "hr")
				}
			}
		}
		if int64(out.Len()) >= maxText {
			truncated = true
			goto done
		}
	}

done:
	s := strings.TrimSpace(out.String())
	if int64(len(s)) > maxText {
		var cut bool
		s, cut = TruncateUTF8(s, int(maxText))
		truncated = truncated || cut
	}
	return s, truncated, nil
}

func appendCleanedHTMLText(out *bytes.Buffer, raw []byte, maxBytes int) {
	inSpace := out.Len() == 0 || endsWithHTMLSpace(out.Bytes())
	for _, b := range raw {
		if out.Len() >= maxBytes {
			return
		}
		if b == 0 {
			continue
		}
		if b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '\f' {
			if !inSpace && out.Len() > 0 {
				out.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		out.WriteByte(b)
		inSpace = false
	}
}

func appendHTMLSeparator(out *bytes.Buffer, newline bool) {
	if out.Len() == 0 {
		return
	}
	b := out.Bytes()
	last := b[len(b)-1]
	if newline {
		if last == ' ' {
			b[len(b)-1] = '\n'
			return
		}
		if last != '\n' {
			out.WriteByte('\n')
		}
		return
	}
	if last != ' ' && last != '\n' && last != '\t' {
		out.WriteByte(' ')
	}
}

func endsWithHTMLSpace(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	last := b[len(b)-1]
	return last == ' ' || last == '\n' || last == '\t'
}
