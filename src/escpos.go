package main

import (
	"bytes"
	"image"
)

// escposRaster converts a black & white ticket into ESC/POS commands
// (GS v 0 raster image), understood by almost all receipt printers
// (Epson, Aures, Bixolon, Xprinter, Star in ESC/POS mode...).
// It never sends the "open cash drawer" command.
func escposRaster(img *image.Gray, cut bool) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	bpr := (w + 7) / 8
	var b bytes.Buffer
	b.Write([]byte{0x1B, 0x40}) // ESC @ : reset
	const band = 128            // send the image in strips, gentle on small printer buffers
	for y0 := 0; y0 < h; y0 += band {
		rows := min(band, h-y0)
		b.Write([]byte{0x1D, 0x76, 0x30, 0x00, byte(bpr), byte(bpr >> 8), byte(rows), byte(rows >> 8)})
		for y := y0; y < y0+rows; y++ {
			line := img.Pix[y*img.Stride : y*img.Stride+w]
			for bx := 0; bx < bpr; bx++ {
				var v byte
				for bit := 0; bit < 8; bit++ {
					x := bx*8 + bit
					if x < w && line[x] < 128 {
						v |= 0x80 >> bit
					}
				}
				b.WriteByte(v)
			}
		}
	}
	if cut {
		b.Write([]byte{0x1D, 0x56, 0x42, 0x00}) // GS V B 0 : feed to the cutter and cut
	} else {
		b.Write([]byte{0x1B, 0x64, 0x06}) // ESC d 6 : feed 6 lines so the ticket can be torn off
	}
	return b.Bytes()
}
