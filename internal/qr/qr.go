// Package qr draws QR symbols into panel frames.
//
// The Pixoo has no QR command: a symbol is just pixels, so it goes out through
// the same RGB24 frame upload the animation path uses. Three properties of the
// hardware decide how it is drawn, all measured on a simulated 64x64 panel
// (LED dot spread + camera blur, decoded with a ZXing-based reader):
//
//   - One LED per module. Two LEDs per module looks better on paper but is
//     worse in practice: the centre of an even-scaled module falls on the gap
//     between the LEDs, and the symbol stopped decoding in every blur/brightness
//     combination tested. At one LED per module the sample point is the LED
//     itself, which decodes with margin.
//   - Standard polarity. Light modules are lit and dark modules are off.
//     Inverted symbols (lit modules on a dark background) are rejected by
//     ZXing-based scanners.
//   - A light quiet zone of four modules, with the rest of the panel dark. The
//     spec's quiet zone is what makes the symbol findable; the dark margin
//     around it keeps the lit area down and does not hurt decoding.
//
// Geometry is the only hard limit: a 64x64 panel fits QR version 9 (53x53
// modules) plus a four-module quiet zone, which is 61x61 pixels. That caps a
// byte-mode payload at 230 bytes at ECC L, 180 at M, 130 at Q and 98 at H.
// Larger versions do not get harder to scan — every module is still one LED —
// they just make the code physically bigger.
package qr

import (
	"fmt"
	"image/color"
	"strings"

	bqr "github.com/boombuler/barcode/qr"
	"github.com/csubj/displays/internal/render"
)

// QuietZone is the light margin the QR spec requires around a symbol, in
// modules. Shrinking it to 2 buys one more version (10) on a 64x64 panel but
// leaves less for a scanner to lock onto; four is the safe default.
const QuietZone = 4

// Level is a QR error-correction level.
type Level string

const (
	LevelLow      Level = "L"
	LevelMedium   Level = "M"
	LevelQuartile Level = "Q"
	LevelHigh     Level = "H"
)

// ParseLevel reads an error-correction level, defaulting to M when empty. M is
// the default because a diffused LED panel loses modules to bloom at the edges
// and the redundancy costs nothing at this payload size.
func ParseLevel(s string) (Level, error) {
	switch Level(strings.ToUpper(strings.TrimSpace(s))) {
	case "":
		return LevelMedium, nil
	case LevelLow:
		return LevelLow, nil
	case LevelMedium:
		return LevelMedium, nil
	case LevelQuartile:
		return LevelQuartile, nil
	case LevelHigh:
		return LevelHigh, nil
	default:
		return "", fmt.Errorf("qr: error correction %q is not L, M, Q or H", s)
	}
}

// Symbol is an encoded QR symbol: its module grid including the quiet zone.
// Module (0,0) is the top-left corner of the quiet zone.
type Symbol struct {
	n   int
	mod []bool // row-major; true is a dark module
}

// Encode builds the symbol for text at level. The payload is whatever the
// caller wants scanned: a URL, plain text, or a WIFI: string from Wifi.String.
func Encode(text string, level Level) (*Symbol, error) {
	if text == "" {
		return nil, fmt.Errorf("qr: payload is empty")
	}
	var lv bqr.ErrorCorrectionLevel
	switch level {
	case LevelLow:
		lv = bqr.L
	case LevelQuartile:
		lv = bqr.Q
	case LevelHigh:
		lv = bqr.H
	default:
		lv = bqr.M
	}
	code, err := bqr.Encode(text, lv, bqr.Auto)
	if err != nil {
		return nil, fmt.Errorf("qr: encode: %w", err)
	}
	b := code.Bounds()
	n := b.Dx() + 2*QuietZone
	sym := &Symbol{n: n, mod: make([]bool, n*n)}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			if code.At(x, y) == color.Black {
				sym.set(x+QuietZone, y+QuietZone, true)
			}
		}
	}
	return sym, nil
}

// Size is the symbol's edge length in modules, quiet zone included.
func (s *Symbol) Size() int { return s.n }

// Modules is the symbol's edge length without the quiet zone.
func (s *Symbol) Modules() int { return s.n - 2*QuietZone }

// At reports whether the module at (x, y) is dark. Out-of-range is light.
func (s *Symbol) At(x, y int) bool {
	if x < 0 || y < 0 || x >= s.n || y >= s.n {
		return false
	}
	return s.mod[y*s.n+x]
}

func (s *Symbol) set(x, y int, dark bool) {
	if x < 0 || y < 0 || x >= s.n || y >= s.n {
		return
	}
	s.mod[y*s.n+x] = dark
}

// Canvas draws the symbol on a w x h panel at one pixel per module, centred,
// with the quiet zone light and everything else dark. It returns an error when
// the symbol does not fit: that means the payload is too long for this panel,
// not that the request is malformed.
func (s *Symbol) Canvas(w, h int) (*render.Canvas, error) {
	if s.n > w || s.n > h {
		return nil, fmt.Errorf("qr: symbol is %dx%d modules including a %d-module quiet zone, panel is %dx%d (shorten the payload or lower the error correction)",
			s.n, s.n, QuietZone, w, h)
	}
	c := render.New(w, h)
	offX, offY := (w-s.n)/2, (h-s.n)/2
	for y := 0; y < s.n; y++ {
		for x := 0; x < s.n; x++ {
			if s.At(x, y) {
				c.Set(offX+x, offY+y, dark)
			} else {
				c.Set(offX+x, offY+y, light)
			}
		}
	}
	return c, nil
}

var (
	// light is the lit module colour: white at full brightness, so the panel's
	// brightness setting is the only thing that scales it.
	light = render.RGB{R: 255, G: 255, B: 255}
	// dark is an unlit module. The surrounding margin stays black too.
	dark = render.RGB{}
)
