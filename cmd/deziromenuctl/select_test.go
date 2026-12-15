package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func TestSelectorConsoleErrors(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	for _, test := range []struct {
		data string
		code int
	}{
		{"", 1}, {"input\x00", 2}, {strings.Repeat("\n", 16385), 2}, {"<input>\n", 3},
	} {
		if test.code == 3 && runtime.GOOS != "linux" {
			continue
		}
		var out, err bytes.Buffer
		status := cmdSelect(cliConfig{stdout: &out, stderr: &err, jsonOut: true}, nil, strings.NewReader(test.data))
		if status != test.code || out.Len() != 0 || (status == 1) != (err.Len() == 0) {
			t.Fatalf("status %d stdout=%q stderr=%q", status, out.String(), err.String())
		}
	}
}
