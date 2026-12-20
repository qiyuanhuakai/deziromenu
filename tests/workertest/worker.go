// Package workertest builds private executables for the worker integration tests.
package workertest

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Build checks that the newly linked program starts before measuring a request.
// On Windows the first launch immediately after linking can take several
// seconds on a busy runner. The probe exits, so each job still runs in a new
// process with the production supervisor's full startup and execution deadline.
func Build(t testing.TB) string {
	t.Helper()
	path := build(t, "cmd/deziromenu-worker")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	start := time.Now()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != model.AppName+" "+model.AppVersion {
		t.Fatalf("worker startup check after %s: %v, output %q", time.Since(start), err, out)
	}
	t.Logf("worker startup check took %s", time.Since(start))
	return path
}

// Reply writes launch counts in its own directory. Only the test may start it.
func Reply(t testing.TB) string {
	t.Helper()
	return build(t, "internal/worker/testdata/reply")
}

func build(t testing.TB, pkg string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "deziromenu-worker")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-tags", "moeluanojit", "-o", path, "github.com/qiyuanhuakai/deziromenu/"+pkg)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v: %s", pkg, err, out)
	}
	return path
}
