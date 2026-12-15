package command

import (
	"context"
	"errors"
	"testing"
)

func TestRoutesAndInvocation(t *testing.T) {
	calls := 0
	a := Descriptor{ID: "user.one", Source: "user", Title: "First", Kind: Action, Aliases: []string{"go"}, Args: []Arg{{Name: "project", Type: "text", Required: true}}, Expose: []string{UI, CLI}, Revision: "1"}
	b := a
	b.ID = "plugin.example.run"
	b.Source = "plugin:example"
	b.Private = true
	r, err := New([]Descriptor{a, b}, func(ctx context.Context, d Descriptor, q Request) (Outcome, error) {
		calls++
		return Outcome{Type: "executed"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`C:\Users\me\a.txt`, "a>b", "https://example.org/", "ext:pdf", `"go x"`, "going home", `\> abc`} {
		if r.Route(s).Command {
			t.Fatal("hijacked", s)
		}
	}
	if v := r.Route("GO foo  bar"); !v.Command || v.Parameter != "foo  bar" || len(v.Matches) != 2 {
		t.Fatal(v)
	}
	if v := r.SearchCommands(CLI, "go", 5); len(v) != 1 || v[0].ID != a.ID {
		t.Fatal(v)
	}
	if v := r.SearchCommands(MCP, "", 0); len(v) != 0 {
		t.Fatal(v)
	}
	denied := []struct {
		q Request
		e error
	}{
		{Request{Caller: UI, ID: a.ID}, ErrInteractive},
		{Request{Caller: MCP, ID: a.ID}, ErrDenied},
		{Request{Caller: CLI, ID: b.ID}, ErrDenied},
		{Request{Caller: CLI, ID: a.ID, Operation: "fake"}, ErrDenied},
		{Request{Caller: CLI, ID: a.ID, Revision: "old"}, ErrStale},
		{Request{Caller: CLI, ID: a.ID, Args: map[string]any{"project": "test", "extra": true}}, ErrInvalid},
	}
	for _, x := range denied {
		if _, err := r.Invoke(t.Context(), x.q); !errors.Is(err, x.e) {
			t.Fatal(x, err)
		}
	}
	if calls != 0 {
		t.Fatal("discovery or rejected request executed")
	}
	if _, err := r.Invoke(t.Context(), Request{Caller: UI, ID: a.ID, Args: map[string]any{"project": "demo"}}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	for _, s := range []string{"ext", "in", "type", "C:", "foo bar", "--in"} {
		if ValidAlias(s) {
			t.Fatal(s)
		}
	}
}
