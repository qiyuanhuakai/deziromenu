//go:build !windows

package mygoui

import "strings"

func parseLaunchArgs(raw string) []string   { return strings.Fields(raw) }
func formatLaunchArgs(args []string) string { return strings.Join(args, " ") }
