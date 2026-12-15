package mygoui

import (
	"container/list"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Static SVG glyphs used across the launcher chrome (rendered via MyGo vector icons).
var (
	glyphApp       = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/></svg>`))
	glyphFile      = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg>`))
	glyphFolder    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z"/></svg>`))
	glyphContent   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><line x1="8" y1="13" x2="16" y2="13"/><line x1="8" y1="17" x2="14" y2="17"/></svg>`))
	glyphSettings  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.68 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 9 4.68a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>`))
	glyphDiag      = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="22 12 18 12 15 21 9 3 6 12 2 12"/></svg>`))
	glyphPin       = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V17h14v-1.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V6h1a2 2 0 0 0 0-4H8a2 2 0 0 0 0 4h1v4.76z"/></svg>`))
	glyphCode      = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/></svg>`))
	glyphImage     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8.5" cy="8.5" r="1.5"/><polyline points="21 15 16 10 5 21"/></svg>`))
	glyphArchive   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 8v13H3V8"/><path d="M1 3h22v5H1z"/><line x1="10" y1="12" x2="14" y2="12"/></svg>`))
	glyphMedia     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polygon points="5 3 19 12 5 21 5 3"/></svg>`))
	glyphWarning   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>`))
	glyphPlus      = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="12" y1="5" x2="12" y2="19"/><line x1="5" y1="12" x2="19" y2="12"/></svg>`))
	glyphIncognito = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94"/><path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19"/><line x1="1" y1="1" x2="23" y2="23"/></svg>`))
	_              = controls.Kit{}
	_              = theme.Tokens{}
)

// GlyphForItem selects an appropriate vector fallback icon based on SearchItemKind and TypeGroup.
func GlyphForItem(kind model.SearchItemKind, tg model.TypeGroup) *ui.SVG {
	switch kind {
	case model.ItemKindApp:
		return glyphApp
	case model.ItemKindFolder:
		return glyphFolder
	case model.ItemKindContentHit:
		return glyphContent
	}
	switch tg {
	case model.TypeGroupFolder:
		return glyphFolder
	case model.TypeGroupApp:
		return glyphApp
	case model.TypeGroupCode:
		return glyphCode
	case model.TypeGroupImage:
		return glyphImage
	case model.TypeGroupArchive:
		return glyphArchive
	case model.TypeGroupAudio, model.TypeGroupVideo:
		return glyphMedia
	case model.TypeGroupDocument:
		return glyphContent
	default:
		return glyphFile
	}
}

// TextureCache is a bounded LRU cache of decoded icon images enforcing the Spec §15.2 GPU texture budget (32 MiB).
// Call ReleaseAll() when the launcher panel hides (Spec §9.3) so unused GPU textures are freed immediately.
type TextureCache struct {
	mu       sync.Mutex
	maxBytes int64
	curBytes int64
	ll       *list.List
	items    map[string]*list.Element
}

type textureEntry struct {
	key   string
	bmp   *ui.Bitmap
	bytes int64
}

// DefaultTextureCacheMaxBytes caps decoded GPU icon bitmaps at 12 MiB (v0.1.6 REG-042).
const DefaultTextureCacheMaxBytes = 12 * 1024 * 1024

// NewTextureCache creates a bounded icon texture cache. Defaults to 12 MiB if maxBytes <= 0.
func NewTextureCache(maxBytes int64) *TextureCache {
	if maxBytes <= 0 {
		maxBytes = DefaultTextureCacheMaxBytes
	}
	return &TextureCache{
		maxBytes: maxBytes,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

// Get retrieves a cached icon bitmap by key (keyed by target+DPI+theme per Spec §9.3).
func (c *TextureCache) Get(key string) (*ui.Bitmap, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		return elem.Value.(*textureEntry).bmp, true
	}
	return nil, false
}

// PutPNG decodes PNG icon bytes into a compact 48px scaled GPU-ready *ui.Bitmap within the 12 MiB texture budget (v0.1.6 REG-042).
func (c *TextureCache) PutPNG(key string, data []byte) (*ui.Bitmap, bool) {
	if len(data) == 0 {
		return nil, false
	}
	bmp, err := ui.DecodeBitmapScaled(data, 48)
	if err != nil || bmp == nil {
		return nil, false
	}
	w, h := ui.ImageSize(bmp)
	estBytes := int64(w) * int64(h) * 4
	if estBytes <= 0 {
		estBytes = 4096
	}
	c.Put(key, bmp, estBytes)
	return bmp, true
}

// Put stores a bitmap with its estimated RGBA texture byte footprint, evicting LRU entries as needed.
func (c *TextureCache) Put(key string, bmp *ui.Bitmap, estBytes int64) {
	if bmp == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if estBytes > c.maxBytes {
		return
	}
	if elem, ok := c.items[key]; ok {
		old := elem.Value.(*textureEntry)
		c.curBytes -= old.bytes
		old.bmp = bmp
		old.bytes = estBytes
		c.curBytes += estBytes
		c.ll.MoveToFront(elem)
	} else {
		elem := c.ll.PushFront(&textureEntry{key: key, bmp: bmp, bytes: estBytes})
		c.items[key] = elem
		c.curBytes += estBytes
	}
	c.evictLocked()
}

func (c *TextureCache) setBudget(bytes int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxBytes = bytes
	c.evictLocked()
}

func (c *TextureCache) evictLocked() {
	for c.curBytes > c.maxBytes && c.ll.Len() > 0 {
		back := c.ll.Back()
		ent := back.Value.(*textureEntry)
		c.ll.Remove(back)
		delete(c.items, ent.key)
		c.curBytes -= ent.bytes
	}
}

// ReleaseAll clears all cached textures (invoked when the panel hides per Spec §9.3).
func (c *TextureCache) ReleaseAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	clear(c.items)
	c.curBytes = 0
}

// Bytes returns the current estimated GPU texture memory held in the cache.
func (c *TextureCache) Bytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curBytes
}

// BudgetBytes returns the configured GPU texture budget in bytes.
func (c *TextureCache) BudgetBytes() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.maxBytes
}
