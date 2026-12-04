// Package render draws pixel boards into raw RGB24 frames, the format the
// Pixoo frame upload takes.
//
// Frames are composited here, directly in RGB24, rather than in a GIF palette:
// the panel never receives a GIF from displayd, so overlay colours stay exact
// without reserving palette slots. GIF is only the on-disk format of the
// pre-rendered backgrounds.
package render

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"strings"
	"unicode"
)

// RGB is one pixel colour.
type RGB struct{ R, G, B uint8 }

// Hex parses "RRGGBB" (with or without a leading #).
func Hex(s string) (RGB, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return RGB{}, fmt.Errorf("render: colour %q is not RRGGBB", s)
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return RGB{}, fmt.Errorf("render: colour %q: %w", s, err)
	}
	return RGB{uint8(v >> 16), uint8(v >> 8), uint8(v)}, nil
}

// Luma is the perceived brightness, 0..255.
func (c RGB) Luma() int { return (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000 }

// Scale multiplies every channel by k (0..1).
func (c RGB) Scale(k float64) RGB {
	f := func(v uint8) uint8 { return uint8(min(255, max(0, float64(v)*k))) }
	return RGB{f(c.R), f(c.G), f(c.B)}
}

// Canvas is a W x H RGB24 frame, row-major.
type Canvas struct {
	W, H int
	Pix  []byte
}

// New returns a black canvas.
func New(w, h int) *Canvas { return &Canvas{W: w, H: h, Pix: make([]byte, w*h*3)} }

// FromRGB24 copies a raw frame into a canvas.
func FromRGB24(w, h int, pix []byte) (*Canvas, error) {
	if len(pix) != w*h*3 {
		return nil, fmt.Errorf("render: %d bytes is not a %dx%d RGB24 frame", len(pix), w, h)
	}
	return &Canvas{W: w, H: h, Pix: bytes.Clone(pix)}, nil
}

// RGB24 returns the frame bytes (shared, not copied).
func (c *Canvas) RGB24() []byte { return c.Pix }

// Set paints one pixel; points outside the canvas are ignored.
func (c *Canvas) Set(x, y int, col RGB) {
	if x < 0 || y < 0 || x >= c.W || y >= c.H {
		return
	}
	i := (y*c.W + x) * 3
	c.Pix[i], c.Pix[i+1], c.Pix[i+2] = col.R, col.G, col.B
}

// At reads one pixel (black outside the canvas).
func (c *Canvas) At(x, y int) RGB {
	if x < 0 || y < 0 || x >= c.W || y >= c.H {
		return RGB{}
	}
	i := (y*c.W + x) * 3
	return RGB{c.Pix[i], c.Pix[i+1], c.Pix[i+2]}
}

// Fill paints the whole canvas.
func (c *Canvas) Fill(col RGB) { c.Rect(0, 0, c.W-1, c.H-1, col) }

// Rect fills the inclusive rectangle (x0,y0)-(x1,y1), clipped to the canvas.
func (c *Canvas) Rect(x0, y0, x1, y1 int, col RGB) {
	x0, x1 = max(0, min(x0, x1)), min(c.W-1, max(x0, x1))
	y0, y1 = max(0, min(y0, y1)), min(c.H-1, max(y0, y1))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c.Set(x, y, col)
		}
	}
}

// Font is a fixed-width bitmap font.
type Font struct {
	W, H int
	// Gap is the blank columns between glyphs.
	Gap    int
	glyphs map[rune][]string
}

// Has reports whether the font draws r (after upper-casing).
func (f *Font) Has(r rune) bool { _, ok := f.glyphs[unicode.ToUpper(r)]; return ok }

// Width is the pixel width of s, including the gaps between glyphs.
func (f *Font) Width(s string) int {
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return n*f.W + (n-1)*f.Gap
}

// Text draws s with its top-left corner at (x, y) and returns its width.
// Letters are upper-cased; characters the font lacks draw as blanks.
func (c *Canvas) Text(f *Font, x, y int, s string, col RGB) int {
	cx := x
	for i, r := range []rune(s) {
		if i > 0 {
			cx += f.Gap
		}
		if rows, ok := f.glyphs[unicode.ToUpper(r)]; ok {
			for gy, row := range rows {
				for gx := 0; gx < len(row); gx++ {
					if row[gx] == '#' {
						c.Set(cx+gx, y+gy, col)
					}
				}
			}
		}
		cx += f.W
	}
	return f.Width(s)
}

