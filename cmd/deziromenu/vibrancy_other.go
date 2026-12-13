//go:build !windows

package main

func applyLiquidGlassBackdrop(_ uintptr, _ bool) {}

func clearLiquidGlassBackdrop(_ uintptr) bool { return false }
