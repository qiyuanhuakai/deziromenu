//go:build windows

package windows

import (
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
)

// The native visibility check and the idle request run on the GUI thread.
func (p *Port) ReclaimHiddenPanel() {
	p.panelHeap.Reclaim(0, platform.TrimProcessWorkingSet)
}

// Preserve resident pages when the advanced trim option is off.
func (p *Port) PauseHiddenPanel() { p.panelHeap.Pause() }

func (p *Port) TaskbarMeasured(delay time.Duration) { p.panelHeap.NativeWorkDone(delay) }

func (p *Port) ResumePanel() { p.panelHeap.Resume() }
