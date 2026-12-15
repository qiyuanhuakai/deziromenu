package gittool

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func TestGitProbeAndPin(t *testing.T) {
	if worker.ElevatedHost() {
		t.Skip("normal user required")
	}
	image, e := exec.LookPath("git")
	if e != nil {
		t.Skip("Git unavailable on host")
	}
	scope, digest, e := Probe(t.Context(), image, nil)
	if e != nil || len(digest) != 64 || scope.Root != image {
		t.Fatalf("probe: %v", e)
	}
	job := worker.Job{File: image, Plugin: scope.Identity, Revision: digest}
	result, e := Run(t.Context(), worker.GitVersionMethod, job, nil)
	if e != nil || !strings.HasPrefix(result.Outcome.Text, "git version ") {
		t.Fatalf("%+v %v", result, e)
	}
	t.Log(result.Outcome.Text)
	job.Revision = strings.Repeat("0", 64)
	if _, e := Run(t.Context(), worker.GitVersionMethod, job, nil); !errors.Is(e, command.ErrStale) {
		t.Fatal("digest mismatch accepted")
	}
	job.Revision = digest
	job.Args = map[string]any{"args": []any{"status"}}
	if _, e := Run(t.Context(), worker.GitVersionMethod, job, nil); !errors.Is(e, command.ErrDenied) {
		t.Fatal("unexpected argument accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, e := Probe(ctx, image, nil); !errors.Is(e, context.Canceled) {
		t.Fatal("cancel ignored")
	}
	if _, _, e := Probe(t.Context(), image, []string{filepath.Dir(image)}); !errors.Is(e, ErrUnavailable) {
		t.Fatal("protected directory")
	}
}
func TestGitProbeMissingAndBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "git")
	if _, _, e := Probe(t.Context(), path, nil); e == nil {
		t.Fatal("missing binary accepted")
	}
	if err := os.WriteFile(path, []byte("plain text"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, e := Probe(t.Context(), path, nil); e == nil {
		t.Fatal("non-executable image")
	}
	var out output
	if _, e := io.Copy(&out, bytes.NewReader(make([]byte, 4097))); !errors.Is(e, command.ErrLimit) || !out.overflow || out.buf.Len() > 4096 {
		t.Fatal("output unbounded")
	}
}
