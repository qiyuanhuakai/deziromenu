package library

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestSnippetTransformsAndCaret(t *testing.T) {
	now := time.Date(2028, 3, 1, 9, 8, 7, 0, time.Local)
	e := Entry{Kind: Snippet}
	const body = "{{{arg:user|trim|upper}}} {date:-1d:YYYYMMDD} {date:+1d:YYYY/MM/DD} {time:HH:mm:ss}\n{clipboard|trim|lower|url} {clipboard|trim}🙂{cursor}{uuid} {uuid}"
	if err := e.PrepareTemplate(body); err != nil || !e.UsesClipboard {
		t.Fatal(err, e)
	}
	reads := 0
	got, err := e.ExpandSnippet(body, map[string]any{"user": "  Ada$1 "}, now, func() (string, error) { reads++; return " A+ 中 ", nil })
	const want = "{ADA$1} 20280229 2028/03/02 09:08:07\na%2B+%E4%B8%AD A+ 中🙂"
	if err != nil || reads != 1 || !strings.HasPrefix(got.Text, want) || got.Caret != len(want) {
		t.Fatal(got, err, reads)
	}
	id, id2, ok := strings.Cut(got.Text[got.Caret:], " ")
	if !ok || id != id2 || uuid.Validate(id) != nil || id == uuid.Nil.String() {
		t.Fatal("invalid uuid", id, id2)
	}
	if _, err := e.ExpandSnippet(body, map[string]any{"user": "Ada"}, now, nil); !errors.Is(err, ErrClipboard) {
		t.Fatal(err)
	}
}

func TestNumberedSnippetBodyAndRoundTrip(t *testing.T) {
	root := t.TempDir()
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	body := `func ${3|Run,Show\,More|}(${1:private-default}) {
  print($1, ${1}, \$2, ${CLIPBOARD}, ${CURRENT_YEAR})$0
}`
	_, e, err := c.Apply(t.Context(), root, Mutation{Entry: Entry{Kind: Snippet, Title: "fn", Enabled: true, Sensitive: true, RecordHistory: true}, Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	c, err = Load(root)
	if err != nil || len(c.Entries) != 1 {
		t.Fatal(err)
	}
	loaded := c.Entries[0]
	if loaded.ID != e.ID || !loaded.HasSlots() || !loaded.UsesClipboard || loaded.RecordHistory {
		t.Fatal(loaded)
	}
	meta, err := json.Marshal(c)
	if err != nil || strings.Contains(string(meta), "private-default") || strings.Contains(string(meta), "Show") {
		t.Fatal("body in metadata", err)
	}
	gotBody, err := ReadBody(root, loaded)
	if err != nil || gotBody != body {
		t.Fatal(err)
	}
	fields, err := loaded.SlotFields(gotBody)
	if err != nil || len(fields) != 2 || fields[0].Name != "slot1" || fields[0].Default != "private-default" || fields[1].Options[1] != "Show,More" {
		t.Fatal(fields, err)
	}
	if _, err := loaded.SlotFields("${1:x}"); !errors.Is(err, command.ErrStale) {
		t.Fatal(err)
	}
	reads := 0
	read := func() (string, error) { reads++; return "${1} {cursor}", nil }
	if _, err := loaded.ExpandSnippet(body, map[string]any{"slot3": "Other"}, time.Time{}, read); err == nil || reads != 0 {
		t.Fatal("invalid choice read clipboard")
	}
	now := time.Date(2029, 1, 2, 3, 4, 5, 0, time.UTC)
	r, err := loaded.ExpandSnippet(body, map[string]any{"slot3": "Show,More"}, now, read)
	const want = "func Show,More(private-default) {\n  print(private-default, private-default, $2, ${1} {cursor}, 2029)\n}"
	if err != nil || reads != 1 || r.Text != want || r.Caret != len(want)-2 {
		t.Fatal(err, r, reads)
	}
}

func TestSnippetBoundsAndCompatibility(t *testing.T) {
	for _, bad := range []string{"{cursor}{cursor}", "{arg:x|exec}", "{date:+100000d}", "{date:+1h}", "{date:hh}", "{time|trim|trim|trim|trim|trim}", "${1:unfinished", "${1|a,a|}", "${2|a,,b|}", "${1:${2}}", "${25}", "${00}", "${0:a}", "${1} $0 $0", "${1} ${EXEC}", "${1:x} ${1:y}", strings.Repeat("${1}", 2050)} {
		e := Entry{Kind: Snippet}
		if err := e.PrepareTemplate(bad); err == nil {
			t.Errorf("accepted %.80q", bad)
		}
	}
	const old = "Literal $0 $1 $30 {{name}} {arg:v}"
	e := Entry{Kind: Snippet}
	if err := e.PrepareTemplate(old); err != nil || e.HasSlots() {
		t.Fatal(err)
	}
	got, err := e.ExpandSnippet(old, map[string]any{"v": "{clipboard}"}, time.Time{}, nil)
	if err != nil || got.Caret != -1 || got.Text != "Literal $0 $1 $30 {name} {clipboard}" {
		t.Fatal(err, got)
	}
	for _, body := range []string{"{clipboard}{clipboard}", "{clipboard|url}", "${1}${CLIPBOARD}${CLIPBOARD}"} {
		e = Entry{Kind: Snippet}
		if err := e.PrepareTemplate(body); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ExpandSnippet(body, nil, time.Time{}, func() (string, error) { return strings.Repeat("+", MaxBody), nil }); !errors.Is(err, command.ErrLimit) {
			t.Fatal(err)
		}
	}
}
