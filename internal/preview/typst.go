package preview

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

// Translate the document subset of Typst to the same inert markup as
// Markdown. This is deliberately not a Typst interpreter. Code, imports,
// file reads, plugins and network requests have no execution path.
func typesetMarkup(source string) string {
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	var out strings.Builder
	constants := map[string]string{}
	code := false
	for len(source) > 0 && out.Len() < worker.PreviewTextLimit {
		line, rest, _ := strings.Cut(source, "\n")
		source = rest
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			code = !code
			out.WriteString(line + "\n")
			continue
		}
		if code || len(trim) > 8192 {
			out.WriteString(line + "\n")
			continue
		}
		if trim == "" {
			out.WriteByte('\n')
			continue
		}
		switch {
		case strings.HasPrefix(trim, "//"):
			continue
		case strings.HasPrefix(trim, "#let "):
			key, value, ok := strings.Cut(strings.TrimSpace(trim[5:]), "=")
			key, value = strings.TrimSpace(key), strings.TrimSpace(value)
			if ok && len(constants) < 64 && len(value) <= 256 && key != "" && key == typName(key) {
				if v, err := strconv.Unquote(value); err == nil && utf8.ValidString(v) {
					constants[key] = v
					continue
				}
				if _, err := strconv.ParseFloat(value, 64); err == nil {
					constants[key] = value
					continue
				}
			}
		case strings.HasPrefix(trim, "#set "):
			// Page dimensions and font directives are not portable UI styling.
			if strings.HasSuffix(trim, ")") {
				continue
			}
		case trim == "#pagebreak()" || trim == "#line(length: 100%)":
			out.WriteString("\n---\n\n")
			continue
		case strings.HasPrefix(trim, "#table("):
			// Limit physical lines as well as bytes. A malformed table may
			// be followed by a document consisting mostly of blank lines.
			var joined strings.Builder
			joined.WriteString(trim)
			for lines := 1; lines < 512 && len(source) > 0 && !strings.HasSuffix(joined.String(), ")"); lines++ {
				more, tail, _ := strings.Cut(source, "\n")
				if len(more)+joined.Len()+1 > 8192 {
					break
				}
				source = tail
				joined.WriteByte(' ')
				joined.WriteString(strings.TrimSpace(more))
			}
			trim = joined.String()
			if table := typTable(trim, constants); table != "" {
				out.WriteString(table)
				continue
			}
		}
		heading := len(trim) - len(strings.TrimLeft(trim, "="))
		switch {
		case heading > 0 && heading <= 6 && len(trim) > heading && trim[heading] == ' ':
			trim = strings.Repeat("#", heading) + trim[heading:]
			// Heading markers are Markdown, not Typst functions.
			out.WriteString(trim[:heading] + " " + typInline(strings.TrimSpace(trim[heading:]), constants, 0) + "\n")
			continue
		case strings.HasPrefix(trim, "+ "):
			trim = "1. " + trim[2:]
		case strings.HasPrefix(trim, "- "):
			trim = line
		case strings.HasPrefix(trim, "$ ") && strings.HasSuffix(trim, " $") && len(trim) > 3:
			out.WriteString("\n$$\n" + typMath(trim[2:len(trim)-2], 0) + "\n$$\n\n")
			continue
		}
		out.WriteString(typInline(trim, constants, 0) + "\n")
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func typName(s string) string {
	n := 0
	for _, r := range s {
		if !(unicode.IsLetter(r) || r == '_' || n > 0 && (unicode.IsDigit(r) || r == '-')) {
			break
		}
		n += utf8.RuneLen(r)
	}
	return s[:n]
}

// A group is never expanded as code. Bound nesting and scans of unbalanced
// input. This is also used to skip literal commas in tables and equations.
func typGroup(s string) (value, rest string, ok bool) {
	if len(s) < 2 || s[0] != '(' && s[0] != '[' {
		return "", s, false
	}
	var stack [24]byte
	depth := 0
	quoted := false
	for i := 0; i < len(s) && i <= 8192; i++ {
		ch := s[i]
		if ch == '\\' {
			i++
			continue
		}
		if ch == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		switch ch {
		case '(', '[':
			if depth == len(stack) {
				return "", s, false
			}
			stack[depth] = ch
			depth++
		case ')', ']':
			depth--
			if depth < 0 || ch == ')' && stack[depth] != '(' || ch == ']' && stack[depth] != '[' {
				return "", s, false
			}
			if depth == 0 {
				return s[1:i], s[i+1:], true
			}
		}
	}
	return "", s, false
}

func typArgs(s string) []string {
	var args []string
	from := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '(' || s[i] == '[' {
			_, rest, ok := typGroup(s[i:])
			if !ok {
				return nil
			}
			i = len(s) - len(rest) - 1
		} else if s[i] == ',' {
			args = append(args, strings.TrimSpace(s[from:i]))
			from = i + 1
			if len(args) > 256 {
				return nil
			}
		}
	}
	if value := strings.TrimSpace(s[from:]); value != "" {
		args = append(args, value)
	}
	return args
}

func typTable(s string, constants map[string]string) string {
	body, rest, ok := typGroup(strings.TrimPrefix(s, "#table"))
	if !ok || rest != "" {
		return ""
	}
	cols := 0
	var cells []string
	for _, arg := range typArgs(body) {
		if v, ok := strings.CutPrefix(arg, "columns:"); ok {
			v = strings.TrimSpace(v)
			cols, _ = strconv.Atoi(v)
			if widths, _, ok := typGroup(v); ok {
				cols = len(typArgs(widths))
			}
		} else if strings.HasPrefix(arg, "[") {
			v, tail, ok := typGroup(arg)
			if !ok || tail != "" {
				return ""
			}
			cells = append(cells, strings.ReplaceAll(typInline(v, constants, 0), "|", `\|`))
		}
	}
	if cols < 1 || cols > 12 || len(cells) < cols {
		return ""
	}
	var b strings.Builder
	b.WriteByte('\n')
	for i := 0; i < len(cells); i += cols {
		b.WriteString("| " + strings.Join(cells[i:min(i+cols, len(cells))], " | ") + " |\n")
		if i == 0 {
			b.WriteString("|" + strings.Repeat(" --- |", cols) + "\n")
		}
	}
	b.WriteByte('\n')
	return b.String()
}

