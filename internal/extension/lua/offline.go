package lua

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	lua "github.com/yuchanns/moelua"
)

// These bounded functions live in the disposable, unprivileged worker. No
// plugin receives an ambient filesystem, process or network adapter here.
// Native work is also bounded separately from the VM's instruction counter.
func registerOffline(ctx context.Context, vm *lua.State) {
	calls, remaining := 32, 64<<10
	vm.RegisterFunc1("__offline", func(s *lua.State, args []lua.Value) (lua.Value, error) {
		if err := ctx.Err(); err != nil {
			return lua.Nil(), err
		}
		calls--
		if calls < 0 || len(args) < 2 || len(args) > 5 {
			return lua.Nil(), command.ErrLimit
		}
		var values [5]string
		for n, v := range args {
			if !v.IsString() {
				return lua.Nil(), command.ErrInvalid
			}
			value, _ := s.ToString(v)
			if !command.ValidText(value, 16384) {
				return lua.Nil(), command.ErrInvalid
			}
			remaining -= len(value)
			if remaining < 0 {
				return lua.Nil(), command.ErrLimit
			}
			values[n] = value
		}
		out := offline(ctx, values[0], values[1:len(args)])
		return toLua(s, out, 0)
	})
}

type result = map[string]any

func problem(code string) result { return result{"error": code} }
func offline(ctx context.Context, op string, args []string) result {
	switch op {
	case "json.pretty", "json.compact":
		if len(args) == 1 {
			return formatJSON(args[0], op == "json.compact")
		}
	case "url.encode":
		if len(args) == 1 {
			return result{"value": strings.ReplaceAll(url.QueryEscape(args[0]), "+", "%20")}
		}
	case "url.decode":
		if len(args) == 1 {
			text, err := url.PathUnescape(args[0])
			if err != nil || !command.ValidText(text, 16384) {
				return problem("url")
			}
			return result{"value": text}
		}
	case "regex.find":
		if len(args) == 2 {
			return matches(args[0], args[1])
		}
	case "text.diff":
		if len(args) == 2 {
			return lineDiff(ctx, args[0], args[1])
		}
	case "time.convert":
		if len(args) == 4 {
			return convertTime(args[0], args[1], args[2], args[3])
		}
	case "time.days":
		if len(args) == 2 {
			return dayGap(args[0], args[1])
		}
	}
	return problem("arguments")
}

func formatJSON(text string, compact bool) result {
	data := []byte(text)
	// Keep exact decimal digits, duplicated keys and object order. Decoding
	// to a map would silently change the input before it could be reviewed.
	if !json.Valid(data) {
		var raw json.RawMessage
		err := json.Unmarshal(data, &raw)
		offset := len(text)
		var cause *json.SyntaxError
		if errors.As(err, &cause) && cause.Offset > 0 {
			offset = min(len(text), int(cause.Offset)-1)
			if cause.Offset == int64(len(text)) && strings.Contains(cause.Error(), "unexpected end") {
				offset = len(text)
			}
		}
		prefix := text[:offset]
		line := 1 + strings.Count(prefix, "\n")
		column := 1 + utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:])
		return result{"error": "json", "line": line, "column": column, "reason": err.Error()}
	}
	// Limit indentation amplification before allocating the output.
	depth, quoted, escaped := 0, false, false
	for _, b := range data {
		if quoted {
			if escaped {
				escaped = false
			} else if b == '\\' {
				escaped = true
			} else if b == '"' {
				quoted = false
			}
		} else {
			switch b {
			case '"':
				quoted = true
			case '{', '[':
				depth++
				if depth > 64 {
					return problem("limit")
				}
			case '}', ']':
				depth--
			}
		}
	}
	var out bytes.Buffer
	var err error
	if compact {
		err = json.Compact(&out, data)
	} else {
		err = json.Indent(&out, data, "", "  ")
	}
	if err != nil || out.Len() > 30<<10 {
		return problem("limit")
	}
	return result{"value": out.String()}
}

func shortValue(s string) string {
	if len(s) <= 480 {
		return s
	}
	n := 480
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
func matches(pattern, text string) result {
	if len(pattern) > 512 {
		return problem("limit")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return result{"error": "regex", "reason": err.Error()}
	}
	hits := re.FindAllStringIndex(text, 51)
	items := make([]any, 0, min(50, len(hits)))
	truncated := false
	for _, hit := range hits[:min(50, len(hits))] {
		start := 1 + utf8.RuneCountInString(text[:hit[0]])
		match := text[hit[0]:hit[1]]
		truncated = truncated || len(match) > 480
		items = append(items, result{"start": start, "length": utf8.RuneCountInString(match), "text": shortValue(match)})
	}
	return result{"items": items, "truncated": truncated || len(hits) > len(items)}
}

// Small line comparisons only. LCS pairs unchanged lines across insertions
// and deletions so the rest of a document is not marked as replaced.
func lineDiff(ctx context.Context, left, right string) result {
	left = strings.ReplaceAll(left, "\r\n", "\n")
	right = strings.ReplaceAll(right, "\r\n", "\n")
	if strings.Count(left, "\n") >= 512 || strings.Count(right, "\n") >= 512 {
		return problem("limit")
	}
	a, b := strings.Split(left, "\n"), strings.Split(right, "\n")
	n, m := len(a), len(b)
	stride := m + 1
	table := make([]uint16, (n+1)*stride)
	for i := n - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			return problem("cancelled")
		}
		for j := m - 1; j >= 0; j-- {
			k := i*stride + j
			if a[i] == b[j] {
				table[k] = table[k+stride+1] + 1
			} else {
				table[k] = max(table[k+1], table[k+stride])
			}
		}
	}
	items := []any{}
	changes := 0
	truncated := false
	for i, j := 0, 0; i < n || j < m; {
		if i < n && j < m && a[i] == b[j] {
			i++
			j++
			continue
		}
		l, r := i, j
		for i < n || j < m {
			if i < n && j < m && a[i] == b[j] {
				break
			}
			if j == m || i < n && table[(i+1)*stride+j] >= table[i*stride+j+1] {
				i++
			} else {
				j++
			}
		}
		for l < i || r < j {
			change := result{}
			if l < i {
				truncated = truncated || len(a[l]) > 480
				change["before"] = shortValue(a[l])
				change["left"] = l + 1
				l++
			}
			if r < j {
				truncated = truncated || len(b[r]) > 480
				change["after"] = shortValue(b[r])
				change["right"] = r + 1
				r++
			}
			if len(items) < 50 {
				items = append(items, change)
			}
			changes++
		}
	}
	return result{"items": items, "changes": changes, "truncated": truncated || changes > len(items)}
}
