//go:build windows

package windows

import (
	"runtime/debug"
	"testing"
)

func TestPortRestoresHeapOnResumeOrClose(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
	p := &Port{}
	defer p.ResumePanel()
	p.panelHeap.Pause()
	p.ResumePanel()
	if debug.SetMemoryLimit(-1) != 512<<20 {
		t.Fatal("budget still active after resume")
	}
	p.panelHeap.Pause()
	_ = p.Close()
	if debug.SetMemoryLimit(-1) != 512<<20 {
		t.Fatal("budget still active after close")
	}
}
