package linux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestStartAndReap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cmd := exec.Command("/bin/true")
	if e := startAndReap(ctx, cmd); !errors.Is(e, context.Canceled) || cmd.Process != nil {
		t.Fatal("launched a cancelled request", e)
	}
	if e := startAndReap(context.Background(), cmd); e != nil {
		t.Fatal(e)
	}
	proc := fmt.Sprintf("/proc/%d", cmd.Process.Pid)
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		if _, e := os.Stat(proc); os.IsNotExist(e) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("child still registered", proc)
}
