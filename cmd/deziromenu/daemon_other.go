//go:build !windows

package main

import "os/exec"

func configureDaemonCmd(_ *exec.Cmd) {}
