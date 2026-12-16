package model

import (
	"fmt"
	"strings"
	"time"
)

// AppSourceKind distinguishes system-discovered applications from user-added manual entries.
type AppSourceKind string

const (
	AppSourceSystem AppSourceKind = "system"
	AppSourceManual AppSourceKind = "manual"
)

// AppOrigin classifies where an application entry originates (v0.1.2 Windows vs WSL vs Linux vs Manual).
type AppOrigin string

const (
	AppOriginWindows AppOrigin = "windows"
	AppOriginWSL     AppOrigin = "wsl"
	AppOriginLinux   AppOrigin = "linux"
	AppOriginManual  AppOrigin = "manual"
)

// LaunchTargetKind discriminates the LaunchTarget tagged union (Spec APP-002).
type LaunchTargetKind string

const (
	LaunchTargetSystemApp  LaunchTargetKind = "system_app"
	LaunchTargetExecutable LaunchTargetKind = "executable"
	LaunchTargetShortcut   LaunchTargetKind = "shortcut"
)

// SystemAppRef identifies an OS-registered application entry (AppsFolder AUMID or Linux .desktop ID).
type SystemAppRef struct {
	PlatformID   string `json:"platform_id"`
	DesktopFile  string `json:"desktop_file,omitempty"`
	SupportsArgs bool   `json:"supports_args,omitempty"`
	SupportsCWD  bool   `json:"supports_cwd,omitempty"`
}

// ExecutableRef identifies a direct executable launched with structured argv (never shell-interpolated).
type ExecutableRef struct {
	Path             string   `json:"path"`
	Args             []string `json:"args,omitempty"`
	CWD              string   `json:"cwd,omitempty"`
	RequiresTerminal bool     `json:"requires_terminal,omitempty"`
	HideTerminal     bool     `json:"hide_terminal,omitempty"` // Windows only. Neither flag set means detect the PE subsystem.
}

// ShortcutRef identifies an OS shortcut entry (.lnk, .desktop file, etc.).
type ShortcutRef struct {
	Path       string   `json:"path"`
	TargetPath string   `json:"target_path,omitempty"`
	Args       []string `json:"args,omitempty"`
	CWD        string   `json:"cwd,omitempty"`
	NativeID   string   `json:"native_id,omitempty"`
}

// LaunchTarget is a typed union for launching an application entry (Spec §4 APP-002, §12.1).
type LaunchTarget struct {
	Kind       LaunchTargetKind `json:"kind"`
	SystemApp  *SystemAppRef    `json:"system_app,omitempty"`
	Executable *ExecutableRef   `json:"executable,omitempty"`
	Shortcut   *ShortcutRef     `json:"shortcut,omitempty"`
}

// Validate verifies that exactly the variant matching Kind is populated and non-empty.
func (lt LaunchTarget) Validate() error {
	switch lt.Kind {
	case LaunchTargetSystemApp:
		if lt.SystemApp == nil || strings.TrimSpace(lt.SystemApp.PlatformID) == "" {
			return fmt.Errorf("system_app target requires non-empty platform_id")
		}
		if lt.Executable != nil || lt.Shortcut != nil {
			return fmt.Errorf("system_app target must not set executable or shortcut variants")
		}
		return nil
	case LaunchTargetExecutable:
		if lt.Executable == nil || strings.TrimSpace(lt.Executable.Path) == "" {
			return fmt.Errorf("executable target requires non-empty path")
		}
		if lt.Executable.RequiresTerminal && lt.Executable.HideTerminal {
			return fmt.Errorf("conflicting console preferences")
		}
		if lt.SystemApp != nil || lt.Shortcut != nil {
			return fmt.Errorf("executable target must not set system_app or shortcut variants")
		}
		return nil
	case LaunchTargetShortcut:
		if lt.Shortcut == nil || (strings.TrimSpace(lt.Shortcut.Path) == "" && strings.TrimSpace(lt.Shortcut.NativeID) == "") {
			return fmt.Errorf("shortcut target requires non-empty path or native_id")
		}
		if lt.SystemApp != nil || lt.Executable != nil {
			return fmt.Errorf("shortcut target must not set system_app or executable variants")
		}
		return nil
	default:
		return fmt.Errorf("unknown launch_target kind %q", lt.Kind)
	}
}

