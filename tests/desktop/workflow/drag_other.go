//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
)

func driveDrag(ctx context.Context, _ uintptr, rowY int32, op, _, first, second string) error {
	cmd := exec.CommandContext(ctx, "bash", "tests/docker/workflow-drag.sh", op, first, second, strconv.Itoa(int(rowY)))
	cmd.Stderr, cmd.Stdout = os.Stderr, os.Stdout
	return cmd.Run()
}
