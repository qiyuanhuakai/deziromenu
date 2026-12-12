package extractor

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func buildTestWorkerBinary(t *testing.T) string {
	t.Helper()
	binName := "deziromenu-extractor"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	outPath := filepath.Join(t.TempDir(), binName)
	cmd := exec.Command("go", "build", "-o", outPath, "../../cmd/deziromenu-extractor")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build worker binary: %v\n%s", err, string(out))
	}
	return outPath
}

func TestPoolWorkerPDFAndOOXML(t *testing.T) {
	workerBin := buildTestWorkerBinary(t)
	pool := NewPool(PoolConfig{
		MaxWorkers:   1,
		WorkerBinary: workerBin,
		SoftTimeout:  5 * time.Second,
		HardTimeout:  10 * time.Second,
		IdleTimeout:  30 * time.Second,
	})
	defer pool.Close()

	ctx := context.Background()
	fixtures := []struct {
		file    string
		wantSub string
	}{
		{"multipage.pdf", "FlateDecode needle alpha"},
		{"sample.docx", "文档内容检索验证"},
		{"macro.docm", "Confidential Project Header"},
		{"sample.xlsx", "DeziroMenu Enterprise"},
		{"sample.pptx", "Slide Two Roadmap Milestones"},
	}
	for _, tc := range fixtures {
		res, err := pool.Extract(ctx, ExtractRequest{
			NativePath: fixturePath(t, tc.file),
			Priority:   PriorityInteractive,
		})
		if err != nil {
			t.Fatalf("%s worker extract err: %v", tc.file, err)
		}
		if res.Status != StatusOK {
			t.Fatalf("%s status=%s reason=%q, want ok", tc.file, res.Status, res.Reason)
		}
		if !strings.Contains(res.Text, tc.wantSub) {
			t.Errorf("%s text missing %q", tc.file, tc.wantSub)
		}
		if res.HasVerifiedLines {
			t.Errorf("%s must not claim HasVerifiedLines", tc.file)
		}
	}

	if active := pool.ActiveWorkers(); active != 1 {
		t.Errorf("expected 1 warm reusable worker, got %d", active)
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if active := pool.ActiveWorkers(); active != 0 {
		t.Errorf("expected 0 active workers after Close, got %d", active)
	}
}

func TestPoolWorkerHardKillOnCancel_AC_TXT_08(t *testing.T) {
	workerBin := buildTestWorkerBinary(t)
	pool := NewPool(PoolConfig{
		MaxWorkers:   1,
		WorkerBinary: workerBin,
		SoftTimeout:  5 * time.Second,
		HardTimeout:  10 * time.Second,
		IdleTimeout:  30 * time.Second,
	})
	defer pool.Close()

	// Start an unresponsive container parse (30s hang ignoring soft context) and cancel after 150ms.
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	res, err := pool.Extract(ctx, ExtractRequest{
		NativePath: fixturePath(t, "multipage.pdf"),
		Priority:   PriorityInteractive,
		TestHangMS: 30000,
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected cancellation/deadline error for hanging worker")
	}
	if res.Status != StatusTimeout && res.Status != StatusCancelled {
		t.Fatalf("expected timeout/cancelled status, got %s", res.Status)
	}
	if elapsed > 2*time.Second {
		t.Errorf("hard kill took too long (%v); unresponsive worker was not terminated promptly", elapsed)
	}
	if active := pool.ActiveWorkers(); active != 0 {
		t.Errorf("killed worker leaked! ActiveWorkers() = %d, want 0", active)
	}

	// Pool must seamlessly recover on next request by spawning a fresh worker.
	okRes, okErr := pool.Extract(context.Background(), ExtractRequest{
		NativePath: fixturePath(t, "multipage.pdf"),
		Priority:   PriorityInteractive,
	})
	if okErr != nil || okRes.Status != StatusOK {
		t.Fatalf("post-kill recovery extract failed: status=%s err=%v", okRes.Status, okErr)
	}
}

func TestPoolWorkerHardTimeout_AC_TXT_08(t *testing.T) {
	workerBin := buildTestWorkerBinary(t)
	pool := NewPool(PoolConfig{
		MaxWorkers:   1,
		WorkerBinary: workerBin,
		SoftTimeout:  100 * time.Millisecond,
		HardTimeout:  300 * time.Millisecond,
		IdleTimeout:  30 * time.Second,
	})
	defer pool.Close()

	start := time.Now()
	res, err := pool.Extract(context.Background(), ExtractRequest{
		NativePath: fixturePath(t, "sample.docx"),
		TestHangMS: 20000,
	})
	elapsed := time.Since(start)

	if err == nil || res.Status != StatusTimeout {
		t.Fatalf("expected hard timeout StatusTimeout, got status=%s err=%v", res.Status, err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("hard timeout took too long: %v", elapsed)
	}
	if active := pool.ActiveWorkers(); active != 0 {
		t.Errorf("expected 0 active workers after hard timeout kill, got %d", active)
	}
}

func TestPoolWorkerIdleAutoExit(t *testing.T) {
	workerBin := buildTestWorkerBinary(t)
	pool := NewPool(PoolConfig{
		MaxWorkers:   1,
		WorkerBinary: workerBin,
		IdleTimeout:  300 * time.Millisecond,
	})
	defer pool.Close()

	res, err := pool.Extract(context.Background(), ExtractRequest{
		NativePath: fixturePath(t, "multipage.pdf"),
	})
	if err != nil || res.Status != StatusOK {
		t.Fatalf("initial extract failed: status=%s err=%v", res.Status, err)
	}
	if pool.ActiveWorkers() != 1 {
		t.Fatalf("expected 1 active worker immediately after extract, got %d", pool.ActiveWorkers())
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if pool.ActiveWorkers() == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("worker did not auto-exit after IdleTimeout; ActiveWorkers()=%d", pool.ActiveWorkers())
}

func TestPoolPriorityInteractiveOverBackground(t *testing.T) {
	// Directly test the priorityLimiter used by Pool to guarantee deterministic ordering
	// without flaky wall-clock timing.
	lim := newPriorityLimiter(1)
	defer lim.Close()

	if err := lim.Acquire(context.Background(), PriorityBackground); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var order []string
	var wg sync.WaitGroup

	// Queue 2 background waiters first.
	for i := 0; i < 2; i++ {
		label := "bg"
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := lim.Acquire(context.Background(), PriorityBackground); err != nil {
				return
			}
			mu.Lock()
			order = append(order, label)
			mu.Unlock()
			lim.Release()
		}()
	}
	// Give background goroutines a moment to enqueue.
	time.Sleep(30 * time.Millisecond)

	// Queue 1 interactive waiter AFTER background waiters.
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := lim.Acquire(context.Background(), PriorityInteractive); err != nil {
			return
		}
		mu.Lock()
		order = append(order, "interactive")
		mu.Unlock()
		lim.Release()
	}()
	time.Sleep(30 * time.Millisecond)

	// Release the initial slot: interactive MUST run first!
	lim.Release()
	wg.Wait()

	if len(order) != 3 || order[0] != "interactive" {
		t.Fatalf("expected interactive task to preempt queued background tasks, got order %v", order)
	}
}

func TestPoolConcurrencyStressRace(t *testing.T) {
	workerBin := buildTestWorkerBinary(t)
	pool := NewPool(PoolConfig{
		MaxWorkers:   2,
		WorkerBinary: workerBin,
		SoftTimeout:  5 * time.Second,
		HardTimeout:  10 * time.Second,
		IdleTimeout:  5 * time.Second,
	})
	defer pool.Close()

	files := []string{
		"utf8.txt", "sample.html", "multipage.pdf", "sample.docx",
		"sample.xlsx", "sample.pptx", "encrypted.pdf", "arbitrary.zip",
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			pri := PriorityBackground
			if i%3 == 0 {
				pri = PriorityInteractive
			}
			res, err := pool.Extract(context.Background(), ExtractRequest{
				NativePath: fixturePath(t, files[i%len(files)]),
				Priority:   pri,
			})
			if err != nil {
				t.Errorf("task %d unexpected error: %v", i, err)
				return
			}
			if res == nil || res.Status == "" {
				t.Errorf("task %d empty result", i)
			}
		}()
	}
	wg.Wait()

	if err := pool.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if active := pool.ActiveWorkers(); active != 0 {
		t.Errorf("expected 0 workers after stress close, got %d", active)
	}
}
