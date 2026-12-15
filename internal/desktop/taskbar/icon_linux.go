package taskbar

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/shape"
	x "github.com/jezek/xgb/xproto"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/image/draw"
)

// The application window is independent from the X11 button. System
// placement is the fallback on Wayland and desktops without a panel.
type Icon struct {
	mu     sync.Mutex
	button *panelButton
}
type panelButton struct {
	c                 *xgb.Conn
	root, w           x.Window
	gc                x.Gcontext
	work, desktop     x.Atom
	depth             byte
	picture           image.Image
	pixels            []byte
	bar, slot         image.Rectangle
	fn                Callbacks
	position          string
	start             image.Point
	pressed, dragging bool
}

func (b *Icon) Native() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.button == nil || b.button.slot.Empty()
}
func (b *Icon) Close() {
	b.mu.Lock()
	old := b.button
	b.button = nil
	b.mu.Unlock()
	if old != nil {
		old.c.Close()
	}
}

func (b *Icon) Configure(pos string, raw []byte, fn Callbacks) {
	session := strings.ToLower(os.Getenv("XDG_SESSION_TYPE"))
	if pos == "" || pos == "auto" || os.Getenv("DISPLAY") == "" || session == "wayland" || session != "x11" && os.Getenv("WAYLAND_DISPLAY") != "" {
		b.Close()
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if p := b.button; p != nil {
		p.fn = fn
		if p.position != pos {
			p.position = pos
			p.arrange()
		}
		return
	}
	pic, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return
	}
	c, err := xgb.NewConn()
	if err != nil {
		return
	}
	screen := x.Setup(c).DefaultScreen(c)
	// Only send SHAPE requests. shape.Init also mutates the process-wide
	// event decoder map while a previous connection may still be draining.
	// We never select ShapeNotify, so only the per-connection opcode is needed.
	ext, err := x.QueryExtension(c, 5, "SHAPE").Reply()
	if (screen.RootDepth != 24 && screen.RootDepth != 32) || err != nil || ext == nil || !ext.Present {
		c.Close()
		return
	}
	c.ExtLock.Lock()
	c.Extensions["SHAPE"] = ext.MajorOpcode
	c.ExtLock.Unlock()
	w, err := x.NewWindowId(c)
	if err != nil {
		c.Close()
		return
	}
	gc, err := x.NewGcontextId(c)
	if err != nil {
		c.Close()
		return
	}
	atom := func(key string) x.Atom {
		a, err := x.InternAtom(c, false, uint16(len(key)), key).Reply()
		if err != nil || a == nil {
			return 0
		}
		return a.Atom
	}
	p := &panelButton{c: c, root: screen.Root, w: w, gc: gc, picture: pic, fn: fn, depth: screen.RootDepth, position: pos, work: atom("_NET_WORKAREA"), desktop: atom("_NET_CURRENT_DESKTOP")}
	events := uint32(x.EventMaskExposure | x.EventMaskButtonPress | x.EventMaskButtonRelease | x.EventMaskButton1Motion)
	if err := x.CreateWindowChecked(c, p.depth, w, p.root, 0, 0, 1, 1, 0, x.WindowClassInputOutput, screen.RootVisual, x.CwOverrideRedirect|x.CwEventMask, []uint32{1, events}).Check(); err != nil {
		c.Close()
		return
	}
	x.CreateGC(c, gc, x.Drawable(w), 0, nil)
	x.ChangeProperty(c, x.PropModeReplace, w, x.AtomWmName, x.AtomString, 8, uint32(len(model.AppName)), []byte(model.AppName))
	x.ChangeWindowAttributes(c, p.root, x.CwEventMask, []uint32{x.EventMaskPropertyChange | x.EventMaskStructureNotify})
	b.button = p
	p.arrange()
	go b.watch(p)
}

func (p *panelButton) bounds() image.Rectangle {
	geom, err := x.GetGeometry(p.c, x.Drawable(p.root)).Reply()
	if err != nil || geom == nil {
		return image.Rectangle{}
	}
	screen := image.Rect(0, 0, int(geom.Width), int(geom.Height))
	desk := uint32(0)
	if a, err := x.GetProperty(p.c, false, p.root, p.desktop, x.AtomCardinal, 0, 1).Reply(); err == nil && a != nil && len(a.Value) == 4 {
		desk = xgb.Get32(a.Value)
	}
	a, err := x.GetProperty(p.c, false, p.root, p.work, x.AtomCardinal, 4*desk, 4).Reply()
	if err != nil || a == nil || len(a.Value) != 16 {
		return image.Rectangle{}
	}
	v := a.Value
	o := image.Pt(int(int32(xgb.Get32(v))), int(int32(xgb.Get32(v[4:]))))
	work := image.Rectangle{Min: o, Max: o.Add(image.Pt(int(xgb.Get32(v[8:])), int(xgb.Get32(v[12:]))))}
	if work.Empty() || !work.In(screen) {
		return image.Rectangle{}
	}
	for _, bar := range []image.Rectangle{
		image.Rect(0, work.Max.Y, screen.Max.X, screen.Max.Y), image.Rect(0, 0, screen.Max.X, work.Min.Y),
		image.Rect(0, 0, work.Min.X, screen.Max.Y), image.Rect(work.Max.X, 0, screen.Max.X, screen.Max.Y),
	} {
		if n := min(bar.Dx(), bar.Dy()); n >= 20 && n <= 160 {
			return bar
		}
	}
	return image.Rectangle{}
}

