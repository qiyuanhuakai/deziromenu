package taskbar

import (
	"image"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestFindSlotAvoidsControls(t *testing.T) {
	for _, bar := range []image.Rectangle{image.Rect(0, 1040, 1920, 1080), image.Rect(-2560, -120, -400, -48), image.Rect(0, 0, 60, 1440), image.Rect(1880, 0, 1920, 1440)} {
		mid := bar.Min.Add(bar.Size().Div(2))
		busy := []image.Rectangle{image.Rect(mid.X-55, mid.Y-55, mid.X+55, mid.Y+55), {Min: bar.Min, Max: bar.Min.Add(image.Pt(96, 96))}}
		var last int
		for i := 0; i <= 1000; i++ {
			r := place(bar, busy, i)
			if r.Empty() || !r.In(bar) || r.Dx() != r.Dy() || r.Overlaps(busy[0]) || r.Overlaps(busy[1]) {
				t.Fatalf("bad slot for %v: %d -> %v", bar, i, r)
			}
			if i > 0 && axis(bar, r.Min) < last {
				t.Fatal("drag direction reversed")
			}
			last = axis(bar, r.Min)
		}
		if r := place(bar, []image.Rectangle{bar}, 500); !r.Empty() {
			t.Fatalf("no free space: %v", r)
		}
		if dropPosition(bar, bar.Min) != 0 || dropPosition(bar, mid) != 500 || dropPosition(bar, bar.Max) != 1000 {
			t.Fatal("DPI-independent drop calculation")
		}
	}
	for s, n := range map[string]int{"left": 0, "right": 1000, "center": 500, "auto": 500, "at:278": 278, "at:2000": 500, "at:-1": 500} {
		if model.TaskbarPermille(s) != n {
			t.Errorf("bad position %q", s)
		}
	}
}

func TestSecondaryBarVisibility(t *testing.T) {
	for _, screen := range []image.Rectangle{image.Rect(-2560, -360, 0, 1080), image.Rect(1920, 0, 3840, 1080), image.Rect(0, -1080, 1920, 0)} {
		bar := image.Rect(screen.Min.X, screen.Max.Y-72, screen.Max.X, screen.Max.Y)
		busy := []image.Rectangle{image.Rect(bar.Min.X, bar.Min.Y, bar.Min.X+300, bar.Max.Y)}
		slot := place(bar, busy, 0)
		if !hasControls(busy, bar) || !slotVisible(screen, bar, slot) || slot.Overlaps(busy[0]) {
			t.Fatalf("lost secondary button %v on %v", slot, bar)
		}
		if slotVisible(image.Rect(0, 0, 1920, 1080), bar, slot) || slotVisible(screen, bar.Add(image.Pt(0, 70)), slot) {
			t.Fatal("stale display or auto-hidden bar accepted")
		}
	}
}
