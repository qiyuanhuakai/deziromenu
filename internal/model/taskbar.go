package model

import (
	"strconv"
	"strings"
)

// A dragged icon keeps its relative position across resolution/DPI changes.
// The four string presets remain compatible with previous settings files.
func NormalizeTaskbarPosition(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "left", "center", "right", "auto":
		return s
	}
	if n, ok := strings.CutPrefix(s, "at:"); ok {
		if x, err := strconv.Atoi(n); err == nil && x >= 0 && x <= 1000 {
			return "at:" + strconv.Itoa(x)
		}
	}
	return "center"
}

func TaskbarPermille(s string) int {
	s = NormalizeTaskbarPosition(s)
	switch s {
	case "left":
		return 0
	case "right":
		return 1000
	case "auto", "center":
		return 500
	}
	x, _ := strconv.Atoi(strings.TrimPrefix(s, "at:"))
	return x
}