func (p *panelButton) arrange() {
	p.bar = p.bounds()
	p.place(model.TaskbarPermille(p.position))
}
func (p *panelButton) usableBar() image.Rectangle {
	// Leave room at both ends for the launcher menu and status area.
	bar := p.bar
	size := min(bar.Dx(), bar.Dy())
	if vertical(bar) {
		bar.Min.Y += size
		bar.Max.Y -= size
	} else {
		bar.Min.X += size
		bar.Max.X -= size
	}
	return bar
}
func (p *panelButton) drop(pt image.Point) int {
	bar := p.usableBar()
	first, last := place(bar, nil, 0), place(bar, nil, 1000)
	start := axis(bar, first.Min) + first.Dx()/2
	return min(1000, max(0, ((axis(bar, pt)-start)*1000)/max(1, axis(bar, last.Min)-axis(bar, first.Min))))
}
func (p *panelButton) place(permille int) {
	slot := place(p.usableBar(), nil, permille)
	if slot.Empty() {
		x.UnmapWindow(p.c, p.w)
		p.slot = slot
		return
	}
	n := slot.Dx()
	if n != p.slot.Dx() {
		p.raster(n)
	}
	p.slot = slot
	x.ConfigureWindow(p.c, p.w, x.ConfigWindowX|x.ConfigWindowY|x.ConfigWindowWidth|x.ConfigWindowHeight|x.ConfigWindowStackMode, []uint32{uint32(slot.Min.X), uint32(slot.Min.Y), uint32(n), uint32(n), x.StackModeAbove})
	x.MapWindow(p.c, p.w)
	p.paint()
}

// Shape clips both paint and input to the icon silhouette on desktops
// with or without a compositor. Rasterize only when panel height changes.
func (p *panelButton) raster(n int) {
	bmp := image.NewNRGBA(image.Rect(0, 0, n, n))
	draw.CatmullRom.Scale(bmp, bmp.Bounds(), p.picture, p.picture.Bounds(), draw.Src, nil)
	p.pixels = make([]byte, n*n*4)
	var rects []x.Rectangle
	for y := 0; y < n; y++ {
		start := -1
		for i := 0; i <= n; i++ {
			col := color.NRGBA{}
			if i < n {
				col = bmp.NRGBAAt(i, y)
			}
			if col.A >= 64 {
				if start < 0 {
					start = i
				}
				k := (y*n + i) * 4
				p.pixels[k], p.pixels[k+1], p.pixels[k+2], p.pixels[k+3] = col.B, col.G, col.R, 255
			} else if start >= 0 {
				rects = append(rects, x.Rectangle{X: int16(start), Y: int16(y), Width: uint16(i - start), Height: 1})
				start = -1
			}
		}
	}
	shape.Rectangles(p.c, shape.SoSet, shape.SkBounding, 0, p.w, 0, 0, rects)
}
func (p *panelButton) paint() {
	if n := uint16(p.slot.Dx()); n != 0 {
		x.PutImage(p.c, x.ImageFormatZPixmap, x.Drawable(p.w), p.gc, n, n, 0, 0, 0, p.depth, p.pixels)
	}
}

func (b *Icon) watch(p *panelButton) {
	for {
		ev, err := p.c.WaitForEvent()
		if err != nil {
			continue
		}
		b.mu.Lock()
		if b.button != p {
			b.mu.Unlock()
			return
		}
		fn := p.fn
		var notify func()
		switch e := ev.(type) {
		case nil:
			b.button = nil
			notify = fn.Changed
		case x.PropertyNotifyEvent:
			if e.Atom == p.work || e.Atom == p.desktop {
				native := p.slot.Empty()
				p.arrange()
				if native != p.slot.Empty() {
					notify = fn.Changed
				}
			}
		case x.ConfigureNotifyEvent:
			native := p.slot.Empty()
			p.arrange()
			if native != p.slot.Empty() {
				notify = fn.Changed
			}
		case x.ExposeEvent:
			if e.Count == 0 {
				p.paint()
			}
		case x.ButtonPressEvent:
			if e.Detail == 1 {
				p.start = image.Pt(int(e.RootX), int(e.RootY))
				p.pressed = true
				p.dragging = false
			}
		case x.MotionNotifyEvent:
			pt := image.Pt(int(e.RootX), int(e.RootY))
			if d := pt.Sub(p.start); p.pressed && (p.dragging || d.X*d.X+d.Y*d.Y >= 36) {
				p.dragging = true
				p.place(p.drop(pt))
			}
		case x.ButtonReleaseEvent:
			if e.Detail == 1 && p.pressed {
				p.pressed = false
				if p.dragging {
					p.dragging = false
					v := p.drop(image.Pt(int(e.RootX), int(e.RootY)))
					pos := "at:" + strconv.Itoa(v)
					p.position = pos
					p.place(v)
					if fn.Moved != nil {
						notify = func() { fn.Moved(pos) }
					}
				} else if fn.Activate != nil {
					notify = func() { fn.Activate(false) }
				}
			} else if e.Detail == 3 && fn.Activate != nil {
				notify = func() { fn.Activate(true) }
			}
		}
		b.mu.Unlock()
		if notify != nil {
			if fn.Post != nil {
				fn.Post(notify)
			} else {
				notify()
			}
		}
		if ev == nil {
			return
		}
	}
}
