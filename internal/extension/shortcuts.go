package extension

import (
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"slices"
	"strings"
)

// Shortcuts are host preferences. They are never accepted in plugin.toml.
type Shortcut struct {
	ID    string `json:"id"`
	Combo string `json:"combo"`
}

func NormalizeCombo(combo string) string {
	parts := strings.Split(strings.ToUpper(strings.TrimSpace(combo)), "+")
	if len(parts) < 3 || len(parts) > 4 {
		return ""
	}
	mods := map[string]bool{}
	for _, p := range parts[:len(parts)-1] {
		if mods[p] || p != "CTRL" && p != "ALT" && p != "SHIFT" {
			return ""
		}
		mods[p] = true
	}
	key := parts[len(parts)-1]
	if len(key) != 1 || !strings.Contains("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", key) {
		return ""
	}
	var out string
	for _, p := range []string{"Ctrl", "Alt", "Shift"} {
		if mods[strings.ToUpper(p)] {
			out += p + "+"
		}
	}
	return out + key
}

func (i Installed) bindable(id string) bool {
	if !i.Enabled {
		return false
	}
	for _, cmd := range slices.Concat(i.Manifest.Commands, i.Manifest.Providers) {
		d := i.Descriptor(cmd)
		if d.ID == id && d.Visible(command.UI) {
			return true
		}
	}
	return false
}
func (i Installed) Combo(id string) string {
	for _, v := range i.Shortcuts {
		if v.ID == id {
			return v.Combo
		}
	}
	return ""
}

func (c *Catalog) Shortcuts() []Shortcut {
	var result []Shortcut
	if c != nil {
		for _, i := range c.Items {
			if i.Enabled {
				result = append(result, i.Shortcuts...)
			}
		}
	}
	return result
}
func (c *Catalog) validShortcuts() bool {
	keys, ids := map[string]bool{}, map[string]bool{}
	for _, i := range c.Items {
		for _, s := range i.Shortcuts {
			if len(keys) >= 24 || keys[s.Combo] || ids[s.ID] || s.Combo == "" || NormalizeCombo(s.Combo) != s.Combo || !i.bindable(s.ID) {
				return false
			}
			keys[s.Combo] = true
			ids[s.ID] = true
		}
	}
	return true
}
