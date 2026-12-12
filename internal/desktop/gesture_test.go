package desktop

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestGestureRecognizerDoubleTapAndZeroFalseTriggers(t *testing.T) {
	base := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	now := base
	rec := NewGestureRecognizer(func() time.Time { return now }, false)

	var searchHits, launchpadHits atomic.Int32
	rec.SetSlot("search", model.DefaultSearchHotkey(), func() { searchHits.Add(1) })
	rec.SetSlot("launchpad", model.DefaultLaunchpadHotkey(), func() { launchpadHits.Add(1) })

	// 1. Clean Double-Tap Ctrl within 350ms -> fires Search once, Launchpad zero.
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: base})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: base.Add(60 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: base.Add(180 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: base.Add(240 * time.Millisecond)})
	if searchHits.Load() != 1 || launchpadHits.Load() != 0 {
		t.Fatalf("expected 1 search hit & 0 launchpad hits, got search=%d launchpad=%d", searchHits.Load(), launchpadHits.Load())
	}

	// 2. Clean Double-Tap Alt within 350ms -> fires Launchpad once.
	t2 := base.Add(2 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyAlt, Down: true, At: t2})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyAlt, Down: false, At: t2.Add(50 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyAlt, Down: true, At: t2.Add(160 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyAlt, Down: false, At: t2.Add(210 * time.Millisecond)})
	if launchpadHits.Load() != 1 {
		t.Fatalf("expected 1 launchpad hit, got %d", launchpadHits.Load())
	}

	// 3. Ctrl+C followed immediately by Ctrl+V MUST NEVER falsely trigger Double-Tap Ctrl!
	t3 := base.Add(4 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t3})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: true, At: t3.Add(20 * time.Millisecond)}) // 'C'
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: false, At: t3.Add(40 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t3.Add(70 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t3.Add(150 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: true, At: t3.Add(170 * time.Millisecond)}) // 'V'
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: false, At: t3.Add(190 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t3.Add(210 * time.Millisecond)})
	if searchHits.Load() != 1 {
		t.Fatalf("Ctrl+C / Ctrl+V falsely triggered Double-Tap Ctrl: hits=%d", searchHits.Load())
	}

	// 4. Clean Ctrl tap, then typing a letter, then another Ctrl tap within 350ms MUST NOT trigger!
	t4 := base.Add(6 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t4})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t4.Add(40 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: true, At: t4.Add(100 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: false, At: t4.Add(120 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t4.Add(180 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t4.Add(220 * time.Millisecond)})
	if searchHits.Load() != 1 {
		t.Fatalf("intervening key failed to cancel Double-Tap Ctrl: hits=%d", searchHits.Load())
	}

	// 5. Ctrl+Click (NonTargetInput) MUST NOT trigger!
	t5 := base.Add(8 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t5})
	rec.ProcessEvent(KeyEvent{NonTargetInput: true, At: t5.Add(30 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t5.Add(60 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t5.Add(120 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t5.Add(160 * time.Millisecond)})
	if searchHits.Load() != 1 {
		t.Fatalf("Ctrl+Click falsely triggered Double-Tap Ctrl: hits=%d", searchHits.Load())
	}

	// 6. Ctrl+Shift+C MUST NOT trigger!
	t6 := base.Add(10 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t6})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyShift, Down: true, At: t6.Add(20 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: true, At: t6.Add(30 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: false, At: t6.Add(50 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyShift, Down: false, At: t6.Add(60 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t6.Add(80 * time.Millisecond)})
	if searchHits.Load() != 1 {
		t.Fatalf("Ctrl+Shift+C falsely triggered Double-Tap Ctrl: hits=%d", searchHits.Load())
	}

	// 7. Expired gap (> 350ms) resets to fresh 1st tap; quick next tap fires!
	t7 := base.Add(12 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t7})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t7.Add(40 * time.Millisecond)})
	// Wait 500ms (> 350ms threshold) -> starts fresh 1st tap, does NOT fire.
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t7.Add(540 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t7.Add(580 * time.Millisecond)})
	if searchHits.Load() != 1 {
		t.Fatalf("expired double-tap window should not trigger")
	}
	// Quick follow-up tap within 350ms -> fires!
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t7.Add(700 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t7.Add(740 * time.Millisecond)})
	if searchHits.Load() != 2 {
		t.Fatalf("expected 2nd search hit after fresh double-tap, got %d", searchHits.Load())
	}
}

func TestGestureRecognizerLongPress(t *testing.T) {
	base := time.Date(2026, 12, 12, 13, 0, 0, 0, time.UTC)
	rec := NewGestureRecognizer(func() time.Time { return base }, false)

	var hits atomic.Int32
	rec.SetSlot("search", model.HotkeyBinding{
		Trigger:     model.HotkeyTriggerLongPress,
		Key:         "Ctrl",
		ThresholdMs: 450,
	}, func() { hits.Add(1) })

	// 1. Short hold (200ms < 450ms) -> zero triggers.
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: base})
	rec.Tick(base.Add(200 * time.Millisecond))
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: base.Add(200 * time.Millisecond)})
	rec.Tick(base.Add(600 * time.Millisecond))
	if hits.Load() != 0 {
		t.Fatalf("short hold must not fire long-press, got %d", hits.Load())
	}

	// 2. Clean hold >= 450ms -> fires ONCE (even across further ticks/repeats).
	t2 := base.Add(2 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t2})
	rec.Tick(t2.Add(449 * time.Millisecond))
	if hits.Load() != 0 {
		t.Fatalf("must not fire before threshold")
	}
	rec.Tick(t2.Add(450 * time.Millisecond))
	rec.Tick(t2.Add(900 * time.Millisecond))
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t2.Add(950 * time.Millisecond)}) // OS repeat
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t2.Add(1000 * time.Millisecond)})
	if hits.Load() != 1 {
		t.Fatalf("expected exactly 1 long-press trigger, got %d", hits.Load())
	}

	// 3. Intervening key while holding cancels long-press immediately!
	t3 := base.Add(5 * time.Second)
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: true, At: t3})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: true, At: t3.Add(100 * time.Millisecond)})
	rec.ProcessEvent(KeyEvent{Key: GestureKeyOther, Down: false, At: t3.Add(130 * time.Millisecond)})
	rec.Tick(t3.Add(600 * time.Millisecond))
	rec.ProcessEvent(KeyEvent{Key: GestureKeyCtrl, Down: false, At: t3.Add(650 * time.Millisecond)})
	if hits.Load() != 1 {
		t.Fatalf("intervening key must cancel long-press, got %d", hits.Load())
	}
}