func typInline(s string, constants map[string]string, depth int) string {
	if depth >= 8 {
		return s
	}
	var out strings.Builder
	for len(s) > 0 && out.Len() < worker.PreviewTextLimit {
		switch ch := s[0]; ch {
		case '\\':
			if len(s) > 1 {
				_, n := utf8.DecodeRuneInString(s[1:])
				out.WriteString(s[:1+n])
				s = s[1+n:]
				continue
			}
		case '`', '*', '_', '$':
			if i := strings.IndexByte(s[1:], ch); i >= 1 {
				body := s[1 : 1+i]
				switch ch {
				case '`':
					out.WriteString("`" + body + "`")
				case '*':
					out.WriteString("**" + typInline(body, constants, depth+1) + "**")
				case '_':
					out.WriteString("_" + typInline(body, constants, depth+1) + "_")
				case '$':
					out.WriteString("$" + typMath(body, 0) + "$")
				}
				s = s[i+2:]
				continue
			}
		case '#':
			name := typName(s[1:])
			if name == "" {
				break
			}
			after := s[1+len(name):]
			if value, ok := constants[name]; ok {
				out.WriteString(value)
				s = after
				continue
			}
			args := ""
			tail := after
			if strings.HasPrefix(after, "(") {
				var ok bool
				args, tail, ok = typGroup(after)
				if !ok {
					break
				}
			}
			if strings.HasPrefix(tail, "[") {
				value, rest, ok := typGroup(tail)
				if !ok {
					break
				}
				value = typInline(value, constants, depth+1)
				switch name {
				case "strong":
					value = "**" + value + "**"
				case "emph":
					value = "_" + value + "_"
				case "title", "heading":
					value = "# " + value
				case "quote":
					value = "> " + value
				case "strike":
					value = "~~" + value + "~~"
				case "link":
					if url, e := strconv.Unquote(args); e == nil && utf8.ValidString(url) && (strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) {
						value = "[" + value + "](" + url + ")"
					}
				case "text", "block", "box", "align", "rect", "underline", "highlight", "pad", "center":
					if strings.Contains(args, "bold") {
						value = "**" + value + "**"
					}
				default:
					value = "`#" + name + "` " + value
				}
				out.WriteString(value)
				s = rest
				continue
			}
			if name == "linebreak" || name == "parbreak" {
				out.WriteString("\n\n")
			} else {
				out.WriteString("`" + strings.ReplaceAll(s[:len(s)-len(tail)], "`", "'") + "`")
			}
			s = tail
			continue
		}
		_, n := utf8.DecodeRuneInString(s)
		out.WriteString(s[:n])
		s = s[n:]
	}
	return out.String()
}

var mathSymbol = regexp.MustCompile(`\b(alpha|beta|gamma|delta|epsilon|theta|phi|lambda|mu|sigma|pi|omega|tau|rho|Gamma|Delta|Sigma|Omega|infinity|sum|product|integral|sin|cos|tan|lim|log|ln|exp|dot|times|plus\.minus|arrow\.r|in|oo)\b`)
var mathSimpleRatio = regexp.MustCompile(`\b([0-9]+|[a-zA-Z])/([0-9]+|[a-zA-Z])\b`)
var mathAliases = map[string]string{"infinity": "infty", "oo": "infty", "product": "prod", "integral": "int", "plus.minus": "pm", "arrow.r": "to", "dot": "cdot"}

func typMath(s string, depth int) string {
	s = strings.TrimSpace(s)
	if len(s) > 384 || depth > 8 {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		if s[0] == '(' {
			v, tail, ok := typGroup(s)
			if ok {
				prev := b.String()
				name := typArgs(v)
				switch {
				case strings.HasSuffix(prev, "frac") && len(name) == 2:
					b.Reset()
					b.WriteString(strings.TrimSuffix(prev, "frac") + `\frac{` + typMath(name[0], depth+1) + "}{" + typMath(name[1], depth+1) + "}")
				case strings.HasSuffix(prev, "sqrt"):
					b.Reset()
					b.WriteString(strings.TrimSuffix(prev, "sqrt") + `\sqrt{` + typMath(v, depth+1) + "}")
				case strings.HasSuffix(prev, "_") || strings.HasSuffix(prev, "^"):
					b.WriteString("{" + typMath(v, depth+1) + "}")
				default:
					b.WriteString("(" + typMath(v, depth+1) + ")")
				}
				s = tail
				continue
			}
		}
		b.WriteByte(s[0])
		s = s[1:]
	}
	if depth > 0 {
		return b.String()
	}
	translated := mathSymbol.ReplaceAllStringFunc(strings.ReplaceAll(b.String(), "_", " _"), func(s string) string {
		if alias := mathAliases[s]; alias != "" {
			s = alias
		}
		return "\\" + s + " "
	})
	translated = strings.NewReplacer("<=", `\le `, ">=", `\ge `, "!=", `\ne `, "->", `\to `, "+-", `\pm `).Replace(translated)
	return mathSimpleRatio.ReplaceAllString(translated, `\frac{$1}{$2}`)
}
