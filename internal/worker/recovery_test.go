package worker_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func TestInvalidWorkerExitAndRecovery(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "test-reply")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if b, e := exec.Command("go", "build", "-o", exe, "./testdata/reply").CombinedOutput(); e != nil {
		t.Fatalf("fixture: %v %s", e, b)
	}
	s := worker.New(exe)
	defer s.Close()
	var calls atomic.Int32
	invoke := func(ctx context.Context, handler string) (worker.Result, error) {
		return s.Run(ctx, "execute", worker.Job{Handler: handler}, func(context.Context, worker.Call) (any, error) {
			calls.Add(1)
			return nil, errors.New("unexpected call")
		})
	}
	for _, handler := range []string{"crash", "malformed", "oversize", "duplicate", "extra", "mixed", "contradiction", "session", "sequence", "wrong", "hang", "crash_after_result"} {
		t.Run(handler, func(t *testing.T) {
			ctx := t.Context()
			if handler == "hang" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 450*time.Millisecond)
				defer cancel()
			}
			before := calls.Load()
			res, e := invoke(ctx, handler)
			if e == nil || res.Outcome.Type != "" || res.Preview != nil || calls.Load() != before {
				t.Fatalf("accepted %s: %v %+v calls=%d", handler, e, res, calls.Load())
			}
			if errors.Is(e, context.DeadlineExceeded) != (handler == "hang") {
				t.Fatalf("unexpected timeout state: %v", e)
			}
			if stats := s.Stats(); stats.LuaPID != 0 || stats.Admitted != 0 || stats.LastError == "" {
				t.Fatal(stats)
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("untrusted worker reached broker")
	}
	// A normal invocation with the same supervisor still works. No worker
	// stays resident while the next plugin is being selected.
	s.Path = buildWorker(t)
	result, err := s.Run(t.Context(), "execute", worker.Job{Code: []byte(`return "still available"`)}, nil)
	if err != nil || result.Outcome.Text != "still available" || s.Stats().LuaPID != 0 {
		t.Fatal(result, err, s.Stats())
	}
}
