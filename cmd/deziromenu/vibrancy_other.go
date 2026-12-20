//go:build !windows && !linux

package main

func applyLiquidGlassBackdrop(_ uintptr) bool { return false }

func clearLiquidGlassBackdrop(_ uintptr) bool { return false }