// PNG encodes the canvas, upscaled by scale, for previews and test output.
func (c *Canvas) PNG(scale int) ([]byte, error) {
	scale = max(1, scale)
	img := image.NewRGBA(image.Rect(0, 0, c.W*scale, c.H*scale))
	for y := 0; y < c.H*scale; y++ {
		for x := 0; x < c.W*scale; x++ {
			p := c.At(x/scale, y/scale)
			img.Set(x, y, color.RGBA{p.R, p.G, p.B, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func font(w, h, gap int, src map[rune]string) *Font {
	f := &Font{W: w, H: h, Gap: gap, glyphs: map[rune][]string{}}
	for r, g := range src {
		rows := strings.Fields(g)
		if len(rows) != h {
			panic(fmt.Sprintf("render: glyph %q has %d rows, want %d", r, len(rows), h))
		}
		for _, row := range rows {
			if len(row) != w {
				panic(fmt.Sprintf("render: glyph %q row %q is not %d wide", r, row, w))
			}
		}
		f.glyphs[r] = rows
	}
	return f
}

// Font5x7 is the board's main font: digits, A-Z, space and dash, 6 px per
// character with the gap.
var Font5x7 = font(5, 7, 1, map[rune]string{
	' ': "..... ..... ..... ..... ..... ..... .....",
	'-': "..... ..... ..... ##### ..... ..... .....",
	'0': ".###. #...# #..## #.#.# ##..# #...# .###.",
	'1': "..#.. .##.. ..#.. ..#.. ..#.. ..#.. .###.",
	'2': ".###. #...# ....# ...#. ..#.. .#... #####",
	'3': "##### ...#. ..#.. ...#. ....# #...# .###.",
	'4': "...#. ..##. .#.#. #..#. ##### ...#. ...#.",
	'5': "##### #.... ####. ....# ....# #...# .###.",
	'6': "..##. .#... #.... ####. #...# #...# .###.",
	'7': "##### ....# ...#. ..#.. .#... .#... .#...",
	'8': ".###. #...# #...# .###. #...# #...# .###.",
	'9': ".###. #...# #...# .#### ....# ...#. .##..",
	'A': ".###. #...# #...# ##### #...# #...# #...#",
	'B': "####. #...# #...# ####. #...# #...# ####.",
	'C': ".###. #...# #.... #.... #.... #...# .###.",
	'D': "###.. #..#. #...# #...# #...# #..#. ###..",
	'E': "##### #.... #.... ####. #.... #.... #####",
	'F': "##### #.... #.... ####. #.... #.... #....",
	'G': ".###. #...# #.... #.### #...# #...# .####",
	'H': "#...# #...# #...# ##### #...# #...# #...#",
	'I': ".###. ..#.. ..#.. ..#.. ..#.. ..#.. .###.",
	'J': "..### ...#. ...#. ...#. ...#. #..#. .##..",
	'K': "#...# #..#. #.#.. ##... #.#.. #..#. #...#",
	'L': "#.... #.... #.... #.... #.... #.... #####",
	'M': "#...# ##.## #.#.# #.#.# #...# #...# #...#",
	'N': "#...# #...# ##..# #.#.# #..## #...# #...#",
	'O': ".###. #...# #...# #...# #...# #...# .###.",
	'P': "####. #...# #...# ####. #.... #.... #....",
	'Q': ".###. #...# #...# #...# #.#.# #..#. .##.#",
	'R': "####. #...# #...# ####. #.#.. #..#. #...#",
	'S': ".#### #.... #.... .###. ....# ....# ####.",
	'T': "##### ..#.. ..#.. ..#.. ..#.. ..#.. ..#..",
	'U': "#...# #...# #...# #...# #...# #...# .###.",
	'V': "#...# #...# #...# #...# #...# .#.#. ..#..",
	'W': "#...# #...# #...# #.#.# #.#.# #.#.# .#.#.",
	'X': "#...# #...# .#.#. ..#.. .#.#. #...# #...#",
	'Y': "#...# #...# #...# .#.#. ..#.. ..#.. ..#..",
	'Z': "##### ....# ...#. ..#.. .#... #.... #####",
})

// Font3x5 is the small label font: digits, A-Z, space and dash, 4 px per
// character with the gap.
var Font3x5 = font(3, 5, 1, map[rune]string{
	' ': "... ... ... ... ...",
	'-': "... ... ### ... ...",
	'0': "### #.# #.# #.# ###",
	'1': ".#. ##. .#. .#. ###",
	'2': "### ..# ### #.. ###",
	'3': "### ..# ### ..# ###",
	'4': "#.# #.# ### ..# ..#",
	'5': "### #.. ### ..# ###",
	'6': "### #.. ### #.# ###",
	'7': "### ..# ..# ..# ..#",
	'8': "### #.# ### #.# ###",
	'9': "### #.# ### ..# ###",
	'A': ".#. #.# ### #.# #.#",
	'B': "##. #.# ##. #.# ##.",
	'C': ".## #.. #.. #.. .##",
	'D': "##. #.# #.# #.# ##.",
	'E': "### #.. ##. #.. ###",
	'F': "### #.. ##. #.. #..",
	'G': ".## #.. #.# #.# .##",
	'H': "#.# #.# ### #.# #.#",
	'I': "### .#. .#. .#. ###",
	'J': "..# ..# ..# #.# .#.",
	'K': "#.# #.# ##. #.# #.#",
	'L': "#.. #.. #.. #.. ###",
	'M': "#.# ### ### #.# #.#",
	'N': "##. #.# #.# #.# #.#",
	'O': ".#. #.# #.# #.# .#.",
	'P': "##. #.# ##. #.. #..",
	'Q': ".#. #.# #.# ##. .##",
	'R': "##. #.# ##. #.# #.#",
	'S': ".## #.. .#. ..# ##.",
	'T': "### .#. .#. .#. .#.",
	'U': "#.# #.# #.# #.# ###",
	'V': "#.# #.# #.# #.# .#.",
	'W': "#.# #.# ### ### #.#",
	'X': "#.# #.# .#. #.# #.#",
	'Y': "#.# #.# .#. .#. .#.",
	'Z': "### ..# .#. #.. ###",
})
