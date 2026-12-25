package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// encodePNG encodes the black & white ticket as a small 1-bit-looking PNG.
func encodePNG(img image.Image) []byte {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	_ = enc.Encode(&buf, img)
	return buf.Bytes()
}

// mockup puts the ticket on a "paper" background with torn edges, for showing the design.
func mockup(t *image.Gray) image.Image {
	tw, th := t.Bounds().Dx(), t.Bounds().Dy()
	margin := 56
	tooth := 14
	paperPad := 18
	W := tw + 2*margin + 2*paperPad
	H := th + 2*margin + 2*paperPad + 2*tooth
	bg := color.RGBA{0xE9, 0xE5, 0xDD, 0xFF}
	paper := color.RGBA{0xFF, 0xFE, 0xFB, 0xFF}
	ink := color.RGBA{0x1E, 0x1D, 0x22, 0xFF}
	out := image.NewRGBA(image.Rect(0, 0, W, H))
	draw.Draw(out, out.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)

	px0, px1 := margin, W-margin
	py0, py1 := margin+tooth, H-margin-tooth
	inPaper := func(x, y int) bool {
		if x < px0 || x >= px1 {
			return false
		}
		d := (x - px0) % (2 * tooth)
		if d > tooth {
			d = 2*tooth - d
		}
		return y >= py0-d && y < py1+d
	}
	// soft shadow
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if inPaper(x, y) {
				continue
			}
			best := 99
			for dy := -10; dy <= 2; dy += 2 {
				for dx := -6; dx <= 6; dx += 2 {
					if inPaper(x+dx, y+dy) {
						d := max(abs(dx), abs(dy+4))
						best = min(best, d)
					}
				}
			}
			if best < 12 {
				a := 0.10 * (1 - float64(best)/12)
				o := out.RGBAAt(x, y)
				out.SetRGBA(x, y, color.RGBA{uint8(float64(o.R) * (1 - a)), uint8(float64(o.G) * (1 - a)), uint8(float64(o.B) * (1 - a)), 255})
			}
		}
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if inPaper(x, y) {
				out.SetRGBA(x, y, paper)
			}
		}
	}
	ox, oy := margin+paperPad, margin+tooth+paperPad
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			if t.Pix[y*t.Stride+x] == 0 {
				out.SetRGBA(ox+x, oy+y, ink)
			}
		}
	}
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
