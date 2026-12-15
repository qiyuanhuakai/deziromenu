//go:build !windows

package main

import (
	"context"
	"os/exec"
	"sync"
	"time"
)

func setProcessAppUserModelID(_ string) {}

func configureDaemonCmd(_ *exec.Cmd) {}

type daemonSupervisor struct {
	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

func newDaemonSupervisor() *daemonSupervisor {
	return &daemonSupervisor{}
}

func (s *daemonSupervisor) JobActive() bool {
	return s != nil
}

func (s *daemonSupervisor) Track(cmd *exec.Cmd) {
	if s == nil || cmd == nil || cmd.Process == nil {
		return
	}
	done := make(chan struct{})
	s.mu.Lock()
	s.cmd = cmd
	s.done = done
	s.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
}

func (s *daemonSupervisor) TerminateAndClose(graceWait time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	cmd := s.cmd
	done := s.done
	s.mu.Unlock()

	if done != nil && graceWait > 0 {
		select {
		case <-done:
		case <-time.After(graceWait):
		}
	}
	if cmd != nil && cmd.Process != nil {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
		}
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func endManagedSeekFS(profile string, stop bool) error { return nil }

func needsNTFSConsent(context.Context, string) bool { return false }
