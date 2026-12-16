package library

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

// Only a braced slot or known code variable opts into snippets. Dollar amounts,
// shell parameters and old templates containing "$1" stay literal.
var slotOpener = regexp.MustCompile(`\$\{(?:[0-9]+[:|}]|(?:CLIPBOARD|UUID|CURRENT_(?:YEAR|MONTH|DATE|HOUR|MINUTE|SECOND))\})`)

func NumberedSnippet(text string) bool { return slotOpener.MatchString(text) }

type slotPart struct{ text, name string }
type slotDocument struct {
	parts     []slotPart
	fields    []command.Arg
	clipboard bool
}

func (e Entry) HasSlots() bool {
	return e.Kind == Snippet && len(e.Args) > 0 && strings.HasPrefix(e.Args[0].Title, "$") && e.Args[0].Name == "slot"+strings.TrimPrefix(e.Args[0].Title, "$")
}

// Load options only for a foreground form. Keep the body and its defaults
// out of command discovery, metadata, and history.
func (e Entry) SlotFields(body string) ([]command.Arg, error) {
	doc, err := parseSlots(body)
	if err != nil {
		return nil, err
	}
	if !slices.EqualFunc(e.Args, doc.fields, func(a, b command.Arg) bool { return a.Name == b.Name && a.Title == b.Title }) || e.UsesClipboard != doc.clipboard {
		return nil, command.ErrStale
	}
	return doc.fields, nil
}
func (d slotDocument) schema() []command.Arg {
	fields := make([]command.Arg, len(d.fields))
	for i, a := range d.fields {
		fields[i] = command.Arg{Name: a.Name, Title: a.Title, Type: "text"}
	}
	return fields
}

var slotDates = map[string]string{
	"CURRENT_YEAR": "2006", "CURRENT_MONTH": "01", "CURRENT_DATE": "02", "CURRENT_HOUR": "15", "CURRENT_MINUTE": "04", "CURRENT_SECOND": "05",
}

func parseSlots(body string) (slotDocument, error) {
	d := slotDocument{}
	if !command.ValidText(body, MaxBody) || body == "" || !NumberedSnippet(body) {
		return d, command.ErrInvalid
	}
	var fields [25]command.Arg
	var literal strings.Builder
	hasCaret := false
	for len(body) > 0 {
		if len(d.parts) > 2048 {
			return d, command.ErrLimit
		}
		if body[0] == '\\' && len(body) > 1 && (body[1] == '$' || body[1] == '\\') {
			literal.WriteByte(body[1])
			body = body[2:]
			continue
		}
		if body[0] != '$' || len(body) < 2 {
			literal.WriteByte(body[0])
			body = body[1:]
			continue
		}
		braced := body[1] == '{'
		at := 1
		if braced {
			at++
		}
		end := at
		for end < len(body) && body[end] >= '0' && body[end] <= '9' {
			end++
		}
		var key string
		if end == at {
			if !braced {
				literal.WriteByte('$')
				body = body[1:]
				continue
			}
			i := strings.IndexByte(body[at:min(len(body), at+32)], '}')
			if i < 0 {
				return d, command.ErrInvalid
			}
			key = body[at : at+i]
			switch key {
			case "CLIPBOARD":
				d.clipboard = true
			case "UUID":
			default:
				if slotDates[key] == "" {
					return d, command.ErrInvalid
				}
			}
			body = body[at+i+1:]
		} else {
			id := body[at:end]
			n, err := strconv.Atoi(id)
			if err != nil || n >= len(fields) || strconv.Itoa(n) != id {
				return d, command.ErrInvalid
			}
			body = body[end:]
			if n == 0 {
				if hasCaret {
					return d, command.ErrInvalid
				}
				hasCaret = true
				key = "cursor"
			} else {
				key = "slot" + id
				if fields[n].Name == "" {
					fields[n] = command.Arg{Name: key, Title: "$" + id, Type: "text"}
				}
			}
			if braced {
				switch {
				case strings.HasPrefix(body, "}"):
					body = body[1:]
				case n > 0 && fields[n].Default == nil && (strings.HasPrefix(body, ":") || strings.HasPrefix(body, "|")):
					var values []string
					choice := body[0] == '|'
					values, body, err = slotValues(body[1:], choice)
					if err != nil {
						return d, err
					}
					fields[n].Default = values[0]
					if choice {
						fields[n].Type = "choice"
						fields[n].Options = values
					}
				default:
					return d, command.ErrInvalid
				}
			}
		}
		d.parts = append(d.parts, slotPart{text: literal.String(), name: key})
		literal.Reset()
	}
	d.parts = append(d.parts, slotPart{text: literal.String()})
	for _, field := range fields {
		if field.Name != "" {
			d.fields = append(d.fields, field)
		}
	}
	return d, command.ValidateSchema(d.fields)
}

func slotValues(text string, choice bool) ([]string, string, error) {
	var values []string
	var b strings.Builder
	for len(text) > 0 {
		if text[0] == '\\' && len(text) > 1 && strings.ContainsRune(`}|\,$`, rune(text[1])) {
			b.WriteByte(text[1])
			text = text[2:]
			continue
		}
		if strings.HasPrefix(text, "${") {
			return nil, "", command.ErrInvalid
		}
		if choice && (text[0] == ',' || strings.HasPrefix(text, "|}")) {
			if b.Len() == 0 || len(values) >= 64 || slices.Contains(values, b.String()) {
				return nil, "", command.ErrInvalid
			}
			values = append(values, b.String())
			b.Reset()
			if text[0] == '|' {
				return values, text[2:], nil
			}
		} else if text[0] == '}' {
			if choice {
				return nil, "", command.ErrInvalid
			}
			return []string{b.String()}, text[1:], nil
		} else {
			b.WriteByte(text[0])
		}
		text = text[1:]
	}
	return nil, "", command.ErrInvalid
}

func (d slotDocument) render(x *snippetExpansion, args map[string]any) (Expansion, error) {
	var b strings.Builder
	caret := -1
	for _, part := range d.parts {
		b.WriteString(part.text)
		switch part.name {
		case "":
		case "cursor":
			caret = b.Len()
		case "CLIPBOARD":
			s, err := x.readClipboard()
			if err != nil {
				return Expansion{}, err
			}
			b.WriteString(s)
		case "UUID":
			b.WriteString(x.identifier())
		default:
			if layout := slotDates[part.name]; layout != "" {
				b.WriteString(x.now.Format(layout))
			} else {
				s, _ := args[part.name].(string)
				b.WriteString(s)
			}
		}
		if b.Len() > MaxBody {
			return Expansion{}, command.ErrLimit
		}
	}
	return Expansion{Text: b.String(), Caret: caret}, nil
}
