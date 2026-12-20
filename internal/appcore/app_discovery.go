package appcore

import (
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
)

const appChangeDelay = 600 * time.Millisecond

// refreshAppsIfNeededLocked also drains a queued change when a show or a
// menu request wins the event loop's select just ahead of the notification.
func (c *Core) refreshAppsIfNeededLocked() {
	select {
	case <-c.appChanges:
		c.deferredDiscovery = true
	default:
	}
	if c.deferredDiscovery {
		c.spawnAppDiscovery()
	}
}

func (c *Core) spawnAppDiscovery() {
	c.deferredDiscovery = false
	c.appRefreshAfter = nil
	if c.catalogReady != nil {
		// Do not race two OS enumerations and let an older result win.
		c.appRescan = true
		return
	}
	c.catalogReady = make(chan struct{})
	c.startCatalogReadLocked()
}

func (c *Core) startCatalogReadLocked() {
	ctx := c.loopCtx
	go func() {
		// Subscribe before reading, including on the very first (deferred)
		// show. The application can change while enumeration is in progress.
		c.appWatchOnce.Do(func() {
			if source, ok := c.desktop.(desktop.AppChangeSource); ok {
				source.WatchAppChanges(ctx, func() {
					select {
					case c.appChanges <- struct{}{}:
					default:
					}
				})
			}
		})
		apps, err := c.desktop.DiscoverApps(ctx)
		c.emitInternal(internalEvent{
			kind:           evAppsDiscovered,
			discoveredApps: apps,
			err:            err,
		})
	}()
}

func (c *Core) finishAppDiscoveryLocked() {
	// A direct request (including a waiting CLI caller) must be served
	// even after hiding. Automatic work can wait for the next summon.
	if c.appRescan || (c.deferredDiscovery && !c.panelHidden && c.appRefreshAfter == nil) {
		c.appRescan = false
		c.deferredDiscovery = false
		c.appRefreshAfter = nil
		c.startCatalogReadLocked()
		return
	}
	close(c.catalogReady)
	c.catalogReady = nil
}
