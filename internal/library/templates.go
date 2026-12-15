package library

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

const (
	Quicklink = "quicklink"
	Snippet   = "snippet"
	MaxBody   = 64 << 10
	MaxBodies = 16 << 20
)

var (
	argPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)
	ErrClipboard = errors.New("CLIPBOARD_UNAVAILABLE")
)

func (e Entry) Private() bool {
	return e.Sensitive || slices.ContainsFunc(e.Args, func(a command.Arg) bool { return a.Sensitive })
}

// ArgSpec is the compact editor syntax. "!token, q, lang?=en" declares
// a sensitive value, a required text field and an optional field with default.
func ArgSpec(args []command.Arg) string {
	var out []string
	for _, a := range args {
		k := a.Name
		if a.Sensitive {
			k = "!" + k
		}
		if !a.Required {
			k += "?"
		}
		if v, ok := a.Default.(string); ok {
			k += "=" + v
		}
		out = append(out, k)
	}
	return strings.Join(out, ", ")
}

func ParseArgs(raw string) ([]command.Arg, error) {
	var out []command.Arg
	for _, v := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == '，' }) {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		name, value, has := strings.Cut(v, "=")
		a := command.Arg{Type: "text", Sensitive: strings.HasPrefix(name, "!"), Required: !strings.HasSuffix(name, "?")}
		a.Name = strings.TrimSuffix(strings.TrimPrefix(name, "!"), "?")
		if has {
			if a.Required || a.Sensitive {
				return nil, command.ErrInvalid
			}
			a.Default = value
		}
		out = append(out, a)
	}
	return out, command.ValidateSchema(out)
}

