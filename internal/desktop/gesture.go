package desktop

import (
	"strings"
	"sync"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// GestureKey classifies physical modifier keys monitored by the Double-Tap / Long-Press recognizer.
type GestureKey string

const (
	GestureKeyNone  GestureKey = ""
	GestureKeyCtrl  GestureKey = "Ctrl"
	GestureKeyAlt   GestureKey = "Alt"
	GestureKeyShift GestureKey = "Shift"
	GestureKeySuper GestureKey = "Super"
	GestureKeyOther GestureKey = "Other"
)

// NormalizeGestureKey canonicalizes a user-configured key name (e.g. "ctrl", "Control", "LAlt") to GestureKey.
func NormalizeGestureKey(raw string) GestureKey {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ctrl", "control", "lctrl", "rctrl", "leftctrl", "rightctrl":
		return GestureKeyCtrl
	case "alt", "option", "menu", "lalt", "ralt", "leftalt", "rightalt":
		return GestureKeyAlt
	case "shift", "lshift", "rshift", "leftshift", "rightshift":
		return GestureKeyShift
	case "super", "win", "meta", "cmd", "command", "lwin", "rwin":
		return GestureKeySuper
	default:
		return GestureKeyOther
	}
}

// KeyEvent represents a single low-level keyboard or interrupting input event fed into GestureRecognizer.
type KeyEvent struct {
	Key            GestureKey
	Down           bool
	At             time.Time
	NonTargetInput bool // Set true for mouse clicks or non-keyboard interrupts that must cancel gestures.
}

type tapPhase int

const (
	tapIdle tapPhase = iota
	tapFirstDown
	tapFirstUp
	tapSecondDown
	tapPoisoned
)

type gestureSlotState struct {
	slotID    string
	binding   model.HotkeyBinding
	targetKey GestureKey
	onTrigger func()

	// Double-tap tracking
	phase       tapPhase
	firstDownAt time.Time
	firstUpAt   time.Time
	secDownAt   time.Time

	// Long-press tracking
	holdActive   bool
	holdPoisoned bool
	holdFired    bool
	holdDownAt   time.Time
	holdTimer    *time.Timer
	holdGen      uint64
}

// GestureRecognizer is a deterministic, thread-safe recognizer for Double-Tap and Long-Press modifier hotkeys.
//
// Guarantees:
//   - Double-Tap triggers ONLY after 2 clean down+up cycles of the target modifier within ThresholdMs
//     with ZERO intervening keys or mouse clicks (so Ctrl+C, Ctrl+V, Ctrl+S, Ctrl+Tab, Ctrl+Click never fire).
//   - Long-Press triggers ONCE when the target modifier is held continuously >= ThresholdMs with ZERO
//     intervening keys, and cancels immediately if any other key is pressed or the modifier is released early.
type GestureRecognizer struct {
	mu           sync.Mutex
	slots        map[string]*gestureSlotState
	heldKeys     map[GestureKey]bool
	nowFn        func() time.Time
	useRealTimer bool
}

// NewGestureRecognizer creates a GestureRecognizer. Set useRealTimer=true in production OS hooks
// so Long-Press fires automatically while a key is held without waiting for key repeat;
// unit tests may pass useRealTimer=false and call Tick(now) deterministically.
func NewGestureRecognizer(nowFn func() time.Time, useRealTimer bool) *GestureRecognizer {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &GestureRecognizer{
		slots:        make(map[string]*gestureSlotState),
		heldKeys:     make(map[GestureKey]bool),
		nowFn:        nowFn,
		useRealTimer: useRealTimer,
	}
}

// SetSlot registers or replaces a named gesture binding slot (e.g. "search", "launchpad").
func (g *GestureRecognizer) SetSlot(slotID string, binding model.HotkeyBinding, onTrigger func()) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if prev, ok := g.slots[slotID]; ok && prev.holdTimer != nil {
		prev.holdTimer.Stop()
	}
	if binding.Trigger != model.HotkeyTriggerDoubleTap && binding.Trigger != model.HotkeyTriggerLongPress {
		delete(g.slots, slotID)
		return
	}
	tk := NormalizeGestureKey(binding.Key)
	if tk == GestureKeyOther || tk == GestureKeyNone {
		delete(g.slots, slotID)
		return
	}
	g.slots[slotID] = &gestureSlotState{
		slotID:    slotID,
		binding:   binding,
		targetKey: tk,
		onTrigger: onTrigger,
	}
}

