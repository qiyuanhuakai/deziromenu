package library

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

// Caret is a UTF-8 byte boundary in the final text, or -1 if absent. The
// marker is never sent to the clipboard. Inserted values are literal.
type Expansion struct {
	Text  string
	Caret int
}
type snippetExpansion struct {
	now           time.Time
	read          func() (string, error)
	clipboard, id string
	readOnce      bool
}

func (e Entry) ExpandSnippet(body string, values map[string]any, now time.Time, read func() (string, error)) (Expansion, error) {
	if e.Kind != Snippet {
		return Expansion{}, command.ErrInvalid
	}
	x := snippetExpansion{now: now, read: read}
	if NumberedSnippet(body) {
		doc, err := parseSlots(body)
		if err != nil {
			return Expansion{}, err
		}
		args, err := command.ValidateArgs(doc.fields, values)
		if err != nil {
			return Expansion{}, err
		}
		return doc.render(&x, args)
	}
	args, err := command.ValidateArgs(e.Args, values)
	if err != nil {
		return Expansion{}, err
	}
	return x.expand(body, e.lookup(args))
}

func (x *snippetExpansion) readClipboard() (string, error) {
	if !x.readOnce {
		if x.read == nil {
			return "", ErrClipboard
		}
		text, err := x.read()
		if err != nil || !command.ValidText(text, MaxBody) {
			return "", ErrClipboard
		}
		x.clipboard, x.readOnce = text, true
	}
	return x.clipboard, nil
}

func (x *snippetExpansion) identifier() string {
	if x.id == "" {
		if x.now.IsZero() {
			return "00000000-0000-0000-0000-000000000000"
		} // validate without generating a value
		x.id = uuid.NewString()
	}
	return x.id
}

// AddDate uses local calendar days, including across DST transitions.
func snippetDate(now time.Time, format string) (string, error) {
	if strings.HasPrefix(format, "+") || strings.HasPrefix(format, "-") {
		offset, rest, _ := strings.Cut(format, ":")
		n, err := strconv.Atoi(strings.TrimSuffix(offset, "d"))
		if err != nil || !strings.HasSuffix(offset, "d") || n < -36500 || n > 36500 {
			return "", command.ErrInvalid
		}
		now = now.AddDate(0, 0, n)
		format = rest
	}
	switch format {
	case "", "YYYY-MM-DD":
		return now.Format("2006-01-02"), nil
	case "YYYYMMDD":
		return now.Format("20060102"), nil
	case "YYYY/MM/DD":
		return now.Format("2006/01/02"), nil
	case "YYYY年MM月DD日":
		return now.Format("2006年01月02日"), nil
	}
	return "", command.ErrInvalid
}

func (x *snippetExpansion) value(code string, get func(string) (string, error)) (string, error) {
	parts := strings.SplitN(code, "|", 6)
	if len(parts) > 5 {
		return "", command.ErrLimit
	}
	key, param, _ := strings.Cut(parts[0], ":")
	var s string
	var err error
	switch {
	case key == "date":
		s, err = snippetDate(x.now, param)
	case parts[0] == "time" || parts[0] == "time:HH:mm":
		s = x.now.Format("15:04")
	case parts[0] == "time:HH:mm:ss":
		s = x.now.Format("15:04:05")
	case parts[0] == "uuid":
		s = x.identifier()
	case parts[0] == "clipboard":
		s, err = x.readClipboard()
	case key == "arg" && argPattern.MatchString(param):
		s, err = get(param)
	default:
		return "", command.ErrInvalid
	}
	if err != nil {
		return "", err
	}
	for _, fn := range parts[1:] {
		switch fn {
		case "trim":
			s = strings.TrimSpace(s)
		case "upper":
			s = strings.ToUpper(s)
		case "lower":
			s = strings.ToLower(s)
		case "url":
			s = url.QueryEscape(s)
		default:
			return "", command.ErrInvalid
		}
		if len(s) > MaxBody {
			return "", command.ErrLimit
		}
	}
	return s, nil
}

func (x *snippetExpansion) expand(text string, get func(string) (string, error)) (Expansion, error) {
	if !command.ValidText(text, MaxBody) || text == "" {
		return Expansion{}, command.ErrInvalid
	}
	var b strings.Builder
	caret := -1
	for len(text) > 0 {
		switch {
		case strings.HasPrefix(text, "{{"), strings.HasPrefix(text, "}}"):
			b.WriteByte(text[0])
			text = text[2:]
		case text[0] == '{':
			code, rest, ok := strings.Cut(text[1:], "}")
			if !ok {
				return Expansion{}, command.ErrInvalid
			}
			text = rest
			if code == "cursor" {
				if caret >= 0 {
					return Expansion{}, command.ErrInvalid
				}
				caret = b.Len()
				continue
			}
			s, err := x.value(code, get)
			if err != nil {
				return Expansion{}, err
			}
			b.WriteString(s)
		case text[0] == '}':
			return Expansion{}, command.ErrInvalid
		default:
			n := strings.IndexAny(text, "{}")
			if n < 0 {
				n = len(text)
			}
			b.WriteString(text[:n])
			text = text[n:]
		}
		if b.Len() > MaxBody {
			return Expansion{}, command.ErrLimit
		}
	}
	return Expansion{Text: b.String(), Caret: caret}, nil
}
