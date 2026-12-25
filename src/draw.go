package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	"rsc.io/qr"
)

var (
	black = color.Gray{0}
	white = color.Gray{255}
)

// canvas is a tall grayscale image the ticket is drawn on (white = paper).
type canvas struct {
	img *image.Gray
}

func newCanvas(w, h int) *canvas {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	return &canvas{img: img}
}

func (c *canvas) fillRect(x0, y0, x1, y1 int, col color.Gray) {
	draw.Draw(c.img, image.Rect(x0, y0, x1, y1), image.NewUniform(col), image.Point{}, draw.Src)
}

// ---------- vector shapes ----------

type pt struct{ X, Y float32 }

// shape rasterizes a path (absolute coordinates, inside bounds) and paints src through it.
func (c *canvas) shape(bounds image.Rectangle, src image.Image, path func(z *vector.Rasterizer, ox, oy float32)) {
	b := bounds.Intersect(c.img.Bounds())
	if b.Empty() {
		return
	}
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	z.DrawOp = draw.Over
	path(z, float32(b.Min.X), float32(b.Min.Y))
	z.Draw(c.img, b, src, b.Min)
}

func boundsOf(pts []pt) image.Rectangle {
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for _, p := range pts {
		minX, maxX = min(minX, p.X), max(maxX, p.X)
		minY, maxY = min(minY, p.Y), max(maxY, p.Y)
	}
	return image.Rect(int(math.Floor(float64(minX)))-1, int(math.Floor(float64(minY)))-1,
		int(math.Ceil(float64(maxX)))+1, int(math.Ceil(float64(maxY)))+1)
}

func (c *canvas) polygon(pts []pt, src image.Image) {
	if len(pts) < 3 {
		return
	}
	c.shape(boundsOf(pts), src, func(z *vector.Rasterizer, ox, oy float32) {
		z.MoveTo(pts[0].X-ox, pts[0].Y-oy)
		for _, p := range pts[1:] {
			z.LineTo(p.X-ox, p.Y-oy)
		}
		z.ClosePath()
	})
}

func roundRectPath(z *vector.Rasterizer, x0, y0, x1, y1, r float32) {
	if r <= 0 {
		z.MoveTo(x0, y0)
		z.LineTo(x1, y0)
		z.LineTo(x1, y1)
		z.LineTo(x0, y1)
		z.ClosePath()
		return
	}
	r = min(r, (x1-x0)/2, (y1-y0)/2)
	k := r * 0.5523
	z.MoveTo(x0+r, y0)
	z.LineTo(x1-r, y0)
	z.CubeTo(x1-r+k, y0, x1, y0+r-k, x1, y0+r)
	z.LineTo(x1, y1-r)
	z.CubeTo(x1, y1-r+k, x1-r+k, y1, x1-r, y1)
	z.LineTo(x0+r, y1)
	z.CubeTo(x0+r-k, y1, x0, y1-r+k, x0, y1-r)
	z.LineTo(x0, y0+r)
	z.CubeTo(x0, y0+r-k, x0+r-k, y0, x0+r, y0)
	z.ClosePath()
}

func (c *canvas) roundRect(x0, y0, x1, y1 int, r float32, col color.Gray) {
	c.shape(image.Rect(x0, y0, x1, y1), image.NewUniform(col), func(z *vector.Rasterizer, ox, oy float32) {
		roundRectPath(z, float32(x0)-ox, float32(y0)-oy, float32(x1)-ox, float32(y1)-oy, r)
	})
}

// strokeRoundRect draws a rounded outline of thickness t (inside the rectangle).
func (c *canvas) strokeRoundRect(x0, y0, x1, y1 int, r float32, t int) {
	c.roundRect(x0, y0, x1, y1, r, black)
	c.roundRect(x0+t, y0+t, x1-t, y1-t, max(0, r-float32(t)), white)
}

func (c *canvas) circle(cx, cy, r float32, col color.Gray) {
	k := r * 0.5523
	b := image.Rect(int(cx-r)-1, int(cy-r)-1, int(cx+r)+2, int(cy+r)+2)
	c.shape(b, image.NewUniform(col), func(z *vector.Rasterizer, ox, oy float32) {
		x, y := cx-ox, cy-oy
		z.MoveTo(x+r, y)
		z.CubeTo(x+r, y+k, x+k, y+r, x, y+r)
		z.CubeTo(x-k, y+r, x-r, y+k, x-r, y)
		z.CubeTo(x-r, y-k, x-k, y-r, x, y-r)
		z.CubeTo(x+k, y-r, x+r, y-k, x+r, y)
		z.ClosePath()
	})
}

// thickLine draws a straight segment with the given width.
func (c *canvas) thickLine(a, b pt, w float32, col color.Gray) {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 {
		return
	}
	nx, ny := -dy/l*w/2, dx/l*w/2
	c.polygon([]pt{{a.X + nx, a.Y + ny}, {b.X + nx, b.Y + ny}, {b.X - nx, b.Y - ny}, {a.X - nx, a.Y - ny}}, image.NewUniform(col))
}

// checkmark draws a ✓ inside the box (x, y, size).
func (c *canvas) checkmark(x, y, size float32, w float32, col color.Gray) {
	p1 := pt{x + size*0.10, y + size*0.55}
	p2 := pt{x + size*0.38, y + size*0.82}
	p3 := pt{x + size*0.92, y + size*0.18}
	c.thickLine(p1, p2, w, col)
	c.thickLine(p2, p3, w, col)
	c.circle(p2.X, p2.Y, w/2, col)
}

// checkbox draws an empty square to tick by hand.
func (c *canvas) checkbox(x, y, size, t int) {
	c.strokeRoundRect(x, y, x+size, y+size, float32(size)/7, t)
}

