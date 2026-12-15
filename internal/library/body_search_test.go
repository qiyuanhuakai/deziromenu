package library

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestBodySearchSkipsPrivateAndStale(t *testing.T) {
	root := t.TempDir()
	c, _ := Load(root)
	body := "例子 CASE {arg:text} {clipboard}"
	for i := range 4 {
		e := Entry{Kind: Snippet, Title: "example", Enabled: i != 3, Sensitive: i == 1}
		if err := e.PrepareTemplate(body); err != nil {
			t.Fatal(err)
		}
		e.Args[0].Sensitive = i == 2
		var err error
		c, _, err = c.Apply(t.Context(), root, Mutation{Entry: e, Body: &body})
		if err != nil {
			t.Fatal(err)
		}
	}
	pub := c.Entries[0]
	// If the scan attempted even a single read of an excluded body, the
	// missing file would be reported as skipped.
	for _, e := range c.Entries[1:] {
		if err := os.Remove(bodyPath(root, e.BodyRef)); err != nil {
			t.Fatal(err)
		}
	}
	found, err := c.SearchBodies(t.Context(), root, " 例子 case ")
	if err != nil || found.Skipped || !found.For("例子 CaSe") || found.For("other") || !found.Matches(pub) || len(found.hits) != 1 {
		t.Fatal(found, err)
	}
	old := pub
	old.Revision = "new"
	if found.Matches(old) {
		t.Fatal("matched a different revision")
	}
	if _, err = c.SearchBodies(t.Context(), root, " "); !errors.Is(err, command.ErrInvalid) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = c.SearchBodies(ctx, root, "x"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = os.Remove(bodyPath(root, pub.BodyRef)); err != nil {
		t.Fatal(err)
	}
	if found, err = c.SearchBodies(t.Context(), root, "case"); err != nil || !found.Skipped || len(found.hits) != 0 {
		t.Fatal(found, err)
	}
}
