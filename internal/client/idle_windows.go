package client

import (
	"context"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// PauseIdle stops private SeekFS maintenance without evicting caches.
func (c *Client) PauseIdle(ctx context.Context) error {
	return c.ReleaseIdle(ctx, false, false)
}

// PauseUntil transfers one cancellable deadline to a supporting Windows
// daemon. Only an explicit acknowledgement suppresses the legacy timer.
// ctx lasts until the panel reopens, its profile changes or the app exits.
func (c *Client) PauseUntil(ctx context.Context, deadline time.Time, unload bool) (bool, error) {
	var result protocol.MemoryTrimResult
	after := time.Until(deadline)
	if after <= 0 {
		return false, context.DeadlineExceeded
	}
	req, cancel := context.WithTimeout(ctx, min(after, 2*time.Second))
	defer cancel()
	err := c.callConnected(req, protocol.MethodMemoryTrim, protocol.MemoryTrimParams{
		PanelHidden: true, ReleaseAfterMS: max(1, (after + time.Millisecond - 1).Milliseconds()), ReleaseWorkers: unload,
	}, &result)
	if err != nil || result.ReleaseID == "" {
		return false, err
	}
	context.AfterFunc(ctx, func() {
		if time.Now().Before(deadline) {
			c.cancelConnected(result.ReleaseID)
		}
	})
	return true, nil
}
