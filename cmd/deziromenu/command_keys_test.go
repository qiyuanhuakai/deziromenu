package main

import (
	"errors"
	"github.com/egoist/mygo"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"testing"
)

type mockCommandKeys map[string]func()

func (m mockCommandKeys) RegisterWith(combo string, opts mygo.GlobalShortcutOptions, fn func()) error {
	if m[combo] != nil || opts.ID == "" {
		return errors.New("conflict")
	}
	m[combo] = fn
	return nil
}
func (m mockCommandKeys) Unregister(combo string) { delete(m, combo) }

func TestReconcileGlobalKeys(t *testing.T) {
	taken := "Ctrl+Alt+Z"
	called := 0
	fake := mockCommandKeys{taken: func() { called-- }}
	manager := commandKeys{driver: fake, fire: func(b extension.Shortcut) {
		if b.ID != "one" {
			t.Error(b)
		}
		called++
	}}
	keys := []extension.Shortcut{{ID: "one", Combo: "Ctrl+Alt+M"}, {ID: "two", Combo: taken}}
	if failures := manager.sync(keys); len(failures) != 1 || !failures["two"] {
		t.Fatal(failures)
	}
	old := fake[keys[0].Combo]
	old()
	manager.sync(keys[:1])
	if len(fake) != 2 || called != 1 {
		t.Fatal("reconcile replaced unrelated shortcut")
	}
	manager.sync(nil)
	old()
	if len(fake) != 1 || fake[taken] == nil || called != 1 {
		t.Fatal("stale callback or lost key")
	}
}