func (e *Entry) PrepareTemplate(text string) error {
	if len(e.Args) > 24 || command.ValidateSchema(e.Args) != nil {
		return command.ErrInvalid
	}
	var names []string
	collect := func(name string) (string, error) {
		if !argPattern.MatchString(name) {
			return "", command.ErrInvalid
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		if len(names) > 24 {
			return "", command.ErrLimit
		}
		return "x", nil
	}
	var err error
	switch e.Kind {
	case Quicklink:
		_, err = link(text, collect)
		e.Template = text
	case Snippet:
		e.UsesClipboard = false
		_, err = expand(text, time.Time{}, collect, func() (string, error) { e.UsesClipboard = true; return "", nil })
	default:
		return command.ErrInvalid
	}
	if err != nil {
		return err
	}
	for _, a := range e.Args {
		if !slices.Contains(names, a.Name) || a.Type != "text" {
			return command.ErrInvalid
		}
	}
	for _, k := range names {
		if !slices.ContainsFunc(e.Args, func(a command.Arg) bool { return a.Name == k }) {
			e.Args = append(e.Args, command.Arg{Name: k, Type: "text", Required: true})
		}
	}
	if e.Private() {
		e.RecordHistory = false
	}
	return command.ValidateSchema(e.Args)
}

func (e Entry) Resolve(body string, values map[string]any, now time.Time, read func() (string, error)) (string, error) {
	args, err := command.ValidateArgs(e.Args, values)
	if err != nil {
		return "", err
	}
	lookup := func(name string) (string, error) {
		v, ok := args[name].(string)
		if !ok {
			if !slices.ContainsFunc(e.Args, func(a command.Arg) bool { return a.Name == name && !a.Required }) {
				return "", command.ErrInvalid
			}
			return "", nil
		}
		return v, nil
	}
	if e.Kind == Quicklink {
		return link(e.Template, lookup)
	}
	if e.Kind == Snippet {
		return expand(body, now, lookup, read)
	}
	return "", command.ErrInvalid
}

func link(template string, get func(string) (string, error)) (string, error) {
	if !command.ValidText(template, 8192) || strings.ContainsRune(template, '\\') || strings.IndexFunc(template, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return "", command.ErrInvalid
	}
	scheme, rest, ok := strings.Cut(template, "://")
	if !ok || (scheme != "https" && scheme != "http") {
		return "", command.ErrInvalid
	}
	host := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host = rest[:i]
	}
	if host == "" || strings.ContainsAny(host, "{}@%") {
		return "", command.ErrInvalid
	}
	pathAndQuery, fragment, hasFragment := strings.Cut(rest[len(host):], "#")
	if strings.ContainsAny(fragment, "{}") {
		return "", command.ErrInvalid
	}
	path, query, hasQuery := strings.Cut(pathAndQuery, "?")
	apply := func(input string, inQuery bool) (string, error) {
		var b strings.Builder
		for len(input) > 0 {
			pos := strings.IndexAny(input, "{}")
			if pos == -1 {
				b.WriteString(input)
				break
			}
			if input[pos] != '{' {
				return "", command.ErrInvalid
			}
			b.WriteString(input[:pos])
			name, tail, ok := strings.Cut(input[pos+1:], "}")
			if !ok || !argPattern.MatchString(name) {
				return "", command.ErrInvalid
			}
			v, err := get(name)
			if err != nil {
				return "", err
			}
			if strings.IndexFunc(v, unicode.IsControl) >= 0 {
				return "", command.ErrInvalid
			}
			if inQuery {
				b.WriteString(url.QueryEscape(v))
			} else {
				b.WriteString(url.PathEscape(v))
			}
			if b.Len() > 16384 {
				return "", command.ErrLimit
			}
			input = tail
		}
		return b.String(), nil
	}
	path, err := apply(path, false)
	if err != nil {
		return "", err
	}
	for _, segment := range strings.Split(path, "/") {
		decoded, err := url.PathUnescape(segment)
		if err != nil || decoded == "." || decoded == ".." || strings.IndexFunc(decoded, unicode.IsControl) >= 0 {
			return "", command.ErrInvalid
		}
	}
	s := scheme + "://" + host + path
	if hasQuery {
		query, err = apply(query, true)
		if err != nil {
			return "", err
		}
		if _, err = url.ParseQuery(query); err != nil {
			return "", command.ErrInvalid
		}
		s += "?" + query
	}
	if hasFragment {
		s += "#" + fragment
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != scheme || u.Host != host || u.Hostname() == "" || u.User != nil || u.Opaque != "" || len(s) > 16384 {
		return "", command.ErrInvalid
	}
	return s, nil
}

func expand(text string, now time.Time, get func(string) (string, error), read func() (string, error)) (string, error) {
	if !command.ValidText(text, MaxBody) || text == "" {
		return "", command.ErrInvalid
	}
	var b strings.Builder
	var clipboard string
	readOnce := false
	for len(text) > 0 {
		switch {
		case strings.HasPrefix(text, "{{"), strings.HasPrefix(text, "}}"):
			b.WriteByte(text[0])
			text = text[2:]
		case text[0] == '{':
			code, rest, ok := strings.Cut(text[1:], "}")
			if !ok {
				return "", command.ErrInvalid
			}
			text = rest
			var s string
			var err error
			switch code {
			case "date", "date:YYYY-MM-DD":
				s = now.Format("2006-01-02")
			case "date:YYYYMMDD":
				s = now.Format("20060102")
			case "date:YYYY/MM/DD":
				s = now.Format("2006/01/02")
			case "time", "time:HH:mm":
				s = now.Format("15:04")
			case "time:HH:mm:ss":
				s = now.Format("15:04:05")
			case "clipboard":
				if read == nil {
					return "", ErrClipboard
				}
				if !readOnce {
					clipboard, err = read()
					if err != nil || !command.ValidText(clipboard, MaxBody) {
						return "", ErrClipboard
					}
					readOnce = true
				}
				s = clipboard
			default:
				k, ok := strings.CutPrefix(code, "arg:")
				if !ok || !argPattern.MatchString(k) {
					return "", command.ErrInvalid
				}
				s, err = get(k)
			}
			if err != nil {
				return "", err
			}
			b.WriteString(s)
		case text[0] == '}':
			return "", command.ErrInvalid
		default:
			n := strings.IndexAny(text, "{}")
			if n < 0 {
				n = len(text)
			}
			b.WriteString(text[:n])
			text = text[n:]
		}
		if b.Len() > MaxBody {
			return "", command.ErrLimit
		}
	}
	if !utf8.ValidString(b.String()) {
		return "", command.ErrInvalid
	}
	return b.String(), nil
}
