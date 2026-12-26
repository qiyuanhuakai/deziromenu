package extension

import (
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"testing"
)

func TestKeypadBindingsAndLegacyCalculator(t *testing.T) {
	cmd := Command{ID: "run", Kind: command.Query, Args: []command.Arg{{Name: "q", Type: "text"}}}
	k := &Keypad{Rows: [][]string{{"(", ")", "="}}, Bindings: map[string]string{"(": "wrap:", ")": "close", "=": "accept"}}
	if !k.validate(cmd) {
		t.Fatal("rejected valid keypad")
	}
	for binding, valid := range map[string]bool{"operator:+": true, "wrap:sin": true, "open.url:foo": false, "clear:cmd": false, "backspace": true, "accept": true, "ctrl+enter": false} {
		k.Bindings["("] = binding
		if k.validate(cmd) != valid {
			t.Fatal(binding)
		}
	}
	i := Installed{Version: Version{Manifest: Manifest{ID: "example.calculator", Providers: []Command{cmd}}, Digest: previousCalculator}, Enabled: true}
	if k := i.KeypadFor("plugin.example.calculator.run"); k == nil || len(k.Rows) != 5 {
		t.Fatal("lost legacy keypad")
	}
	i.Digest = "modified"
	if i.KeypadFor("plugin.example.calculator.run") != nil || i.BuiltinKey() != "" {
		t.Fatal("ID-only trusted calculator")
	}
	cmd.Keypad = k
	cmd.Keypad.Bindings["("] = "wrap:"
	i.Manifest.Providers[0] = cmd
	if i.KeypadFor("plugin.example.calculator.run") == nil {
		t.Fatal("non-bundled keyboard hidden")
	}
}