// RemoveSlot removes a gesture slot and cancels any pending hold timer.
func (g *GestureRecognizer) RemoveSlot(slotID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if prev, ok := g.slots[slotID]; ok {
		if prev.holdTimer != nil {
			prev.holdTimer.Stop()
		}
		delete(g.slots, slotID)
	}
}

// HasActiveSlots reports whether any Double-Tap or Long-Press gesture slots are currently registered.
func (g *GestureRecognizer) HasActiveSlots() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.slots) > 0
}

// Reset clears all transient press/tap state and stops pending timers.
func (g *GestureRecognizer) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.heldKeys = make(map[GestureKey]bool)
	for _, s := range g.slots {
		s.phase = tapIdle
		s.holdActive = false
		s.holdPoisoned = false
		s.holdFired = false
		s.holdGen++
		if s.holdTimer != nil {
			s.holdTimer.Stop()
			s.holdTimer = nil
		}
	}
}

// ProcessEvent feeds a single key/interrupt event and returns any triggered callbacks (invoked outside lock).
func (g *GestureRecognizer) ProcessEvent(ev KeyEvent) []string {
	if ev.At.IsZero() {
		ev.At = g.nowFn()
	}

	g.mu.Lock()
	var firedCallbacks []func()
	var firedSlots []string

	if ev.NonTargetInput || ev.Key == GestureKeyOther || ev.Key == GestureKeyNone {
		if ev.Down || ev.NonTargetInput {
			// Any non-target key press or mouse click immediately poisons/cancels all in-progress gestures.
			for _, s := range g.slots {
				poisonSlotLocked(s)
			}
		}
		g.mu.Unlock()
		return nil
	}

	wasAlreadyHeld := g.heldKeys[ev.Key]
	if ev.Down {
		g.heldKeys[ev.Key] = true
	} else {
		delete(g.heldKeys, ev.Key)
	}
	otherKeyHeld := g.hasOtherHeldKeyLocked(ev.Key)

	for _, s := range g.slots {
		if s.targetKey != ev.Key {
			// Pressing any other modifier (e.g. Shift while holding Ctrl) cancels this slot's gesture.
			if ev.Down {
				poisonSlotLocked(s)
			}
			continue
		}

		switch s.binding.Trigger {
		case model.HotkeyTriggerDoubleTap:
			if g.stepDoubleTapLocked(s, ev, wasAlreadyHeld, otherKeyHeld) {
				firedSlots = append(firedSlots, s.slotID)
				if s.onTrigger != nil {
					firedCallbacks = append(firedCallbacks, s.onTrigger)
				}
			}
		case model.HotkeyTriggerLongPress:
			if g.stepLongPressLocked(s, ev, wasAlreadyHeld, otherKeyHeld) {
				firedSlots = append(firedSlots, s.slotID)
				if s.onTrigger != nil {
					firedCallbacks = append(firedCallbacks, s.onTrigger)
				}
			}
		}
	}
	g.mu.Unlock()

	for _, cb := range firedCallbacks {
		cb()
	}
	return firedSlots
}

// Tick evaluates time-based Long-Press thresholds at the supplied timestamp (primarily for deterministic tests).
func (g *GestureRecognizer) Tick(now time.Time) []string {
	g.mu.Lock()
	var firedCallbacks []func()
	var firedSlots []string

	for _, s := range g.slots {
		if s.binding.Trigger != model.HotkeyTriggerLongPress {
			continue
		}
		if s.holdActive && !s.holdPoisoned && !s.holdFired {
			threshold := time.Duration(s.binding.ThresholdMs) * time.Millisecond
			if now.Sub(s.holdDownAt) >= threshold {
				s.holdFired = true
				firedSlots = append(firedSlots, s.slotID)
				if s.onTrigger != nil {
					firedCallbacks = append(firedCallbacks, s.onTrigger)
				}
			}
		}
	}
	g.mu.Unlock()

	for _, cb := range firedCallbacks {
		cb()
	}
	return firedSlots
}

func (g *GestureRecognizer) hasOtherHeldKeyLocked(exclude GestureKey) bool {
	for k, down := range g.heldKeys {
		if down && k != exclude {
			return true
		}
	}
	return false
}

func poisonSlotLocked(s *gestureSlotState) {
	switch s.phase {
	case tapFirstDown, tapSecondDown:
		s.phase = tapPoisoned
	case tapFirstUp:
		s.phase = tapIdle
	}
	if s.holdActive {
		s.holdPoisoned = true
		s.holdGen++
		if s.holdTimer != nil {
			s.holdTimer.Stop()
			s.holdTimer = nil
		}
	}
}

