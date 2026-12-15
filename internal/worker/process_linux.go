package worker

import (
	"os"
	"os/exec"
	"syscall"
)

func configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
func contain(cmd *exec.Cmd) (func(), func(), error) {
	return func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }, func() {}, nil
}

func ElevatedHost() bool {
	return os.Geteuid() == 0 || os.Geteuid() != os.Getuid() || os.Getegid() != os.Getgid()
}
