package main

import (
	"embed"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
)

// Fonts: Barlow & Barlow Condensed (SIL Open Font License, see fonts/OFL-Barlow.txt).
//
//go:embed fonts/*.ttf
var fontFiles embed.FS

const (
	condBlack     = "BarlowCondensed-Black"
	condExtraBold = "BarlowCondensed-ExtraBold"
	condBold      = "BarlowCondensed-Bold"
	condSemiBold  = "BarlowCondensed-SemiBold"
	condMedium    = "BarlowCondensed-Medium"
	sansRegular   = "Barlow-Regular"
	sansMedium    = "Barlow-Medium"
	sansSemiBold  = "Barlow-SemiBold"
	sansBold      = "Barlow-Bold"
	sansItalic    = "Barlow-MediumItalic"
)

var (
	fontMu    sync.Mutex
	fontCache = map[string]*opentype.Font{}
	faceCache = map[string]font.Face{}
)

func loadFont(name string) *opentype.Font {
	if f, ok := fontCache[name]; ok {
		return f
	}
	data, err := fontFiles.ReadFile("fonts/" + name + ".ttf")
	if err != nil {
		panic(err)
	}
	f, err := opentype.Parse(data)
	if err != nil {
		panic(err)
	}
	fontCache[name] = f
	return f
}

// face returns a font face of the given family at size px.
func face(name string, size float64) font.Face {
	fontMu.Lock()
	defer fontMu.Unlock()
	key := fmt.Sprintf("%s@%.2f", name, size)
	if f, ok := faceCache[key]; ok {
		return f
	}
	f, err := opentype.NewFace(loadFont(name), &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		panic(err)
	}
	faceCache[key] = f
	return f
}

var replacer = strings.NewReplacer(
	"\u00a0", " ", "\u202f", " ", "\u2009", " ", "\t", " ", "\r", "",
	"\u200b", "", "\u200d", "", "\ufe0f", "",
)

// clean removes characters the fonts cannot draw (emoji, etc.) so that a
// customer note full of emoji still prints nicely.
func clean(s string) string {
	fontMu.Lock()
	defer fontMu.Unlock()
	f := loadFont(sansRegular)
	var buf sfnt.Buffer
	s = replacer.Replace(s)
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == ' ' {
			b.WriteRune(r)
			continue
		}
		if idx, err := f.GlyphIndex(&buf, r); err == nil && idx != 0 {
			b.WriteRune(r)
		}
	}
	// collapse runs of spaces created by removed characters
	out := b.String()
	for strings.Contains(out, "  ") {
		out = strings.ReplaceAll(out, "  ", " ")
	}
	return strings.TrimSpace(out)
}
