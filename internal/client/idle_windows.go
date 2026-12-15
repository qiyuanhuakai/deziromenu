package client

import "context"

// PauseIdle stops private SeekFS maintenance without evicting caches.
func (c *Client) PauseIdle(ctx context.Context) error {
	return c.ReleaseIdle(ctx, false, false)
}
