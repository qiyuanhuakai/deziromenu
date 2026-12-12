package mygoui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

var (
	trayIconOnce sync.Once
	trayIconPNG  []byte
)

// TrayIconPNG returns a crisp 32x32 PNG icon for the system tray (Windows & Linux).
func TrayIconPNG() []byte {
	trayIconOnce.Do(func() {
		const size = 32
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		bg := color.NRGBA{R: 59, G: 130, B: 246, A: 255}
		fg := color.NRGBA{R: 255, G: 255, B: 255, A: 255}

		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				// Rounded square background (radius 7)
				if inRoundedRect(float64(x)+0.5, float64(y)+0.5, 2, 2, size-4, size-4, 7) {
					img.SetNRGBA(x, y, bg)
				}
				// Magnifying glass ring centered at (13.5, 13.5), r=6.5, thickness=2.6
				dx := float64(x) + 0.5 - 13.5
				dy := float64(y) + 0.5 - 13.5
				d := math.Hypot(dx, dy)
				if d >= 4.7 && d <= 7.4 {
					img.SetNRGBA(x, y, fg)
				}
				// Handle from (18.5, 18.5) to (24.5, 24.5)
				if distToSegment(float64(x)+0.5, float64(y)+0.5, 18.2, 18.2, 24.5, 24.5) <= 1.55 {
					img.SetNRGBA(x, y, fg)
				}
			}
		}

		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err == nil {
			trayIconPNG = buf.Bytes()
		}
	})
	return trayIconPNG
}

func inRoundedRect(px, py, x, y, w, h, r float64) bool {
	if px < x || px > x+w || py < y || py > y+h {
		return false
	}
	cx := math.Max(x+r, math.Min(px, x+w-r))
	cy := math.Max(y+r, math.Min(py, y+h-r))
	return math.Hypot(px-cx, py-cy) <= r
}

func distToSegment(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-x1, py-y1)
	}
	t := math.Max(0, math.Min(1, ((px-x1)*dx+(py-y1)*dy)/l2))
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}
