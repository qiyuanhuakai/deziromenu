package desktop

import (
	"fmt"
	"strings"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// HotkeyManager implements the Spec §2.3 6-state global hotkey state machine:
// Unavailable, Registering, Active, Unbound, Conflict, Error.
// On Wayland it tracks portal prompt attempts so the user is never repeatedly prompted.
type HotkeyManager struct {
	mu            sync.RWMutex
	status        HotkeyStatus
	onStatusHooks []func(HotkeyStatus)
}

// NewHotkeyManager creates a HotkeyManager initialized with the copyable fallback command.
func NewHotkeyManager(customCmd string) *HotkeyManager {
	if strings.TrimSpace(customCmd) == "" {
		customCmd = DefaultCustomShortcutCommand
	}
	return &HotkeyManager{
		status: HotkeyStatus{
			State:         model.HotkeyUnbound,
			CustomCommand: customCmd,
		},
	}
}

// OnStatusChange registers a listener notified whenever HotkeyStatus transitions.
func (m *HotkeyManager) OnStatusChange(fn func(HotkeyStatus)) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	m.onStatusHooks = append(m.onStatusHooks, fn)
	m.mu.Unlock()
}

// Status returns the current HotkeyStatus snapshot.
func (m *HotkeyManager) Status() HotkeyStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

// BeginRegistering transitions into Registering state for requested accelerator.
func (m *HotkeyManager) BeginRegistering(accelerator string, portalPrompt bool) HotkeyStatus {
	m.mu.Lock()
	m.status.State = model.HotkeyRegistering
	m.status.Requested = accelerator
	m.status.Reason = ""
	if portalPrompt {
		m.status.PortalPrompted = true
	}
	st := m.status
	hooks := append(([]func(HotkeyStatus))(nil), m.onStatusHooks...)
	m.mu.Unlock()
	notifyHotkeyHooks(hooks, st)
	return st
}

// SetActive marks the shortcut active with the actually bound accelerator string.
func (m *HotkeyManager) SetActive(bound string) HotkeyStatus {
	m.mu.Lock()
	m.status.State = model.HotkeyActive
	m.status.Bound = bound
	m.status.Reason = ""
	st := m.status
	hooks := append(([]func(HotkeyStatus))(nil), m.onStatusHooks...)
	m.mu.Unlock()
	notifyHotkeyHooks(hooks, st)
	return st
}

// SetUnbound marks the shortcut as unbound (e.g., user declined Wayland portal or cleared binding).
func (m *HotkeyManager) SetUnbound(reason string) HotkeyStatus {
	m.mu.Lock()
	m.status.State = model.HotkeyUnbound
	m.status.Bound = ""
	m.status.Reason = reason
	st := m.status
	hooks := append(([]func(HotkeyStatus))(nil), m.onStatusHooks...)
	m.mu.Unlock()
	notifyHotkeyHooks(hooks, st)
	return st
}

// SetUnavailable marks global shortcuts unavailable on the current session (e.g., Wayland without portal).
func (m *HotkeyManager) SetUnavailable(reason string) HotkeyStatus {
	m.mu.Lock()
	m.status.State = model.HotkeyUnavailable
	m.status.Bound = ""
	m.status.Reason = reason
	st := m.status
	hooks := append(([]func(HotkeyStatus))(nil), m.onStatusHooks...)
	m.mu.Unlock()
	notifyHotkeyHooks(hooks, st)
	return st
}

// SetConflict marks a hotkey collision on Windows/X11 without hijacking other apps (Spec §2.3).
func (m *HotkeyManager) SetConflict(requested, reason string) HotkeyStatus {
	m.mu.Lock()
	m.status.State = model.HotkeyConflict
	m.status.Requested = requested
	m.status.Bound = ""
	if reason == "" {
		reason = fmt.Sprintf("shortcut %s is already used by another application", requested)
	}
	m.status.Reason = reason
	st := m.status
	hooks := append(([]func(HotkeyStatus))(nil), m.onStatusHooks...)
	m.mu.Unlock()
	notifyHotkeyHooks(hooks, st)
	return st
}

// SetError records an unexpected registration error.
func (m *HotkeyManager) SetError(reason string) HotkeyStatus {
	m.mu.Lock()
	m.status.State = model.HotkeyError
	m.status.Bound = ""
	m.status.Reason = reason
	st := m.status
	hooks := append(([]func(HotkeyStatus))(nil), m.onStatusHooks...)
	m.mu.Unlock()
	notifyHotkeyHooks(hooks, st)
	return st
}

// HandleWaylandPortalKeys applies the asynchronous GlobalShortcuts portal OnKeys callback result.
// Empty keys means the user declined or unbound the shortcut in the desktop portal (Spec §2.3).
func (m *HotkeyManager) HandleWaylandPortalKeys(keys string) HotkeyStatus {
	trimmed := strings.TrimSpace(keys)
	if trimmed == "" {
		return m.SetUnbound("global shortcut not bound in desktop portal; use custom shortcut command " + m.Status().CustomCommand)
	}
	return m.SetActive(trimmed)
}

// WasPortalPrompted reports whether a Wayland portal authorization prompt was already attempted
// in this session so callers do not repeatedly nag the user (Spec §2.3).
func (m *HotkeyManager) WasPortalPrompted() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status.PortalPrompted
}

func notifyHotkeyHooks(hooks []func(HotkeyStatus), st HotkeyStatus) {
	for _, fn := range hooks {
		fn(st)
	}
}

// ClassifyRegistrationError maps common platform hotkey registration errors to Conflict vs Error.
func ClassifyRegistrationError(err error) model.HotkeyState {
	if err == nil {
		return model.HotkeyActive
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "already registered"),
		strings.Contains(lower, "in use"),
		strings.Contains(lower, "conflict"),
		strings.Contains(lower, "badaccess"),
		strings.Contains(lower, "hotkey is already"):
		return model.HotkeyConflict
	case strings.Contains(lower, "unsupported"),
		strings.Contains(lower, "unavailable"),
		strings.Contains(lower, "no portal"),
		strings.Contains(lower, "not supported"):
		return model.HotkeyUnavailable
	default:
		return model.HotkeyError
	}
}
