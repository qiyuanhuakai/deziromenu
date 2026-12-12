//go:build windows

package native

import (
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	winport "github.com/qiyuanhuakai/deziromenu/internal/desktop/windows"
)

// New constructs the native Windows DesktopPort implementation.
func New(opts desktop.PortOptions) desktop.DesktopPort {
	return winport.NewPort(opts)
}
