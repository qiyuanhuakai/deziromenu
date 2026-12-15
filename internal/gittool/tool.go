// Package gittool implements one fixed, explicitly authorized command.
// The only input from the trusted parent identifies a pinned Git executable.
// No arguments, environment, working directory or input come from Lua.
package gittool

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

var ErrUnavailable = errors.New("TOOL_UNAVAILABLE")

const imageLimit = 64 << 20

func inspect(ctx context.Context, name string, protected []string) (capfs.Scope, *os.File, string, error) {
	var zero capfs.Scope
	if worker.ElevatedHost() {
		return zero, nil, "", command.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		return zero, nil, "", err
	}
	s, f, e := capfs.OpenGit(name, protected)
	if e != nil {
		return zero, nil, "", ErrUnavailable
	}
	fail := func(err error) (capfs.Scope, *os.File, string, error) { _ = f.Close(); return zero, nil, "", err }
	f, e = lockImage(f, name)
	if e != nil {
		return zero, nil, "", ErrUnavailable
	}
	st, e := f.Stat()
	if e != nil || st.Size() < 4 || st.Size() > imageLimit || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || !nativeImage(f, st) {
		return fail(ErrUnavailable)
	}
	h := sha256.New()
	r := io.NewSectionReader(f, 0, st.Size())
	var b [32 << 10]byte
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		n, e := r.Read(b[:])
		if n > 0 {
			total += int64(n)
			_, _ = h.Write(b[:n])
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return fail(ErrUnavailable)
		}
	}
	post, e := f.Stat()
	if e != nil || post.Size() != st.Size() || !post.ModTime().Equal(st.ModTime()) || total != st.Size() {
		return fail(command.ErrStale)
	}
	return s, f, hex.EncodeToString(h.Sum(nil)), nil
}

// Probe checks a dependency without running it.
func Probe(ctx context.Context, name string, protected []string) (capfs.Scope, string, error) {
	s, f, sum, e := inspect(ctx, name, protected)
	if f != nil {
		_ = f.Close()
	}
	return s, sum, e
}

type output struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *output) Write(p []byte) (int, error) {
	if len(p) > 4096-b.buf.Len() {
		b.overflow = true
		return 0, command.ErrLimit
	}
	return b.buf.Write(p)
}

func Run(ctx context.Context, method string, j worker.Job, _ worker.Broker) (worker.Result, error) {
	var zero worker.Result
	if method != worker.GitVersionMethod || j.Plugin == "" || len(j.Revision) != 64 || j.Args != nil || j.Context != nil || len(j.Code) != 0 || len(j.Modules) != 0 || j.Handler != "" {
		return zero, command.ErrDenied
	}
	ctx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	s, f, sum, e := inspect(ctx, j.File, nil)
	if e != nil {
		return zero, e
	}
	defer f.Close()
	if s.Identity != j.Plugin || sum != j.Revision {
		return zero, command.ErrStale
	}
	cmd := exec.CommandContext(ctx, j.File, "--version")
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	cmd.Dir = filepath.Dir(j.File)
	cmd.WaitDelay = 100 * time.Millisecond
	if !pin(cmd, f) {
		return zero, command.ErrStale
	}
	var out output
	cmd.Stdout = &out
	e = cmd.Run()
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	if out.overflow {
		return zero, command.ErrLimit
	}
	version := strings.TrimSpace(out.buf.String())
	if e != nil || !utf8.ValidString(version) || !strings.HasPrefix(version, "git version ") || strings.IndexFunc(version, func(ch rune) bool { return unicode.IsControl(ch) || unicode.Is(unicode.Cf, ch) }) >= 0 {
		return zero, ErrUnavailable
	}
	return worker.Result{Outcome: command.Outcome{Type: "text", Text: version}}, nil
}
