//go:build !windows && !linux

package main

func applyCoveBlur(_ uintptr) bool { return false }

func clearSystemBlur(_ uintptr) bool { return false }

type backdropClip struct{}

func (*backdropClip) active() bool                 { return false }
func (*backdropClip) enable(_ uintptr, _ int) bool { return false }
func (*backdropClip) resize(_ uintptr) bool        { return false }
func (*backdropClip) reset(_ uintptr)              {}
