package main

import (
	"crypto/sha256"
	"fmt"

	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
)

type keyDriver interface {
	RegisterWith(string, mygo.GlobalShortcutOptions, func()) error
	Unregister(string)
}

// Owned by the application, independent of window creation and teardown.
// Release only combinations successfully registered by this component.
type commandKeys struct {
	driver keyDriver
	active map[string]string
	fire   func(extension.Shortcut)
}

func (k *commandKeys) sync(bindings []extension.Shortcut) map[string]bool {
	want := map[string]string{}
	for _, b := range bindings {
		want[b.Combo] = b.ID
	}
	for combo, id := range k.active {
		if id != want[combo] {
			k.driver.Unregister(combo)
			delete(k.active, combo)
		}
	}
	conflicts := map[string]bool{}
	for _, b := range bindings {
		if k.active[b.Combo] == b.ID {
			continue
		}
		digest := sha256.Sum256([]byte(b.ID))
		opts := mygo.GlobalShortcutOptions{ID: fmt.Sprintf("deziromenu-command-%x", digest[:12]), Description: "DeziroMenu · " + b.ID}
		if err := k.driver.RegisterWith(b.Combo, opts, func() {
			if k.active[b.Combo] == b.ID {
				k.fire(b)
			}
		}); err != nil {
			conflicts[b.ID] = true
			continue
		}
		if k.active == nil {
			k.active = map[string]string{}
		}
		k.active[b.Combo] = b.ID
	}
	return conflicts
}
