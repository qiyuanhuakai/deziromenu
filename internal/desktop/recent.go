package desktop

import (
	"context"
	"time"
)

// RecentFile describes a local document already known to the desktop.
// Implementations read only the OS history metadata, never a document body.
type RecentFile struct {
	Path string
	Used time.Time
}
type RecentFilesProvider interface {
	RecentFiles(context.Context, int) []RecentFile
}
