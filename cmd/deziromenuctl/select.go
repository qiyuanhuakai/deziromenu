package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/selector"
)

// The child never supplies the output text. Its only possible result is one
// validated zero-based index into the original stdin, or -1 for cancellation.
func cmdSelect(cfg cliConfig, args []string, r io.Reader) int {
	return cmdSelectContext(context.Background(), cfg, args, r)
}
func cmdSelectContext(parent context.Context, cfg cliConfig, args []string, r io.Reader) int {
	fail := func(err error, status int) int {
		if cfg.jsonOut {
			_ = writeJSON(cfg.stderr, map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintln(cfg.stderr, err)
		}
		return status
	}
	fs := flag.NewFlagSet("select", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	prompt := fs.String("prompt", "", "selector title")
	query := fs.String("query", "", "initial filter")
	if fs.Parse(args) != nil || fs.NArg() != 0 || cfg.startMenu {
		return fail(selector.ErrInvalid, 2)
	}
	input, rows, err := selector.Read(r, *prompt, *query)
	if err != nil {
		return fail(err, 2)
	}
	if len(rows) == 0 {
		return 1
	}
	if runtime.GOOS == "linux" && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		return fail(selector.ErrGUI, 3)
	}
	exe, e := os.Executable()
	if e != nil {
		return fail(selector.ErrGUI, 3)
	}
	name := "deziromenu"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	ctx, cancel := signal.NotifyContext(parent, os.Interrupt)
	defer cancel()
	n, e := invokeSelector(ctx, filepath.Join(filepath.Dir(exe), name), input)
	if errors.Is(e, context.Canceled) {
		return 1
	}
	if e != nil || n < -1 || n >= len(rows) {
		return fail(selector.ErrGUI, 3)
	}
	if n < 0 {
		return 1
	}
	if cfg.jsonOut {
		return writeJSON(cfg.stdout, selector.Selection{Index: n, Text: rows[n]})
	}
	if _, e = fmt.Fprintln(cfg.stdout, rows[n]); e != nil {
		return 3
	}
	return 0
}

type indexBuffer struct{ b bytes.Buffer }

func (w *indexBuffer) Write(data []byte) (int, error) {
	if len(data) > 32-w.b.Len() {
		return 0, selector.ErrGUI
	}
	return w.b.Write(data)
}

func invokeSelector(ctx context.Context, exe string, in selector.Input) (int, error) {
	cmd := exec.CommandContext(ctx, exe, "--selector-child")
	var selected indexBuffer
	cmd.Stdout = &selected
	stdin, e := cmd.StdinPipe()
	if e != nil {
		return -1, e
	}
	defer stdin.Close()
	if e = cmd.Start(); e != nil {
		return -1, e
	}
	if e = selector.Send(stdin, in); e != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return -1, e
	}
	if e = cmd.Wait(); ctx.Err() != nil {
		return -1, ctx.Err()
	} else if e != nil {
		return -1, e
	}
	return strconv.Atoi(strings.TrimSpace(selected.b.String()))
}
