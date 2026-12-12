package mygoui

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

var (
	trayIconOnce sync.Once
	trayIconPNG  []byte
	appIconOnce  sync.Once
	appIconPNG   []byte
)

// TrayIconPNG returns a crisp 32x32 Deziro-series squircle PNG icon for the system tray.
func TrayIconPNG() []byte {
	trayIconOnce.Do(func() {
		trayIconPNG = RenderDeziroIconPNG(32)
	})
	return trayIconPNG
}

// AppIconPNG returns a crisp 128x128 Deziro-series squircle PNG icon for windows and dialogs.
func AppIconPNG() []byte {
	appIconOnce.Do(func() {
		appIconPNG = RenderDeziroIconPNG(128)
	})
	return appIconPNG
}

// RenderDeziroIconPNG renders the authentic DeziroMenu squircle icon (matching Deziro family
// indigo-violet tile, luminous glass rim, 2x2 white-lavender/lavender tiles, and mint-teal spotlight lens)
// with 4x supersampled anti-aliasing at any requested square pixel size.
func RenderDeziroIconPNG(size int) []byte {
	if size <= 0 {
		size = 64
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4 // 4x4 supersampling for silky smooth anti-aliased curves
	invSS := 1.0 / float64(ss)
	invSamples := 1.0 / float64(ss*ss)

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var rSum, gSum, bSum, aSum float64
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(x) + (float64(sx)+0.5)*invSS) / float64(size) * 256.0
					v := (float64(y) + (float64(sy)+0.5)*invSS) / float64(size) * 256.0
					r, g, b, a := sampleDeziroIcon(u, v)
					rSum += r * a
					gSum += g * a
					bSum += b * a
					aSum += a
				}
			}
			a := aSum * invSamples
			if a <= 0.001 {
				continue
			}
			r := clampByte(rSum * invSamples / a)
			g := clampByte(gSum * invSamples / a)
			b := clampByte(bSum * invSamples / a)
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: clampByte(a * 255.0)})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// EncodeWindowsICO packs multiple PNG-encoded icon sizes (16..256) into a valid Windows .ico file.
func EncodeWindowsICO(sizes []int) []byte {
	if len(sizes) == 0 {
		sizes = []int{16, 24, 32, 48, 64, 128, 256}
	}
	pngs := make([][]byte, len(sizes))
	for i, sz := range sizes {
		pngs[i] = RenderDeziroIconPNG(sz)
	}

	var out bytes.Buffer
	// ICONDIR header: reserved=0, type=1 (icon), count=len(sizes)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, sz := range sizes {
		w := byte(sz)
		h := byte(sz)
		if sz >= 256 {
			w, h = 0, 0 // 0 encodes 256px in ICO directory entry
		}
		out.WriteByte(w)
		out.WriteByte(h)
		out.WriteByte(0) // color palette
		out.WriteByte(0) // reserved
		_ = binary.Write(&out, binary.LittleEndian, uint16(1))            // color planes
		_ = binary.Write(&out, binary.LittleEndian, uint16(32))           // bits per pixel
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(pngs[i]))) // data size
		_ = binary.Write(&out, binary.LittleEndian, offset)               // data offset
		offset += uint32(len(pngs[i]))
	}
	for _, p := range pngs {
		out.Write(p)
	}
	return out.Bytes()
}

