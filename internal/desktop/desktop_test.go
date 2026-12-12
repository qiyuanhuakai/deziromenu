package desktop

import (
	"bytes"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestIconCacheBoundedLRUAndCompositeKeys(t *testing.T) {
	cache := NewIconCache(340)

	reqLight := IconRequest{Key: "app1", Size: 32, DPI: 1.0, Theme: "light"}
	reqDark := IconRequest{Key: "app1", Size: 32, DPI: 1.0, Theme: "dark"}
	reqHiDPI := IconRequest{Key: "app1", Size: 32, DPI: 2.0, Theme: "light"}

	if CacheKey(reqLight) == CacheKey(reqDark) {
		t.Fatalf("expected distinct keys for light vs dark theme")
	}
	if CacheKey(reqLight) == CacheKey(reqHiDPI) {
		t.Fatalf("expected distinct keys for 1x vs 2x DPI")
	}

	d1 := IconData{Bytes: bytes.Repeat([]byte("a"), 60), Format: "png", Width: 32, Height: 32}
	d2 := IconData{Bytes: bytes.Repeat([]byte("b"), 60), Format: "png", Width: 32, Height: 32}
	d3 := IconData{Bytes: bytes.Repeat([]byte("c"), 60), Format: "png", Width: 32, Height: 32}

	cache.Put(CacheKey(reqLight), d1)
	cache.Put(CacheKey(reqDark), d2)
	// Promote reqLight to MRU.
	got, ok := cache.Get(CacheKey(reqLight))
	if !ok || !bytes.Equal(got.Bytes, d1.Bytes) {
		t.Fatalf("expected hit for reqLight")
	}

	// Inserting d3 should evict LRU (reqDark), keeping usedBytes <= maxBytes.
	cache.Put(CacheKey(reqHiDPI), d3)
	stats := cache.Stats()
	if stats.UsedBytes > stats.MaxBytes {
		t.Fatalf("cache exceeded bound: used=%d max=%d", stats.UsedBytes, stats.MaxBytes)
	}
	if stats.Evictions == 0 {
		t.Fatalf("expected at least 1 LRU eviction")
	}
	if _, ok := cache.Get(CacheKey(reqDark)); ok {
		t.Fatalf("expected LRU entry reqDark to be evicted")
	}
	if _, ok := cache.Get(CacheKey(reqLight)); !ok {
		t.Fatalf("expected promoted MRU entry reqLight to remain cached")
	}

	// Oversized single entry must be rejected rather than overflowing budget.
	oversized := IconData{Bytes: bytes.Repeat([]byte("x"), 512)}
	cache.Put("huge", oversized)
	if _, ok := cache.Get("huge"); ok {
		t.Fatalf("expected oversized icon not to be cached")
	}

	// ShrinkTo trims cache cleanly on panel hide.
	cache.ShrinkTo(0)
	if cache.Stats().Entries != 0 || cache.Stats().UsedBytes != 0 {
		t.Fatalf("expected empty cache after ShrinkTo(0), got %+v", cache.Stats())
	}
}

func TestHotkeyManagerStateMachine(t *testing.T) {
	hm := NewHotkeyManager("")
	if hm.Status().CustomCommand != DefaultCustomShortcutCommand {
		t.Fatalf("expected default custom command %q, got %q", DefaultCustomShortcutCommand, hm.Status().CustomCommand)
	}

	var transitions []model.HotkeyState
	hm.OnStatusChange(func(st HotkeyStatus) {
		transitions = append(transitions, st.State)
	})

	st := hm.BeginRegistering("Alt+Space", true)
	if st.State != model.HotkeyRegistering || !hm.WasPortalPrompted() {
		t.Fatalf("expected Registering with PortalPrompted=true, got %+v", st)
	}

	// Wayland portal decline -> Unbound (empty bound keys).
	st = hm.HandleWaylandPortalKeys("")
	if st.State != model.HotkeyUnbound || st.Bound != "" {
		t.Fatalf("expected Unbound on empty portal keys, got %+v", st)
	}

	// Wayland portal grant -> Active with actual desktop-bound keys.
	st = hm.HandleWaylandPortalKeys("Ctrl+Alt+Space")
	if st.State != model.HotkeyActive || st.Bound != "Ctrl+Alt+Space" {
		t.Fatalf("expected Active with Ctrl+Alt+Space, got %+v", st)
	}

	st = hm.SetConflict("Alt+Space", "already in use")
	if st.State != model.HotkeyConflict {
		t.Fatalf("expected Conflict, got %+v", st)
	}

	st = hm.SetUnavailable("no portal")
	if st.State != model.HotkeyUnavailable {
		t.Fatalf("expected Unavailable, got %+v", st)
	}

	st = hm.SetError("dbus timeout")
	if st.State != model.HotkeyError {
		t.Fatalf("expected Error, got %+v", st)
	}

	if len(transitions) != 6 {
		t.Fatalf("expected 6 transitions across all 6 states, got %d: %v", len(transitions), transitions)
	}
}

func TestFormatCopyPayloadACT002(t *testing.T) {
	// Raw native path with special chars: NO shell quotes added.
	special := `/home/user/my "file"; $HOME/-dash.txt`
	got, err := FormatCopyPayload(model.ActionCopyPath, special, nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != special {
		t.Fatalf("expected raw unquoted path %q, got %q", special, got)
	}

	// Virtual AppsFolder path must be rejected for CopyPath and supported for CopyAppID.
	if _, err := FormatCopyPayload(model.ActionCopyPath, `shell:AppsFolder\Microsoft.WindowsCalculator_8wekyb3d8bbwe!App`, nil, "Microsoft.WindowsCalculator_8wekyb3d8bbwe!App"); err == nil {
		t.Fatalf("expected virtual AppsFolder path to fail CopyPath")
	}
	appID, err := FormatCopyPayload(model.ActionCopyAppID, `shell:AppsFolder\Microsoft.WindowsCalculator_8wekyb3d8bbwe!App`, nil, "Microsoft.WindowsCalculator_8wekyb3d8bbwe!App")
	if err != nil || appID != "Microsoft.WindowsCalculator_8wekyb3d8bbwe!App" {
		t.Fatalf("expected CopyAppID to return AUMID, got %q err=%v", appID, err)
	}

	// Non-UTF-8 Linux native bytes must NOT be silently mangled into Unicode replacement chars.
	invalidUTF8 := []byte{'/', 't', 'm', 'p', '/', 0xff, 0xfe, '.', 't', 'x', 't'}
	if _, err := FormatCopyPayload(model.ActionCopyPath, "", invalidUTF8, ""); err == nil {
		t.Fatalf("expected error for non-UTF-8 native path bytes")
	}

	// Explicit URI & QuotedPath options work cleanly across both Windows & Linux (including UNC and POSIX literal '\').
	uri, err := FormatCopyPayload(model.ActionCopyURI, `C:\Work\annual report.pdf`, nil, "")
	if err != nil || uri != "file:///C:/Work/annual%20report.pdf" {
		t.Fatalf("unexpected Windows file URI: %q err=%v", uri, err)
	}
	uncURI, err := FormatCopyPayload(model.ActionCopyURI, `\\fileserver\share\q1 report.pdf`, nil, "")
	if err != nil || uncURI != "file://fileserver/share/q1%20report.pdf" {
		t.Fatalf("unexpected UNC file URI: %q err=%v", uncURI, err)
	}
	posixBackslashURI, err := FormatCopyPayload(model.ActionCopyURI, `/tmp/a\b.txt`, nil, "")
	if err != nil || posixBackslashURI != "file:///tmp/a%5Cb.txt" {
		t.Fatalf("expected POSIX literal backslash preserved in URI, got %q err=%v", posixBackslashURI, err)
	}
	quoted, err := FormatCopyPayload(model.ActionCopyQuotedPath, `C:\Work\annual report.pdf`, nil, "")
	if err != nil || quoted != `"C:\Work\annual report.pdf"` {
		t.Fatalf("unexpected quoted path: %q err=%v", quoted, err)
	}
}