// Clone returns a deep copy of the LaunchTarget.
func (lt LaunchTarget) Clone() LaunchTarget {
	out := LaunchTarget{Kind: lt.Kind}
	if lt.SystemApp != nil {
		cp := *lt.SystemApp
		out.SystemApp = &cp
	}
	if lt.Executable != nil {
		cp := *lt.Executable
		if lt.Executable.Args != nil {
			cp.Args = append([]string(nil), lt.Executable.Args...)
		}
		out.Executable = &cp
	}
	if lt.Shortcut != nil {
		cp := *lt.Shortcut
		if lt.Shortcut.Args != nil {
			cp.Args = append([]string(nil), lt.Shortcut.Args...)
		}
		out.Shortcut = &cp
	}
	return out
}

// AppEntry represents a discoverable or user-created application in the launcher catalog (Spec §12.1).
type AppEntry struct {
	AppID             string        `json:"app_id"`
	SourceKind        AppSourceKind `json:"source_kind"`
	Origin            AppOrigin     `json:"origin,omitempty"`
	PlatformID        string        `json:"platform_id,omitempty"`
	DisplayName       string        `json:"display_name"`
	LaunchTarget      LaunchTarget  `json:"launch_target"`
	Args              []string      `json:"args,omitempty"`
	CWD               string        `json:"cwd,omitempty"`
	RequiresTerminal  bool          `json:"requires_terminal,omitempty"`
	SystemCategories  []string      `json:"system_categories,omitempty"`
	Keywords          []string      `json:"keywords,omitempty"`
	IconRef           string        `json:"icon_ref,omitempty"`
	EntryPath         string        `json:"entry_path,omitempty"`
	ExecutablePath    string        `json:"executable_path,omitempty"`
	OriginSystemAppID string        `json:"origin_system_app_id,omitempty"`
	Available         bool          `json:"available"`
	PendingRepair     bool          `json:"pending_repair,omitempty"`
	UnavailableReason string        `json:"unavailable_reason,omitempty"`
}

// AppOverride stores user customizations separately from the discovered system catalog (Spec APP-004, §12.1).
type AppOverride struct {
	Origin     AppOrigin `json:"origin,omitempty"` // Empty keeps the detected origin. Does not alter the launch target.
	AppID      string    `json:"app_id"`
	Hidden     bool      `json:"hidden,omitempty"`
	Pinned     bool      `json:"pinned,omitempty"`
	Order      int       `json:"order,omitempty"`
	Alias      string    `json:"alias,omitempty"`
	Aliases    []string  `json:"aliases,omitempty"`
	Category   string    `json:"category,omitempty"`
	CustomIcon string    `json:"custom_icon,omitempty"`
	UpdatedAt  time.Time `json:"updated_at,omitempty"`
}

// AllAliases returns deduplicated non-empty aliases from Alias and Aliases.
func (o AppOverride) AllAliases() []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	add(o.Alias)
	for _, a := range o.Aliases {
		add(a)
	}
	return out
}

// AppCategory represents a flat user-defined application category (Spec APP-004).
type AppCategory struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Order int    `json:"order"`
}

// FolderSize controls how many grid cells a Launchpad folder occupies (v0.1.3).
type FolderSize string

const (
	FolderSize1x1 FolderSize = "1x1"
	FolderSize2x1 FolderSize = "2x1"
	FolderSize2x2 FolderSize = "2x2"
)

// IsValid reports whether s is one of the supported Launchpad folder grid sizes.
func (s FolderSize) IsValid() bool {
	switch s {
	case FolderSize1x1, FolderSize2x1, FolderSize2x2:
		return true
	default:
		return false
	}
}

// NormalizeFolderSize coerces empty or unknown folder sizes to 1x1.
func NormalizeFolderSize(s FolderSize) FolderSize {
	if s.IsValid() {
		return s
	}
	return FolderSize1x1
}

// LaunchpadFolder groups multiple applications on the Launchpad grid (v0.1.3).
type LaunchpadFolder struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	AppIDs []string   `json:"app_ids"`
	Size   FolderSize `json:"size"`
	Order  int        `json:"order"`
}