func sampleDeziroIcon(u, v float64) (r, g, b, a float64) {
	// Outer Deziro squircle tile: rect(8, 8, 240, 240, rx=59)
	dTile := sdRoundedBox(u-128, v-128, 120, 120, 59)
	if dTile > 0 {
		return 0, 0, 0, 0
	}

	// Indigo-violet night diagonal gradient: #453b98 -> #262966 (58%) -> #181b45 (100%)
	t := clamp01((u + v - 16.0) / 480.0)
	r, g, b = grad3(t, 0.58,
		0x45, 0x3b, 0x98,
		0x26, 0x29, 0x66,
		0x18, 0x1b, 0x45,
	)
	a = 1.0

	// Top-left soft radial sheen (#7c73df @ 0.34)
	dr := math.Hypot((u-64)/175.0, (v-52)/175.0)
	if dr < 1.0 {
		sheen := (1.0 - dr) * (1.0 - dr) * 0.32
		r, g, b = blendRGB(r, g, b, 0x7c, 0x73, 0xdf, sheen)
	}

	// Inner luminous glass rim stroke: 1px inset, 2px stroke, white @ 0.18
	if dTile >= -3.0 && dTile <= -0.5 {
		r, g, b = blendRGB(r, g, b, 255, 255, 255, 0.18)
	}

	// Subtle drop shadow under foreground motif
	shadowAlpha := 0.0
	if sdRoundedBox(u-82, v-88, 30, 30, 18) <= 4 ||
		sdRoundedBox(u-158, v-88, 30, 30, 18) <= 4 ||
		sdRoundedBox(u-82, v-164, 30, 30, 18) <= 4 ||
		math.Hypot(u-156, v-162) <= 41 {
		shadowAlpha = 0.24
	}
	if shadowAlpha > 0 {
		r, g, b = blendRGB(r, g, b, 0x0d, 0x0f, 0x2b, shadowAlpha)
	}

	// Top-Left tile: luminous white-lavender (#ffffff -> #bdb9ff)
	if d := sdRoundedBox(u-82, v-82, 30, 30, 18); d <= 0 {
		gt := clamp01(((u - 52) + (v - 52)) / 120.0)
		tr, tg, tb := lerpRGB(gt, 0xff, 0xff, 0xff, 0xbd, 0xb9, 0xff)
		r, g, b = tr, tg, tb
		if d >= -1.8 {
			r, g, b = blendRGB(r, g, b, 255, 255, 255, 0.45)
		}
	}

	// Top-Right tile: soft lavender-violet (#a5a0ff -> #8663dc)
	if d := sdRoundedBox(u-158, v-82, 30, 30, 18); d <= 0 {
		gt := clamp01(((u - 128) + (v - 52)) / 120.0)
		tr, tg, tb := lerpRGB(gt, 0xa5, 0xa0, 0xff, 0x86, 0x63, 0xdc)
		r, g, b = tr, tg, tb
		if d >= -1.8 {
			r, g, b = blendRGB(r, g, b, 0xe4, 0xdb, 0xff, 0.30)
		}
	}

	// Bottom-Left tile: soft lavender-violet (#a5a0ff -> #8663dc @ 0.92)
	if d := sdRoundedBox(u-82, v-158, 30, 30, 18); d <= 0 {
		gt := clamp01(((u - 52) + (v - 128)) / 120.0)
		tr, tg, tb := lerpRGB(gt, 0xa5, 0xa0, 0xff, 0x86, 0x63, 0xdc)
		r, g, b = blendRGB(r, g, b, tr, tg, tb, 0.92)
		if d >= -1.8 {
			r, g, b = blendRGB(r, g, b, 0xe4, 0xdb, 0xff, 0.25)
		}
	}

	// Bottom-Right: Signature Mint-Teal Spotlight Lens + Handle
	// Handle segment (181,181) -> (206,206), radius 6.5
	if dh := distToSegment(u, v, 181, 181, 206, 206); dh <= 6.5 {
		gt := clamp01(((u - 181) + (v - 181)) / 50.0)
		mr, mg, mb := grad3(gt, 0.45, 0xbf, 0xf7, 0xea, 0x8b, 0xe2, 0xd3, 0x5e, 0xd0, 0xc5)
		r, g, b = mr, mg, mb
		if dh <= 1.8 {
			r, g, b = blendRGB(r, g, b, 0xbf, 0xf7, 0xea, 0.55)
		}
	}

	// Lens interior + ring centered at (156,156), r=34, stroke=11
	dl := math.Hypot(u-156, v-156)
	if dl < 29.0 {
		gt := clamp01(((u - 128) + (v - 128)) / 60.0)
		lr, lg, lb := lerpRGB(gt, 0xbf, 0xf7, 0xea, 0x26, 0x29, 0x66)
		r, g, b = blendRGB(r, g, b, lr, lg, lb, 0.48)
		// Specular arc highlight inside lens
		ang := math.Atan2(v-156, u-156)
		if math.Abs(dl-19.0) <= 2.3 && ang >= -2.55 && ang <= -1.35 {
			r, g, b = blendRGB(r, g, b, 0xbf, 0xf7, 0xea, 0.92)
		}
	}
	if dl >= 28.5 && dl <= 39.5 {
		gt := clamp01(((u - 120) + (v - 120)) / 78.0)
		mr, mg, mb := grad3(gt, 0.45, 0xbf, 0xf7, 0xea, 0x8b, 0xe2, 0xd3, 0x5e, 0xd0, 0xc5)
		r, g, b = mr, mg, mb
	}

	return r, g, b, a
}

func sdRoundedBox(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - bx + r
	qy := math.Abs(py) - by + r
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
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

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func lerpRGB(t, r1, g1, b1, r2, g2, b2 float64) (float64, float64, float64) {
	return r1 + (r2-r1)*t, g1 + (g2-g1)*t, b1 + (b2-b1)*t
}

func grad3(t, mid, r1, g1, b1, r2, g2, b2, r3, g3, b3 float64) (float64, float64, float64) {
	if t <= mid {
		return lerpRGB(t/mid, r1, g1, b1, r2, g2, b2)
	}
	return lerpRGB((t-mid)/(1.0-mid), r2, g2, b2, r3, g3, b3)
}

func blendRGB(dr, dg, db, sr, sg, sb, alpha float64) (float64, float64, float64) {
	return dr*(1-alpha) + sr*alpha, dg*(1-alpha) + sg*alpha, db*(1-alpha) + sb*alpha
}
