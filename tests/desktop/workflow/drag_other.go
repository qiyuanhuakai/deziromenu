//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
)

func driveDrag(ctx context.Context, _ uintptr, op, _, first, second string) error {
	cmd := exec.CommandContext(ctx, "bash", "tests/docker/workflow-drag.sh", op, first, second)
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	return cmd.Run()
}
