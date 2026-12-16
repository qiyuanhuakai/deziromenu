//go:build windows

package windows

import "github.com/qiyuanhuakai/deziromenu/internal/engine/platform"

// The native visibility check and the idle request run on the GUI thread.
func (p *Port) ReclaimHiddenPanel() {
	p.panelHeap.Reclaim(0, platform.TrimProcessWorkingSet)
}

// Preserve resident pages when the advanced trim option is off.
func (p *Port) PauseHiddenPanel() { p.panelHeap.Pause() }

func (p *Port) ResumePanel() { p.panelHeap.Resume() }
