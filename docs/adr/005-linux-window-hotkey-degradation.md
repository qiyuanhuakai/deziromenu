# ADR-005: Linux Windowing, Global Hotkey, and Tray Degradation

- **Status:** Accepted (M0)
- **Date:** 2026-12-12
- **Spec References:** §1.1, §2.1–2.3, §9.2, §11.3, §13.4, AC-UX-03..06

## Context

Windows 11, Linux X11 (Cinnamon), KDE/Wayland, and GNOME/Wayland expose fundamentally different window-placement, focus, global-shortcut, and tray capabilities. Wayland compositors intentionally prohibit arbitrary client-driven window positioning or global keyboard grabbing outside portals, and GNOME does not implement `wlr-layer-shell`.

## Decision

1. **Runtime Capability Probing (`model.DesktopCapabilities`):**
   - `internal/desktop` probes capabilities at startup and re-verifies after session/display/portal changes rather than caching permanent assumptions:
     - Display session (`windows`, `x11`, `wayland`, `headless`)
     - GTK version (`>= 4.14` required on Linux by MyGo Native)
     - Optional `libgtk4-layer-shell.so.0` availability
     - XDG `GlobalShortcuts` portal availability
     - System tray host availability and blur/transparency capability.

2. **Explicit Window Degradation Matrix:**
   - **Windows 11:** Focusable frameless panel (`DisableFocus` MUST NEVER be set).
   - **Linux X11 (Cinnamon):** Utility / keep-above window hints, centered on active monitor.
   - **KDE/Wayland (with `libgtk4-layer-shell.so.0`):** Overlay layer-shell panel; click-outside-to-hide is NOT assumed when layer-shell holds exclusive keyboard grab.
   - **GNOME/Wayland (or Wayland without layer-shell):** Standard focusable normal window accepting compositor placement and stacking.
   - **Explicit Dismiss Paths Everywhere:** `Esc` (when not consumed by IME/popover), re-triggering hotkey, and successful launch/open always dismiss the panel. Dialogs, menus, file pickers, and IME candidate windows NEVER trigger click-outside auto-hide.

3. **Activation Token Scope (AC-UX-06):**
   - Hotkey callbacks, second-instance `--show`/`--toggle` activations, and tray clicks MUST call `Show()`/`Focus()` synchronously inside MyGo's native activation callback scope (preserving short-lived Wayland activation tokens), then dispatch async queries to `AppCore`.

4. **Global Hotkey State Machine & Fallback:**
   - Exposes all 6 states: `Unavailable`, `Registering`, `Active`, `Unbound`, `Conflict`, `Error`.
   - Default requested binding: `Alt+Space`. On Wayland, submitting a portal request enters `Registering` and updates only when portal confirmation arrives; denied/missing portal never loops prompts and provides desktop entry (`io.deziro.DeziroMenu.desktop`) + copyable custom shortcut command (`deziromenu --show`).
   - Tray icon is a convenience entry only; Linux NEVER positions the panel from tray icon coordinates.

## Consequences

- Honest, predictable UX across Windows 11, Cinnamon/X11, GNOME/Wayland, and KDE/Wayland without claiming impossible Wayland behaviors.
