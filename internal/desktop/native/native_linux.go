//go:build linux

package native

import (
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	linuxport "github.com/qiyuanhuakai/deziromenu/internal/desktop/linux"
)

// New constructs the native Linux DesktopPort implementation.
func New(opts desktop.PortOptions) desktop.DesktopPort {
	return linuxport.NewPort(opts)
}
