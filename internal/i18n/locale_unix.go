//go:build !windows

package i18n

import (
	"os"
	"strings"
)

// detectOSLocale reads standard POSIX locale environment variables on Linux/Unix.
func detectOSLocale() string {
	for _, k := range []string{"DEZIROMENU_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return "en"
}
