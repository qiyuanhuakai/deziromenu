package selector

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestFrameAndOriginalIndices(t *testing.T) {
	data := "中文\r\n\r\n中文\n  ÅTest\t文本  \n$(demo)\n"
	in, rows, e := Read(strings.NewReader(data), "选择", "中文")
	want := []string{"中文", "", "中文", "  ÅTest\t文本  ", "$(demo)"}
	if e != nil || !reflect.DeepEqual(rows, want) {
		t.Fatal(e, rows)
	}
	var b bytes.Buffer
	if e = Send(&b, in); e != nil {
		t.Fatal(e)
	}
	frame := bytes.Clone(b.Bytes())
	got, other, e := Receive(&b)
	if e != nil || !reflect.DeepEqual(got, in) || !reflect.DeepEqual(other, want) {
		t.Fatal(got, other, e)
	}
	c := New(other)
	if x := c.Filter("中文"); !reflect.DeepEqual(x, []int{0, 2}) {
		t.Fatal(x)
	}
	before, s, after := c.Highlight(3, "åteST")
	if s != "ÅTest" || before+s+after != rows[3] {
		t.Fatal(before, s, after)
	}
	for _, raw := range [][]byte{frame[:3], frame[:len(frame)-1], {255, 255, 255, 255}} {
		if _, _, e = Receive(bytes.NewReader(raw)); e == nil {
			t.Fatal("invalid frame accepted")
		}
	}
	for value, n := range map[string]int{"": 0, "\n": 1, "\n\n": 2, " a ": 1, "a\r\nb": 2} {
		_, r, e := Read(strings.NewReader(value), "", "")
		if e != nil || len(r) != n {
			t.Fatalf("%q: %q %v", value, r, e)
		}
	}
}
func TestRejectRatherThanTruncate(t *testing.T) {
	for _, value := range []string{"a\x00b", "bad\xff", "\x1b[1m", "a\rb"} {
		if _, _, e := Read(strings.NewReader(value), "", ""); !errors.Is(e, ErrInvalid) {
			t.Fatal(e)
		}
	}
	for _, value := range []string{strings.Repeat("a", MaxInput+1), strings.Repeat("行", MaxLine), strings.Repeat("\n", MaxRows+1)} {
		if _, _, e := Read(strings.NewReader(value), "", ""); !errors.Is(e, ErrLimit) {
			t.Fatal(e)
		}
	}
}
