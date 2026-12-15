package menuapi

import (
	"context"
	"errors"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"testing"
	"time"
)

func TestService(t *testing.T) {
	p, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	q := Request{Caller: command.CLI, Method: "commands.list"}
	if _, err = Call(ctx, p, q); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	started := make(chan struct{})
	stopped := make(chan struct{})
	s, err := Listen(ctx, p, func(ctx context.Context, r Request) (Response, error) {
		if r.Command.Caller != r.Caller {
			t.Error("untrusted caller")
		}
		switch r.Method {
		case "commands.list":
			return Response{Commands: []command.Descriptor{{ID: "core.version"}}}, nil
		case "wait":
			close(started)
			<-ctx.Done()
			close(stopped)
			return Response{}, ctx.Err()
		case "form":
			return Response{}, command.ErrInteractive
		default:
			return Response{}, command.ErrDenied
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out, err := Call(ctx, p, q)
	if err != nil || len(out.Commands) != 1 || out.Commands[0].ID != "core.version" {
		t.Fatal(out, err)
	}
	q.Caller = command.UI
	if _, err = Call(ctx, p, q); Code(err) != "INVALID_ARGUMENT" {
		t.Fatal(err)
	}
	q.Caller = command.MCP
	q.Method = "form"
	if v, e := Call(ctx, p, q); e != nil || v.Outcome == nil || v.Outcome.Type != "requires_interaction" {
		t.Fatal(v, e)
	}
	q.Method = "wait"
	child, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { _, e := Call(child, p, q); done <- e }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("didn't start")
	}
	stop()
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("disconnect did not cancel")
	}
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
