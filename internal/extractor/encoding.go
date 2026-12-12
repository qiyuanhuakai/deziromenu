package extractor

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

// SupportedEncodings lists all directory-configurable encodings supported by the extractor (Spec TXT-002).
func SupportedEncodings() []string {
	return []string{
		"utf-8",
		"utf-16le",
		"utf-16be",
		"gb18030",
		"gbk",
		"big5",
		"shift-jis",
		"euc-jp",
		"euc-kr",
		"windows-1252",
		"iso-8859-1",
		"windows-1251",
		"windows-1250",
		"iso-8859-2",
	}
}

// lookupExplicitEncoding resolves a user/directory-configured encoding label.
func lookupExplicitEncoding(label string) (canonical string, enc encoding.Encoding, ok bool) {
	norm := strings.ToLower(strings.TrimSpace(label))
	norm = strings.ReplaceAll(norm, "_", "-")
	switch norm {
	case "", "auto":
		return "", nil, true
	case "utf-8", "utf8":
		return "utf-8", nil, true
	case "utf-16le", "utf16le":
		return "utf-16le", nil, true
	case "utf-16be", "utf16be":
		return "utf-16be", nil, true
	case "gb18030":
		return "gb18030", simplifiedchinese.GB18030, true
	case "gbk", "gb2312", "cp936":
		return "gbk", simplifiedchinese.GBK, true
	case "big5":
		return "big5", traditionalchinese.Big5, true
	case "shift-jis", "shiftjis", "sjis", "cp932", "ms932":
		return "shift-jis", japanese.ShiftJIS, true
	case "euc-jp", "eucjp":
		return "euc-jp", japanese.EUCJP, true
	case "euc-kr", "euckr", "cp949":
		return "euc-kr", korean.EUCKR, true
	case "windows-1252", "cp1252", "win1252":
		return "windows-1252", charmap.Windows1252, true
	case "iso-8859-1", "latin1", "latin-1":
		return "iso-8859-1", charmap.ISO8859_1, true
	case "windows-1251", "cp1251":
		return "windows-1251", charmap.Windows1251, true
	case "windows-1250", "cp1250":
		return "windows-1250", charmap.Windows1250, true
	case "iso-8859-2", "latin2", "latin-2":
		return "iso-8859-2", charmap.ISO8859_2, true
	default:
		return "", nil, false
	}
}

func sniffBOM(b []byte) (name string, bomLen int) {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		return "utf-8-bom", 3
	case len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE:
		return "utf-16le-bom", 2
	case len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		return "utf-16be-bom", 2
	default:
		return "", 0
	}
}

// DecodeTextStrict decodes raw bytes into valid UTF-8 strictly following Spec TXT-002 / TXT-003 / AC-TXT-01:
//   - BOM UTF-8, BOM UTF-16 LE/BE are always decoded accurately.
//   - Explicit directory-configured encodings (GB18030, GBK, Shift-JIS, Windows-1252, etc.) are honored.
//   - Unknown non-UTF-8 bytes are NEVER silently corrupted or guessed — returns StatusEncodingUnsupported.
//   - If rawTruncated is true (file cut at MaxRawBytes), an incomplete trailing multibyte sequence at the
//     exact cut boundary is trimmed cleanly rather than failing decoding.
func DecodeTextStrict(raw []byte, explicitEncoding string, rawTruncated bool) (text string, usedEncoding string, status Status, reason string) {
	if len(raw) == 0 {
		return "", "utf-8", StatusOK, ""
	}

	// 1. BOM always wins when present.
	if bomEnc, bomLen := sniffBOM(raw); bomLen > 0 {
		body := raw[bomLen:]
		switch bomEnc {
		case "utf-8-bom":
			if rawTruncated {
				body = trimIncompleteTrailingUTF8(body)
			}
			if !utf8.Valid(body) {
				return "", bomEnc, StatusEncodingUnsupported, "invalid UTF-8 bytes after UTF-8 BOM"
			}
			return string(body), bomEnc, StatusOK, ""
		case "utf-16le-bom":
			if !rawTruncated && len(body)%2 != 0 {
				return "", bomEnc, StatusEncodingUnsupported, "odd byte count in UTF-16LE stream"
			}
			return decodeUTF16(body, true), bomEnc, StatusOK, ""
		case "utf-16be-bom":
			if !rawTruncated && len(body)%2 != 0 {
				return "", bomEnc, StatusEncodingUnsupported, "odd byte count in UTF-16BE stream"
			}
			return decodeUTF16(body, false), bomEnc, StatusOK, ""
		}
	}

	// 2. Explicit directory-configured encoding.
	if strings.TrimSpace(explicitEncoding) != "" {
		canonical, enc, ok := lookupExplicitEncoding(explicitEncoding)
		if !ok {
			return "", explicitEncoding, StatusEncodingUnsupported, fmt.Sprintf("unsupported configured encoding %q", explicitEncoding)
		}
		switch canonical {
		case "", "utf-8":
			body := raw
			if rawTruncated {
				body = trimIncompleteTrailingUTF8(body)
			}
			if !utf8.Valid(body) {
				return "", "utf-8", StatusEncodingUnsupported, "invalid UTF-8 bytes"
			}
			return string(body), "utf-8", StatusOK, ""
		case "utf-16le":
			if !rawTruncated && len(raw)%2 != 0 {
				return "", canonical, StatusEncodingUnsupported, "odd byte count in UTF-16LE stream"
			}
			return decodeUTF16(raw, true), canonical, StatusOK, ""
		case "utf-16be":
			if !rawTruncated && len(raw)%2 != 0 {
				return "", canonical, StatusEncodingUnsupported, "odd byte count in UTF-16BE stream"
			}
			return decodeUTF16(raw, false), canonical, StatusOK, ""
		default:
			if enc != nil {
				out, ok := decodeWithXText(enc, raw, rawTruncated)
				if !ok {
					return "", canonical, StatusEncodingUnsupported, fmt.Sprintf("invalid byte sequence for configured encoding %s", canonical)
				}
				return out, canonical, StatusOK, ""
			}
		}
	}

	// 3. Default (no BOM, no explicit encoding): strict UTF-8 only!
	// Never silently corrupt unknown non-UTF-8 bytes.
	if looksBinary(raw) {
		return "", "", StatusFormatUnsupported, "binary file (NUL bytes detected)"
	}
	body := raw
	if rawTruncated {
		body = trimIncompleteTrailingUTF8(body)
	}
	if !utf8.Valid(body) {
		return "", "", StatusEncodingUnsupported, "non-UTF-8 file without BOM or configured directory encoding"
	}
	return string(body), "utf-8", StatusOK, ""
}

