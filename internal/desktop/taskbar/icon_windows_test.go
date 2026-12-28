package taskbar

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

// Run on an interactive Windows desktop. Only our own HWND receives test
// messages. No mouse input, focus transfer or changes to Explorer settings.
func TestDesktopButton(t *testing.T) {
	if os.Getenv("DEZIROMENU_DESKTOP_TEST") != "1" {
		t.Skip("requires the primary Windows taskbar")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	scale := user.NewProc("SetThreadDpiAwarenessContext")
	old, _, _ := scale.Call(^uintptr(3))
	if old != 0 {
		defer scale.Call(old)
	}
	var buf bytes.Buffer
	picture := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < len(picture.Pix); i += 4 {
		picture.Pix[i+2] = 0xf2
		picture.Pix[i+3] = 0xff
	}
	if err := png.Encode(&buf, picture); err != nil {
		t.Fatal(err)
	}
	var b Icon
	var clicks []bool
	fn := Callbacks{Activate: func(lp bool) { clicks = append(clicks, lp) }}
	defer b.Close()
	b.Configure("center", buf.Bytes(), fn)
	if b.hwnd == 0 {
		t.Fatal("cannot create button")
	}
	peek, dispatch := user.NewProc("PeekMessageW"), user.NewProc("DispatchMessageW")
	for end := time.Now().Add(4 * time.Second); b.measuring() && time.Now().Before(end); {
		var msg [64]byte
		if ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1); ok != 0 {
			dispatch.Call(uintptr(unsafe.Pointer(&msg)))
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if b.Native() || b.slot.Empty() || len(b.busy) == 0 {
		t.Fatalf("no reachable slot on %v with %d controls", b.bar, len(b.busy))
	}
	t.Logf("taskbar=%v secondary=%d", b.bar, len(b.secondary))
	for _, other := range b.secondary {
		if other.Native() || !slotVisible(monitorBounds(other.shell), other.bar, windowRect(other.hwnd)) {
			t.Fatalf("secondary bar %v slot %v", other.bar, other.slot)
		}
	}
	for _, pos := range []string{"left", "center", "right", "at:260"} {
		b.Configure(pos, buf.Bytes(), fn)
		got := windowRect(b.hwnd)
		if !got.In(b.bar) || got != b.slot || got.Empty() {
			t.Fatalf("bounds %v != %v, bar=%v", got, b.slot, b.bar)
		}
		for _, busy := range b.busy {
			if got.Overlaps(busy) {
				t.Fatal("overlap")
			}
		}
		t.Logf("%s: %v, %d controls", pos, got, len(b.busy))
	}
	send := user.NewProc("SendMessageW")
	send.Call(b.hwnd, 0x201, 0, 0)
	send.Call(b.hwnd, 0x202, 0, 0)
	send.Call(b.hwnd, 0x205, 0, 0)
	if len(clicks) != 2 || clicks[0] || !clicks[1] {
		t.Fatalf("clicks %v", clicks)
	}
	h := b.hwnd
	b.Configure("auto", nil, fn)
	if ok, _, _ := user.NewProc("IsWindow").Call(h); ok != 0 || !b.Native() || current != nil {
		t.Fatal("failed to detach")
	}
}

func TestShellChangesOnlyCancelMatchingTransientButtons(t *testing.T) {
	var s shellChanges
	if !s.observe(1, 11) || !s.observe(1, 12) || !s.observe(2, 11) || s.observe(2, 12) {
		t.Fatal("short-lived buttons should cancel only when all have gone")
	}
	if !s.observe(2, 42) || !s.observe(1, 9) || !s.observe(2, 9) || !s.dirty {
		t.Fatal("a transient window lost an unrelated removal")
	}
	s = shellChanges{}
	if !s.observe(13, 9) || !s.observe(2, 9) || !s.dirty {
		t.Fatal("a replaced window must trigger remeasurement")
	}
	s = shellChanges{}
	s.scanning()
	if s.dirty || !s.observe(1, 7) {
		t.Fatal("an unrelated earlier scan blocked pairing")
	}
	s.scanning()
	if !s.observe(2, 7) || !s.dirty {
		t.Fatal("a scan could have seen the transient button")
	}
	s = shellChanges{}
	for i := 1; i <= 100; i++ {
		s.observe(1, uintptr(i))
	}
	if !s.dirty || len(s.newWindows) > 64 {
		t.Fatal("unbounded shell event burst")
	}
}
