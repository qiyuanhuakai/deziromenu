package mygoui

import (
	"strings"

	"golang.org/x/sys/windows"
)

func parseLaunchArgs(raw string) []string {
	args, err := windows.DecomposeCommandLine("app " + raw)
	if err != nil || len(args) < 2 {
		return nil
	}
	return args[1:]
}
func formatLaunchArgs(args []string) string {
	return strings.TrimSpace(strings.TrimPrefix(windows.ComposeCommandLine(append([]string{"app"}, args...)), "app"))
}
