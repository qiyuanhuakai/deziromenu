//go:build windows

package i18n

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	modKernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procGetUserDefaultLocaleName = modKernel32.NewProc("GetUserDefaultLocaleName")
	procGetUserDefaultUILanguage = modKernel32.NewProc("GetUserDefaultUILanguage")
)

// detectOSLocale queries the active Windows user locale via Win32 GetUserDefaultLocaleName
// (with GetUserDefaultUILanguage fallback) so "Follow System" resolves accurately on Windows
// even when Unix LANG/LC_ALL environment variables are unset.
func detectOSLocale() string {
	// Allow explicit environment override (e.g. testing or user override).
	for _, k := range []string{"DEZIROMENU_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}

	// LOCALE_NAME_MAX_LENGTH is 85 UTF-16 code units.
	var buf [85]uint16
	r1, _, _ := procGetUserDefaultLocaleName.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if r1 > 0 {
		if name := strings.TrimSpace(syscall.UTF16ToString(buf[:r1])); name != "" {
			return name
		}
	}

	// Fallback to Win32 LANGID primary language identifier.
	langID, _, _ := procGetUserDefaultUILanguage.Call()
	primary := uint16(langID) & 0x03FF
	switch primary {
	case 0x04: // LANG_CHINESE
		return "zh-CN"
	case 0x09: // LANG_ENGLISH
		return "en-US"
	default:
		if langID != 0 {
			return fmt.Sprintf("langid-0x%04x", uint16(langID))
		}
		return "en"
	}
}