func (c *canvas) hline(x0, x1, y, t int) {
	c.fillRect(x0, y, x1, y+t, black)
}

func (c *canvas) dottedLine(x0, x1, y, dot, gap, t int) {
	for x := x0; x < x1; x += dot + gap {
		c.fillRect(x, y, min(x+dot, x1), y+t, black)
	}
}

func (c *canvas) dashedRect(x0, y0, x1, y1, dash, gap, t int) {
	for x := x0; x < x1; x += dash + gap {
		c.fillRect(x, y0, min(x+dash, x1), y0+t, black)
		c.fillRect(x, y1-t, min(x+dash, x1), y1, black)
	}
	for y := y0; y < y1; y += dash + gap {
		c.fillRect(x0, y, x0+t, min(y+dash, y1), black)
		c.fillRect(x1-t, y, x1, min(y+dash, y1), black)
	}
}

// pattern is an infinite procedural texture (true = ink).
type pattern func(x, y int) bool

func (p pattern) ColorModel() color.Model { return color.GrayModel }
func (p pattern) Bounds() image.Rectangle {
	return image.Rect(-1<<29, -1<<29, 1<<29, 1<<29)
}
func (p pattern) At(x, y int) color.Color {
	if p(x, y) {
		return black
	}
	return white
}

func hatch(period, width int) pattern {
	return func(x, y int) bool {
		v := (x + y) % period
		if v < 0 {
			v += period
		}
		return v < width
	}
}

func stripes(period, width int) pattern {
	return func(x, y int) bool {
		v := (x - y) % period
		if v < 0 {
			v += period
		}
		return v < width
	}
}

// ---------- text ----------

func textWidth(f font.Face, s string) int {
	return font.MeasureString(f, s).Ceil()
}

func spacedWidth(f font.Face, s string, spacing int) int {
	n := utf8.RuneCountInString(s)
	if n == 0 {
		return 0
	}
	w := 0
	for _, r := range s {
		w += font.MeasureString(f, string(r)).Round()
	}
	return w + spacing*(n-1)
}

func capHeight(f font.Face) int {
	b, _ := font.BoundString(f, "H")
	return -b.Min.Y.Floor()
}

func (c *canvas) text(f font.Face, x, baseline int, s string, col color.Gray) int {
	d := &font.Drawer{Dst: c.img, Src: image.NewUniform(col), Face: f, Dot: fixed.P(x, baseline)}
	d.DrawString(s)
	return d.Dot.X.Round() - x
}

func (c *canvas) textRight(f font.Face, xRight, baseline int, s string, col color.Gray) {
	c.text(f, xRight-textWidth(f, s), baseline, s, col)
}

func (c *canvas) textCenter(f font.Face, cx, baseline int, s string, col color.Gray) {
	c.text(f, cx-textWidth(f, s)/2, baseline, s, col)
}

func (c *canvas) textSpaced(f font.Face, x, baseline int, s string, spacing int, col color.Gray) int {
	cx := x
	for _, r := range s {
		cx += c.text(f, cx, baseline, string(r), col) + spacing
	}
	return cx - spacing - x
}

func (c *canvas) textSpacedCenter(f font.Face, cx, baseline int, s string, spacing int, col color.Gray) {
	c.textSpaced(f, cx-spacedWidth(f, s, spacing)/2, baseline, s, spacing, col)
}

// wrap splits s into lines no wider than maxW.
func wrap(f font.Face, s string, maxW int) []string {
	maxW = max(maxW, 40) // a zero or negative width would never end
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			continue
		}
		cur := ""
		for _, w := range words {
			try := w
			if cur != "" {
				try = cur + " " + w
			}
			if textWidth(f, try) <= maxW {
				cur = try
				continue
			}
			if cur != "" {
				lines = append(lines, cur)
			}
			for w != "" && textWidth(f, w) > maxW {
				n := fitPrefix(f, w, maxW)
				lines = append(lines, w[:n])
				w = w[n:]
			}
			cur = w
		}
		if cur != "" {
			lines = append(lines, cur)
		}
	}
	return lines
}

// fitPrefix returns the byte length of the longest prefix of s narrower than maxW (at least one rune).
func fitPrefix(f font.Face, s string, maxW int) int {
	best := 0
	for i := range s {
		if i == 0 {
			continue
		}
		if textWidth(f, s[:i]) > maxW {
			break
		}
		best = i
	}
	if best == 0 {
		_, size := utf8.DecodeRuneInString(s)
		best = size
	}
	return best
}

// fitFace returns the largest size (<= size) at which s fits in maxW.
func fitFace(name string, size float64, s string, spacing int, maxW int) font.Face {
	for ; size > 8; size -= 1 {
		f := face(name, size)
		if spacedWidth(f, s, spacing) <= maxW {
			return f
		}
	}
	return face(name, size)
}

// ---------- QR code ----------

func (c *canvas) qrCode(x, y, size int, text string) int {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return 0
	}
	scale := size / code.Size
	if scale < 2 {
		scale = 2
	}
	for j := 0; j < code.Size; j++ {
		for i := 0; i < code.Size; i++ {
			if code.Black(i, j) {
				c.fillRect(x+i*scale, y+j*scale, x+(i+1)*scale, y+(j+1)*scale, black)
			}
		}
	}
	return code.Size * scale
}

// ---------- output ----------

// mono returns a pure black/white copy of the top h rows (thermal printers have no grey).
func (c *canvas) mono(h int) *image.Gray {
	w := c.img.Bounds().Dx()
	h = min(h, c.img.Bounds().Dy())
	out := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if c.img.Pix[y*c.img.Stride+x] < 128 {
				out.Pix[y*out.Stride+x] = 0
			} else {
				out.Pix[y*out.Stride+x] = 255
			}
		}
	}
	return out
}
