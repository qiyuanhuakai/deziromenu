package query

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Completion replaces the final token from Start (rune index). A directory
// suggestion is completed with a native path selected by the user.
type Completion struct {
	Field       string
	Start       int
	Text        string
	SelectValue bool
}

var examples = []struct {
	field  string
	values []string
}{
	{"ext", []string{"pdf", "docx", "xlsx", "png", "jpg", "md", "txt", "go", "zip", "pptx", "svg", "json", "mp4", "webp", "exe", "py"}},
	{"type", []string{"document", "code", "image", "archive", "audio", "video"}},
	{"kind", []string{"file", "folder"}},
	{"size", []string{">10MiB", "<1MiB", "1MiB..100MiB", ">=1GiB"}},
	{"modified", []string{"today", "7d", "30d", "yesterday", "24h"}},
	{"in", []string{""}},
}

// Suggestions share the parser's quoting and token boundaries. A partial
// name offers examples; a complete field narrows the options by value.
func Suggestions(raw string, showAll bool) []Completion {
	if strings.HasPrefix(strings.TrimSpace(raw), ">") || len(raw) > 8192 {
		return nil
	}
	last, _ := utf8.DecodeLastRuneInString(raw)
	if !showAll && (raw == "" || unicode.IsSpace(last)) {
		return nil
	}
	tokens, err := lex(raw)
	if err != nil {
		return nil
	}
	var prefix, value string
	var colon bool
	start := utf8.RuneCountInString(raw)
	if !showAll {
		if len(tokens) == 0 {
			return nil
		}
		t := tokens[len(tokens)-1]
		if t.quoted || strings.ContainsAny(t.text, `/\ "`) {
			return nil
		}
		start = t.offset
		prefix, value, colon = strings.Cut(strings.ToLower(t.text), ":")
		if len(prefix) < 2 || prefix == "in" && !colon {
			return nil
		}
	}
	var out []Completion
	for _, ex := range examples {
		if !strings.HasPrefix(ex.field, prefix) || colon && ex.field != prefix {
			continue
		}
		base, partial := ex.field+":", value
		if ex.field == "ext" || ex.field == "type" || ex.field == "kind" {
			if i := strings.LastIndexByte(value, ','); i >= 0 {
				base += value[:i+1]
				partial = value[i+1:]
			}
			if ex.field == "ext" {
				partial = strings.TrimPrefix(partial, ".")
			}
		}
		for _, v := range ex.values {
			if !strings.HasPrefix(v, partial) || partial != "" && partial == v {
				continue
			}
			text := base + v
			if showAll && raw != "" && !unicode.IsSpace(last) {
				text = " " + text
			}
			out = append(out, Completion{Field: ex.field, Start: start, Text: text, SelectValue: !colon})
			if showAll || len(out) >= 6 {
				break
			}
		}
	}
	return out
}