func decodeUTF16(body []byte, littleEndian bool) string {
	if len(body)%2 != 0 {
		body = body[:len(body)-1]
	}
	units := make([]uint16, len(body)/2)
	if littleEndian {
		for i := range units {
			units[i] = uint16(body[2*i]) | uint16(body[2*i+1])<<8
		}
	} else {
		for i := range units {
			units[i] = uint16(body[2*i])<<8 | uint16(body[2*i+1])
		}
	}
	// Strip a trailing lone high surrogate if cut mid-surrogate-pair.
	if len(units) > 0 && units[len(units)-1] >= 0xD800 && units[len(units)-1] <= 0xDBFF {
		units = units[:len(units)-1]
	}
	return string(utf16.Decode(units))
}

func decodeWithXText(enc encoding.Encoding, raw []byte, rawTruncated bool) (string, bool) {
	// If truncated at raw cap, a multibyte sequence (up to 4 bytes in GB18030) may be cut at the very end.
	maxTrim := 0
	if rawTruncated {
		maxTrim = 3
	}
	for trim := 0; trim <= maxTrim && trim <= len(raw); trim++ {
		candidate := raw[:len(raw)-trim]
		dec := enc.NewDecoder()
		out, _, err := transform.Bytes(dec, candidate)
		if err != nil {
			continue
		}
		// Reject streams where the decoder substituted U+FFFD for invalid input bytes.
		if bytes.Contains(out, []byte("\uFFFD")) {
			continue
		}
		if !utf8.Valid(out) {
			continue
		}
		return string(out), true
	}
	return "", false
}

// trimIncompleteTrailingUTF8 trims 1..3 trailing bytes ONLY if they form an incomplete valid
// UTF-8 multibyte lead+continuation sequence cut at the raw byte cap.
func trimIncompleteTrailingUTF8(b []byte) []byte {
	n := len(b)
	if n == 0 {
		return b
	}
	// Look back at most 3 bytes for a UTF-8 lead byte.
	for back := 1; back <= 3 && back <= n; back++ {
		lead := b[n-back]
		if lead < 0x80 {
			// ASCII byte ends any prior sequence.
			return b
		}
		if lead&0xC0 == 0x80 {
			// Continuation byte; keep looking back.
			continue
		}
		// Found a lead byte at n-back. Check expected length.
		var need int
		switch {
		case lead >= 0xC2 && lead <= 0xDF:
			need = 2
		case lead >= 0xE0 && lead <= 0xEF:
			need = 3
		case lead >= 0xF0 && lead <= 0xF4:
			need = 4
		default:
			// Invalid lead byte, do not mask it.
			return b
		}
		if back < need {
			// Verify all bytes after lead are valid continuation bytes.
			for j := n - back + 1; j < n; j++ {
				if b[j]&0xC0 != 0x80 {
					return b
				}
			}
			return b[:n-back]
		}
		return b
	}
	return b
}

// TruncateUTF8 cuts s to at most maxBytes bytes without splitting a UTF-8 rune.
func TruncateUTF8(s string, maxBytes int) (string, bool) {
	if maxBytes < 0 {
		maxBytes = 0
	}
	if len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}
