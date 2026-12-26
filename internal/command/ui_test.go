package command

import (
	"errors"
	"testing"
)

func TestFormDependencyAndHiddenArguments(t *testing.T) {
	fields := []Arg{
		{Name: "mode", Type: "choice", Options: []string{"url", "diff"}, Default: "url"},
		{Name: "format", Type: "boolean"},
		{Name: "second", Type: "text", Required: true, Multiline: true, When: "mode", ShowFor: []string{"diff"}},
		{Name: "formatText", Type: "text", Required: true, When: "format", ShowFor: []string{"true"}},
	}
	if e := ValidateSchema(fields); e != nil {
		t.Fatal(e)
	}
	args, e := ValidateArgs(fields, map[string]any{"second": "not for plugin", "formatText": "invisible"})
	if e != nil || len(args) != 2 || args["mode"] != "url" || args["format"] != false {
		t.Fatal(args, e)
	}
	if _, e = ValidateArgs(fields, map[string]any{"mode": "diff"}); !errors.Is(e, ErrInteractive) {
		t.Fatal("missing visible value", e)
	}
	if _, e = ValidateArgs(fields, map[string]any{"format": true}); !errors.Is(e, ErrInteractive) {
		t.Fatal("checkbox", e)
	}
	args, e = ValidateArgs(fields, map[string]any{"mode": "diff", "second": "line1\nline2"})
	if e != nil || args["second"] != "line1\nline2" {
		t.Fatal(args, e)
	}
	for _, bad := range []Arg{{Name: "x", Type: "text", ShowFor: []string{"url"}}, {Name: "x", Type: "number", Multiline: true}, {Name: "x", Type: "text", When: "mode", ShowFor: []string{"nonexistent"}}, {Name: "x", Type: "text", When: "second", ShowFor: []string{"true"}}} {
		if ValidateSchema(append(fields, bad)) == nil {
			t.Error("accepted", bad)
		}
	}
}
func TestDeclarativeControls(t *testing.T) {
	buttons := []Choice{{ID: "ok", Title: "Accept", Group: "choice"}}
	for _, o := range []Outcome{{Type: "table", Columns: []string{"a", "b"}, Items: []Row{{ID: "one", Cells: []string{"甲", "2"}}}}, {Type: "grid", GridColumns: 3, Items: []Row{{ID: "a", Title: "A", Actions: buttons}}}, {Type: "buttons", Actions: buttons}, {Type: "rename", Names: []string{"ok.txt", "../invalid"}}} {
		if e := o.Validate(); e != nil {
			t.Fatal(o, e)
		}
	}
	for _, o := range []Outcome{{Type: "table", Columns: []string{"a"}, Items: []Row{{ID: "dup", Title: "Mismatch"}}}, {Type: "grid", GridColumns: 7}, {Type: "buttons"}, {Type: "text", Names: []string{"a"}}, {Type: "rename", Names: []string{"a"}, Actions: buttons}, {Type: "rename", Names: make([]string, 201)}} {
		if e := o.Validate(); e == nil {
			t.Fatal("invalid", o)
		}
	}
}
