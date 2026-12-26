package extension

import (
	"context"
	"strings"
	"sync"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

// Keypad is a local text editing surface for a single-field provider.
// Bindings cannot run arbitrary code, imitate shortcuts or press system keys.
type Keypad struct {
	Rows        [][]string        `toml:"rows" json:"rows"`
	Bindings    map[string]string `toml:"bindings,omitempty" json:"bindings,omitempty"`
	Samples     []string          `toml:"samples,omitempty" json:"samples,omitempty"`
	Placeholder string            `toml:"placeholder,omitempty" json:"placeholder,omitempty"`
	Hint        string            `toml:"hint,omitempty" json:"hint,omitempty"`
}

func (k *Keypad) validate(c Command) bool {
	if k == nil {
		return true
	}
	if c.Kind != command.Query || len(c.Args) != 1 || c.Args[0].Type != "text" || c.Args[0].Sensitive || c.Args[0].Multiline || len(k.Rows) == 0 || len(k.Rows) > 8 || len(k.Samples) > 8 || !command.ValidLabel(k.Hint, 256) || !command.ValidLabel(k.Placeholder, 128) {
		return false
	}
	for _, sample := range k.Samples {
		if !command.ValidLabel(sample, 128) || sample == "" {
			return false
		}
	}
	seen := map[string]bool{}
	for _, row := range k.Rows {
		if len(row) == 0 || len(row) > 8 {
			return false
		}
		for _, label := range row {
			if strings.TrimSpace(label) == "" || seen[label] || !command.ValidLabel(label, 32) {
				return false
			}
			seen[label] = true
		}
	}
	for label, value := range k.Bindings {
		if !seen[label] || !command.ValidLabel(value, 96) {
			return false
		}
		op, arg, has := strings.Cut(value, ":")
		switch op {
		case "insert", "operator":
			if !has || arg == "" {
				return false
			}
		case "wrap":
			if !has {
				return false
			}
		case "clear", "backspace", "accept", "close":
			if has {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (k *Keypad) Binding(label string) (string, string) {
	if value, ok := k.Bindings[label]; ok {
		op, arg, _ := strings.Cut(value, ":")
		return op, arg
	}
	return "insert", label
}

// v0.2 shipped the same calculator provider with its keyboard in the host.
// Retain its original behavior only for that precise embedded package.
const previousCalculator = "bd65069b9926e8fc088b3c84124d070df208a4a8c4fcfdde49e4ce20f0f0fe31"

var previousLayout = sync.OnceValue(func() *Keypad {
	p, e := loadBuiltin(context.Background(), "calculator")
	if e == nil && len(p.Manifest.Providers) == 1 {
		return p.Manifest.Providers[0].Keypad
	}
	return nil
})

func (i Installed) KeypadFor(id string) *Keypad {
	if !i.Enabled {
		return nil
	}
	c, ok := i.Manifest.Command(strings.TrimPrefix(id, "plugin."+i.Manifest.ID+"."))
	if !ok {
		return nil
	}
	if c.Keypad == nil && i.Manifest.ID == "example.calculator" && i.Digest == previousCalculator && c.ID == "run" {
		return previousLayout()
	}
	return c.Keypad
}
