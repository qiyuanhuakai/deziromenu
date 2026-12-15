//go:build !windows && !linux

package taskbar

// Non-Windows compositors control the order of taskbar items.
type Icon struct{}

func (*Icon) Configure(string, []byte, Callbacks) {}
func (*Icon) Native() bool                        { return true }
func (*Icon) Close()                              {}