func (g *GestureRecognizer) stepDoubleTapLocked(s *gestureSlotState, ev KeyEvent, wasAlreadyHeld, otherKeyHeld bool) bool {
	threshold := time.Duration(s.binding.ThresholdMs) * time.Millisecond
	if threshold <= 0 {
		threshold = 350 * time.Millisecond
	}
	maxTapHold := threshold + 150*time.Millisecond
	if maxTapHold > 500*time.Millisecond {
		maxTapHold = 500 * time.Millisecond
	}

	if ev.Down {
		if wasAlreadyHeld {
			// OS auto-repeat while target key is already held: if held too long, invalidate tap.
			if s.phase == tapFirstDown && ev.At.Sub(s.firstDownAt) > maxTapHold {
				s.phase = tapPoisoned
			} else if s.phase == tapSecondDown && ev.At.Sub(s.secDownAt) > maxTapHold {
				s.phase = tapPoisoned
			}
			return false
		}
		if otherKeyHeld {
			s.phase = tapPoisoned
			return false
		}

		switch s.phase {
		case tapIdle:
			s.phase = tapFirstDown
			s.firstDownAt = ev.At
		case tapFirstUp:
			if ev.At.Sub(s.firstUpAt) <= threshold {
				s.phase = tapSecondDown
				s.secDownAt = ev.At
			} else {
				// Window expired: treat as a clean new first tap!
				s.phase = tapFirstDown
				s.firstDownAt = ev.At
			}
		case tapPoisoned:
			// Stay poisoned until released.
		}
		return false
	}

	// Key Up
	switch s.phase {
	case tapFirstDown:
		if ev.At.Sub(s.firstDownAt) <= maxTapHold {
			s.phase = tapFirstUp
			s.firstUpAt = ev.At
		} else {
			s.phase = tapIdle
		}
		return false

	case tapSecondDown:
		s.phase = tapIdle
		if ev.At.Sub(s.secDownAt) <= maxTapHold && ev.At.Sub(s.firstUpAt) <= threshold+maxTapHold {
			return true
		}
		return false

	case tapPoisoned:
		s.phase = tapIdle
		return false

	default:
		return false
	}
}

func (g *GestureRecognizer) stepLongPressLocked(s *gestureSlotState, ev KeyEvent, wasAlreadyHeld, otherKeyHeld bool) bool {
	threshold := time.Duration(s.binding.ThresholdMs) * time.Millisecond
	if threshold <= 0 {
		threshold = 450 * time.Millisecond
	}

	if ev.Down {
		if wasAlreadyHeld {
			// OS key repeat: check if threshold has elapsed.
			if s.holdActive && !s.holdPoisoned && !s.holdFired && ev.At.Sub(s.holdDownAt) >= threshold {
				s.holdFired = true
				if s.holdTimer != nil {
					s.holdTimer.Stop()
					s.holdTimer = nil
				}
				return true
			}
			return false
		}
		if otherKeyHeld {
			s.holdActive = true
			s.holdPoisoned = true
			s.holdFired = false
			return false
		}

		s.holdActive = true
		s.holdPoisoned = false
		s.holdFired = false
		s.holdDownAt = ev.At
		s.holdGen++
		if s.holdTimer != nil {
			s.holdTimer.Stop()
			s.holdTimer = nil
		}

		if g.useRealTimer {
			gen := s.holdGen
			slotID := s.slotID
			s.holdTimer = time.AfterFunc(threshold, func() {
				g.fireHoldTimer(slotID, gen)
			})
		}
		return false
	}

	// Key Up: cancel hold tracking cleanly.
	s.holdActive = false
	s.holdPoisoned = false
	s.holdFired = false
	s.holdGen++
	if s.holdTimer != nil {
		s.holdTimer.Stop()
		s.holdTimer = nil
	}
	return false
}

func (g *GestureRecognizer) fireHoldTimer(slotID string, gen uint64) {
	g.mu.Lock()
	s, ok := g.slots[slotID]
	if !ok || !s.holdActive || s.holdPoisoned || s.holdFired || s.holdGen != gen {
		g.mu.Unlock()
		return
	}
	s.holdFired = true
	s.holdTimer = nil
	cb := s.onTrigger
	g.mu.Unlock()

	if cb != nil {
		cb()
	}
}
