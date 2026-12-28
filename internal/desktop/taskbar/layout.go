// Package taskbar hosts the optional launcher button. All callbacks
// run on the GUI thread. System-managed taskbar placement remains available.
package taskbar

import (
	"cmp"
	"image"
	"slices"
)

type Callbacks struct {
	Post     func(func())
	Activate func(launchpad bool)
	Moved    func(string)
	Changed  func()
	Measured func() // a native taskbar scan completed, not an activation or pointer event
}

func vertical(bar image.Rectangle) bool { return bar.Dy() > bar.Dx() }
func axis(bar image.Rectangle, p image.Point) int {
	if vertical(bar) {
		return p.Y
	}
	return p.X
}

// Work entirely in screen pixels, including negative monitor offsets. Find
// the nearest empty interval without touching any Explorer-owned control.
func place(bar image.Rectangle, busy []image.Rectangle, permille int) image.Rectangle {
	cross := min(bar.Dx(), bar.Dy())
	if cross < 20 || cross > 512 {
		return image.Rectangle{}
	}
	gap := max(2, cross/12)
	size := cross - gap*2
	begin := axis(bar, bar.Min) + gap
	end := axis(bar, bar.Max) - gap
	want := begin + (end-begin-size)*permille/1000
	type span struct{ lo, hi int }
	spans := make([]span, 0, len(busy))
	for _, r := range busy {
		r = r.Intersect(bar)
		if !r.Empty() {
			spans = append(spans, span{axis(bar, r.Min) - gap, axis(bar, r.Max) + gap})
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.lo, b.lo) })
	left, best, distance := begin, 0, end-begin+1
	for _, s := range append(spans, span{end, end}) {
		if s.lo-left >= size {
			x := max(left, min(want, s.lo-size))
			d := max(x-want, want-x)
			if d < distance {
				best, distance = x, d
			}
		}
		left = max(left, s.hi)
	}
	if distance > end-begin {
		return image.Rectangle{}
	}
	p := image.Pt(best, bar.Min.Y+gap)
	if vertical(bar) {
		p = image.Pt(bar.Min.X+gap, best)
	}
	return image.Rectangle{Min: p, Max: p.Add(image.Pt(size, size))}
}

func dropPosition(bar image.Rectangle, point image.Point) int {
	return max(0, min(1000, (axis(bar, point)-axis(bar, bar.Min))*1000/max(1, axis(bar, bar.Size()))))
}

func slotVisible(screen, bar, slot image.Rectangle) bool {
	return !slot.Empty() && slot.In(screen) && slot.In(bar)
}
func hasControls(controls []image.Rectangle, bar image.Rectangle) bool {
	for _, r := range controls {
		if r.Overlaps(bar) {
			return true
		}
	}
	return false
}
