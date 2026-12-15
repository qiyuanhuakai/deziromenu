// Package selector handles plain candidate data. Neither the launcher model nor
// the graphical runtime is linked into the console path through this package.
package selector

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxInput = 4 << 20
	MaxWire  = 6 << 20
	MaxRows  = 16384
	MaxLine  = 8192
	MaxQuery = 1024
)

var ErrInvalid = errors.New("INVALID_SELECTOR_INPUT")
var ErrLimit = errors.New("SELECTOR_LIMIT")
var ErrGUI = errors.New("SELECTOR_UNAVAILABLE")

type Input struct {
	Prompt string `json:"prompt"`
	Query  string `json:"query"`
	Data   []byte `json:"data"`
}
type Selection struct {
	Index int    `json:"index"`
	Text  string `json:"text"`
}

func valid(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\t' }) < 0
}

func Read(r io.Reader, prompt, query string) (Input, []string, error) {
	raw, e := io.ReadAll(io.LimitReader(r, MaxInput+1))
	if e != nil {
		return Input{}, nil, ErrInvalid
	}
	in := Input{Prompt: prompt, Query: query, Data: raw}
	lines, e := in.Lines()
	return in, lines, e
}

func (in Input) Lines() ([]string, error) {
	if len(in.Data) > MaxInput || len(in.Prompt) > 256 || len(in.Query) > MaxQuery {
		return nil, ErrLimit
	}
	if !valid(in.Prompt) || !valid(in.Query) {
		return nil, ErrInvalid
	}
	// A terminal newline closes the previous candidate. It never creates an
	// extra candidate, while a blank line before it is a real selectable item.
	data := string(in.Data)
	rows := make([]string, 0, min(MaxRows, strings.Count(data, "\n")+1))
	for len(data) > 0 {
		line, rest, terminated := strings.Cut(data, "\n")
		if terminated {
			line = strings.TrimSuffix(line, "\r")
		}
		if len(line) > MaxLine || len(rows) >= MaxRows {
			return nil, ErrLimit
		}
		if !valid(line) {
			return nil, ErrInvalid
		}
		rows = append(rows, line)
		data = rest
	}
	return rows, nil
}

type Catalog struct {
	Rows   []string
	folded []string
}

func New(rows []string) *Catalog {
	c := &Catalog{Rows: rows, folded: make([]string, len(rows))}
	for i, v := range rows {
		c.folded[i] = strings.ToLower(v)
	}
	return c
}
func (c *Catalog) Filter(q string) []int {
	if len(q) > MaxQuery || !valid(q) {
		return nil
	}
	key := strings.ToLower(q)
	indices := make([]int, 0, len(c.Rows))
	for i, v := range c.folded {
		if strings.Contains(v, key) {
			indices = append(indices, i)
		}
	}
	return indices
}

// The folded key can have a different byte length than the original. Only
// visible rows need this conversion back to the display string.
func (c *Catalog) Highlight(i int, q string) (string, string, string) {
	s, key := c.Rows[i], strings.ToLower(q)
	pos := strings.Index(c.folded[i], key)
	if key == "" || pos < 0 {
		return s, "", ""
	}
	before := utf8.RuneCountInString(c.folded[i][:pos])
	n := utf8.RuneCountInString(key)
	runes := []rune(s)
	return string(runes[:before]), string(runes[before : before+n]), string(runes[before+n:])
}

// Use one length-prefixed frame. The parent keeps the pipe open while
// waiting so the child can detect a disappeared caller without polling.
func Send(w io.Writer, in Input) error {
	data, e := json.Marshal(in)
	if e != nil || len(data) > MaxWire {
		return ErrLimit
	}
	if e = binary.Write(w, binary.LittleEndian, uint32(len(data))); e != nil {
		return e
	}
	n, e := w.Write(data)
	if e == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return e
}
func Receive(r io.Reader) (Input, []string, error) {
	var size uint32
	var in Input
	if binary.Read(r, binary.LittleEndian, &size) != nil || size == 0 || size > MaxWire {
		return in, nil, ErrInvalid
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil || !utf8.Valid(data) {
		return in, nil, ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(&struct{}{}) != io.EOF {
		return in, nil, ErrInvalid
	}
	lines, e := in.Lines()
	return in, lines, e
}
